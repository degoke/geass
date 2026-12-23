package alerts

import (
	"context"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	monitoringv1alpha1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/degoke/geass/pkg/platform"
)

// StateConfigMapName is the ConfigMap, in the customer's own cluster, that keeps what is firing and which channels were told.
// The operator keeps it so that a restart neither repeats a message nor forgets one, and the dashboard reads it.
const StateConfigMapName = "geass-alert-state"

const (
	stateKey = "state"
	// firstRetry and lastRetry bound the wait before a message that could not be sent is tried again.
	firstRetry = 30 * time.Second
	lastRetry  = 5 * time.Minute
)

// The waits that Alertmanager is given as text (see render.go).
var (
	groupWaitFor     = mustDuration(groupWait)
	groupIntervalFor = mustDuration(groupInterval)
	repeatEvery      = mustDuration(repeatInterval)
)

func mustDuration(text string) time.Duration {
	d, err := time.ParseDuration(text)
	if err != nil {
		panic(err)
	}
	return d
}

// AlertState is where an alert is between being seen and being over.
type AlertState string

const (
	AlertPending  AlertState = "pending"
	AlertFiring   AlertState = "firing"
	AlertResolved AlertState = "resolved"
)

// Alert is one thing that is wrong, with the labels that routes match on and the words a message says.
type Alert struct {
	Rule        string            `json:"rule"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations,omitempty"`
	State       AlertState        `json:"state"`
	Since       time.Time         `json:"since"`
	// Node is the server whose word the alert is, when it is one server's: while that server cannot be asked, nobody can
	// say that the problem is over.
	Node string `json:"node,omitempty"`

	seen time.Time
}

// Timing is how long an alert waits. It is what the Prometheus rules call for and keep_firing_for.
type Timing struct {
	For, Keep time.Duration
	// Linger is how long an alert that is not firing yet may go unseen: a pod that crashes runs for a while in between.
	Linger time.Duration
}

// group is what one channel was told about the alerts of one kind in one project and environment.
type group struct {
	Channel  string    `json:"channel"`
	Opened   time.Time `json:"opened"`
	Sent     time.Time `json:"sent,omitzero"`
	Told     []string  `json:"told,omitempty"`
	Failures int       `json:"failures,omitempty"`
	Retry    time.Time `json:"retry,omitzero"`
	Error    string    `json:"error,omitempty"`
}

// Tracker does for one cluster what the Prometheus rules and Alertmanager do together: it waits until a problem has lasted,
// groups the alerts, and says which channel is due which message. It sends nothing and reads nothing, so that all of it can
// be tested with a clock.
type Tracker struct {
	Alerts map[string]*Alert `json:"alerts"`
	Groups map[string]*group `json:"groups"`
}

// NewTracker returns a tracker that knows of nothing.
func NewTracker() *Tracker {
	return &Tracker{Alerts: map[string]*Alert{}, Groups: map[string]*group{}}
}

func keyOf(alert Alert) string {
	var key strings.Builder
	key.WriteString(alert.Rule)
	for _, name := range slices.Sorted(maps.Keys(alert.Labels)) {
		if value := alert.Labels[name]; value != "" {
			key.WriteString("\x00" + name + "=" + value)
		}
	}
	return key.String()
}

// passed allows a second for a clock that ticks a little early.
func passed(now, since time.Time, wait time.Duration) bool { return now.Sub(since)+time.Second >= wait }

