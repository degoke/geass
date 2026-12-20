package installer

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"strings"
	"time"
)

// geass-auth serves HTTPS inside the cluster with a self-signed certificate, which the console and customers' operators
// trust alone. The certificate is in geass-auth's env Secret, and the console Secret holds a copy without the key.
const (
	authTLSCertKey  = "TLS_CERT"
	authTLSKeyKey   = "TLS_KEY"
	consoleAuthCA   = "auth-ca"
	consoleAuthURL  = "auth-url"
	authTLSLifetime = 20 * 365 * 24 * time.Hour
)

// authURL is geass-auth's address inside the cluster.
func authURL() string { return fmt.Sprintf("https://%s.%s.svc:%d", authApp, authNamespace, authPort) }

// authCertificate makes geass-auth's certificate and key, in PEM, for its Service names.
func authCertificate() (certPEM, keyPEM string, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return "", "", err
	}
	service := authApp + "." + authNamespace
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: service + ".svc"},
		DNSNames:     []string{authApp, service, service + ".svc", service + ".svc.cluster.local"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(authTLSLifetime),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return "", "", err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", "", err
	}
	certPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
	return certPEM, keyPEM, nil
}

// authTLS is geass-auth's certificate and key: the ones in its env Secret, or new ones.
func authTLS(step string) (certPEM, keyPEM string, err error) {
	certPEM = secretValue(step, authNamespace, authEnvSecret, authTLSCertKey)
	keyPEM = secretValue(step, authNamespace, authEnvSecret, authTLSKeyKey)
	if strings.Contains(certPEM, "CERTIFICATE") && strings.Contains(keyPEM, "PRIVATE KEY") {
		return certPEM + "\n", keyPEM + "\n", nil
	}
	return authCertificate()
}
