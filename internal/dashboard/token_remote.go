package dashboard

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/degoke/geass/pkg/apitokens"
)

// On a hosted cluster the organization's API keys are kept in geass-auth (Better Auth's API key plugin), and the
// dashboard checks, lists, makes, and deletes them there. The customer's operator learns where from these, which the
// console sets (internal/console).
const (
	envAuthURL          = "GEASS_AUTH_URL"
	envAuthOrganization = "GEASS_AUTH_ORGANIZATION"
	envAuthCredential   = "GEASS_AUTH_KEY_CREDENTIAL"
	envAuthCA           = "GEASS_AUTH_CA"

	// remoteKeyCacheFor is how long a good answer about a key is kept, so a revoked key stops working within it.
	remoteKeyCacheFor = 30 * time.Second
)

// What the metadata of a key says of its limits. Its scopes are the key's permissions.
const (
	metadataScoped      = "scoped"
	metadataProjects    = "projects"
	metadataOnlyCreated = "onlyCreated"
)

var errRemoteCreate = errors.New("a key of a hosted cluster is made by geass-auth, not added to the records")

// remoteTokens is geass-auth's key routes, for one organization.
type remoteTokens struct {
	url, organization, credential string
	http                          *http.Client
	now                           func() time.Time
	verified                      sync.Map // sha256 of a key -> remoteVerdict
}

type remoteVerdict struct {
	record apitokens.Record
	until  time.Time
}

// remoteTokensFromEnv is geass-auth when the console set it up for this cluster, or nil.
func remoteTokensFromEnv() *remoteTokens {
	url, org, credential := os.Getenv(envAuthURL), os.Getenv(envAuthOrganization), os.Getenv(envAuthCredential)
	if url == "" || org == "" || credential == "" {
		return nil
	}
	return &remoteTokens{url: strings.TrimSuffix(url, "/"), organization: org, credential: credential,
		http: authHTTPClient(os.Getenv(envAuthCA)), now: time.Now}
}

// authHTTPClient reaches geass-auth, and trusts only its certificate when there is one.
func authHTTPClient(caPEM string) *http.Client {
	transport := directTransport()
	if caPEM != "" {
		// A certificate that does not read leaves the pool empty, so that every call fails rather than falls back.
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM([]byte(caPEM))
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return &http.Client{Timeout: 10 * time.Second, Transport: transport}
}

// directTransport dials geass-auth itself. A customer's operator sends the *.svc names of Go's default transport
// through the customer's API server (--outside-cluster), and geass-auth runs on the management cluster, not there.
// It trusts only geass-auth's certificate when GEASS_AUTH_CA is set.
func directTransport() *http.Transport {
	return &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns:        10,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}
}

// remote is geass-auth, or nil when this cluster keeps its own tokens.
func (s *Server) remote() *remoteTokens {
	s.remoteOnce.Do(func() {
		if s.remoteTokens == nil {
			s.remoteTokens = remoteTokensFromEnv()
		}
	})
	return s.remoteTokens
}

// remoteKey is a key as geass-auth describes it.
type remoteKey struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	ConfigID string            `json:"configId"`
	Metadata map[string]string `json:"metadata"`
	// Permissions are Better Auth's own: the scopes, by what they are about ({"apps": ["read", "write"]}).
	Permissions map[string][]string `json:"permissions"`
	ExpiresAt   *time.Time          `json:"expiresAt"`
	CreatedAt   *time.Time          `json:"createdAt"`
	LastRequest *time.Time          `json:"lastRequest"`
}

var scopeOfConfig = map[string]string{
	"workspace":   apitokens.ScopeWorkspace,
	"project":     apitokens.ScopeProject,
	"deploy-hook": apitokens.ScopeService,
}

func configOfScope(scope string) string {
	for config, s := range scopeOfConfig {
		if s == scope {
			return config
		}
	}
	return ""
}

// scopeOfKey is the scope a presented key's prefix says, or "".
func scopeOfKey(presented string) string {
	switch {
	case strings.HasPrefix(presented, "gsw_"):
		return apitokens.ScopeWorkspace
	case strings.HasPrefix(presented, "gsp_"):
		return apitokens.ScopeProject
	case strings.HasPrefix(presented, "gsh_"):
		return apitokens.ScopeService
	}
	return ""
}

func (k remoteKey) record() apitokens.Record {
	record := apitokens.Record{
		ID: k.ID, Name: k.Name, Scope: scopeOfConfig[k.ConfigID],
		Project: k.Metadata["project"], Environment: k.Metadata["environment"], App: k.Metadata["app"], Role: k.Metadata[formRole],
		CreatedBy: k.Metadata["createdBy"], ExpiresAt: k.ExpiresAt, LastUsedAt: k.LastRequest,
	}
	// A key stores the role apitokens.New gave it. One without is given the weakest.
	if record.Role == "" {
		record.Role = apitokens.RoleViewer
	}
	if k.CreatedAt != nil {
		record.CreatedAt = *k.CreatedAt
	}
	record.Scopes = apitokens.ScopesOfPermissions(k.Permissions)
	if projects := k.Metadata[metadataProjects]; projects != "" {
		record.Projects = strings.Split(projects, ",")
	}
	record.OnlyCreated = k.Metadata[metadataOnlyCreated] == boolTrue
	// A key that says it has scopes and comes without them is no key for everything: it is one that cannot be read.
	if k.Metadata[metadataScoped] == boolTrue && !record.Scoped() {
		record.Scope = ""
	}
	return record
}

