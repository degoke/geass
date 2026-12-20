package console

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

var page = template.Must(template.New("console").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Geass</title>
<style>
body{font-family:system-ui,sans-serif;max-width:44rem;margin:4rem auto;padding:0 1rem;color:#1b1f1d;background:#fff}
@media (prefers-color-scheme:dark){body{color:#e6ebe8;background:#0e1110}code,pre{background:#1a1f1d}}
h1{font-size:1.4rem}pre{padding:1rem;overflow-x:auto;background:#f1f4f2;border-radius:6px}
a.button,button{display:inline-block;padding:.6rem 1rem;border:0;border-radius:6px;background:#2f9e63;color:#fff;font-size:1rem;text-decoration:none;cursor:pointer}
.muted{opacity:.7}
</style></head><body>
<p class="muted">{{.Email}} · <a href="/auth/organization">Organization</a> · <a href="/auth/security">Sign-in security</a> · <a href="/auth/sign-out">Sign out</a></p>
{{if .Ready}}<h1>Your cluster</h1>
<p><a class="button" href="{{.DashboardURL}}">Open dashboard</a></p>
<h2>Connect another server</h2>{{else}}<h1>Connect your first server</h1>{{end}}
{{if .CanConnect}}
{{if .Command}}<p>Run this on the server as root. It works once, for one hour.</p>
<pre><code>{{.Command}}</code></pre>
{{else}}<form method="post" action="/join-tokens"><button type="submit">Show the command</button></form>{{end}}
{{else}}<p>An owner or admin of your organization connects servers.</p>{{end}}
</body></html>`))

type pageData struct {
	Email        string
	Ready        bool
	DashboardURL string
	CanConnect   bool
	Command      string
}

// home is the console page: the join command, and the dashboard once the cluster runs.
func (c *Console) home(w http.ResponseWriter, r *http.Request) {
	c.render(w, r, "")
}

func (c *Console) render(w http.ResponseWriter, r *http.Request, command string) {
	ctx := r.Context()
	p, err := c.signedIn(ctx, r)
	if errors.Is(err, errNoSession) {
		http.Redirect(w, r, "/auth/sign-in", http.StatusSeeOther)
		return
	}
	if err != nil {
		c.fail(w, r, err)
		return
	}
	if p.OrganizationID == "" {
		// The organization page picks one the person belongs to, or sends them to make one.
		http.Redirect(w, r, "/auth/organization", http.StatusSeeOther)
		return
	}
	cp, err := c.controlPlane(ctx, p.OrganizationID)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	data := pageData{Email: p.Email, CanConnect: p.canConnectServers(), Command: command}
	if cp != nil && controlPlaneReady(cp) && cp.Spec.Dashboard != nil {
		data.Ready = true
		data.DashboardURL = "https://" + cp.Spec.Dashboard.Host + "/auth/oidc/login"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")
	if err := page.Execute(w, data); err != nil {
		logf.FromContext(ctx).Error(err, "Could not render the console page")
	}
}

func (c *Console) fail(w http.ResponseWriter, r *http.Request, err error) {
	path := r.URL.Path
	if token, ok := strings.CutPrefix(path, joinPrefix); ok {
		path = joinPrefix + tokenSecretName(token)
	}
	logf.FromContext(r.Context()).Error(err, "Console request failed", "path", path)
	http.Error(w, "Something went wrong. Try again in a minute.", http.StatusInternalServerError)
}

// newToken makes a join token for the person's organization and shows the command that uses it.
func (c *Console) newToken(w http.ResponseWriter, r *http.Request) {
	if origin := r.Header.Get("Origin"); origin != "https://"+c.Config.Host {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	ctx := r.Context()
	p, err := c.signedIn(ctx, r)
	if errors.Is(err, errNoSession) {
		http.Redirect(w, r, "/auth/sign-in", http.StatusSeeOther)
		return
	}
	if err != nil {
		c.fail(w, r, err)
		return
	}
	if p.OrganizationID == "" || !p.canConnectServers() {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if open, err := c.openTokens(ctx, p.OrganizationID); err != nil {
		c.fail(w, r, err)
		return
	} else if open >= maxOpenTokens {
		http.Error(w, "Too many unused join commands. Use one, or wait an hour.", http.StatusTooManyRequests)
		return
	}
	if _, err := c.ensureClient(ctx, r, p.OrganizationID); err != nil {
		c.fail(w, r, err)
		return
	}
	token, err := newToken()
	if err != nil {
		c.fail(w, r, err)
		return
	}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name: tokenSecretName(token), Namespace: c.Config.Namespace,
			Labels: map[string]string{labelJoinToken: "true", LabelOrganization: p.OrganizationID},
		},
		Data: map[string][]byte{
			"organization": []byte(p.OrganizationID),
			"expires":      []byte(c.now().Add(tokenTTL).UTC().Format(time.RFC3339)),
		},
	}
	if err := c.Client.Create(ctx, secret); err != nil {
		c.fail(w, r, err)
		return
	}
	c.render(w, r, fmt.Sprintf("curl -fsSL https://%s%s%s | sudo sh", c.Config.Host, joinPrefix, token))
}

// join serves the script a server runs to join the organization's cluster. The first request makes the control plane;
// while it starts, the script waits and asks again. The real script is served once.
func (c *Console) join(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	token := r.PathValue("token")
	secret := &corev1.Secret{}
	if !strings.HasPrefix(token, tokenPrefix) {
		failScript(w, "this join command is not valid")
		return
	}
	err := c.Client.Get(ctx, client.ObjectKey{Namespace: c.Config.Namespace, Name: tokenSecretName(token)}, secret)
	if apierrors.IsNotFound(err) || err == nil && secret.Labels[labelJoinToken] != "true" {
		failScript(w, "this join command is not valid")
		return
	}
	if err != nil {
		c.fail(w, r, err)
		return
	}
	expires, err := time.Parse(time.RFC3339, string(secret.Data["expires"]))
	if err != nil || !c.now().Before(expires) || len(secret.Data["used"]) > 0 {
		failScript(w, "this join command has expired or was used. Make a new one in the console")
		return
	}
	if err := c.ensureAuthSecret(ctx, string(secret.Data["organization"])); err != nil {
		c.fail(w, r, err)
		return
	}
	cp, err := c.ensureControlPlane(ctx, string(secret.Data["organization"]))
	if errors.Is(err, errNoClient) {
		failScript(w, "this join command is not ready. Make a new one in the console")
		return
	}
	if errors.Is(err, errFull) {
		logf.FromContext(ctx).Info("Refused new GeassControlPlane", "reason", err.Error())
		failScript(w, "Geass takes no new clusters right now. Try again in an hour")
		return
	}
	if err != nil {
		c.fail(w, r, err)
		return
	}
	creds := &corev1.Secret{}
	if !controlPlaneReady(cp) ||
		c.Client.Get(ctx, client.ObjectKey{Namespace: cp.Namespace, Name: cp.Name + "-token"}, creds) != nil ||
		len(creds.Data["token"]) == 0 || len(creds.Data["url"]) == 0 {
		try, _ := strconv.Atoi(r.URL.Query().Get("try"))
		if try >= joinTries {
			failScript(w, "the cluster did not start in time. Run the command again")
			return
		}
		_, _ = fmt.Fprintf(w, "#!/bin/sh\necho 'geass: the cluster is starting. Trying again in %d seconds.'\nsleep %d\n"+
			"curl -fsSL '%s' | sh\n", joinWaitSecs, joinWaitSecs, fmt.Sprintf("https://%s%s%s?try=%d", c.Config.Host, joinPrefix, token, try+1))
		return
	}
	secret.Data["used"] = []byte(c.now().UTC().Format(time.RFC3339))
	if err := c.Client.Update(ctx, secret); err != nil {
		// A conflict means another request used the token first.
		failScript(w, "this join command was used. Make a new one in the console")
		return
	}
	_, _ = fmt.Fprint(w, joinScript(cp.Status.Version, string(creds.Data["url"]), string(creds.Data["token"])))
}

func failScript(w http.ResponseWriter, message string) {
	_, _ = fmt.Fprintf(w, "#!/bin/sh\necho 'geass: %s.' >&2\nexit 1\n", strings.ReplaceAll(message, "'", ""))
}

func joinScript(version, url, token string) string {
	return "#!/bin/sh\nset -e\n" +
		"command -v curl >/dev/null 2>&1 || (apt-get update -qq && apt-get install -y curl)\n" +
		"(\n" + platform.NodePrerequisitesScript + "\n) || true\n" +
		"curl -sfL https://get.k3s.io | INSTALL_K3S_VERSION=" + quote(version) +
		" INSTALL_K3S_EXEC='agent --disable-apiserver-lb' K3S_URL=" + quote(url) + " K3S_TOKEN=" + quote(token) + " sh -\n" +
		"echo 'geass: done. The server shows up in your dashboard within a minute.'\n"
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// deleteOldTokens deletes the join tokens in namespace that were used, or that expired a day before now.
func deleteOldTokens(ctx context.Context, c client.Client, namespace string, now time.Time) error {
	var tokens corev1.SecretList
	if err := c.List(ctx, &tokens, client.InNamespace(namespace), client.MatchingLabels{labelJoinToken: "true"}); err != nil {
		return err
	}
	for i := range tokens.Items {
		token := &tokens.Items[i]
		expires, err := time.Parse(time.RFC3339, string(token.Data["expires"]))
		if len(token.Data["used"]) == 0 && err == nil && now.Before(expires.Add(24*time.Hour)) {
			continue
		}
		if err := c.Delete(ctx, token); client.IgnoreNotFound(err) != nil {
			return err
		}
	}
	return nil
}

// openTokens is how many unused join tokens the organization has that can still work.
func (c *Console) openTokens(ctx context.Context, organizationID string) (int, error) {
	var tokens corev1.SecretList
	if err := c.Client.List(ctx, &tokens, client.InNamespace(c.Config.Namespace),
		client.MatchingLabels{labelJoinToken: "true", LabelOrganization: organizationID}); err != nil {
		return 0, err
	}
	open := 0
	for _, token := range tokens.Items {
		expires, err := time.Parse(time.RFC3339, string(token.Data["expires"]))
		if err == nil && c.now().Before(expires) && len(token.Data["used"]) == 0 {
			open++
		}
	}
	return open, nil
}

// uninstallCommand removes Geass from a customer's server after its organization is deleted.
const uninstallCommand = "sudo /usr/local/bin/k3s-agent-uninstall.sh"

// deleteOrganization deletes the person's organization: its cluster here, then the organization in geass-auth. Only an
// owner may, after typing the organization's name.
func (c *Console) deleteOrganization(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, message string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": message})
	}
	if r.Header.Get("Origin") != "https://"+c.Config.Host {
		fail(http.StatusForbidden, "Forbidden")
		return
	}
	ctx := r.Context()
	p, err := c.signedIn(ctx, r)
	if errors.Is(err, errNoSession) {
		fail(http.StatusUnauthorized, "Sign in first.")
		return
	}
	if err != nil {
		c.fail(w, r, err)
		return
	}
	var body struct {
		OrganizationID string `json:"organizationId"`
		ConfirmName    string `json:"confirmName"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil || body.OrganizationID == "" {
		fail(http.StatusBadRequest, "Bad request.")
		return
	}
	if body.OrganizationID != p.OrganizationID || p.Role != "owner" {
		fail(http.StatusForbidden, "Only an owner deletes the organization.")
		return
	}
	var org struct {
		Name string `json:"name"`
	}
	if err := c.authGet(ctx, r, "/auth/api/organization/get-full-organization", &org); err != nil {
		c.fail(w, r, err)
		return
	}
	if strings.TrimSpace(body.ConfirmName) != org.Name {
		fail(http.StatusBadRequest, "Type the organization's name to confirm.")
		return
	}
	if err := c.deleteCluster(ctx, body.OrganizationID); err != nil {
		c.fail(w, r, err)
		return
	}
	if err := c.authDeleteOrganization(ctx, r, body.OrganizationID, body.ConfirmName); err != nil {
		c.fail(w, r, err)
		return
	}
	logf.FromContext(ctx).Info("Deleted organization and its GeassControlPlane", "organization", body.OrganizationID)
	writeJSONResponse(w, map[string]any{"deleted": true, "uninstall": uninstallCommand})
}

// deleteCluster deletes the organization's control plane, the Secrets the console made for it (the dashboard's sign-in
// client, the operator's geass-auth settings, and the join tokens), and the dashboard certificate, which cert-manager
// keeps. The host deletes the rest with the control plane, which it owns.
func (c *Console) deleteCluster(ctx context.Context, organizationID string) error {
	cp := &geassv1alpha1.GeassControlPlane{ObjectMeta: metav1.ObjectMeta{Name: ControlPlaneName(organizationID), Namespace: c.Config.Namespace}}
	if err := c.Client.Delete(ctx, cp); client.IgnoreNotFound(err) != nil {
		return err
	}
	var secrets corev1.SecretList
	if err := c.Client.List(ctx, &secrets, client.InNamespace(c.Config.Namespace)); err != nil {
		return err
	}
	for i := range secrets.Items {
		s := &secrets.Items[i]
		if s.Labels[LabelOrganization] != organizationID && !strings.HasPrefix(s.Name, cp.Name+"-") {
			continue
		}
		if err := c.Client.Delete(ctx, s); client.IgnoreNotFound(err) != nil {
			return err
		}
	}
	return nil
}

func writeJSONResponse(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(body)
}
