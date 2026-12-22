package controller

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"time"

	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

const (
	controlPlaneCAValidity     = 10 * 365 * 24 * time.Hour
	controlPlaneClientValidity = 365 * 24 * time.Hour
	// controlPlaneClientRenewBefore is how long before it expires the admin certificate is replaced.
	controlPlaneClientRenewBefore = 30 * 24 * time.Hour
)

// controlPlaneCAs are the certificate authorities K3s takes from the volume instead of making its own. K3s makes the
// others it needs. Owning these lets the operator sign the admin certificate and pin the CA in the join token.
var controlPlaneCAs = []string{"server-ca", "client-ca", "request-header-ca"}

type certKey struct {
	cert, key []byte
}

func newControlPlaneCA(commonName string, now time.Time) (certKey, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return certKey{}, err
	}
	serial, err := randomSerial()
	if err != nil {
		return certKey{}, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: commonName},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(controlPlaneCAValidity),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return certKey{}, err
	}
	return encodeCertKey(der, key)
}

// newControlPlaneClient signs a client certificate with ca. K3s's own admin is CN system:admin in system:masters.
func newControlPlaneClient(ca certKey, commonName string, orgs []string, now time.Time) (certKey, error) {
	caCert, caKey, err := parseCertKey(ca)
	if err != nil {
		return certKey{}, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return certKey{}, err
	}
	serial, err := randomSerial()
	if err != nil {
		return certKey{}, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: commonName, Organization: orgs},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(controlPlaneClientValidity),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &key.PublicKey, caKey)
	if err != nil {
		return certKey{}, err
	}
	return encodeCertKey(der, key)
}

// controlPlaneClientNeedsRenewal reports whether certPEM is missing, unreadable, not signed by caPEM, or near expiry.
func controlPlaneClientNeedsRenewal(certPEM, caPEM []byte, now time.Time) bool {
	cert, err := parseCert(certPEM)
	if err != nil {
		return true
	}
	ca, err := parseCert(caPEM)
	if err != nil {
		return true
	}
	if cert.CheckSignatureFrom(ca) != nil {
		return true
	}
	return now.Add(controlPlaneClientRenewBefore).After(cert.NotAfter)
}

// controlPlaneCAHash is the hash K3s agents check the server's CA against: SHA-256 of the CA file as served.
func controlPlaneCAHash(caPEM []byte) string {
	sum := sha256.Sum256(caPEM)
	return hex.EncodeToString(sum[:])
}

// controlPlaneJoinToken is a K3s secure agent token: the agent rejects a server whose CA does not match the hash.
func controlPlaneJoinToken(caPEM []byte, agentPassword string) string {
	return "K10" + controlPlaneCAHash(caPEM) + "::node:" + agentPassword
}

func controlPlaneKubeconfig(server string, caPEM []byte, client certKey) ([]byte, error) {
	const name = "geass"
	cfg := clientcmdapi.NewConfig()
	cfg.Clusters[name] = &clientcmdapi.Cluster{Server: server, CertificateAuthorityData: caPEM}
	cfg.AuthInfos[name] = &clientcmdapi.AuthInfo{ClientCertificateData: client.cert, ClientKeyData: client.key}
	cfg.Contexts[name] = &clientcmdapi.Context{Cluster: name, AuthInfo: name}
	cfg.CurrentContext = name
	return clientcmd.Write(*cfg)
}

func randomPassword() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func randomSerial() (*big.Int, error) {
	return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
}

func encodeCertKey(der []byte, key *ecdsa.PrivateKey) (certKey, error) {
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return certKey{}, err
	}
	return certKey{
		cert: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		key:  pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
	}, nil
}

func parseCert(certPEM []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("no certificate in PEM data")
	}
	return x509.ParseCertificate(block.Bytes)
}

func parseCertKey(ck certKey) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	cert, err := parseCert(ck.cert)
	if err != nil {
		return nil, nil, err
	}
	block, _ := pem.Decode(ck.key)
	if block == nil {
		return nil, nil, errors.New("no key in PEM data")
	}
	key, err := x509.ParseECPrivateKey(block.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("read CA key: %w", err)
	}
	return cert, key, nil
}
