package console

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/degoke/geass/internal/dashboard"
	"github.com/degoke/geass/pkg/frontdoor"
)

// forwardedPrefixes are the paths the console sends to the organization's dashboard.
var forwardedPrefixes = []string{"/api/", "/ws/", "/hooks/", "/github/callback", "/settings/github/manifest/callback"}

const (
	// OrganizationHeader names the organization a command line request is for.
	OrganizationHeader = "X-Geass-Organization"
	// socketBearerPrefix is how a WebSocket offers a token (dashboard-ui/src/lib/transport.js).
	socketBearerPrefix = "geass.bearer."
	deployHookPrefix   = "/hooks/deploy/"
)

// caller is who a forwarded request is for, and how the dashboard learns it.
type caller struct {
	person person
	// apiKey is set for a request with an API key, which the dashboard checks itself.
	apiKey bool
	// via is frontdoor.ViaToken for a person who sent an access token.
	via string
}

// identify works out who a request to the API is for: a browser session, a command line access token, or an API key.
func (c *Console) identify(r *http.Request) (caller, error) {
	ctx := r.Context()
	if rest, ok := strings.CutPrefix(r.URL.Path, deployHookPrefix); ok {
		org, err := c.keyOrganization(ctx, strings.SplitN(rest, "/", 2)[0])
		return caller{person: person{OrganizationID: org}, apiKey: true}, err
	}
	if token, ok := bearerOf(r); ok {
		if looksLikeAPIKey(token) {
			org, err := c.keyOrganization(ctx, token)
			return caller{person: person{OrganizationID: org}, apiKey: true}, err
		}
		p, err := c.bearerPerson(ctx, token, r.Header.Get(OrganizationHeader))
		return caller{person: p, via: frontdoor.ViaToken}, err
	}
	p, err := c.signedIn(ctx, r)
	return caller{person: p}, err
}

func looksLikeAPIKey(token string) bool {
	for _, prefix := range []string{"gsw_", "gsp_", "gsh_"} {
		if strings.HasPrefix(token, prefix) {
			return true
		}
	}
	return false
}

// bearerOf is the token of an Authorization header or a WebSocket subprotocol.
func bearerOf(r *http.Request) (string, bool) {
	if scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " "); ok && strings.EqualFold(scheme, "bearer") && token != "" {
		return strings.TrimSpace(token), true
	}
	for _, value := range r.Header.Values("Sec-WebSocket-Protocol") {
		for part := range strings.SplitSeq(value, ",") {
			if token, ok := strings.CutPrefix(strings.TrimSpace(part), socketBearerPrefix); ok && token != "" {
				return token, true
			}
		}
	}
	return "", false
}

// forward sends an API request to the dashboard of the caller's organization.
func (c *Console) forward(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	who, err := c.identify(r)
	if errors.Is(err, errNoSession) {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	if err != nil {
		c.fail(w, r, err)
		return
	}
	if who.person.OrganizationID == "" {
		writeError(w, http.StatusForbidden, "choose an organization")
		return
	}
	cp, err := c.controlPlane(ctx, who.person.OrganizationID)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	if cp == nil || !controlPlaneReady(cp) {
		writeError(w, http.StatusConflict, "the organization has no running cluster")
		return
	}
	var token string
	if !who.apiKey {
		token, err = frontdoor.Sign(frontdoor.Key(c.Config.AuthToken, who.person.OrganizationID), frontdoor.Claims{
			UserID: who.person.UserID, Email: who.person.Email, Organization: who.person.OrganizationID, Role: who.person.Role, Via: who.via,
		}, c.now())
		if err != nil {
			c.fail(w, r, err)
			return
		}
	}
	target, err := url.Parse(c.dashboardURL(cp.Name))
	if err != nil {
		c.fail(w, r, err)
		return
	}
	proxy := &httputil.ReverseProxy{
		// Server-sent events and logs are sent on as they come.
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host
			pr.Out.Header.Set("X-Forwarded-For", clientIP(pr.In))
			pr.Out.Header.Set("X-Forwarded-Proto", "https")
			pr.Out.Header.Set("X-Forwarded-Host", pr.In.Host)
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Del(OrganizationHeader)
			pr.Out.Header.Del(frontdoor.Header)
			if token != "" {
				pr.Out.Header.Del("Authorization")
				pr.Out.Header.Set(frontdoor.Header, token)
				dropSocketBearer(pr.Out.Header)
			}
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			logf.FromContext(r.Context()).Error(err, "Could not reach the dashboard", "controlPlane", cp.Name)
			writeError(w, http.StatusBadGateway, "the cluster's dashboard did not answer")
		},
	}
	proxy.ServeHTTP(w, r)
}

