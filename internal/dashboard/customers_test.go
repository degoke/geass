package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

var customersNow = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

type fakeFleetMetrics struct{ err error }

func (f fakeFleetMetrics) QueryVector(_ context.Context, query string) ([]vectorSample, error) {
	if f.err != nil {
		return nil, f.err
	}
	of := func(values map[string]float64) (out []vectorSample) {
		for name, value := range values {
			out = append(out, vectorSample{Labels: map[string]string{MetricsTenantLabel: "geass-customers/" + name}, Value: value})
		}
		return out
	}
	switch {
	case strings.Contains(query, "machine_memory_bytes"):
		return of(map[string]float64{"c-kolo": 2, "c-ada": 1}), nil
	case strings.Contains(query, "backups_on"):
		return of(map[string]float64{"c-kolo": 1, "c-ada": 1, "c-bright": 0}), nil
	case strings.Contains(query, "backup_age"):
		return of(map[string]float64{"c-ada": 60}), nil
	case strings.Contains(query, "disk_used"):
		return of(map[string]float64{"c-bright": 84}), nil
	}
	return of(map[string]float64{"c-bright": 100}), nil
}

func customerPlane(name, org string, ready bool, age time.Duration) *geassv1alpha1.GeassControlPlane {
	status := metav1.ConditionFalse
	if ready {
		status = metav1.ConditionTrue
	}
	return &geassv1alpha1.GeassControlPlane{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: platform.CustomersNamespace, CreationTimestamp: metav1.NewTime(customersNow.Add(-age)),
			Labels: map[string]string{platform.LabelCustomerOrganization: org}},
		Status: geassv1alpha1.GeassControlPlaneStatus{OperatorImage: "ghcr.io/degoke/geass:v0.1.0@sha256:abc",
			Conditions: []metav1.Condition{{Type: "Ready", Status: status}}},
	}
}

func consoleSecretFor(url string) *corev1.Secret {
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: platform.ConsoleSecretName, Namespace: platform.ControlPlaneHostNamespace},
		Data: map[string][]byte{platform.ConsoleKeyAuthURL: []byte(url), platform.ConsoleKeyAuthToken: []byte("internal-token")}}
}

// newManagementServer is a management server with four organizations, three of which have a control plane.
func newManagementServer(t *testing.T, objects ...client.Object) *Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /internal/customers", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer internal-token" || r.Header.Get("X-Geass-Internal") != "1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"customers":[
			{"id":"org-ada","name":"Ada Studio","createdAt":"2026-11-28T09:00:00Z","ownerName":"Ada","ownerEmail":"ada@studio.example","people":1},
			{"id":"org-tunde","name":"Tunde Design","createdAt":"2026-12-20T09:00:00Z","ownerName":null,"ownerEmail":null,"people":0},
			{"id":"org-kolo","name":"Kolo Labs","createdAt":"2026-12-09T09:00:00Z","ownerName":"Sam","ownerEmail":"sam@kolo.example","people":2},
			{"id":"org-bright","name":"Bright Foods","createdAt":"2026-12-02T09:00:00Z","ownerName":"Ops","ownerEmail":"ops@bright.example","people":4}]}`))
	})
	mux.HandleFunc("GET /api/v2/alerts", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[
			{"labels":{"alertname":"GeassFleetCustomerDiskFilling","severity":"warning","geass_tenant":"geass-customers/c-bright"},
			 "annotations":{"summary":"The disk of geass-customers/c-bright is 84% full."},"startsAt":"2026-12-24T11:00:00Z"},
			{"labels":{"alertname":"GeassFleetDiskReporterSilent","severity":"warning"},"annotations":{},"startsAt":"2026-12-24T10:00:00Z"}]`))
	})
	services := httptest.NewServer(mux)
	t.Cleanup(services.Close)
	node := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "main"},
		Status: corev1.NodeStatus{Capacity: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("32Gi")}}}
	objects = append(objects, node, consoleSecretFor(services.URL),
		customerPlane("c-ada", "org-ada", true, 48*time.Hour),
		customerPlane("c-kolo", "org-kolo", false, 48*time.Hour),
		customerPlane("c-bright", "org-bright", true, 48*time.Hour))
	return &Server{Client: newFakeClient(objects...), customers: &customerSources{
		auth: services.Client(), http: services.Client(), alerts: services.URL, metrics: fakeFleetMetrics{},
		now: func() time.Time { return customersNow },
		usage: func(_ context.Context, path string) ([]byte, error) {
			if path == "/nodes" {
				return []byte(`{"items":[{"metadata":{"name":"main"},"usage":{"cpu":"1","memory":"4Gi"}}]}`), nil
			}
			return []byte(`{"items":[
				{"metadata":{"name":"c-ada-0"},"containers":[{"usage":{"memory":"300Mi"}},{"usage":{"memory":"20Mi"}}]},
				{"metadata":{"name":"c-ada-geass-6d5f-x"},"containers":[{"usage":{"memory":"80Mi"}}]},
				{"metadata":{"name":"c-ada2-0"},"containers":[{"usage":{"memory":"999Mi"}}]}]}`), nil
		},
	}}
}