// Observe takes what is wrong now. An alert that is not in it is over once it has been gone for as long as its rule keeps it,
// unless unknown says that nobody could look.
func (t *Tracker) Observe(now time.Time, found []Alert, timing func(rule string) Timing, unknown func(Alert) bool) {
	present := map[string]bool{}
	for _, alert := range found {
		key := keyOf(alert)
		present[key] = true
		known := t.Alerts[key]
		if known == nil || known.State == AlertResolved {
			known = &Alert{Rule: alert.Rule, Labels: alert.Labels, State: AlertPending, Since: now}
			t.Alerts[key] = known
		}
		known.Annotations, known.Node, known.seen = alert.Annotations, alert.Node, now
		if known.State == AlertPending && passed(now, known.Since, timing(alert.Rule).For) {
			known.State = AlertFiring
		}
	}
	for key, alert := range t.Alerts {
		if present[key] || alert.State == AlertResolved {
			continue
		}
		if unknown != nil && unknown(*alert) {
			alert.seen = now
			continue
		}
		wait := timing(alert.Rule).Keep
		if alert.State == AlertPending {
			wait = timing(alert.Rule).Linger
		}
		if wait == 0 || passed(now, alert.seen, wait) {
			alert.State = AlertResolved
		}
	}
}

// Firing lists the alerts that are firing.
func (t *Tracker) Firing() []Alert {
	var out []Alert
	for _, key := range slices.Sorted(maps.Keys(t.Alerts)) {
		if t.Alerts[key].State == AlertFiring {
			out = append(out, *t.Alerts[key])
		}
	}
	return out
}

// Hears says whether a channel is told about an alert with these labels. It is the same filter that Alertmanager is given.
func Hears(channel Channel, labels map[string]string) bool {
	for _, matcher := range matchers(channel) {
		value := labels[matcher.Name]
		if matcher.MatchType == monitoringv1alpha1.MatchRegexp {
			if ok, err := regexp.MatchString("^(?:"+matcher.Value+")$", value); err != nil || !ok {
				return false
			}
		} else if value != matcher.Value {
			return false
		}
	}
	return true
}

func groupKey(channel Channel, labels map[string]string) string {
	return strings.Join([]string{channel.ID, labels[LabelKind], labels[LabelProject], labels[LabelEnvironment]}, "|")
}

