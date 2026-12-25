package controller

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	cnpgv1 "github.com/degoke/geass/pkg/cnpg/v1"
	"github.com/degoke/geass/pkg/platform"
)

const testStorageEndpoint = "https://s3.eu-central-003.backblazeb2.com"

// onCompatibleStorage keeps the project's backups on a storage that is not AWS.
func onCompatibleStorage(cfg *backupEnvConfig) {
	cfg.provider = geassv1alpha1.CloudProviderS3
	cfg.storage.Endpoint = testStorageEndpoint
}

func planOnCompatibleStorage(t *testing.T) (*backupEnv, *backupPlan) {
	t.Helper()
	env := newBackupEnv(t, onCompatibleStorage)
	plan, err := env.r.planBackups(context.Background(), env.db, env.wsNS)
	require.NoError(t, err)
	require.Empty(t, plan.health.StorageError)
	require.NotNil(t, plan.archive)
	return env, plan
}

func TestCompatibleStorageIsUsedWithItsOwnKeyAndBucket(t *testing.T) {
	env, plan := planOnCompatibleStorage(t)

	require.Empty(t, env.storage.ensuredBuckets, "Geass makes buckets on AWS only")
	require.Empty(t, env.storage.userRequests, "and users too")
	require.Contains(t, env.storage.endpoints, testStorageEndpoint)
	require.NotContains(t, env.storage.endpoints, "", "nothing is asked of AWS")
	require.Equal(t, testStorageEndpoint, plan.archive.Spec.Storage.Endpoint, "the record says where the backups are")

	secret := env.secret(env.wsNS, plan.secretName)
	require.Equal(t, "AKIAROOT", string(secret.Data[platform.BackupSecretKeyAccessKeyID]))
	require.Equal(t, testStorageEndpoint, string(secret.Data[platform.BackupSecretKeyEndpoint]))
}

func TestPostgresIsToldTheAddressOfACompatibleStorage(t *testing.T) {
	env, plan := planOnCompatibleStorage(t)
	require.NoError(t, env.ensureCluster(plan, nil))
	var cluster cnpgv1.Cluster
	require.NoError(t, env.client.Get(context.Background(), client.ObjectKey{Name: env.db.Name, Namespace: env.wsNS}, &cluster))
	require.Equal(t, testStorageEndpoint, cluster.Spec.Backup.BarmanObjectStore.EndpointURL)
	require.Contains(t, cluster.Spec.Env, corev1.EnvVar{Name: "AWS_REQUEST_CHECKSUM_CALCULATION", Value: "when_required"})
}

func TestPostgresOnAWSIsNotRestartedForAnAddressItDoesNotHave(t *testing.T) {
	env := newBackupEnv(t)
	plan, err := env.r.planBackups(context.Background(), env.db, env.wsNS)
	require.NoError(t, err)
	require.NoError(t, env.ensureCluster(plan, nil))
	var cluster cnpgv1.Cluster
	require.NoError(t, env.client.Get(context.Background(), client.ObjectKey{Name: env.db.Name, Namespace: env.wsNS}, &cluster))
	require.Empty(t, cluster.Spec.Backup.BarmanObjectStore.EndpointURL)
	require.Empty(t, cluster.Spec.Env)
}

func TestReplacedKeyOfACompatibleStorageReachesTheDatabase(t *testing.T) {
	env, plan := planOnCompatibleStorage(t)
	source := env.secret(platform.SystemNamespace, testAWSSecret)
	source.Data[platform.SecretKeySecretAccessKey] = []byte("rotated")
	require.NoError(t, env.client.Update(context.Background(), source))

	_, err := env.r.planBackups(context.Background(), env.db, env.wsNS)
	require.NoError(t, err)
	require.Equal(t, "rotated", string(env.secret(env.wsNS, plan.secretName).Data[platform.BackupSecretKeySecretAccessKey]))
}

func TestCompatibleStorageThatRefusesTheKeyIsReported(t *testing.T) {
	env := newBackupEnv(t, onCompatibleStorage)
	env.storage.listErr = errors.New("AWS S3 403 Forbidden: <Error><Code>AccessDenied</Code></Error>")
	plan, err := env.r.planBackups(context.Background(), env.db, env.wsNS)
	require.NoError(t, err)
	require.Contains(t, plan.health.StorageError, "AccessDenied")
}

func TestSameBucketNameOnTwoStoragesKeepsTwoKeys(t *testing.T) {
	storage := *defaultTestBackupStorage()
	aws := backupStorageSecretName(storage, "")
	require.Equal(t, platform.BackupStorageSecretName(storage.Bucket), aws, "what a cluster already has keeps its name")
	b2, r2 := backupStorageSecretName(storage, testStorageEndpoint), backupStorageSecretName(storage, "https://acc.r2.cloudflarestorage.com")
	require.NotEqual(t, aws, b2)
	require.NotEqual(t, b2, r2)
	other := storage
	other.ConnectionRef.Name = "someone-elses"
	require.NotEqual(t, b2, backupStorageSecretName(other, testStorageEndpoint), "nor is one account's key given to another")
	require.LessOrEqual(t, len(b2), 253)
}

func TestCompatibleStorageIsAddressedByPath(t *testing.T) {
	storage := geassv1alpha1.GeassBackupStorage{Bucket: "acme", Region: "eu-central-003", Endpoint: testStorageEndpoint}
	require.Equal(t, testStorageEndpoint+"/acme", backupObjectBaseURL(storage))
	s3 := mariadbBucket(storage, "p/", "secret")
	require.Equal(t, "s3.eu-central-003.backblazeb2.com", s3.Endpoint)
	require.True(t, s3.TLS.Enabled)
	storage.Endpoint = ""
	require.Equal(t, "s3.eu-central-003.amazonaws.com", mariadbBucket(storage, "p/", "secret").Endpoint)
}

func TestBackupsAreMeasuredAFewTimesADay(t *testing.T) {
	env, r, archive := archiveEnv(t)
	prefix := platform.BackupObjectPrefix(archive.Spec.Project, archive.Spec.ServerName)
	env.storage.allKeys = []string{prefix + "base/one", prefix + "wals/two", "another/server/three"}
	env.storage.sizes = map[string]int64{prefix + "base/one": 700, prefix + "wals/two": 55, "another/server/three": 9000}

	reconcileArchive(t, r, archive)
	require.Nil(t, env.archive(archive.Name).Status.SizeBytes, "there is nothing to measure before the first backup")

	live := env.archive(archive.Name)
	now := metav1.Now()
	live.Status.LastBackupTime = &now
	require.NoError(t, env.client.Status().Update(context.Background(), live))
	requeue := reconcileArchive(t, r, archive)
	require.EqualValues(t, 755, *env.archive(archive.Name).Status.SizeBytes)
	require.LessOrEqual(t, requeue, archiveMeasureInterval)
	require.Positive(t, requeue)

	listed := len(env.storage.listed)
	reconcileArchive(t, r, archive)
	require.Len(t, env.storage.listed, listed, "a listing costs money, so it is not asked for again before its time")
	require.Greater(t, archiveMeasureInterval, time.Hour)
}
