package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	monitoringv1alpha1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1alpha1"

	"github.com/degoke/geass/pkg/alerts"
	"github.com/degoke/geass/pkg/platform"
)

// slackPosts makes the server's test messages go to a stand-in for Slack, whatever address they are for.
func slackPosts(t *testing.T, srv *Server, status int) *[]string {
	t.Helper()
	posts := &[]string{}
	srv.AlertSender = &alerts.Sender{HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		*posts = append(*posts, r.URL.String()+" "+string(body))
		rec := httptest.NewRecorder()
		rec.WriteHeader(status)
		return rec.Result(), nil
	})}}
	return posts
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func storeFiring(t *testing.T, c client.Client, channel alerts.Channel, sendErr error, firing ...alerts.Alert) {
	t.Helper()
	tracker, now := alerts.NewTracker(), time.Now().Add(-time.Hour)
	tracker.Observe(now, firing, func(string) alerts.Timing { return alerts.Timing{} }, nil)
	config := alerts.Config{Channels: []alerts.Channel{channel}}
	require.Empty(t, tracker.Due(now, config))
	for _, message := range tracker.Due(now.Add(time.Minute), config) {
		tracker.Done(message, now.Add(time.Minute), sendErr)
	}
	encoded, err := tracker.Encode()
	require.NoError(t, err)
	require.NoError(t, alerts.SaveTracker(context.Background(), c, platform.SystemNamespace, encoded))
}

func firingDeploy(project, summary string) alerts.Alert {
	return alerts.Alert{Rule: "GeassDeployFailed", Labels: map[string]string{
		alerts.LabelKind: "deploy.failed", alerts.LabelSeverity: "critical", alerts.LabelProject: project, alerts.LabelResource: summary,
	}, Annotations: map[string]string{"title": "Deploy failed", "summary": summary}}
}

func TestAHostedDashboardNeedsNoAlertmanager(t *testing.T) {
	f, fake := newAlertFixture(t)
	f.srv.Hosted = true
	fake.ready = false
	posts := slackPosts(t, f.srv, http.StatusOK)

	saved := f.saveChannel(t, slackForm("ops"))
	require.NotContains(t, saved, "warning", "nothing is missing")
	id := saved["id"].(string)
	err := f.srv.Client.Get(context.Background(), client.ObjectKey{Name: alerts.AlertmanagerConfigName, Namespace: platform.SystemNamespace}, &monitoringv1alpha1.AlertmanagerConfig{})
	require.True(t, apierrors.IsNotFound(err), "there is one sender, and it is not Alertmanager")

	rec := f.alertPost(t, "channels/test", form("id", id))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.JSONEq(t, `{"ok":true,"error":""}`, rec.Body.String())
	require.Len(t, *posts, 1)
	require.Contains(t, (*posts)[0], slackSecretURL)
	require.Contains(t, (*posts)[0], "Test alert from Geass")
	require.Empty(t, fake.posted)

	channel := alerts.Channel{ID: id, Type: alerts.TypeSlack, SlackURL: slackSecretURL}
	storeFiring(t, f.srv.Client, channel, errors.New("hooks.slack.com answered HTTP 500"), firingDeploy("p1", "web"))
	page, _ := f.alertGet(t)
	var view alertSettingsView
	require.NoError(t, json.Unmarshal(page.Body.Bytes(), &view))
	require.Equal(t, alertmanagerView{Ready: true, BuiltIn: true}, view.Alertmanager)
	require.Len(t, view.Firing, 1)
	require.Equal(t, "web", view.Firing[0].Summary)
	require.Equal(t, "hooks.slack.com answered HTTP 500", view.Channels[0].Problem)
}

func TestAHostedTestThatFailsSaysWhyWithoutTheAddress(t *testing.T) {
	f, _ := newAlertFixture(t)
	f.srv.Hosted = true
	slackPosts(t, f.srv, http.StatusNotFound)
	id := f.saveChannel(t, slackForm("ops"))["id"].(string)

	rec := f.alertPost(t, "channels/test", form("id", id))

	require.Contains(t, rec.Body.String(), "refused the webhook URL (HTTP 404)")
	require.Contains(t, rec.Body.String(), `"ok":false`)
	require.NotContains(t, rec.Body.String(), "SUPERSECRETTOKEN")
}

func TestAnOrganizationOnAHostedDashboardSeesOnlyItsOwn(t *testing.T) {
	f, _ := newOrgAlertFixture(t)
	f.srv.Hosted = true
	posts := slackPosts(t, f.srv, http.StatusOK)
	code, body := f.saveOrgChannel(t, sessionIn(orgA, "", "admin"))
	require.Equal(t, http.StatusOK, code, body)
	id := body["id"].(string)
	storeFiring(t, f.base, alerts.Channel{ID: id, Type: alerts.TypeSlack, SlackURL: orgSlackURL}, nil,
		firingDeploy("pa1", "mine"), firingDeploy("pb1", "theirs"), firingDeploy("", "the cluster's"))

	rec := f.do(sessionIn(orgA, "", "admin"), http.MethodGet, "/api/alerts", nil)
	require.Contains(t, rec.Body.String(), "mine")
	require.NotContains(t, rec.Body.String(), "theirs")
	require.NotContains(t, rec.Body.String(), "the cluster's")

	require.Equal(t, http.StatusBadRequest, f.do(sessionIn(orgB, "", "admin"), http.MethodPost, "/api/alerts/channels/test", form("id", id)).Code)
	require.Empty(t, *posts, "another organization cannot post to the channel")
	require.Equal(t, http.StatusOK, f.do(sessionIn(orgA, "", "admin"), http.MethodPost, "/api/alerts/channels/test", form("id", id)).Code)
	require.Len(t, *posts, 1)
}
