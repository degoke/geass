// Package console is the page where a hosted customer connects servers, and the join script those servers run. It runs
// in the control plane host on a management server. Sign-up and sign-in are the geass-auth service's, which the console
// serves under /auth/.
package console

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/internal/controller"
	"github.com/degoke/geass/pkg/release"
)

const (
	// LabelOrganization names the geass-auth organization a control plane or a join token belongs to.
	LabelOrganization = "geass.dev/organization"
	labelJoinToken    = "geass.dev/join-token"

	tokenPrefix  = "gjt_"
	tokenTTL     = time.Hour
	authPrefix   = "/auth/"
	joinPrefix   = "/join/"
	joinTries    = 40
	joinWaitSecs = 15

	// The ID token claims the customer's dashboard checks: the organization it belongs to, and the person's role there.
	claimOrganization = "organization_id"
	claimRole         = "org_role"
	clientSecretKey   = "clientSecret"

	// internalHeader marks the console's own requests to geass-auth's internal API. The proxy removes it, and the
	// session cookie header, from every request it forwards.
	internalHeader      = "X-Geass-Internal"
	sessionCookieHeader = "X-Session-Cookie"
	// dashboardRefreshMinutes is how often a customer's dashboard asks geass-auth again about each person signed in.
	dashboardRefreshMinutes = 5
	// maxOpenTokens is how many unused join tokens one organization may have.
	maxOpenTokens = 10
)