func getCustomers(t *testing.T, srv *Server) (*httptest.ResponseRecorder, customersReport) {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.handleAPI(rec, withAdminSession(t, srv, httptest.NewRequest(http.MethodGet, "/api/customers", nil)))
	var report customersReport
	_ = json.Unmarshal(rec.Body.Bytes(), &report)
	return rec, report
}

func TestTheCustomersPageJoinsSignUpsWithTheirControlPlanes(t *testing.T) {
	rec, report := getCustomers(t, newManagementServer(t))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Empty(t, report.Missing)
	names, byName := make([]string, 0, len(report.Items)), map[string]customerView{}
	for _, item := range report.Items {
		names = append(names, item.Name+": "+item.Status)
		byName[item.Name] = item
	}
	require.Equal(t, []string{"Kolo Labs: down", "Bright Foods: attention", "Ada Studio: healthy", "Tunde Design: noServer"}, names,
		"the customers that need somebody come first")

	ada := byName["Ada Studio"]
	require.Equal(t, "ada@studio.example", ada.OwnerEmail)
	require.Equal(t, "v0.1.0", ada.Version)
	require.EqualValues(t, 1, *ada.Servers)
	require.EqualValues(t, 400<<20, *ada.MemoryBytes, "its server and its operator, and no other customer's pods")
	require.Equal(t, customersNow.Add(-time.Minute), ada.LastBackupAt.UTC())
	require.True(t, *ada.BackupsOn)

	bright := byName["Bright Foods"]
	require.Equal(t, "The disk of Bright Foods is 84% full.", bright.Alerts[0].Summary)
	require.EqualValues(t, 84, *bright.DiskUsedBytes)
	require.EqualValues(t, 100, *bright.DiskLimitBytes)
	require.False(t, *bright.BackupsOn)
	require.Nil(t, bright.MemoryBytes, "absent, not zero")

	tunde := byName["Tunde Design"]
	require.Empty(t, tunde.ControlPlane)
	require.Nil(t, tunde.Servers)

	require.Len(t, report.Alerts, 1)
	require.Equal(t, "GeassFleetDiskReporterSilent", report.Alerts[0].Summary, "an alert with no summary has its name")
	require.EqualValues(t, 32<<30, *report.MemoryTotalBytes)
	require.EqualValues(t, 28<<30, *report.MemoryAvailableBytes)
	require.NotContains(t, rec.Body.String(), "internal-token")
}

func TestACustomerIsNotHealthyWhenTheAlertsCannotBeRead(t *testing.T) {
	srv := newManagementServer(t)
	srv.customers.alerts = "http://127.0.0.1:1"
	srv.customers.metrics = fakeFleetMetrics{err: errors.New("no")}
	rec, report := getCustomers(t, srv)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, []string{customerPartAlerts, customerPartMetrics}, report.Missing)
	for _, item := range report.Items {
		require.NotEqual(t, customerHealthy, item.Status, item.Name)
		require.Nil(t, item.Servers, "absent, not zero")
	}
}

