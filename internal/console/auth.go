package console

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

// person is who is signed in, as geass-auth says.
type person struct {
	UserID         string
	Email          string
	OrganizationID string
	// Role is the person's role in the organization: owner, admin, or member.
	Role string
}

func (p person) canConnectServers() bool { return p.Role == "owner" || p.Role == "admin" }

// signedIn asks geass-auth who the request's session belongs to. Its cookie is on the console's host, which geass-auth
// shares.
func (c *Console) signedIn(ctx context.Context, r *http.Request) (person, error) {
	cookie := r.Header.Get("Cookie")
	if cookie == "" {
		return person{}, errNoSession
	}
	key := "cookie:" + hashOf(cookie)
	if p, ok := c.cache.get(key, c.now()); ok {
		return p, nil
	}
	p, err := c.askSession(ctx, r)
	if err == nil {
		c.cache.put(key, p, c.now())
	}
	return p, err
}

func (c *Console) askSession(ctx context.Context, r *http.Request) (person, error) {
	var session struct {
		User struct {
			ID    string `json:"id"`
			Email string `json:"email"`
		} `json:"user"`
		Session struct {
			ActiveOrganizationID string `json:"activeOrganizationId"`
		} `json:"session"`
	}
	if err := c.authGet(ctx, r, "/auth/api/get-session", &session); err != nil {
		return person{}, err
	}
	if session.User.Email == "" || session.User.ID == "" {
		return person{}, errNoSession
	}
	p := person{UserID: session.User.ID, Email: session.User.Email, OrganizationID: session.Session.ActiveOrganizationID}
	if p.OrganizationID == "" {
		return p, nil
	}
	var member struct {
		Role string `json:"role"`
	}
	err := c.authGet(ctx, r, "/auth/api/organization/get-active-member", &member)
	var refused *refusedError
	if errors.As(err, &refused) {
		// The session still names an organization the person was removed from or left.
		p.OrganizationID = ""
		return p, nil
	}
	if err != nil {
		return person{}, err
	}
	p.Role = member.Role
	return p, nil
}

func (c *Console) authGet(ctx context.Context, r *http.Request, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Config.AuthURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Cookie", r.Header.Get("Cookie"))
	req.Header.Set("X-Forwarded-For", clientIP(r))
	resp, err := c.http().Do(req)
	if err != nil {
		return fmt.Errorf("ask geass-auth: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return errNoSession
	}
	if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
		return &refusedError{status: resp.Status, path: path}
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("geass-auth answered %s for %s", resp.Status, path)
	}
	// A request with no session gets "null".
	if bytes.Equal(bytes.TrimSpace(body), []byte("null")) {
		return errNoSession
	}
	return json.Unmarshal(body, out)
}