func dropSocketBearer(h http.Header) {
	values := h.Values("Sec-WebSocket-Protocol")
	if len(values) == 0 {
		return
	}
	var kept []string
	for _, value := range values {
		for part := range strings.SplitSeq(value, ",") {
			if part = strings.TrimSpace(part); part != "" && !strings.HasPrefix(part, socketBearerPrefix) {
				kept = append(kept, part)
			}
		}
	}
	h.Del("Sec-WebSocket-Protocol")
	if len(kept) > 0 {
		h.Set("Sec-WebSocket-Protocol", strings.Join(kept, ", "))
	}
}

func (c *Console) dashboardURL(controlPlane string) string {
	if c.DashboardURL != nil {
		return c.DashboardURL(controlPlane)
	}
	return "http://" + controlPlane + "-dashboard." + c.Config.Namespace + ".svc"
}

// me is what the page needs to know before it asks a cluster anything.
func (c *Console) me(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("X-Geass-Console", "1")
	var p person
	var err error
	if token, ok := bearerOf(r); ok && !looksLikeAPIKey(token) {
		p, err = c.bearerPerson(ctx, token, r.Header.Get(OrganizationHeader))
	} else {
		p, err = c.signedIn(ctx, r)
	}
	if errors.Is(err, errNoSession) {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	if err != nil {
		c.fail(w, r, err)
		return
	}
	if cookie := r.Header.Get("Cookie"); cookie != "" {
		// The first person to sign in makes the command line's client.
		if _, err := c.cliClientID(ctx, cookie); err != nil {
			logf.FromContext(ctx).Error(err, "Could not make the command line client")
		}
	}
	cluster := "none"
	if p.OrganizationID != "" {
		cp, err := c.controlPlane(ctx, p.OrganizationID)
		if err != nil {
			c.fail(w, r, err)
			return
		}
		switch {
		case cp != nil && controlPlaneReady(cp):
			cluster = "ready"
		case cp != nil:
			cluster = "starting"
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"email": p.Email, "organization": p.OrganizationID, "role": p.Role, "cluster": cluster, "canConnect": p.canConnectServers(),
	})
}

// deviceProvider tells the command line where it signs in: geass-auth's device authorization.
func (c *Console) deviceProvider(w http.ResponseWriter, r *http.Request) {
	clientID, err := c.cliClientID(r.Context(), "")
	var refused *refusedError
	if errors.As(err, &refused) {
		writeError(w, http.StatusServiceUnavailable, "sign in at https://"+c.Config.Host+" once, then run geass login again")
		return
	}
	if err != nil {
		c.fail(w, r, err)
		return
	}
	issuer := c.issuer()
	writeJSON(w, http.StatusOK, map[string]any{"provider": map[string]string{
		"issuer": issuer, "clientId": clientID, "resource": "https://" + c.Config.Host,
		"deviceAuthorizationEndpoint": issuer + "/device/code", "tokenEndpoint": issuer + "/oauth2/token",
	}})
}

// page serves the dashboard's pages to a person who is signed in.
func (c *Console) page(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/assets/") && !isFile(r.URL.Path) {
		_, err := c.signedIn(r.Context(), r)
		if errors.Is(err, errNoSession) {
			http.Redirect(w, r, "/auth/sign-in?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			return
		}
		if err != nil {
			c.fail(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
	}
	if c.UI != nil {
		c.UI.ServeHTTP(w, r)
		return
	}
	dashboard.ServeUI(w, r)
}

// isFile says whether a path names a file, such as /favicon.svg, and not a page.
func isFile(path string) bool {
	last := path[strings.LastIndex(path, "/")+1:]
	return strings.Contains(last, ".")
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