func TestControlPlanesAreShownWhenTheSignUpServiceDoesNotAnswer(t *testing.T) {
	srv := newManagementServer(t)
	srv.customers.auth = &http.Client{Transport: roundTripError{}}
	rec, report := getCustomers(t, srv)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, []string{customerPartSignUp}, report.Missing)
	require.Len(t, report.Items, 3)
	require.Equal(t, "c-kolo", report.Items[0].Name)
}

type roundTripError struct{}

func (roundTripError) RoundTrip(*http.Request) (*http.Response, error) { return nil, errors.New("no") }

func TestANewControlPlaneIsStartingAndNotDown(t *testing.T) {
	plane := customerPlane("c-new", "org-new", false, time.Minute)
	report := buildCustomers([]geassv1alpha1.GeassControlPlane{*plane}, nil, customerFacts{}, customersNow)
	require.Equal(t, customerStarting, report.Items[0].Status)

	restarted := customerPlane("c-old", "org-old", false, 48*time.Hour)
	restarted.Status.Conditions[0].LastTransitionTime = metav1.NewTime(customersNow.Add(-time.Minute))
	report = buildCustomers([]geassv1alpha1.GeassControlPlane{*restarted}, nil, customerFacts{}, customersNow)
	require.Equal(t, customerStarting, report.Items[0].Status, "new limits restart it, which is not a problem")
}

func TestOnlyAManagementServerHasCustomers(t *testing.T) {
	management := func(srv *Server) bool {
		rec := httptest.NewRecorder()
		srv.handleAPI(rec, adminBootstrapReq(t, srv))
		require.Equal(t, http.StatusOK, rec.Code)
		var data dashboardBootstrap
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &data))
		return data.Platform.Management
	}
	require.True(t, management(newManagementServer(t)))

	own := &Server{Client: newFakeClient()}
	require.False(t, management(own))
	rec, _ := getCustomers(t, own)
	require.Equal(t, http.StatusNotFound, rec.Code)

	// A customer can make this Secret in their own cluster, with an address of their choice in it.
	called := false
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer target.Close()
	hosted := newManagementServer(t)
	hosted.Hosted = true
	require.NoError(t, hosted.Client.Delete(context.Background(), consoleSecretFor("")))
	require.NoError(t, hosted.Client.Create(context.Background(), consoleSecretFor(target.URL)))
	rec, _ = getCustomers(t, hosted)
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.False(t, called)
}

func TestAViewerDoesNotSeeTheCustomers(t *testing.T) {
	srv := newManagementServer(t)
	req := withAdminSession(t, srv, httptest.NewRequest(http.MethodGet, "/api/customers", nil))
	rec := httptest.NewRecorder()
	srv.handleAPI(rec, withDashboardSession(t, srv, httptest.NewRequestWithContext(req.Context(), http.MethodGet, "/api/customers", nil), "viewer", dashboardRoleViewer))
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.NotContains(t, rec.Body.String(), "example")
}

func changeCustomer(t *testing.T, srv *Server, path string, pairs ...string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.handleAPI(rec, withAdminSession(t, srv, postForm("/api/customers/"+path, form(pairs...))))
	return rec
}

func planeOf(t *testing.T, srv *Server, name string) *geassv1alpha1.GeassControlPlane {
	t.Helper()
	plane := &geassv1alpha1.GeassControlPlane{}
	require.NoError(t, srv.Client.Get(context.Background(), client.ObjectKey{Namespace: platform.CustomersNamespace, Name: name}, plane))
	return plane
}

func customerNamed(t *testing.T, srv *Server, name string) customerView {
	t.Helper()
	_, report := getCustomers(t, srv)
	for _, item := range report.Items {
		if item.Name == name {
			return item
		}
	}
	t.Fatalf("no customer %s", name)
	return customerView{}
}

