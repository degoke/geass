/*
Copyright 2026 Adegoke Adewoye. All rights reserved.
*/

package controller

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/degoke/geass/pkg/compute"
)

// The settings the console gives a hosted customer's operator for geass-auth (internal/console).
const (
	envAuthURL          = "GEASS_AUTH_URL"
	envAuthOrganization = "GEASS_AUTH_ORGANIZATION"
	envAuthCredential   = "GEASS_AUTH_KEY_CREDENTIAL"
	envAuthCA           = "GEASS_AUTH_CA"
)

// AssumeRoleFromEnv asks geass-auth for temporary credentials of a role in the customer's AWS account. geass-auth
// holds Geass's own key and adds the organization's external ID, so the operator never sees either. It is nil when
// the operator is not a hosted customer's.
func AssumeRoleFromEnv() compute.AssumeRoleFunc {
	base, organization, credential := os.Getenv(envAuthURL), os.Getenv(envAuthOrganization), os.Getenv(envAuthCredential)
	if base == "" || organization == "" || credential == "" {
		return nil
	}
	// geass-auth runs on the management cluster, so it is dialled directly, not through the customer's API server.
	transport := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout: 10 * time.Second,
		IdleConnTimeout:     90 * time.Second,
	}
	if ca := os.Getenv(envAuthCA); ca != "" {
		// A certificate that does not read leaves the pool empty, so every call fails rather than trusts anything.
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM([]byte(ca))
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return assumeRoleAt(strings.TrimSuffix(base, "/"), organization, credential, &http.Client{Timeout: 20 * time.Second, Transport: transport})
}

func assumeRoleAt(base, organization, credential string, httpClient *http.Client) compute.AssumeRoleFunc {
	return func(ctx context.Context, role string) (compute.TemporaryCredentials, error) {
		var out compute.TemporaryCredentials
		raw, err := json.Marshal(map[string]string{"roleArn": role})
		if err != nil {
			return out, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/internal/aws/assume-role", bytes.NewReader(raw))
		if err != nil {
			return out, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+credential)
		req.Header.Set("X-Geass-Organization", organization)
		req.Header.Set("X-Geass-Internal", "1")
		resp, err := httpClient.Do(req)
		if err != nil {
			return out, fmt.Errorf("reach geass-auth: %w", err)
		}
		defer func() { _ = resp.Body.Close() }()
		data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err != nil {
			return out, err
		}
		var answer struct {
			AccessKeyID     string    `json:"accessKeyId"`
			SecretAccessKey string    `json:"secretAccessKey"`
			SessionToken    string    `json:"sessionToken"`
			Expiration      time.Time `json:"expiration"`
			Message         string    `json:"message"`
		}
		_ = json.Unmarshal(data, &answer)
		if resp.StatusCode != http.StatusOK {
			if answer.Message == "" {
				answer.Message = resp.Status
			}
			return out, fmt.Errorf("%s", answer.Message)
		}
		if answer.AccessKeyID == "" || answer.SecretAccessKey == "" || answer.SessionToken == "" {
			return out, fmt.Errorf("geass-auth gave no credentials")
		}
		return compute.TemporaryCredentials{
			AccessKeyID: answer.AccessKeyID, SecretAccessKey: answer.SecretAccessKey, SessionToken: answer.SessionToken, Expires: answer.Expiration,
		}, nil
	}
}
