package dashboard

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/url"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/cloud"
	"github.com/degoke/geass/pkg/platform"
	"github.com/degoke/geass/pkg/webhooks"
)

// storageKey is a key to a storage. Endpoint is empty for AWS.
type storageKey struct {
	AccessKey, SecretKey, Region, Endpoint string
}

func (k storageKey) client() *cloud.AWSClient {
	c := &cloud.AWSClient{AccessKey: k.AccessKey, SecretKey: k.SecretKey, Region: k.Region}
	if k.Endpoint != "" {
		// A person typed this address in, so the client refuses one inside the cluster or on a private network.
		c.Endpoint, c.HTTP = k.Endpoint, webhooks.NewHTTPClient()
	}
	return c
}

// storageProbe is what a storage is tried with before it is chosen. Tests substitute it.
type storageProbe interface {
	PutObject(bucket, key string, body []byte) error
	GetObject(bucket, key string, limit int64) ([]byte, error)
	DeleteObject(bucket, key string) error
}

func (s *Server) storageProbe(key storageKey) storageProbe {
	if s.newStorageProbe != nil {
		return s.newStorageProbe(key)
	}
	return key.client()
}

// checkStorage writes a small file to a bucket, reads it back and deletes it, which is all that backups need of a storage.
func checkStorage(storage storageProbe, bucket string) error {
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return err
	}
	key, body := "geass-storage-check/"+hex.EncodeToString(suffix)+".json", []byte(`{"check":"geass"}`)
	if err := storage.PutObject(bucket, key, body); err != nil {
		return storageRefusal("write to", bucket, err)
	}
	got, readErr := storage.GetObject(bucket, key, 1024)
	deleteErr := storage.DeleteObject(bucket, key)
	switch {
	case readErr != nil:
		return storageRefusal("read from", bucket, readErr)
	case !bytes.Equal(got, body):
		return platform.Userf("The bucket %s did not return the file that was written to it", bucket)
	case deleteErr != nil:
		return storageRefusal("delete from", bucket, deleteErr)
	}
	return nil
}

// storageRefusal says what went wrong with a storage in words that a person can act on.
func storageRefusal(action, bucket string, err error) error {
	var netErr net.Error
	var urlErr *url.Error
	text := err.Error()
	switch {
	case strings.Contains(text, "NoSuchBucket"):
		return platform.Userf("The storage has no bucket named %s. Create it first", bucket)
	case strings.Contains(text, "InvalidAccessKeyId"), strings.Contains(text, "SignatureDoesNotMatch"):
		return platform.UserError("The storage did not accept the access key. Check the key, the secret and the region")
	case strings.Contains(text, "AccessDenied"), strings.Contains(text, " 403 "), strings.Contains(text, " 401 "):
		return platform.Userf("The key is not allowed to %s the bucket %s", action, bucket)
	case errors.As(err, &urlErr), errors.As(err, &netErr):
		return platform.UserError("The storage could not be reached. Check its address")
	default:
		return platform.Userf("Geass could not %s the bucket %s: %s", action, bucket, summarizeRecoveryError(err))
	}
}

// checkStorageAddress refuses an address that Geass does not connect to.
func checkStorageAddress(ctx context.Context, endpoint string) error {
	if err := webhooks.CheckHost(ctx, endpointHost(endpoint)); err != nil {
		return platform.UserError(err.Error())
	}
	return nil
}

func endpointHost(endpoint string) string {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	return parsed.Hostname()
}

// connectionStorageKey reads the key of a connection to an S3-compatible storage.
func (s *Server) connectionStorageKey(ctx context.Context, connection *geassv1alpha1.GeassCloudConnection, region string) (storageKey, error) {
	var secret corev1.Secret
	if err := s.system().Get(ctx, client.ObjectKey{Name: connection.Spec.SecretRef.Name, Namespace: systemNamespace}, &secret); err != nil {
		return storageKey{}, err
	}
	return storageKey{
		AccessKey: string(secret.Data[platform.SecretKeyAccessKeyID]), SecretKey: string(secret.Data[platform.SecretKeySecretAccessKey]),
		Region:   firstNonEmptyString(region, connection.Spec.Region, platform.S3EndpointRegion(connection.Spec.Endpoint)),
		Endpoint: connection.Spec.Endpoint,
	}, nil
}

const warnStorageOnOwnServer = "This storage is on one of your own servers. If that server is lost, the backups are lost with it."

// storageOnOwnServer reports whether a storage's address is one of the servers that the databases run on.
func (s *Server) storageOnOwnServer(ctx context.Context, endpoint string) bool {
	host := endpointHost(endpoint)
	ips := []net.IP{net.ParseIP(host)}
	if ips[0] == nil {
		ips, _ = webhooks.LookupIP(ctx, host)
	}
	addresses := map[string]bool{}
	add := func(value string) {
		if ip := net.ParseIP(strings.TrimSpace(value)); ip != nil {
			addresses[ip.String()] = true
		}
	}
	var managed geassv1alpha1.GeassNodeList
	if err := s.system().List(ctx, &managed, client.InNamespace(systemNamespace)); err == nil {
		for i := range managed.Items {
			add(managed.Items[i].Spec.EIP)
		}
	}
	var nodes corev1.NodeList
	if err := s.system().List(ctx, &nodes); err == nil {
		for i := range nodes.Items {
			for _, address := range nodes.Items[i].Status.Addresses {
				add(address.Address)
			}
		}
	}
	for _, ip := range ips {
		if addresses[ip.String()] {
			return true
		}
	}
	return false
}
