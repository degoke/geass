package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/yaml"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/cloud"
	"github.com/degoke/geass/pkg/platform"
)

// Each customer's SQLite datastore streams to the bucket of the management cluster's own snapshots, with Litestream. An
// empty volume is filled from the bucket before K3s starts, so a lost disk loses about the last minute.

const (
	datastoreBackupImage = "litestream/litestream:0.5.21-scratch"
	// Litestream uploads one file for each monitor interval, so the sync interval alone does not lower the uploads.
	datastoreBackupInterval   = "1m"
	datastoreBackupConfigKey  = "litestream.yml"
	datastoreBackupConfigDir  = "/etc/litestream"
	datastoreBackupAccessKey  = "LITESTREAM_ACCESS_KEY_ID"
	datastoreBackupSecretKey  = "LITESTREAM_SECRET_ACCESS_KEY"
	datastoreBackupAnnotation = "geass.dev/datastore-backup"
	// The condition says where the datastore streams to, or why it does not.
	controlPlaneBackups              = "DatastoreBackups"
	controlPlaneReasonBackupsOn      = "Streaming"
	controlPlaneReasonBackupsOff     = "NoBucket"
	controlPlaneReasonBackupsElsewhr = "ExternalDatastore"
	controlPlaneStateDB              = controlPlaneDataDir + "/server/db/state.db"
	// K3s's own SQLite settings, without kine's FULL checkpoint after each compaction: it waits for Litestream's read
	// transaction, and blocks every write for the 30 s busy timeout.
	controlPlaneStreamedDatastore = "sqlite://" + controlPlaneStateDB +
		"?_journal_mode=WAL&_busy_timeout=30000&_synchronous=NORMAL&_txlock=immediate&_stmt_cache_size=20&cache=shared" +
		"&_kine_disable_compact_wal_checkpoint=true"
)

// datastoreBackup is where one control plane's datastore streams to.
type datastoreBackup struct {
	Spec      geassv1alpha1.GeassClusterEtcdSnapshotsSpec
	Path      string
	AccessKey string
	SecretKey string
}

func controlPlaneBackupName(cp *geassv1alpha1.GeassControlPlane) string {
	return cp.Name + "-datastore-backup"
}

// datastoreBackupFor finds the bucket of the management cluster's snapshots. The path has the control plane's UID, so a
// new control plane with an old name never starts from another customer's state.
func (r *GeassControlPlaneReconciler) datastoreBackupFor(ctx context.Context, cp *geassv1alpha1.GeassControlPlane) (*datastoreBackup, error) {
	if cp.Spec.Datastore != nil {
		return nil, nil
	}
	var clusters geassv1alpha1.GeassClusterList
	if err := r.List(ctx, &clusters, client.InNamespace(platform.SystemNamespace)); err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	for i := range clusters.Items {
		spec := clusters.Items[i].Spec.EtcdSnapshots
		if spec == nil || spec.Bucket == "" {
			continue
		}
		secret := &corev1.Secret{}
		key := client.ObjectKey{Namespace: platform.SystemNamespace, Name: platform.EtcdSnapshotsCredentialsName(spec)}
		if err := r.Get(ctx, key, secret); err != nil {
			return nil, client.IgnoreNotFound(err)
		}
		access, secretKey := platform.EtcdSnapshotsCredentials(secret)
		if access == "" || secretKey == "" {
			return nil, nil
		}
		return &datastoreBackup{
			Spec:      *spec,
			Path:      platform.EtcdSnapshotsFolder(spec) + "-control-planes/" + cp.Namespace + "/" + cp.Name + "-" + string(cp.UID),
			AccessKey: access,
			SecretKey: secretKey,
		}, nil
	}
	return nil, nil
}