// Due says which messages are to be sent now. Report the outcome of each with Done.
func (t *Tracker) Due(now time.Time, config Config) []Message {
	var due []Message
	kept := map[string]bool{}
	for _, channel := range config.Channels {
		if channel.Disabled {
			continue
		}
		if _, reason := buildReceiver(config, channel, "", "", false); reason != "" {
			continue
		}
		firing := map[string][]string{}
		for _, key := range slices.Sorted(maps.Keys(t.Alerts)) {
			alert := t.Alerts[key]
			if alert.State == AlertFiring && Hears(channel, alert.Labels) {
				name := groupKey(channel, alert.Labels)
				firing[name] = append(firing[name], key)
				if t.Groups[name] == nil {
					t.Groups[name] = &group{Channel: channel.ID, Opened: now}
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(t.Groups)) {
			g := t.Groups[name]
			if g.Channel != channel.ID {
				continue
			}
			var resolved []string
			told := g.Told[:0:0]
			for _, key := range g.Told {
				alert := t.Alerts[key]
				switch {
				case alert == nil || !Hears(channel, alert.Labels):
					// The channel's filters changed: what it no longer hears about is not over.
				case alert.State == AlertFiring:
					told = append(told, key)
				case channel.NotifyResolved:
					told = append(told, key)
					resolved = append(resolved, key)
				}
			}
			g.Told = told
			if len(firing[name]) == 0 && len(resolved) == 0 {
				continue
			}
			kept[name] = true
			if g.due(now, firing[name], len(resolved) > 0) {
				due = append(due, Message{Channel: channel, Group: name, Firing: t.copies(firing[name]), Resolved: t.copies(resolved)})
			}
		}
	}
	// A channel that is gone, paused or cannot send, and a group with nothing left to say, is forgotten.
	maps.DeleteFunc(t.Groups, func(name string, _ *group) bool { return !kept[name] })
	t.forget()
	return due
}

func (g *group) due(now time.Time, firing []string, resolved bool) bool {
	switch {
	case now.Before(g.Retry):
		return false
	case g.Sent.IsZero():
		return passed(now, g.Opened, groupWaitFor)
	case resolved || slices.ContainsFunc(firing, func(key string) bool { return !slices.Contains(g.Told, key) }):
		return passed(now, g.Sent, groupIntervalFor)
	}
	return passed(now, g.Sent, repeatEvery)
}

func (t *Tracker) copies(keys []string) []Alert {
	out := make([]Alert, 0, len(keys))
	for _, key := range keys {
		out = append(out, *t.Alerts[key])
	}
	return out
}

// Done records whether a message was sent. One that was not is due again later, and later each time.
func (t *Tracker) Done(message Message, now time.Time, err error) {
	g := t.Groups[message.Group]
	if g == nil {
		return
	}
	if err != nil {
		wait := min(firstRetry<<min(g.Failures, 10), lastRetry)
		g.Failures++
		g.Retry, g.Error = now.Add(wait), err.Error()
		return
	}
	g.Sent, g.Failures, g.Retry, g.Error = now, 0, time.Time{}, ""
	g.Told = nil
	for _, alert := range message.Firing {
		g.Told = append(g.Told, keyOf(alert))
	}
	if len(g.Told) == 0 {
		delete(t.Groups, message.Group)
	}
	t.forget()
}

// forget drops the alerts that are over once no channel is still to be told so.
func (t *Tracker) forget() {
	told := map[string]bool{}
	for _, g := range t.Groups {
		for _, key := range g.Told {
			told[key] = true
		}
	}
	maps.DeleteFunc(t.Alerts, func(key string, alert *Alert) bool { return alert.State == AlertResolved && !told[key] })
}

// Problem is why the last message to a channel could not be sent, or "" when it was.
func (t *Tracker) Problem(channel string) string {
	for _, name := range slices.Sorted(maps.Keys(t.Groups)) {
		if g := t.Groups[name]; g.Channel == channel && g.Error != "" {
			return g.Error
		}
	}
	return ""
}

// Encode is the tracker as it is stored. What it says changes only when an alert or a message does. The descriptions, which
// are long and which the rules give again at the next look, are left out: a ConfigMap holds a megabyte.
func (t *Tracker) Encode() (string, error) {
	stored := Tracker{Alerts: make(map[string]*Alert, len(t.Alerts)), Groups: t.Groups}
	for key, alert := range t.Alerts {
		short := *alert
		short.Annotations = maps.Clone(alert.Annotations)
		delete(short.Annotations, "description")
		stored.Alerts[key] = &short
	}
	out, err := json.Marshal(stored)
	return string(out), err
}

// LoadTracker reads what was stored. Everything in it counts as seen now: while no operator was looking, nobody could tell
// that a problem was over.
func LoadTracker(ctx context.Context, reader client.Reader, namespace string, now time.Time) (*Tracker, error) {
	var stored corev1.ConfigMap
	if err := reader.Get(ctx, client.ObjectKey{Name: StateConfigMapName, Namespace: namespace}, &stored); err != nil {
		return NewTracker(), client.IgnoreNotFound(err)
	}
	tracker := NewTracker()
	if err := json.Unmarshal([]byte(stored.Data[stateKey]), tracker); err != nil || tracker.Alerts == nil || tracker.Groups == nil {
		// A state that cannot be read is no state: the worst that comes of it is a message that is sent twice.
		return NewTracker(), nil
	}
	maps.DeleteFunc(tracker.Alerts, func(_ string, alert *Alert) bool { return alert == nil })
	maps.DeleteFunc(tracker.Groups, func(_ string, g *group) bool { return g == nil })
	for _, alert := range tracker.Alerts {
		alert.seen = now
	}
	return tracker, nil
}

// SaveTracker stores an encoded tracker.
func SaveTracker(ctx context.Context, c client.Client, namespace, encoded string) error {
	stored := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: StateConfigMapName, Namespace: namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, c, stored, func() error {
		stored.Labels = map[string]string{platform.LabelManagedBy: platform.ManagedByValue}
		stored.Data = map[string]string{stateKey: encoded}
		return nil
	})
	return err
}