// internalPost calls geass-auth's internal API with the console's token, and decodes the answer into out.
func (c *Console) internalPost(ctx context.Context, path string, body any, cookie string, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Config.AuthURL+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Config.AuthToken)
	req.Header.Set(internalHeader, "1")
	if cookie != "" {
		req.Header.Set(sessionCookieHeader, cookie)
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return fmt.Errorf("ask geass-auth: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnauthorized {
		return &refusedError{status: resp.Status, path: path}
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("geass-auth answered %s for %s", resp.Status, path)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

// bearerPerson is who a command line's access token belongs to, in the organization it names. geass-auth's userinfo
// checks the token, and the membership is read again for each organization.
func (c *Console) bearerPerson(ctx context.Context, token, organizationID string) (person, error) {
	key := "bearer:" + hashOf(token) + ":" + organizationID
	if p, ok := c.cache.get(key, c.now()); ok {
		return p, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Config.AuthURL+"/auth/api/oauth2/userinfo", nil)
	if err != nil {
		return person{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.http().Do(req)
	if err != nil {
		return person{}, fmt.Errorf("ask geass-auth: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 && resp.StatusCode < 500 {
		return person{}, errNoSession
	}
	if resp.StatusCode != http.StatusOK {
		return person{}, fmt.Errorf("geass-auth answered %s for userinfo", resp.Status)
	}
	var info struct {
		Sub   string `json:"sub"`
		Email string `json:"email"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&info); err != nil || info.Sub == "" {
		return person{}, errNoSession
	}
	p := person{UserID: info.Sub, Email: info.Email}
	var member struct {
		OrganizationID string `json:"organizationId"`
		Role           string `json:"role"`
	}
	err = c.internalPost(ctx, "/internal/members/role", map[string]string{"userId": info.Sub, "organizationId": organizationID}, "", &member)
	var refused *refusedError
	if err != nil && !errors.As(err, &refused) {
		return person{}, err
	}
	if err == nil {
		p.OrganizationID, p.Role = member.OrganizationID, member.Role
	}
	c.cache.put(key, p, c.now())
	return p, nil
}

// keyOrganization is the organization an API key belongs to. It does not change, so it is kept longer.
func (c *Console) keyOrganization(ctx context.Context, key string) (string, error) {
	cacheKey := "key:" + hashOf(key)
	if p, ok := c.cache.get(cacheKey, c.now()); ok {
		return p.OrganizationID, nil
	}
	var found struct {
		OrganizationID string `json:"organizationId"`
	}
	if err := c.internalPost(ctx, "/internal/api-keys/organization", map[string]string{"key": key}, "", &found); err != nil {
		var refused *refusedError
		if errors.As(err, &refused) {
			return "", errNoSession
		}
		return "", err
	}
	c.cache.put(cacheKey, person{OrganizationID: found.OrganizationID}, c.now())
	return found.OrganizationID, nil
}

// cliClientID is the command line's client in geass-auth. The first person signed in makes it.
func (c *Console) cliClientID(ctx context.Context, cookie string) (string, error) {
	c.cliMu.Lock()
	defer c.cliMu.Unlock()
	if c.cliClient != "" {
		return c.cliClient, nil
	}
	var made struct {
		ClientID string `json:"clientId"`
	}
	if err := c.internalPost(ctx, "/internal/cli-client", map[string]string{}, cookie, &made); err != nil {
		return "", err
	}
	c.cliClient = made.ClientID
	return made.ClientID, nil
}

// authCache keeps answers from geass-auth for a short time, so each API request does not ask again.
type authCache struct {
	mu      sync.Mutex
	entries map[string]cached
}

type cached struct {
	p     person
	until time.Time
}

const (
	authCacheFor  = 15 * time.Second
	authCacheSize = 5000
)

func (a *authCache) get(key string, now time.Time) (person, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	e, ok := a.entries[key]
	if !ok || now.After(e.until) {
		return person{}, false
	}
	return e.p, true
}

func (a *authCache) put(key string, p person, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.entries == nil || len(a.entries) >= authCacheSize {
		a.entries = map[string]cached{}
	}
	a.entries[key] = cached{p: p, until: now.Add(authCacheFor)}
}

func (a *authCache) forget(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.entries, key)
}

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// refusedError is geass-auth refusing a request, as opposed to failing.
type refusedError struct{ status, path string }

func (e *refusedError) Error() string { return "geass-auth refused " + e.path + ": " + e.status }

// authDeleteOrganization has geass-auth delete the organization, as the owner whose session cookie the request carries.
func (c *Console) authDeleteOrganization(ctx context.Context, r *http.Request, organizationID, confirmName string) error {
	body, err := json.Marshal(map[string]string{"organizationId": organizationID, "confirmName": confirmName})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Config.AuthURL+"/internal/organizations/delete", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Config.AuthToken)
	req.Header.Set(sessionCookieHeader, r.Header.Get("Cookie"))
	req.Header.Set(internalHeader, "1")
	req.Header.Set("X-Forwarded-For", clientIP(r))
	resp, err := c.http().Do(req)
	if err != nil {
		return fmt.Errorf("ask geass-auth to delete the organization: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("geass-auth answered %s to deleting the organization", resp.Status)
	}
	return nil
}
