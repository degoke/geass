package controller

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/cloud"
	"github.com/degoke/geass/pkg/platform"
	"github.com/degoke/geass/pkg/webhooks"
)

// backupStorageAPI is the slice of the AWS client that backups use. Tests substitute it.
type backupStorageAPI interface {
	EnsureBucket(bucket string) error
	EnsureBucketUser(buckets []string, userName, existingAccess, existingSecret string) (string, string, error)
	DeletePrefix(bucket, prefix string) error
	ListKeys(bucket, prefix string) ([]string, error)
	ListObjects(bucket, prefix string) ([]cloud.S3Object, error)
	DeleteObject(bucket, key string) error
	PutObject(bucket, key string, body []byte) error
}

// backupAccess is a credential for a bucket and where the bucket is. endpoint is the https address of an S3-compatible
// storage, and empty for AWS.
type backupAccess struct {
	accessKey, secretKey, region, endpoint string
}

// backupStorageFactory builds a storage client from a credential.
type backupStorageFactory func(access backupAccess) backupStorageAPI

func awsBackupStorageFactory(httpClient *http.Client) backupStorageFactory {
	return func(access backupAccess) backupStorageAPI {
		client := &cloud.AWSClient{HTTP: httpClient, AccessKey: access.accessKey, SecretKey: access.secretKey, Region: access.region}
		switch {
		case access.endpoint != "":
			// A person typed this address in, so the client refuses one inside the cluster or on a private network.
			client.Endpoint, client.HTTP = access.endpoint, storageEndpointHTTP
		case standInS3Endpoint != "":
			client.Endpoint = "http://" + standInS3Endpoint
		}
		return client
	}
}

// storageEndpointHTTP is the client for S3-compatible storages.
var storageEndpointHTTP = webhooks.NewHTTPClient()

// backupAccessOf reads a bucket's credential from its Secret.
func backupAccessOf(secret *corev1.Secret) backupAccess {
	return backupAccess{
		accessKey: secretValue(secret, platform.BackupSecretKeyAccessKeyID),
		secretKey: secretValue(secret, platform.BackupSecretKeySecretAccessKey),
		region:    secretValue(secret, platform.BackupSecretKeyRegion),
		endpoint:  secretValue(secret, platform.BackupSecretKeyEndpoint),
	}
}

// standInS3Endpoint is the host and port of an S3 server that stands in for AWS, and is empty everywhere but in a
// build made for testing against one (see backup_standin.go). A bucket is always AWS's in a release.
var standInS3Endpoint string

// storageEndpointURL is the address the database operators are told: the storage's own, the stand-in's in a build made for
// testing, and "" for AWS.
func storageEndpointURL(endpoint string) string {
	return firstNonEmpty(endpoint, standInS3URL())
}

// standInS3URL is the stand-in's address as the Postgres operator is told it, and "" in a release, where the operator
// uses AWS's own.
func standInS3URL() string {
	if standInS3Endpoint == "" {
		return ""
	}
	return "http://" + standInS3Endpoint
}

// backupObjectBaseURL is the address a snapshot's key is appended to. A storage that is not AWS is addressed by path,
// which every S3-compatible one accepts.
func backupObjectBaseURL(storage geassv1alpha1.GeassBackupStorage) string {
	if url := storageEndpointURL(storage.Endpoint); url != "" {
		return url + "/" + storage.Bucket
	}
	return platform.BackupObjectBaseURL(storage.Bucket, storage.Region)
}