func (t *remoteTokens) call(ctx context.Context, route string, body, out any) (int, error) {
	return t.callPath(ctx, "/internal/api-keys/"+route, body, out)
}

// callPath asks one of geass-auth's internal routes, for this organization.
func (t *remoteTokens) callPath(ctx context.Context, path string, body, out any) (int, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url+path, bytes.NewReader(raw))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+t.credential)
	req.Header.Set("X-Geass-Organization", t.organization)
	req.Header.Set("X-Geass-Internal", "1")
	resp, err := t.http.Do(req)
	if err != nil {
		return 0, fmt.Errorf("reach geass-auth: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode != http.StatusOK {
		var problem struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &problem)
		return resp.StatusCode, fmt.Errorf("geass-auth answered %s: %s", resp.Status, problem.Message)
	}
	if out == nil {
		return resp.StatusCode, nil
	}
	return resp.StatusCode, json.Unmarshal(data, out)
}

// verify is the record of a working key, or errInvalidToken.
func (t *remoteTokens) verify(ctx context.Context, presented string) (*apitokens.Record, error) {
	sum := sha256.Sum256([]byte(presented))
	cacheKey := hex.EncodeToString(sum[:])
	if cached, ok := t.verified.Load(cacheKey); ok {
		verdict := cached.(remoteVerdict)
		if t.now().Before(verdict.until) {
			record := verdict.record
			return &record, nil
		}
		t.verified.Delete(cacheKey)
	}
	var answer struct {
		Valid bool      `json:"valid"`
		Key   remoteKey `json:"key"`
	}
	if _, err := t.call(ctx, "verify", map[string]string{"key": presented}, &answer); err != nil {
		return nil, err
	}
	if !answer.Valid {
		return nil, errInvalidToken
	}
	record := answer.Key.record()
	if record.Expired(t.now()) {
		return nil, errInvalidToken
	}
	t.verified.Store(cacheKey, remoteVerdict{record: record, until: t.now().Add(remoteKeyCacheFor)})
	return &record, nil
}

func (t *remoteTokens) list(ctx context.Context) (map[string]apitokens.Record, error) {
	var answer struct {
		Keys []remoteKey `json:"keys"`
	}
	if _, err := t.call(ctx, "list", map[string]string{}, &answer); err != nil {
		return nil, err
	}
	records := make(map[string]apitokens.Record, len(answer.Keys))
	for _, key := range answer.Keys {
		records[key.ID] = key.record()
	}
	return records, nil
}

// create makes a key in geass-auth as the person with actorEmail, who must be an owner or admin of the organization.
func (t *remoteTokens) create(ctx context.Context, request apitokens.Request, actorEmail string) (string, apitokens.Record, error) {
	metadata := map[string]string{"createdBy": request.CreatedBy}
	for key, value := range map[string]string{"project": request.Project, "environment": request.Environment, "app": request.App, formRole: request.Role} {
		if value != "" {
			metadata[key] = value
		}
	}
	body := map[string]any{
		"configId": configOfScope(request.Scope), pathNameParam: request.Name, "expiresInDays": request.ExpiresInDays,
		"metadata": metadata, "actorEmail": actorEmail,
	}
	if len(request.Scopes) > 0 {
		body["permissions"] = apitokens.PermissionsOfScopes(request.Scopes)
		metadata[metadataScoped] = boolTrue
		if len(request.Projects) > 0 {
			metadata[metadataProjects] = strings.Join(request.Projects, ",")
		}
		if request.OnlyCreated {
			metadata[metadataOnlyCreated] = boolTrue
		}
	}
	var answer struct {
		Key    string    `json:"key"`
		Record remoteKey `json:"record"`
	}
	status, err := t.call(ctx, "create", body, &answer)
	if status == http.StatusForbidden {
		return "", apitokens.Record{}, errTokensViewOnly
	}
	if err != nil {
		return "", apitokens.Record{}, err
	}
	record := answer.Record.record()
	if len(record.Scopes) != len(request.Scopes) {
		// An older geass-auth makes the key and drops its scopes. A key that can do more than was asked must not be used.
		if err := t.delete(ctx, []string{record.ID}); err != nil {
			return "", apitokens.Record{}, fmt.Errorf("remove a key that has no scopes: %w", err)
		}
		return "", apitokens.Record{}, errors.New("geass-auth does not know scopes: update it")
	}
	return answer.Key, record, nil
}

func (t *remoteTokens) delete(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := t.call(ctx, "delete", map[string]any{"ids": ids}, nil)
	t.verified.Clear()
	return err
}
