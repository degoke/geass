package geass

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"time"
)

// SetSecret sets a secret variable of a service. It applies at the next deploy. On a hosted Geass, the value is encrypted
// here, to a key that only your own servers have. Scope: variables:write.
func (s *AppsService) SetSecret(ctx context.Context, name, key, value string) (*SecretsChange, error) {
	to, err := s.secretsKey(ctx)
	switch {
	case IsNotFound(err):
		// This Geass keeps secrets itself, and has no such key.
	case err != nil:
		return nil, err
	case to.PublicKey != "":
		if value, err = seal(to.PublicKey, value); err != nil {
			return nil, fmt.Errorf("geass: encrypt the secret: %w", err)
		}
	}
	return s.sendSecret(ctx, name, &AppSendSecretParams{Key: key, Value: value})
}

// seal encrypts a value to a public key: "gsenc1:" and the base64 of a P-256 public key made for this value, a nonce, and
// the AES-256-GCM of the value, under a key from the two public keys.
func seal(publicKey, value string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(publicKey)
	if err != nil {
		return "", err
	}
	to, err := ecdh.P256().NewPublicKey(raw)
	if err != nil {
		return "", err
	}
	mine, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	shared, err := mine.ECDH(to)
	if err != nil {
		return "", err
	}
	point := mine.PublicKey().Bytes()
	key, err := hkdf.Key(sha256.New, shared, nil, "geass sealed v1"+string(point), 32)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := append(point, nonce...)
	return "gsenc1:" + base64.StdEncoding.EncodeToString(gcm.Seal(out, nonce, []byte(value), nil)), nil
}

// ErrDeployFailed says that a deploy ended without a service that works.
var ErrDeployFailed = errors.New("the deploy failed")

// WaitOptions change how WaitUntilReady waits.
type WaitOptions struct {
	// Interval is the time between two reads of the status. The default is 3 seconds.
	Interval time.Duration
	// OnStatus is told each status, to show progress.
	OnStatus func(*AppStatus)
}

// WaitUntilReady waits until a service runs what was deployed. It answers ErrDeployFailed if the deploy failed. The
// context is the time limit: give it one. Scope: apps:read.
func (s *AppsService) WaitUntilReady(ctx context.Context, name string, options *WaitOptions) (*AppStatus, error) {
	if options == nil {
		options = &WaitOptions{}
	}
	interval := options.Interval
	if interval <= 0 {
		interval = 3 * time.Second
	}
	for {
		status, err := s.Status(ctx, name)
		if err != nil {
			return nil, err
		}
		if options.OnStatus != nil {
			options.OnStatus(status)
		}
		build := ""
		if status.Build != nil {
			build = status.Build.Phase
		}
		switch {
		case status.State == "failed" || build == "Failed":
			reason := status.Message
			if status.Build != nil && status.Build.FailureReason != "" {
				reason = status.Build.FailureReason
			}
			return status, fmt.Errorf("geass: %s: %w: %s", name, ErrDeployFailed, reason)
		case status.Ready && status.PendingChanges == 0 && (build == "" || build == "Succeeded"):
			return status, nil
		}
		select {
		case <-ctx.Done():
			return status, fmt.Errorf("geass: %s is not ready (it is %s): %w", name, status.State, ctx.Err())
		case <-time.After(interval):
		}
	}
}