func (b *datastoreBackup) config() ([]byte, error) {
	replica := map[string]any{"type": "s3", "bucket": b.Spec.Bucket, "path": b.Path, "sync-interval": datastoreBackupInterval}
	if b.Spec.Region != "" {
		replica["region"] = b.Spec.Region
	}
	if !platform.EtcdSnapshotsIsAWS(&b.Spec) {
		replica["endpoint"] = b.endpoint()
		replica["force-path-style"] = true
	}
	return yaml.Marshal(map[string]any{
		"snapshot": map[string]any{"interval": "24h", "retention": "168h"},
		"dbs":      []any{map[string]any{"path": controlPlaneStateDB, "monitor-interval": datastoreBackupInterval, "replica": replica}},
	})
}

func (b *datastoreBackup) endpoint() string {
	scheme := "https"
	if b.Spec.Insecure {
		scheme = "http"
	}
	return scheme + "://" + strings.TrimSpace(b.Spec.Endpoint)
}

// ensureBackupSecret writes the Litestream settings and the bucket's key beside the control plane, and returns a hash of
// the settings, which rolls the server when they change.
func (r *GeassControlPlaneReconciler) ensureBackupSecret(ctx context.Context, cp *geassv1alpha1.GeassControlPlane, b *datastoreBackup) (string, error) {
	config, err := b.config()
	if err != nil {
		return "", err
	}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: controlPlaneBackupName(cp), Namespace: cp.Namespace}}
	if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, secret, func() error {
		secret.Labels = controlPlaneLabels(cp)
		secret.Data = map[string][]byte{
			datastoreBackupConfigKey: config,
			datastoreBackupAccessKey: []byte(b.AccessKey),
			datastoreBackupSecretKey: []byte(b.SecretKey),
		}
		// A deleted namespace keeps the key until the copies are deleted.
		controllerutil.AddFinalizer(secret, datastoreFinalizer)
		return controllerutil.SetControllerReference(cp, secret, r.Scheme)
	}); err != nil {
		return "", err
	}
	sum := sha256.Sum256(config)
	return hex.EncodeToString(sum[:8]), nil
}

// withDatastoreBackup adds the restore before K3s starts and the stream beside it.
func withDatastoreBackup(spec *corev1.PodSpec, cp *geassv1alpha1.GeassControlPlane) {
	root := int64(0)
	config := datastoreBackupConfigDir + "/" + datastoreBackupConfigKey
	mounts := []corev1.VolumeMount{
		{Name: "data", MountPath: controlPlaneDataDir},
		{Name: "datastore-backup", MountPath: datastoreBackupConfigDir, ReadOnly: true},
	}
	env := []corev1.EnvFromSource{{SecretRef: &corev1.SecretEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: controlPlaneBackupName(cp)}}}}
	container := func(name string, args ...string) corev1.Container {
		return corev1.Container{
			Name: name, Image: datastoreBackupImage, Args: args, EnvFrom: env, VolumeMounts: mounts,
			// K3s owns the database as root.
			SecurityContext: &corev1.SecurityContext{RunAsUser: &root, RunAsGroup: &root},
		}
	}
	spec.InitContainers = append(spec.InitContainers,
		container("restore", "restore", "-config", config, "-if-db-not-exists", "-if-replica-exists", controlPlaneStateDB))
	spec.Containers[0].Args = append(spec.Containers[0].Args, "--datastore-endpoint="+controlPlaneStreamedDatastore)
	stream := container("backup", "replicate", "-config", config)
	stream.Resources = requirements("10m", "32Mi", "500m", "512Mi")
	spec.Containers = append(spec.Containers, stream)
	spec.Volumes = append(spec.Volumes, corev1.Volume{Name: "datastore-backup", VolumeSource: corev1.VolumeSource{
		Secret: &corev1.SecretVolumeSource{SecretName: controlPlaneBackupName(cp), Items: []corev1.KeyToPath{{Key: datastoreBackupConfigKey, Path: datastoreBackupConfigKey}}},
	}})
}

