package controller

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/audit"
)

const (
	fleetReportEvery      = 30 * time.Second
	fleetBackupCheckEvery = 5 * time.Minute
)

// FleetReporter sends the state of every control plane to the metrics store, where the fleet alerts read it.
type FleetReporter struct {
	Client client.Reader
	Store  string
	HTTP   *http.Client
	// NewS3 lists a datastore's copies. Nil uses AWS's API.
	NewS3 func(region, endpoint, accessKey, secretKey string) S3ObjectDeleter
	Now   func() time.Time

	mu      sync.Mutex
	backups map[string]backupCheck
}

type backupCheck struct {
	checked time.Time
	newest  time.Time
}

func (f *FleetReporter) NeedLeaderElection() bool { return true }

func (f *FleetReporter) Start(ctx context.Context) error {
	ticker := time.NewTicker(fleetReportEvery)
	defer ticker.Stop()
	for {
		if err := f.Report(ctx); err != nil {
			logf.FromContext(ctx).Error(err, "Could not send the state of the control planes")
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Report sends one round of the control planes' state.
func (f *FleetReporter) Report(ctx context.Context) error {
	var planes geassv1alpha1.GeassControlPlaneList
	if err := f.Client.List(ctx, &planes); err != nil {
		return err
	}
	var body bytes.Buffer
	body.WriteString("geass_fleet_reporter_up 1\n")
	// The console's own: a customer's operator sends its audit metrics itself.
	lost, waiting := audit.Unstored()
	fmt.Fprintf(&body, "geass_audit_records_lost_total{%s=\"console\"} %d\ngeass_audit_records_waiting{%s=\"console\"} %d\n",
		metricsTenantLabel, lost, metricsTenantLabel, waiting)
	for i := range planes.Items {
		cp := &planes.Items[i]
		if !cp.DeletionTimestamp.IsZero() {
			continue
		}
		tenant := fmt.Sprintf("%s=%q", metricsTenantLabel, controlPlaneTenant(cp))
		gauge := func(name string, value float64) {
			fmt.Fprintf(&body, "%s{%s} %g\n", name, tenant, value)
		}
		gauge("geass_control_plane_paused", boolValue(cp.Spec.Paused))
		if cp.Spec.Paused {
			// Nothing of it runs, on purpose, so the alerts have nothing to say about it.
			continue
		}
		gauge("geass_control_plane_ready", boolValue(meta.IsStatusConditionTrue(cp.Status.Conditions, controlPlaneReady)))
		if cp.Spec.Datastore != nil {
			continue
		}
		backupsOn := meta.IsStatusConditionTrue(cp.Status.Conditions, controlPlaneBackups)
		gauge("geass_control_plane_backups_on", boolValue(backupsOn))
		if cp.Status.OperatorImage != "" {
			gauge("geass_control_plane_secrets_encrypted", boolValue(meta.IsStatusConditionTrue(cp.Status.Conditions, controlPlaneSecretsEncrypted)))
		}
		if backupsOn {
			if newest, ok := f.newestBackup(ctx, cp); ok {
				gauge("geass_control_plane_backup_age_seconds", f.now().Sub(newest).Seconds())
			}
		}
	}
	return importMetrics(ctx, f.HTTP, f.Store, &body)
}

// importMetrics sends samples to the metrics store. A nil client connects directly.
func importMetrics(ctx context.Context, httpClient *http.Client, store string, body io.Reader) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, store+"/api/v1/import/prometheus", body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/plain")
	if httpClient == nil {
		httpClient = DirectHTTPClient(20 * time.Second)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("the metrics store answered %s", resp.Status)
	}
	return nil
}

// newestBackup is when the newest copy of a control plane's datastore reached its bucket. The bucket is listed every
// fleetBackupCheckEvery, and not on every report.
func (f *FleetReporter) newestBackup(ctx context.Context, cp *geassv1alpha1.GeassControlPlane) (time.Time, bool) {
	key := controlPlaneTenant(cp)
	f.mu.Lock()
	last, seen := f.backups[key]
	f.mu.Unlock()
	if seen && f.now().Sub(last.checked) < fleetBackupCheckEvery {
		return last.newest, !last.newest.IsZero()
	}
	newest, err := f.listNewestBackup(ctx, cp)
	if err != nil {
		logf.FromContext(ctx).Error(err, "Could not list the datastore copies", "controlPlane", key)
		return last.newest, seen && !last.newest.IsZero()
	}
	f.mu.Lock()
	if f.backups == nil {
		f.backups = map[string]backupCheck{}
	}
	f.backups[key] = backupCheck{checked: f.now(), newest: newest}
	f.mu.Unlock()
	return newest, !newest.IsZero()
}

func (f *FleetReporter) listNewestBackup(ctx context.Context, cp *geassv1alpha1.GeassControlPlane) (time.Time, error) {
	secret := &corev1.Secret{}
	if err := f.Client.Get(ctx, client.ObjectKey{Namespace: cp.Namespace, Name: controlPlaneBackupName(cp)}, secret); err != nil {
		return time.Time{}, err
	}
	replicas, err := datastoreReplicas(secret)
	if err != nil {
		return time.Time{}, err
	}
	var newest time.Time
	for _, rep := range replicas {
		access, secretKey := string(secret.Data[datastoreBackupAccessKey]), string(secret.Data[datastoreBackupSecretKey])
		s3 := (&GeassControlPlaneReconciler{NewS3: f.NewS3}).newS3(rep.Region, rep.Endpoint, access, secretKey)
		objects, err := s3.ListObjects(rep.Bucket, strings.TrimSuffix(rep.Path, "/")+"/")
		if err != nil {
			return time.Time{}, err
		}
		for _, object := range objects {
			if object.LastModified.After(newest) {
				newest = object.LastModified
			}
		}
	}
	return newest, nil
}

func (f *FleetReporter) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

func boolValue(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