// resolveBackupConnection reads the connection that a project's backup storage names. The storage's own region and
// endpoint win over the connection's.
func resolveBackupConnection(ctx context.Context, c client.Reader, project string, storage geassv1alpha1.GeassBackupStorage) (*backupAccess, error) {
	name := storage.ConnectionRef.Name
	connection := &geassv1alpha1.GeassCloudConnection{}
	if err := c.Get(ctx, client.ObjectKey{Name: name, Namespace: platform.SystemNamespace}, connection); err != nil {
		return nil, fmt.Errorf("cloud connection %q is unavailable", name)
	}
	if err := platform.ValidateCloudConnectionForProject(ctx, c, *connection, project); err != nil {
		return nil, err
	}
	endpoint := ""
	switch connection.Spec.Provider {
	case geassv1alpha1.CloudProviderAWS:
	case geassv1alpha1.CloudProviderS3:
		if endpoint = firstNonEmpty(storage.Endpoint, connection.Spec.Endpoint); endpoint == "" {
			return nil, platform.Userf("Connection %q has no storage address", name)
		}
	default:
		return nil, platform.UserError("Backups need an AWS or S3-compatible connection")
	}
	secret := &corev1.Secret{}
	if err := c.Get(ctx, client.ObjectKey{Name: connection.Spec.SecretRef.Name, Namespace: platform.SystemNamespace}, secret); err != nil {
		return nil, fmt.Errorf("credentials for cloud connection %q are unavailable", name)
	}
	resolved := &backupAccess{
		accessKey: secretValue(secret, platform.SecretKeyAccessKeyID),
		secretKey: secretValue(secret, platform.SecretKeySecretAccessKey),
		region: firstNonEmpty(storage.Region, connection.Spec.Region, secretValue(secret, platform.SecretKeyRegion),
			platform.S3EndpointRegion(endpoint)),
		endpoint: endpoint,
	}
	if resolved.accessKey == "" || resolved.secretKey == "" {
		return nil, fmt.Errorf("access key and secret key are required on cloud connection %q", name)
	}
	return resolved, nil
}

// liveArchive returns the archive that is currently collecting a database's backups: the one
// for this exact database incarnation that has not been retired. It is nil when there is none.
func liveArchive(ctx context.Context, c client.Reader, db *geassv1alpha1.GeassDatabase) (*geassv1alpha1.GeassBackupArchive, error) {
	archives, err := archivesOf(ctx, c, db)
	if err != nil {
		return nil, err
	}
	for i := range archives {
		if archives[i].Spec.DeleteAfter == nil {
			return &archives[i], nil
		}
	}
	return nil, nil
}

// archivesOf lists every archive, live or retired, that belongs to this database incarnation.
func archivesOf(ctx context.Context, c client.Reader, db *geassv1alpha1.GeassDatabase) ([]geassv1alpha1.GeassBackupArchive, error) {
	var list geassv1alpha1.GeassBackupArchiveList
	if err := c.List(ctx, &list, client.InNamespace(platform.SystemNamespace), client.MatchingLabels{labelGeassName: db.Name}); err != nil {
		return nil, err
	}
	var owned []geassv1alpha1.GeassBackupArchive
	for i := range list.Items {
		if list.Items[i].Spec.Database == db.Name && list.Items[i].Spec.DatabaseUID == string(db.UID) {
			owned = append(owned, list.Items[i])
		}
	}
	return owned, nil
}

// retireArchive schedules an archive's backups for removal. The data stays restorable until
// DeleteAfter; only the archive janitor ever deletes it.
func retireArchive(ctx context.Context, c client.Client, archive *geassv1alpha1.GeassBackupArchive, now time.Time) error {
	latest := &geassv1alpha1.GeassBackupArchive{}
	if err := c.Get(ctx, client.ObjectKeyFromObject(archive), latest); err != nil {
		return client.IgnoreNotFound(err)
	}
	if latest.Spec.DeleteAfter != nil {
		return nil
	}
	deleteAfter := metav1.NewTime(platform.BackupDeleteAfter(now))
	latest.Spec.DeleteAfter = &deleteAfter
	return c.Update(ctx, latest)
}

var (
	storageErrorCode    = regexp.MustCompile(`<Code>([^<]+)</Code>`)
	storageErrorMessage = regexp.MustCompile(`<Message>([^<]+)</Message>`)
)

// summarizeStorageError shortens an AWS error into one line fit for the dashboard. AWS returns XML
// bodies that are unreadable to users, so the code and message are pulled out of them.
func summarizeStorageError(err error) string {
	if err == nil {
		return ""
	}
	text := strings.TrimSpace(err.Error())
	if code := storageErrorCode.FindStringSubmatch(text); code != nil {
		summary := code[1]
		if message := storageErrorMessage.FindStringSubmatch(text); message != nil {
			summary += ": " + message[1]
		}
		return truncate(summary, 200)
	}
	return truncate(strings.Join(strings.Fields(text), " "), 200)
}

func truncate(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return strings.TrimSpace(text[:limit]) + "…"
}
