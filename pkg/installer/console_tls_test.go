package installer

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTheAuthCertificateServesTheServiceName(t *testing.T) {
	certPEM, keyPEM, err := authCertificate()
	require.NoError(t, err)
	pair, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
	require.NoError(t, err)

	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{pair}})
	require.NoError(t, err)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })}
	go func() { _ = srv.Serve(listener) }()
	t.Cleanup(func() { _ = srv.Close() })

	pool := x509.NewCertPool()
	require.True(t, pool.AppendCertsFromPEM([]byte(certPEM)))
	get := func(name string) error {
		transport := &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: name},
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, listener.Addr().String())
			},
		}
		resp, err := (&http.Client{Transport: transport}).Get("https://" + name + ":3000/")
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}
	require.NoError(t, get("geass-auth.geass-production.svc"))
	require.NoError(t, get("geass-auth.geass-production.svc.cluster.local"))
	require.Error(t, get("geass-auth.other.svc"), "no other name")
	require.True(t, strings.HasPrefix(authURL(), "https://geass-auth.geass-production.svc:"))
}
