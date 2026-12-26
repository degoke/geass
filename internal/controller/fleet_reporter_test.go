package controller

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/cloud"
)

type fakeCopies struct{ objects []cloud.S3Object }

func (f fakeCopies) ListObjects(string, string) ([]cloud.S3Object, error) { return f.objects, nil }
func (f fakeCopies) DeleteObject(string, string) error                    { return nil }

func TestTheFleetReporterSendsEachControlPlanesStateAndBackupAge(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	scheme := runtime.NewScheme()
	require.NoError(t, geassv1alpha1.AddToScheme(scheme))
	require.NoError(t, corev1.AddToScheme(scheme))
	cp := testControlPlane()
	cp.Status.OperatorImage = testOperatorImage
	cp.Status.Conditions = []metav1.Condition{
		{Type: controlPlaneReady, Status: metav1.ConditionFalse, Reason: "Starting"},
		{Type: controlPlaneBackups, Status: metav1.ConditionTrue, Reason: controlPlaneReasonBackupsOn},
		{Type: controlPlaneSecretsEncrypted, Status: metav1.ConditionTrue, Reason: "Rewritten"},
	}
	backup := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: controlPlaneBackupName(cp), Namespace: cp.Namespace},
		Data: map[string][]byte{datastoreBackupConfigKey: []byte("dbs:\n- replica: {bucket: snaps, path: cps/customer-1/cp-uid}\n")}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(cp, backup).WithStatusSubresource(cp).Build()
	require.NoError(t, c.Status().Update(context.Background(), cp))

	var sent string
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/v1/import/prometheus", r.URL.Path)
		raw, _ := io.ReadAll(r.Body)
		sent = string(raw)
	}))
	defer store.Close()
	f := &FleetReporter{Client: c, Store: store.URL, Now: func() time.Time { return now },
		NewS3: func(string, string, string, string) S3ObjectDeleter {
			return fakeCopies{objects: []cloud.S3Object{{Key: "a", LastModified: now.Add(-time.Hour)}, {Key: "b", LastModified: now.Add(-90 * time.Second)}}}
		}}

	require.NoError(t, f.Report(context.Background()))

	tenant := `{geass_tenant="customer-1/cp"}`
	require.Contains(t, sent, "geass_fleet_reporter_up 1\n")
	require.Contains(t, sent, "geass_control_plane_ready"+tenant+" 0\n")
	require.Contains(t, sent, "geass_control_plane_backups_on"+tenant+" 1\n")
	require.Contains(t, sent, "geass_control_plane_secrets_encrypted"+tenant+" 1\n")
	require.Contains(t, sent, "geass_control_plane_backup_age_seconds"+tenant+" 90\n", "the age of the newest copy")
	require.Contains(t, sent, "geass_control_plane_paused"+tenant+" 0\n")

	require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(cp), cp))
	cp.Spec.Paused = true
	require.NoError(t, c.Update(context.Background(), cp))
	require.NoError(t, f.Report(context.Background()))
	require.Equal(t, "geass_fleet_reporter_up 1\ngeass_audit_records_lost_total{geass_tenant=\"console\"} 0\n"+
		"geass_audit_records_waiting{geass_tenant=\"console\"} 0\ngeass_control_plane_paused"+tenant+" 1\n", sent, "a paused control plane sets off no alert")
}
