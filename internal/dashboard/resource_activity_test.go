/*
Copyright 2026 Adegoke Adewoye. All rights reserved.
*/

package dashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kubefake "k8s.io/client-go/kubernetes/fake"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

func clusterEvent(namespace, kind, object, reason, message string, second int) *corev1.Event {
	return &corev1.Event{
		ObjectMeta:     metav1.ObjectMeta{Name: object + "." + reason, Namespace: namespace},
		InvolvedObject: corev1.ObjectReference{Kind: kind, Name: object, Namespace: namespace},
		Type:           corev1.EventTypeWarning, Reason: reason, Message: message,
		LastTimestamp: metav1.NewTime(time.Date(2026, 12, 18, 12, 0, second, 0, time.UTC)),
	}
}

func activityFixture(t *testing.T) (tokenFixture, string) {
	t.Helper()
	f := newTokenFixture(t)
	namespace, err := platform.ProjectNamespace(testProjectName, "production")
	require.NoError(t, err)
	other, err := platform.ProjectNamespace("other-project", "production")
	require.NoError(t, err)
	require.NoError(t, f.srv.Client.Create(context.Background(), &geassv1alpha1.GeassDatabase{
		ObjectMeta: metav1.ObjectMeta{Name: "orders-db", Namespace: platform.SystemNamespace},
		Spec:       geassv1alpha1.GeassDatabaseSpec{Project: testProjectName, Environment: geassv1alpha1.EnvironmentProduction, Engine: geassv1alpha1.DatabaseEnginePostgres},
	}))
	started := metav1.NewTime(time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC))
	done := metav1.NewTime(started.Add(time.Minute))
	f.srv.Kube = kubefake.NewClientset(
		clusterEvent(namespace, "Pod", "api-prod-5f7d8c9b6-abcde", "FailedScheduling", "0/1 nodes are available: Insufficient memory.", 3),
		clusterEvent(namespace, "ReplicaSet", "api-prod-5f7d8c9b6", "FailedCreate", "exceeded quota: environment, requested: memory=1Gi", 2),
		clusterEvent(namespace, "Pod", "draft-prod-6c7d-zzzzz", "BackOff", "the neighbour's event", 4),
		clusterEvent(other, "Pod", "api-prod-1", "BackOff", "an event in another project", 5),
		clusterEvent(platform.SystemNamespace, "GeassApp", "api-prod", "DeployFailed", "the service's own event", 1),
		&batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: "api-prod-trigger-nightly", Namespace: namespace, Labels: map[string]string{labelKind: kindGeassApp, labelName: "api-prod"}}},
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{Name: "api-prod-trigger-nightly-29001", Namespace: namespace, CreationTimestamp: started,
				Labels:          map[string]string{labelFunctionTrigger: "nightly"},
				OwnerReferences: []metav1.OwnerReference{{Kind: "CronJob", Name: "api-prod-trigger-nightly"}}},
			Status: batchv1.JobStatus{StartTime: &started, CompletionTime: &done, Succeeded: 1},
		},
		&batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: "draft-prod-trigger-x-1", Namespace: namespace, Labels: map[string]string{labelFunctionTrigger: "x"},
			OwnerReferences: []metav1.OwnerReference{{Kind: "CronJob", Name: "draft-prod-trigger-x"}}}},
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{Name: "orders-db-backup-1", Namespace: namespace, Labels: map[string]string{labelBackupFor: "orders-db", labelBackupRole: "backup"}},
			Status:     batchv1.JobStatus{Conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Message: "Job has reached the specified backoff limit", LastTransitionTime: done}}},
		},
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "api-prod-trigger-nightly-29001-q", Namespace: namespace, Labels: map[string]string{"job-name": "api-prod-trigger-nightly-29001"}},
			Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "trigger"}}}},
	)
	f.srv.podLogs = (&logFixture{logs: map[string]string{
		namespace + "/api-prod-trigger-nightly-29001-q/trigger": stamp(1) + " called /cron/nightly: 200\n",
	}}).open
	return f, namespace
}