// clientIP is the visitor's address. Traefik replaces any X-Forwarded-For a visitor sends with the address it saw, so
// its last entry is the visitor. A request that did not pass Traefik has its remote address.
func clientIP(r *http.Request) string {
	if forwarded := r.Header.Values("X-Forwarded-For"); len(forwarded) > 0 {
		parts := strings.Split(forwarded[len(forwarded)-1], ",")
		if ip := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); ip != nil {
			return ip.String()
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// refuseEncodedPaths refuses a path with encoded dots or slashes, or backslashes, which geass-auth would read as
// another path than the one matched here.
func refuseEncodedPaths(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		escaped := strings.ToLower(r.URL.EscapedPath())
		for _, bad := range []string{"%2e", "%2f", "%5c", "\\", ".."} {
			if strings.Contains(escaped, bad) {
				http.Error(w, "Bad request", http.StatusBadRequest)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// Config is what the console needs to know about the management server.
type Config struct {
	// Host is the console's public host name, such as console.app.example.com.
	Host string
	// Domain is the domain of the customers' host names: <name>.<Domain> and <name>-api.<Domain>.
	Domain string
	// Address is the management server's public IP address.
	Address string
	// Namespace holds the customers' control planes and the join tokens.
	Namespace string
	// AuthURL is geass-auth inside the cluster, such as https://geass-auth.geass-production.svc:3000.
	AuthURL string
	// AuthCA is the PEM certificate that geass-auth serves HTTPS with. Empty means the system's roots.
	AuthCA string
	// AuthToken authenticates the console to geass-auth's internal API.
	AuthToken string
	// K3sVersion is the release a new control plane runs. Empty means the release Geass is tested on.
	K3sVersion string
	// MaxControlPlanes and MaxNewPerHour limit how many control planes there are, and how many are made in an hour.
	// Zero means DefaultMaxControlPlanes and DefaultMaxNewPerHour.
	MaxControlPlanes, MaxNewPerHour int
}

// The limits when the console Secret does not set them.
const (
	DefaultMaxControlPlanes = 200
	DefaultMaxNewPerHour    = 20
)

var errFull = errors.New("the management server takes no new clusters now")

// roomForOne says whether one more control plane may be made now.
func (c *Console) roomForOne(ctx context.Context) error {
	var all geassv1alpha1.GeassControlPlaneList
	if err := c.Client.List(ctx, &all, client.InNamespace(c.Config.Namespace)); err != nil {
		return err
	}
	limit, perHour := c.Config.MaxControlPlanes, c.Config.MaxNewPerHour
	if limit <= 0 {
		limit = DefaultMaxControlPlanes
	}
	if perHour <= 0 {
		perHour = DefaultMaxNewPerHour
	}
	recent := 0
	for _, cp := range all.Items {
		if c.now().Sub(cp.CreationTimestamp.Time) < time.Hour {
			recent++
		}
	}
	if len(all.Items) >= limit || recent >= perHour {
		return fmt.Errorf("%w: %d control planes, %d made in the last hour", errFull, len(all.Items), recent)
	}
	return nil
}

// Console serves the console page, the join script, and geass-auth's pages.
type Console struct {
	Client client.Client
	Config Config
	HTTP   *http.Client
	Now    func() time.Time

	// transport reaches geass-auth. Handler sets it.
	transport http.RoundTripper
}

func (c *Console) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Console) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 15 * time.Second, Transport: c.transport}
}

// authTransport trusts only geass-auth's certificate, when there is one.
func authTransport(caPEM string) (http.RoundTripper, error) {
	if caPEM == "" {
		return http.DefaultTransport, nil
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(caPEM)) {
		return nil, errors.New("the geass-auth certificate is not PEM")
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	return t, nil
}

// Handler routes the console's requests.
func (c *Console) Handler() (http.Handler, error) {
	auth, err := url.Parse(c.Config.AuthURL)
	if err != nil || auth.Host == "" {
		return nil, fmt.Errorf("the geass-auth address %q is not a URL", c.Config.AuthURL)
	}
	if c.transport, err = authTransport(c.Config.AuthCA); err != nil {
		return nil, err
	}
	proxy := &httputil.ReverseProxy{Transport: c.transport, Rewrite: func(pr *httputil.ProxyRequest) {
		pr.SetURL(auth)
		pr.Out.Host = pr.In.Host
		// geass-auth trusts an X-Forwarded-For with one address: the visitor, as Traefik saw them.
		pr.Out.Header.Set("X-Forwarded-For", clientIP(pr.In))
		pr.Out.Header.Del(internalHeader)
		pr.Out.Header.Del(sessionCookieHeader)
	}}
	mux := http.NewServeMux()
	mux.Handle(authPrefix, refuseEncodedPaths(proxy))
	mux.HandleFunc("GET "+joinPrefix+"{token}", c.join)
	mux.HandleFunc("POST /join-tokens", c.newToken)
	mux.HandleFunc("POST /delete-organization", c.deleteOrganization)
	mux.HandleFunc("GET /{$}", c.home)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	return mux, nil
}

// ControlPlaneName is the name of an organization's control plane. Organization IDs mix upper and lower case, which a
// host name cannot keep, so the name is a hash of the ID.
func ControlPlaneName(organizationID string) string {
	sum := sha256.Sum256([]byte(organizationID))
	return "c-" + hex.EncodeToString(sum[:10])
}

func tokenSecretName(token string) string {
	sum := sha256.Sum256([]byte(token))
	return "join-" + hex.EncodeToString(sum[:10])
}

func newToken() (string, error) {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	var b strings.Builder
	b.WriteString(tokenPrefix)
	for range 32 {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", err
		}
		b.WriteByte(alphabet[n.Int64()])
	}
	return b.String(), nil
}

// controlPlane is the organization's control plane, or nil.
func (c *Console) controlPlane(ctx context.Context, organizationID string) (*geassv1alpha1.GeassControlPlane, error) {
	cp := &geassv1alpha1.GeassControlPlane{}
	err := c.Client.Get(ctx, client.ObjectKey{Namespace: c.Config.Namespace, Name: ControlPlaneName(organizationID)}, cp)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err == nil && cp.Labels[LabelOrganization] != organizationID {
		return nil, fmt.Errorf("the control plane %s belongs to another organization", cp.Name)
	}
	return cp, err
}

func controlPlaneReady(cp *geassv1alpha1.GeassControlPlane) bool {
	for _, cond := range cp.Status.Conditions {
		if cond.Type == "Ready" {
			return cond.Status == metav1.ConditionTrue
		}
	}
	return false
}

func dashboardHost(name, domain string) string { return name + "." + domain }

func credentialsName(name string) string { return name + "-dashboard-oidc" }

var errNoClient = errors.New("the dashboard has no sign-in client yet")

// ensureControlPlane makes the organization's control plane unless it exists. Its dashboard's sign-in client was made
// with the join token.
func (c *Console) ensureControlPlane(ctx context.Context, organizationID string) (*geassv1alpha1.GeassControlPlane, error) {
	if cp, err := c.controlPlane(ctx, organizationID); err != nil || cp != nil {
		return cp, err
	}
	name := ControlPlaneName(organizationID)
	credentials := credentialsName(name)
	secret := &corev1.Secret{}
	if err := c.Client.Get(ctx, client.ObjectKey{Namespace: c.Config.Namespace, Name: credentials}, secret); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, errNoClient
		}
		return nil, err
	}
	clientID := string(secret.Data["clientID"])
	if clientID == "" {
		return nil, errNoClient
	}
	if err := c.roomForOne(ctx); err != nil {
		return nil, err
	}
	version := c.Config.K3sVersion
	if version == "" {
		version = release.DefaultK3s
	}
	cp := &geassv1alpha1.GeassControlPlane{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: c.Config.Namespace, Labels: map[string]string{LabelOrganization: organizationID}},
		Spec: geassv1alpha1.GeassControlPlaneSpec{
			Version: version,
			Address: c.Config.Address,
			APIHost: name + "-api." + c.Config.Domain,
			Dashboard: &geassv1alpha1.GeassControlPlaneDashboard{
				Host: dashboardHost(name, c.Config.Domain),
				OIDC: geassv1alpha1.GeassPlatformOIDCSpec{
					DisplayName:   "Geass",
					Issuer:        c.issuer(),
					ClientID:      clientID,
					CredentialRef: &corev1.LocalObjectReference{Name: credentials},
					RoleClaim:     claimRole,
					RoleMap:       map[string]string{"owner": "admin", "admin": "admin", "member": "viewer"},
					RequireClaim:  map[string]string{claimOrganization: organizationID},
					// A role that changed, or a person who left or was removed, ends their sessions within minutes.
					RefreshMinutes: dashboardRefreshMinutes,
					// The command line signs in with geass-auth's access tokens for this dashboard.
					AccessTokens: &geassv1alpha1.GeassPlatformOIDCAccessTokensSpec{Enabled: true, Audience: "https://" + dashboardHost(name, c.Config.Domain)},
				},
			},
		},
	}
	if err := c.Client.Create(ctx, cp); err != nil {
		if apierrors.IsAlreadyExists(err) {
			return c.controlPlane(ctx, organizationID)
		}
		return nil, err
	}
	logf.FromContext(ctx).Info("Created GeassControlPlane", "name", name, "organization", organizationID)
	return cp, nil
}

