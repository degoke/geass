package console

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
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

func (c *Console) fail(w http.ResponseWriter, r *http.Request, err error) {
	path := r.URL.Path
	if token, ok := strings.CutPrefix(path, joinPrefix); ok {
		path = joinPrefix + tokenSecretName(token)
	}
	logf.FromContext(r.Context()).Error(err, "Console request failed", "path", path)
	writeError(w, http.StatusInternalServerError, "something went wrong: try again in a minute")
}

// newToken makes a join token for the person's organization and answers with the command that uses it.
// serverAdder is the signed-in owner or admin who may add servers, or false after it answered the request.
func (c *Console) serverAdder(w http.ResponseWriter, r *http.Request) (person, bool) {
	if origin := r.Header.Get("Origin"); origin != "https://"+c.Config.Host {
		writeError(w, http.StatusForbidden, "forbidden")
		return person{}, false
	}
	p, err := c.signedIn(r.Context(), r)
	if errors.Is(err, errNoSession) {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return p, false
	}
	if err != nil {
		c.fail(w, r, err)
		return p, false
	}
	if p.OrganizationID == "" || !p.canConnectServers() {
		writeError(w, http.StatusForbidden, "only an owner or admin adds servers")
		return p, false
	}
	return p, true
}

// startCluster makes the organization's control plane before it has a server, so that Geass can create the first
// server at the organization's cloud.
func (c *Console) startCluster(w http.ResponseWriter, r *http.Request) {
	p, ok := c.serverAdder(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	cp, err := c.ensureControlPlane(ctx, p.OrganizationID)
	if errors.Is(err, errFull) {
		logf.FromContext(ctx).Info("Refused new GeassControlPlane", "reason", err.Error())
		writeError(w, http.StatusServiceUnavailable, "Geass takes no new clusters right now. Try again in an hour")
		return
	}
	if err == nil {
		err = c.ensureAuthSecret(ctx, cp)
	}
	if err != nil {
		c.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"cluster": clusterState(cp)})
}

func (c *Console) newToken(w http.ResponseWriter, r *http.Request) {
	p, ok := c.serverAdder(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if cp, err := c.controlPlane(ctx, p.OrganizationID); err != nil {
		c.fail(w, r, err)
		return
	} else if clusterState(cp) == clusterPaused {
		writeError(w, http.StatusConflict, notRunning(cp))
		return
	}
	if open, err := c.openTokens(ctx, p.OrganizationID); err != nil {
		c.fail(w, r, err)
		return
	} else if open >= maxOpenTokens {
		writeError(w, http.StatusTooManyRequests, "too many unused commands: use one, or wait an hour")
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
	writeJSON(w, http.StatusOK, map[string]string{
		"command": fmt.Sprintf("curl -fsSL https://%s%s%s | sudo sh", c.Config.Host, joinPrefix, token),
	})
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
	cp, err := c.ensureControlPlane(ctx, string(secret.Data["organization"]))
	if errors.Is(err, errFull) {
		logf.FromContext(ctx).Info("Refused new GeassControlPlane", "reason", err.Error())
		failScript(w, "Geass takes no new clusters right now. Try again in an hour")
		return
	}
	if err == nil {
		err = c.ensureAuthSecret(ctx, cp)
	}
	if err != nil {
		c.fail(w, r, err)
		return
	}
	if clusterState(cp) == clusterPaused {
		failScript(w, notRunning(cp))
		return
	}
	creds := &corev1.Secret{}
	if clusterState(cp) != clusterReady ||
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
	c.recordJoin(r, string(secret.Data["organization"]))
	_, _ = fmt.Fprint(w, joinScript(cp.Status.Version, string(creds.Data["url"]), string(creds.Data["token"]),
		cp.Spec.ServerNetwork == geassv1alpha1.ServerNetworkWireGuard, clientIP(r)))
}

func failScript(w http.ResponseWriter, message string) {
	_, _ = fmt.Fprintf(w, "#!/bin/sh\necho 'geass: %s.' >&2\nexit 1\n", strings.ReplaceAll(message, "'", ""))
}

// ownNameCommand adds an ID to the server's name, because K3s refuses a second server with a name that is taken, and many
// have the same host name. A server that joined without an ID keeps its name: its volumes are bound to it. A name with an ID
// has at most 63 characters, as a Kubernetes label has.
const ownNameCommand = `if [ -e /etc/rancher/node/id ] || [ ! -e /etc/rancher/node/password ]; then
  exec="$exec --with-node-id"
  name="$(hostname)"
  [ "${#name}" -le 54 ] || export K3S_NODE_NAME="$(printf %s "$name" | cut -c1-54 | sed 's/[^a-zA-Z0-9]*$//')"
fi
`

// joinScript joins a server as a K3s agent. In the WireGuard network, the server advertises address, which the request
// for the script came from. Behind a router, that is the router's address.
func joinScript(version, url, token string, wireGuard bool, address string) string {
	network, exec := "", "agent --disable-apiserver-lb"
	if wireGuard {
		network = "(\n" + platform.WireGuardCommand + "\n)\n(\n" + platform.OpenWireGuardPortCommand + "\n) || true\n"
		if ip := net.ParseIP(address); ip != nil && ip.To4() != nil && platform.IsPublicIP(address) {
			exec += " --node-external-ip=" + ip.String()
		}
	}
	return "#!/bin/sh\nset -e\n" +
		"command -v curl >/dev/null 2>&1 || (apt-get update -qq && apt-get install -y curl)\n" +
		"(\n" + platform.NodePrerequisitesScript + "\n) || true\n" + network +
		"(\n" + platform.NewNodeReserveScript(false) + ") || echo 'geass: could not keep memory for the system.' >&2\n" +
		"exec=" + quote(exec) + "\n" + ownNameCommand +
		"curl -sfL https://get.k3s.io | INSTALL_K3S_VERSION=" + quote(version) +
		" INSTALL_K3S_EXEC=\"$exec\" K3S_URL=" + quote(url) + " K3S_TOKEN=" + quote(token) + " sh -\n" +
		"echo 'geass: done. The server shows up in the console within a minute.'\n"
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
const uninstallCommand = platform.UninstallAgentCommand

// deleteOrganization deletes the person's organization: its cluster here, then the organization in geass-auth. Only an
// owner may, after typing the organization's name.
func (c *Console) deleteOrganization(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "https://"+c.Config.Host {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	ctx := r.Context()
	p, err := c.signedIn(ctx, r)
	if errors.Is(err, errNoSession) {
		writeError(w, http.StatusUnauthorized, "authentication required")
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
		writeError(w, http.StatusBadRequest, "bad request")
		return
	}
	if body.OrganizationID != p.OrganizationID || p.Role != "owner" {
		writeError(w, http.StatusForbidden, "only an owner deletes the organization")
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
		writeError(w, http.StatusBadRequest, "type the organization's name to confirm")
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
	c.cache.forget("cookie:" + hashOf(r.Header.Get("Cookie")))
	logf.FromContext(ctx).Info("Deleted organization and its GeassControlPlane", "organization", body.OrganizationID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "uninstall": uninstallCommand})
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