// S3ObjectDeleter lists and deletes objects in a bucket.
type S3ObjectDeleter interface {
	ListObjects(bucket, prefix string) ([]cloud.S3Object, error)
	DeleteObject(bucket, key string) error
}

// deleteDatastoreBackup deletes the copies of a deleted control plane, and then lets its backup Secret go.
func (r *GeassControlPlaneReconciler) deleteDatastoreBackup(ctx context.Context, cp *geassv1alpha1.GeassControlPlane) error {
	secret := &corev1.Secret{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: cp.Namespace, Name: controlPlaneBackupName(cp)}, secret); err != nil {
		return client.IgnoreNotFound(err)
	}
	replicas, err := datastoreReplicas(secret)
	if err != nil {
		return err
	}
	for _, rep := range replicas {
		s3 := r.newS3(rep.Region, rep.Endpoint, string(secret.Data[datastoreBackupAccessKey]), string(secret.Data[datastoreBackupSecretKey]))
		objects, err := s3.ListObjects(rep.Bucket, strings.TrimSuffix(rep.Path, "/")+"/")
		if err != nil {
			return fmt.Errorf("list the datastore copies: %w", err)
		}
		for _, object := range objects {
			if err := s3.DeleteObject(rep.Bucket, object.Key); err != nil {
				return fmt.Errorf("delete the datastore copy %s: %w", object.Key, err)
			}
		}
	}
	if controllerutil.RemoveFinalizer(secret, datastoreFinalizer) {
		return client.IgnoreNotFound(r.Update(ctx, secret))
	}
	return nil
}

// datastoreReplica is one place a control plane's datastore streams to.
type datastoreReplica struct {
	Bucket   string `json:"bucket"`
	Path     string `json:"path"`
	Region   string `json:"region"`
	Endpoint string `json:"endpoint"`
}

// datastoreReplicas reads the replicas from a control plane's backup Secret.
func datastoreReplicas(secret *corev1.Secret) ([]datastoreReplica, error) {
	var settings struct {
		DBs []struct {
			Replica datastoreReplica `json:"replica"`
		} `json:"dbs"`
	}
	if err := yaml.Unmarshal(secret.Data[datastoreBackupConfigKey], &settings); err != nil {
		return nil, fmt.Errorf("read the backup settings: %w", err)
	}
	var replicas []datastoreReplica
	for _, db := range settings.DBs {
		if db.Replica.Bucket != "" && db.Replica.Path != "" {
			replicas = append(replicas, db.Replica)
		}
	}
	return replicas, nil
}

func (r *GeassControlPlaneReconciler) newS3(region, endpoint, accessKey, secretKey string) S3ObjectDeleter {
	if r.NewS3 != nil {
		return r.NewS3(region, endpoint, accessKey, secretKey)
	}
	return &cloud.AWSClient{HTTP: &http.Client{Timeout: time.Minute}, AccessKey: accessKey, SecretKey: secretKey, Region: region, Endpoint: endpoint}
}

func setBackupsCondition(cp *geassv1alpha1.GeassControlPlane, b *datastoreBackup) {
	condition := metav1.Condition{Type: controlPlaneBackups, ObservedGeneration: cp.Generation}
	switch {
	case cp.Spec.Datastore != nil:
		condition.Status, condition.Reason, condition.Message = metav1.ConditionFalse, controlPlaneReasonBackupsElsewhr,
			"The datastore is backed up with its PostgreSQL"
	case b == nil:
		condition.Status, condition.Reason, condition.Message = metav1.ConditionFalse, controlPlaneReasonBackupsOff,
			"The management cluster has no snapshot bucket"
	default:
		condition.Status, condition.Reason, condition.Message = metav1.ConditionTrue, controlPlaneReasonBackupsOn,
			"Streams to s3://"+b.Spec.Bucket+"/"+b.Path
	}
	meta.SetStatusCondition(&cp.Status.Conditions, condition)
}