func activityItems(t *testing.T, f tokenFixture, token, path string) (int, []map[string]any) {
	t.Helper()
	rec := f.do(jsonRequest(token, http.MethodGet, path, nil))
	var body struct {
		Items []map[string]any `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return rec.Code, body.Items
}

func TestAServicesEventsAreItsOwnNewestFirst(t *testing.T) {
	f, _ := activityFixture(t)

	status, items := activityItems(t, f, f.workspaceToken(t, "admin"), "/api/v1/apps/api-prod/events")

	require.Equal(t, http.StatusOK, status)
	reasons := make([]string, 0, len(items))
	for _, item := range items {
		reasons = append(reasons, item["reason"].(string))
	}
	require.Equal(t, []string{"FailedScheduling", "FailedCreate", "DeployFailed"}, reasons, "no event of a neighbour or of another project")
	require.Equal(t, "Pod api-prod-5f7d8c9b6-abcde", items[0]["object"])
}

func TestEventsAndRunsAreKeptFromViewersLikeLogs(t *testing.T) {
	f, _ := activityFixture(t)
	viewer := f.workspaceToken(t, "viewer")
	for _, path := range []string{"/api/v1/apps/api-prod/events", "/api/v1/apps/api-prod/runs", "/api/v1/databases/orders-db/runs"} {
		status, _ := activityItems(t, f, viewer, path)
		require.Equal(t, http.StatusForbidden, status, path)
	}
}

func TestAProjectTokenReadsTheEventsAndRunsOfItsOwnServicesOnly(t *testing.T) {
	f, _ := activityFixture(t)
	token := f.projectToken(t, "production")

	status, items := activityItems(t, f, token, "/api/v1/apps/api-prod/runs")
	require.Equal(t, http.StatusOK, status)
	require.Len(t, items, 1)
	status, _ = activityItems(t, f, token, "/api/v1/apps/other-app/events")
	require.NotEqual(t, http.StatusOK, status)
}

func TestAFunctionsScheduledRunsAndTheirOutput(t *testing.T) {
	f, _ := activityFixture(t)
	admin := f.workspaceToken(t, "admin")

	status, items := activityItems(t, f, admin, "/api/v1/apps/api-prod/runs")
	require.Equal(t, http.StatusOK, status)
	require.Len(t, items, 1, "a neighbour's run is not listed")
	require.Equal(t, "Schedule nightly", items[0]["what"])
	require.Equal(t, runStatusSucceeded, items[0]["status"])

	rec := f.do(jsonRequest(admin, http.MethodGet, "/api/v1/apps/api-prod/runs/api-prod-trigger-nightly-29001/logs", nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "called /cron/nightly: 200")

	rec = f.do(jsonRequest(admin, http.MethodGet, "/api/v1/apps/api-prod/runs/draft-prod-trigger-x-1/logs", nil))
	require.Equal(t, http.StatusNotFound, rec.Code, "a run of another service is not read through this one")
}

func TestAFailedBackupIsAFailedRunWithItsReason(t *testing.T) {
	f, _ := activityFixture(t)

	status, items := activityItems(t, f, f.workspaceToken(t, "admin"), "/api/v1/databases/orders-db/runs")

	require.Equal(t, http.StatusOK, status)
	require.Len(t, items, 1)
	require.Equal(t, "Backup", items[0]["what"])
	require.Equal(t, runStatusFailed, items[0]["status"])
	require.Contains(t, items[0]["message"], "backoff limit")
}

func TestObjectsAreTakenForTheLongestResourceName(t *testing.T) {
	names := []string{"web", "web-api", "db"}
	require.Equal(t, "web", ownerByName("web-5f7d8c9b6-abcde", names))
	require.Equal(t, "web-api", ownerByName("web-api-5f7d8c9b6-abcde", names))
	require.Equal(t, "web", ownerByName("web", names))
	require.Empty(t, ownerByName("webby-1", names))
}