func TestAnAdministratorPausesAndResumesACustomer(t *testing.T) {
	srv := newManagementServer(t)
	require.Equal(t, http.StatusOK, changeCustomer(t, srv, "c-bright/pause").Code)
	require.True(t, planeOf(t, srv, "c-bright").Spec.Paused)
	require.False(t, planeOf(t, srv, "c-ada").Spec.Paused, "only that customer")

	bright := customerNamed(t, srv, "Bright Foods")
	require.Equal(t, customerPaused, bright.Status, "and not a problem")
	require.Nil(t, bright.Servers, "not measured, and not zero")

	require.Equal(t, http.StatusOK, changeCustomer(t, srv, "c-bright/resume").Code)
	require.False(t, planeOf(t, srv, "c-bright").Spec.Paused)
	require.Equal(t, http.StatusNotFound, changeCustomer(t, srv, "c-nobody/pause").Code)
	require.Equal(t, http.StatusNotFound, changeCustomer(t, srv, "c-bright/erase").Code)
}

func TestACustomersLimitsChangeWithinBoundsAndTheDefaultsAreNotStored(t *testing.T) {
	srv := newManagementServer(t)
	ada := customerNamed(t, srv, "Ada Studio")
	require.EqualValues(t, 1000, ada.CPULimitMillis)
	require.EqualValues(t, 1536<<20, ada.MemoryLimitBytes)

	require.Equal(t, http.StatusOK, changeCustomer(t, srv, "c-ada/limits", "cpu", "2000m", "memory", "3221225472").Code)
	resources := planeOf(t, srv, "c-ada").Spec.Resources
	require.EqualValues(t, 3<<30, resources.Limits.Memory().Value())
	require.Equal(t, "512Mi", resources.Requests.Memory().String(), "the server sets aside no more than before")
	require.Equal(t, "1Gi", resources.Limits.StorageEphemeral().String())
	require.EqualValues(t, 3<<30, customerNamed(t, srv, "Ada Studio").MemoryLimitBytes)

	for _, bad := range [][]string{{"cpu", "2", "memory", "512Mi"}, {"cpu", "2", "memory", "1Ti"}, {"cpu", "0", "memory", "2Gi"}, {"cpu", "-1", "memory", "2Gi"}, {"cpu", "2"}, {"cpu", "lots", "memory", "2Gi"}} {
		require.Equal(t, http.StatusBadRequest, changeCustomer(t, srv, "c-ada/limits", bad...).Code, "%v", bad)
	}
	require.EqualValues(t, 3<<30, planeOf(t, srv, "c-ada").Spec.Resources.Limits.Memory().Value())

	require.Equal(t, http.StatusOK, changeCustomer(t, srv, "c-ada/limits", "cpu", "1000m", "memory", "1610612736").Code)
	require.Empty(t, planeOf(t, srv, "c-ada").Spec.Resources, "a later release can change the defaults")
}

func TestOnlyAnAdministratorOfAManagementServerChangesACustomer(t *testing.T) {
	srv := newManagementServer(t)
	withAdminSession(t, srv, postForm("/api/customers/c-ada/pause", form()))
	rec := httptest.NewRecorder()
	srv.handleAPI(rec, withDashboardSession(t, srv, postForm("/api/customers/c-ada/pause", form()), "viewer", dashboardRoleViewer))
	require.Equal(t, http.StatusForbidden, rec.Code)

	crossSite := withAdminSession(t, srv, postForm("/api/customers/c-ada/pause", form()))
	crossSite.Header.Set("Origin", "https://elsewhere.example")
	rec = httptest.NewRecorder()
	srv.handleAPI(rec, crossSite)
	require.NotEqual(t, http.StatusOK, rec.Code)

	srv.Hosted = true
	require.Equal(t, http.StatusNotFound, changeCustomer(t, srv, "c-ada/pause").Code)
	require.False(t, planeOf(t, srv, "c-ada").Spec.Paused)
}