func (c *Console) issuer() string { return "https://" + c.Config.Host + "/auth/api" }

// ensureClient asks geass-auth for the sign-in client of the organization's dashboard, as the person with this cookie,
// and keeps it in a Secret. A Secret that holds a client already is used as it is, so a retry does not make a second
// client.
func (c *Console) ensureClient(ctx context.Context, r *http.Request, organizationID string) (string, error) {
	name := ControlPlaneName(organizationID)
	credentials := credentialsName(name)
	secret := &corev1.Secret{}
	err := c.Client.Get(ctx, client.ObjectKey{Namespace: c.Config.Namespace, Name: credentials}, secret)
	if err == nil && len(secret.Data["clientID"]) > 0 && len(secret.Data[clientSecretKey]) > 0 {
		return string(secret.Data["clientID"]), nil
	}
	if err != nil && !apierrors.IsNotFound(err) {
		return "", err
	}
	made, err := c.authClient(ctx, r, organizationID, "https://"+dashboardHost(name, c.Config.Domain))
	if err != nil {
		return "", err
	}
	secret = &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: credentials, Namespace: c.Config.Namespace}}
	if _, err := controllerutil.CreateOrUpdate(ctx, c.Client, secret, func() error {
		secret.Labels = map[string]string{LabelOrganization: organizationID}
		secret.Data = map[string][]byte{
			"clientID": []byte(made.ClientID), clientSecretKey: []byte(made.ClientSecret),
			keyCLIClientID: []byte(made.CLIClientID), keyResource: []byte(made.Resource),
		}
		return nil
	}); err != nil {
		return "", err
	}
	return made.ClientID, nil
}

var errNoSession = errors.New("not signed in")

// The settings a customer's operator reads from controller.CustomerAuthSecretName, to check and make the organization's
// API keys in geass-auth.
const (
	EnvAuthURL          = "GEASS_AUTH_URL"
	EnvAuthOrganization = "GEASS_AUTH_ORGANIZATION"
	EnvAuthCredential   = "GEASS_AUTH_KEY_CREDENTIAL"
	EnvAuthCA           = "GEASS_AUTH_CA"
	// EnvAuthIssuer, EnvAuthCLIClientID, and EnvAuthResource are what the command line signs in to the dashboard with.
	EnvAuthIssuer      = "GEASS_AUTH_ISSUER"
	EnvAuthCLIClientID = "GEASS_AUTH_CLI_CLIENT_ID"
	EnvAuthResource    = "GEASS_AUTH_RESOURCE"

	keyCLIClientID = "cliClientID"
	keyResource    = "resource"
)

// KeyCredential is what one organization's control plane presents to geass-auth's key routes. geass-auth makes the
// same from its internal token (keyCredential in auth/src/server.js), so it needs no list of credentials.
func KeyCredential(internalToken, organizationID string) string {
	mac := hmac.New(sha256.New, []byte(internalToken))
	mac.Write([]byte("api-keys:" + organizationID))
	return hex.EncodeToString(mac.Sum(nil))
}

// ensureAuthSecret gives the organization's operator its geass-auth settings.
func (c *Console) ensureAuthSecret(ctx context.Context, organizationID string) error {
	credentials := &corev1.Secret{}
	name := ControlPlaneName(organizationID)
	if err := c.Client.Get(ctx, client.ObjectKey{Namespace: c.Config.Namespace, Name: credentialsName(name)}, credentials); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
		Name: controller.CustomerAuthSecretName(ControlPlaneName(organizationID)), Namespace: c.Config.Namespace,
	}}
	_, err := controllerutil.CreateOrUpdate(ctx, c.Client, secret, func() error {
		secret.Labels = map[string]string{LabelOrganization: organizationID}
		secret.Data = map[string][]byte{
			EnvAuthURL:          []byte(c.Config.AuthURL),
			EnvAuthCA:           []byte(c.Config.AuthCA),
			EnvAuthOrganization: []byte(organizationID),
			EnvAuthCredential:   []byte(KeyCredential(c.Config.AuthToken, organizationID)),
			EnvAuthIssuer:       []byte(c.issuer()),
			EnvAuthCLIClientID:  credentials.Data[keyCLIClientID],
			EnvAuthResource:     credentials.Data[keyResource],
		}
		return nil
	})
	return err
}
