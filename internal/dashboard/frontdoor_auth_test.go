package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/frontdoor"
	"github.com/degoke/geass/pkg/platform"
)

func TestFrontDoorToken(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	key := frontdoor.Key("internal", "org-a")
	srv := &Server{Client: newFakeClient(), frontDoorKey: key, frontDoorOrg: "org-a", frontDoorNow: func() time.Time { return now }}
	var seen *dashboardSessionInfo
	handler := srv.withAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = srv.currentSession(r)
		w.WriteHeader(http.StatusOK)
	}))
	sign := func(k, org, role string, at time.Time) string {
		token, err := frontdoor.Sign(k, frontdoor.Claims{UserID: "u1", Email: "a@example.com", Organization: org, Role: role}, at)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	call := func(method, token string) int {
		req := httptest.NewRequest(method, "/api/bootstrap", nil)
		if token != "" {
			req.Header.Set(frontdoor.Header, token)
		}
		rec := httptest.NewRecorder()
		seen = nil
		handler.ServeHTTP(rec, req)
		return rec.Code
	}

	if got := call(http.MethodGet, sign(key, "org-a", "member", now)); got != http.StatusOK || seen == nil || seen.Username != "a@example.com" || seen.CanMutate {
		t.Fatalf("member: %d %+v", got, seen)
	}
	if got := call(http.MethodGet, sign(key, "org-a", "owner", now)); got != http.StatusOK || !seen.CanMutate {
		t.Fatalf("owner: %d %+v", got, seen)
	}
	if got := call(http.MethodPost, sign(key, "org-a", "member", now)); got != http.StatusForbidden {
		t.Fatalf("member write: %d", got)
	}
	for name, token := range map[string]string{
		"another organization": sign(frontdoor.Key("internal", "org-b"), "org-b", "owner", now),
		"wrong key":            sign(frontdoor.Key("other", "org-a"), "org-a", "owner", now),
		"old token":            sign(key, "org-a", "owner", now.Add(-10*time.Minute)),
	} {
		if got := call(http.MethodGet, token); got != http.StatusUnauthorized {
			t.Errorf("%s: got %d, want 401", name, got)
		}
	}
	if got := call(http.MethodGet, ""); got != http.StatusUnauthorized {
		t.Errorf("no token: got %d", got)
	}
}

func TestADashboardBehindTheConsoleUsesTheAddressTheHostSets(t *testing.T) {
	config := &geassv1alpha1.GeassPlatformConfig{
		ObjectMeta: metav1.ObjectMeta{Name: platform.HAReadinessName, Namespace: systemNamespace},
		Spec:       geassv1alpha1.GeassPlatformConfigSpec{DashboardURL: "https://console.app.example.com"},
	}
	alone := &Server{Client: newFakeClient(config.DeepCopy())}
	readiness, err := alone.platformReadiness(context.Background())
	if err != nil || readiness.HasDashboardURL {
		t.Fatalf("a dashboard on its own verifies its domain first: ready=%v err=%v", readiness.HasDashboardURL, err)
	}
	hosted := &Server{Client: newFakeClient(config.DeepCopy()), frontDoorKey: "key", frontDoorOrg: "org-a"}
	readiness, err = hosted.platformReadiness(context.Background())
	if err != nil || !readiness.HasDashboardURL {
		t.Fatalf("a dashboard behind the console has its address: ready=%v err=%v", readiness.HasDashboardURL, err)
	}
}
