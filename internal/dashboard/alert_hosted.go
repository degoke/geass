package dashboard

import (
	"context"
	"time"

	"github.com/degoke/geass/pkg/alerts"
)

// A hosted customer has no Alertmanager: the customer's own operator sends the alerts (controller.HostedAlerts). It runs in
// the process that serves this dashboard, and keeps what it knows in the customer's cluster.

// hostedTestWait bounds a test message: the conversation with a slow mail server is the longest.
const hostedTestWait = 45 * time.Second

func (s *Server) alertSender() *alerts.Sender {
	if s.AlertSender != nil {
		return s.AlertSender
	}
	return &alerts.Sender{}
}

// hostedAlerts is what the operator says is firing. It also notes on each channel why its last alert could not be sent.
func (s *Server) hostedAlerts(ctx context.Context, channels []alertChannelView) ([]alerts.Firing, alertmanagerView) {
	tracker, err := alerts.LoadTracker(asSystem(ctx), s.Client, systemNamespace, time.Now())
	if err != nil {
		return nil, alertmanagerView{BuiltIn: true, Error: "Could not read which alerts are firing."}
	}
	for i := range channels {
		channels[i].Problem = tracker.Problem(channels[i].ID)
	}
	alertsNow := tracker.Firing()
	firing := make([]alerts.Firing, 0, len(alertsNow))
	for _, alert := range alertsNow {
		firing = append(firing, alerts.Firing{Labels: alert.Labels, Annotations: alert.Annotations, StartsAt: alert.Since})
	}
	return firing, alertmanagerView{BuiltIn: true, Ready: true}
}
