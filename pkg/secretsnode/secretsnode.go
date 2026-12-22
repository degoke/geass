// Package secretsnode runs on each of a hosted customer's servers. It keeps the private key that opens the customer's
// secrets on the server's disk, gives it to the customer's other servers, and gives a pod its secrets as files through
// the Secrets Store CSI Driver. The control plane, which Geass runs, only ever holds the public key and sealed values.
//
// The key moves between servers, and to the person who downloads the recovery key, through ConfigMaps in geass-system:
// the receiver writes a one-time public key, and a server that has the key seals the key to it.
package secretsnode

import (
	"context"
	"crypto/ecdh"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/degoke/geass/pkg/sealed"
)

const (
	Namespace      = "geass-system"
	PublicKeyName  = "geass-secrets-key"
	RequestLabel   = "geass.dev/secrets-key-request"
	RequestNode    = "node"
	RequestRecover = "recovery"
	ProviderName   = "geass"

	KeyPublicKey   = "publicKey"
	KeyFingerprint = "fingerprint"
	KeyRecovery    = "recoveryIssued"
	KeyNode        = "node"
	KeySealedKey   = "sealedKey"
	KeyAnsweredBy  = "answeredBy"

	// KeyDir is on the server's disk, and ProviderSocket in the CSI driver's providers directory.
	KeyDir         = "/var/lib/geass/secrets"
	ProviderSocket = "/var/run/secrets-store-csi-providers/geass.sock"

	keyFile      = "key"
	recoveryFile = "recovery-issued"
)

type Agent struct {
	Client client.Client
	Node   string
	Dir    string
	Every  time.Duration

	key atomic.Pointer[ecdh.PrivateKey]
}

// Key is the private key, once this server has it.
func (a *Agent) Key() *ecdh.PrivateKey { return a.key.Load() }

// Run gets the key, then answers other servers' requests for it until ctx ends.
func (a *Agent) Run(ctx context.Context) error {
	log := logf.FromContext(ctx)
	every := a.Every
	if every == 0 {
		every = 5 * time.Second
	}
	for {
		if a.Key() == nil {
			if err := a.ObtainKey(ctx); err != nil {
				log.Info("Waiting for the secrets key", "reason", err.Error())
			}
		}
		if a.Key() != nil {
			if err := a.AnswerRequests(ctx); err != nil {
				log.Error(err, "Could not answer requests for the secrets key")
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(every):
		}
	}
}

// ObtainKey reads the key from disk, makes it on the customer's first server, or asks another server for it.
func (a *Agent) ObtainKey(ctx context.Context) error {
	if raw, err := os.ReadFile(filepath.Join(a.Dir, keyFile)); err == nil {
		key, err := sealed.ParsePrivate(raw)
		if err != nil {
			return fmt.Errorf("the key on disk is not a key: %w", err)
		}
		a.key.Store(key)
		return a.publish(ctx)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	published := &corev1.ConfigMap{}
	err := a.Client.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: PublicKeyName}, published)
	if apierrors.IsNotFound(err) {
		key, err := sealed.NewKey()
		if err != nil {
			return err
		}
		if err := a.save(key); err != nil {
			return err
		}
		a.key.Store(key)
		return a.publish(ctx)
	}
	if err != nil {
		return err
	}
	return a.requestKey(ctx, published.Data[KeyPublicKey])
}

func (a *Agent) save(key *ecdh.PrivateKey) error {
	if err := os.MkdirAll(a.Dir, 0o700); err != nil {
		return err
	}
	tmp := filepath.Join(a.Dir, keyFile+".tmp")
	if err := os.WriteFile(tmp, key.Bytes(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(a.Dir, keyFile))
}

// publish writes the public key, so the dashboard can seal to it. A key published by another server is kept.
func (a *Agent) publish(ctx context.Context) error {
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: Namespace, Name: PublicKeyName}, Data: map[string]string{
		KeyPublicKey:   sealed.PublicKeyString(a.Key().PublicKey()),
		KeyFingerprint: sealed.Fingerprint(a.Key().PublicKey()),
	}}
	err := a.Client.Create(ctx, cm)
	if apierrors.IsAlreadyExists(err) {
		existing := &corev1.ConfigMap{}
		if err := a.Client.Get(ctx, client.ObjectKeyFromObject(cm), existing); err != nil {
			return err
		}
		if existing.Data[KeyPublicKey] != cm.Data[KeyPublicKey] {
			return errors.New("another key is published: this server's key does not open the customer's secrets")
		}
		return nil
	}
	return err
}

func requestName(node string) string { return "geass-secrets-request-" + node }

