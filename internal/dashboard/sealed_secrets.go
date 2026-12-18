package dashboard

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/degoke/geass/pkg/sealed"
	"github.com/degoke/geass/pkg/secretsnode"
)

// On hosted Geass the customer's servers hold the key that opens their secrets. The dashboard seals each value in the
// browser to the public key the servers publish; these routes give that key, the one recovery download, and the
// restore of the key to new servers from the recovery key.

const (
	errNoSecretsKey   = "Connect a server first: it makes the key that protects your secrets."
	errSealInBrowser  = "Send the value sealed with your servers' public key."
	sealedRequestPath = "/secrets/key-requests/answer"
	recoveryPath      = "/secrets/recovery"
)

func (s *Server) handleSecretsKey(w http.ResponseWriter, r *http.Request) {
	published := &corev1.ConfigMap{}
	err := s.Client.Get(asSystem(r.Context()), client.ObjectKey{Namespace: secretsnode.Namespace, Name: secretsnode.PublicKeyName}, published)
	if apierrors.IsNotFound(err) {
		writeJSON(w, http.StatusNotFound, map[string]string{dashboardLiteralError: errNoSecretsKey})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{dashboardLiteralError: dashboardActionFailed})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"publicKey":      published.Data[secretsnode.KeyPublicKey],
		"fingerprint":    published.Data[secretsnode.KeyFingerprint],
		"recoveryIssued": published.Data[secretsnode.KeyRecovery] != "",
	})
}

// handleSecretsRecoveryStart asks the servers to seal the key to a one-time public key made in the browser.
func (s *Server) handleSecretsRecoveryStart(w http.ResponseWriter, r *http.Request) {
	if r.ParseForm() != nil || !validPublicKey(r.FormValue("publicKey")) {
		writeJSON(w, http.StatusBadRequest, map[string]string{dashboardLiteralError: "publicKey is required"})
		return
	}
	published := &corev1.ConfigMap{}
	err := s.Client.Get(asSystem(r.Context()), client.ObjectKey{Namespace: secretsnode.Namespace, Name: secretsnode.PublicKeyName}, published)
	switch {
	case apierrors.IsNotFound(err):
		writeJSON(w, http.StatusNotFound, map[string]string{dashboardLiteralError: errNoSecretsKey})
		return
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]string{dashboardLiteralError: dashboardActionFailed})
		return
	case published.Data[secretsnode.KeyRecovery] != "":
		writeJSON(w, http.StatusConflict, map[string]string{dashboardLiteralError: "The recovery key was already downloaded."})
		return
	}
	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	request := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Namespace: secretsnode.Namespace, Name: "geass-secrets-recovery-" + hex.EncodeToString(suffix),
			Labels: map[string]string{secretsnode.RequestLabel: secretsnode.RequestRecover}},
		Data: map[string]string{secretsnode.KeyPublicKey: r.FormValue("publicKey")},
	}
	if err := s.Client.Create(asSystem(r.Context()), request); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{dashboardLiteralError: dashboardActionFailed})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"id": request.Name})
}

// handleSecretsRecovery gives the sealed key once a server has answered, and removes the request.
func (s *Server) handleSecretsRecovery(w http.ResponseWriter, r *http.Request) {
	if !s.sessionCanMutate(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{dashboardLiteralError: "administrators only"})
		return
	}
	id := r.URL.Query().Get("id")
	if !strings.HasPrefix(id, "geass-secrets-recovery-") {
		http.NotFound(w, r)
		return
	}
	request := &corev1.ConfigMap{}
	if err := s.Client.Get(asSystem(r.Context()), client.ObjectKey{Namespace: secretsnode.Namespace, Name: id}, request); err != nil {
		http.NotFound(w, r)
		return
	}
	answer := request.Data[secretsnode.KeySealedKey]
	if answer == "" {
		writeJSON(w, http.StatusAccepted, map[string]string{"state": "waiting"})
		return
	}
	_ = s.Client.Delete(asSystem(r.Context()), request)
	writeJSON(w, http.StatusOK, map[string]string{"sealedKey": answer})
}

// handleSecretsKeyRequests lists the servers that wait for the key, for a restore from the recovery key.
func (s *Server) handleSecretsKeyRequests(w http.ResponseWriter, r *http.Request) {
	if !s.sessionCanMutate(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{dashboardLiteralError: "administrators only"})
		return
	}
	var requests corev1.ConfigMapList
	if err := s.Client.List(asSystem(r.Context()), &requests, client.InNamespace(secretsnode.Namespace),
		client.MatchingLabels{secretsnode.RequestLabel: secretsnode.RequestNode}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{dashboardLiteralError: dashboardActionFailed})
		return
	}
	waiting := []map[string]string{}
	for _, request := range requests.Items {
		if request.Data[secretsnode.KeySealedKey] == "" {
			waiting = append(waiting, map[string]string{"id": request.Name, "node": request.Data[secretsnode.KeyNode],
				"publicKey": request.Data[secretsnode.KeyPublicKey]})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": waiting})
}

// handleSecretsKeyRequestAnswer stores the key that the browser sealed from the recovery key. The server checks it.
func (s *Server) handleSecretsKeyRequestAnswer(w http.ResponseWriter, r *http.Request) {
	if !requireMutation(w, r, "/") {
		return
	}
	if r.ParseForm() != nil || !sealed.IsSealed(r.FormValue("sealedKey")) {
		writeJSON(w, http.StatusBadRequest, map[string]string{dashboardLiteralError: "sealedKey is required"})
		return
	}
	request := &corev1.ConfigMap{}
	key := client.ObjectKey{Namespace: secretsnode.Namespace, Name: r.FormValue("id")}
	if err := s.Client.Get(asSystem(r.Context()), key, request); err != nil || request.Labels[secretsnode.RequestLabel] != secretsnode.RequestNode {
		http.NotFound(w, r)
		return
	}
	request.Data[secretsnode.KeySealedKey] = r.FormValue("sealedKey")
	request.Data[secretsnode.KeyAnsweredBy] = "recovery key"
	if err := s.Client.Update(asSystem(r.Context()), request); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{dashboardLiteralError: dashboardActionFailed})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"state": "answered"})
}

func validPublicKey(text string) bool {
	_, err := sealed.ParsePublic(text)
	return err == nil
}