// requestKey asks the other servers for the key, and takes it once one of them answers.
func (a *Agent) requestKey(ctx context.Context, publicKey string) error {
	ephemeralFile := filepath.Join(a.Dir, "request")
	var ephemeral *ecdh.PrivateKey
	if raw, err := os.ReadFile(ephemeralFile); err == nil {
		ephemeral, _ = sealed.ParsePrivate(raw)
	}
	if ephemeral == nil {
		key, err := sealed.NewKey()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(a.Dir, 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(ephemeralFile, key.Bytes(), 0o600); err != nil {
			return err
		}
		ephemeral = key
	}
	request := &corev1.ConfigMap{}
	err := a.Client.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: requestName(a.Node)}, request)
	if apierrors.IsNotFound(err) || (err == nil && request.Data[KeyPublicKey] != sealed.PublicKeyString(ephemeral.PublicKey())) {
		if err == nil {
			_ = a.Client.Delete(ctx, request)
		}
		return a.Client.Create(ctx, &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Namespace: Namespace, Name: requestName(a.Node), Labels: map[string]string{RequestLabel: RequestNode}},
			Data:       map[string]string{KeyNode: a.Node, KeyPublicKey: sealed.PublicKeyString(ephemeral.PublicKey())},
		})
	}
	if err != nil {
		return err
	}
	answer := request.Data[KeySealedKey]
	if answer == "" {
		return errors.New("no server with the key has answered yet")
	}
	raw, err := sealed.Open(ephemeral, answer)
	if err != nil {
		return err
	}
	key, err := sealed.ParsePrivate(raw)
	if err != nil {
		return err
	}
	if sealed.PublicKeyString(key.PublicKey()) != publicKey {
		return errors.New("the key given does not match the published public key")
	}
	if err := a.save(key); err != nil {
		return err
	}
	a.key.Store(key)
	_ = os.Remove(ephemeralFile)
	return a.Client.Delete(ctx, request)
}

// AnswerRequests seals the key to each server that asks for it, and to the one recovery download.
func (a *Agent) AnswerRequests(ctx context.Context) error {
	var requests corev1.ConfigMapList
	if err := a.Client.List(ctx, &requests, client.InNamespace(Namespace), client.HasLabels{RequestLabel}); err != nil {
		return err
	}
	for i := range requests.Items {
		request := &requests.Items[i]
		if request.Data[KeySealedKey] != "" {
			continue
		}
		switch request.Labels[RequestLabel] {
		case RequestNode:
			node := request.Data[KeyNode]
			if node == a.Node || request.Name != requestName(node) {
				continue
			}
			if err := a.Client.Get(ctx, client.ObjectKey{Name: node}, &corev1.Node{}); err != nil {
				continue
			}
		case RequestRecover:
			if ok, err := a.mayIssueRecovery(ctx); err != nil || !ok {
				continue
			}
		default:
			continue
		}
		to, err := sealed.ParsePublic(request.Data[KeyPublicKey])
		if err != nil {
			continue
		}
		answer, err := sealed.Seal(to, a.Key().Bytes())
		if err != nil {
			return err
		}
		request.Data[KeySealedKey] = answer
		request.Data[KeyAnsweredBy] = a.Node
		if err := a.Client.Update(ctx, request); err != nil {
			return err
		}
		if request.Labels[RequestLabel] == RequestRecover {
			if err := a.markRecoveryIssued(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

// mayIssueRecovery allows one recovery download for the customer's key.
func (a *Agent) mayIssueRecovery(ctx context.Context) (bool, error) {
	if _, err := os.Stat(filepath.Join(a.Dir, recoveryFile)); err == nil {
		return false, nil
	}
	published := &corev1.ConfigMap{}
	if err := a.Client.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: PublicKeyName}, published); err != nil {
		return false, err
	}
	if published.Data[KeyRecovery] == "" {
		return true, nil
	}
	// Kept on this server's disk too, so that clearing the control plane's record does not allow a second download.
	marker := filepath.Join(a.Dir, recoveryFile)
	return false, os.WriteFile(marker, []byte(published.Data[KeyRecovery]), 0o600)
}

func (a *Agent) markRecoveryIssued(ctx context.Context) error {
	if err := os.WriteFile(filepath.Join(a.Dir, recoveryFile), []byte(time.Now().UTC().Format(time.RFC3339)), 0o600); err != nil {
		return err
	}
	published := &corev1.ConfigMap{}
	if err := a.Client.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: PublicKeyName}, published); err != nil {
		return err
	}
	published.Data[KeyRecovery] = time.Now().UTC().Format(time.RFC3339)
	return a.Client.Update(ctx, published)
}
