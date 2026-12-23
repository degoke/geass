package alerts

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

var trackerStart = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

// lab runs a tracker against a clock, and sends every message that is due.
type lab struct {
	t       *testing.T
	tracker *Tracker
	config  Config
	now     time.Time
	timing  Timing
	fail    error
	unknown func(Alert) bool
}

func newLab(t *testing.T, channels ...Channel) *lab {
	return &lab{t: t, tracker: NewTracker(), config: Config{Channels: channels}, now: trackerStart, timing: Timing{Keep: 5 * time.Minute}}
}

func down(project, resource string) Alert {
	return Alert{Rule: "GeassServiceDown", Labels: map[string]string{
		LabelKind: "service.down", LabelSeverity: "critical", LabelProject: project, LabelEnvironment: "production", LabelResource: resource,
	}, Annotations: map[string]string{"title": "Service down", "summary": resource, "description": "No replica."}}
}

// run looks every 30 seconds for a while, and returns what was sent.
func (l *lab) run(wait time.Duration, found ...Alert) []Message {
	var sent []Message
	for end := l.now.Add(wait); l.now.Before(end); l.now = l.now.Add(30 * time.Second) {
		l.tracker.Observe(l.now, found, func(string) Timing { return l.timing }, l.unknown)
		for _, message := range l.tracker.Due(l.now, l.config) {
			l.tracker.Done(message, l.now, l.fail)
			sent = append(sent, message)
		}
	}
	return sent
}

func resources(alerts []Alert) []string {
	out := make([]string, 0, len(alerts))
	for _, alert := range alerts {
		out = append(out, alert.Labels[LabelResource])
	}
	return out
}

func TestAnAlertWaitsForItsRuleAndIsThenSentOnce(t *testing.T) {
	l := newLab(t, slackChannel("aaaaaaa1"))
	l.timing.For = 5 * time.Minute

	require.Empty(t, l.run(5*time.Minute, down("p1", "web")), "it has not lasted long enough")
	sent := l.run(time.Hour, down("p1", "web"))

	require.Len(t, sent, 1)
	require.Equal(t, []string{"web"}, resources(sent[0].Firing))
	require.Equal(t, trackerStart, sent[0].Firing[0].Since)
}

func TestAProblemThatPassesBeforeItsWaitIsNeverSent(t *testing.T) {
	l := newLab(t, slackChannel("aaaaaaa1"))
	l.timing.For = 5 * time.Minute

	require.Empty(t, l.run(4*time.Minute, down("p1", "web")))
	require.Empty(t, l.run(time.Minute))
	require.Empty(t, l.run(4*time.Minute, down("p1", "web")), "the wait starts again")
	require.Empty(t, l.run(time.Hour))
	require.Empty(t, l.tracker.Alerts)
}

func TestAPodThatRunsBetweenItsCrashesStillCountsAsCrashing(t *testing.T) {
	l := newLab(t, slackChannel("aaaaaaa1"))
	l.timing = Timing{For: 15 * time.Minute, Keep: 5 * time.Minute, Linger: 5 * time.Minute}

	sent := make([]Message, 0, 1)
	for range 6 {
		sent = append(sent, l.run(time.Minute, down("p1", "web"))...)
		sent = append(sent, l.run(3*time.Minute)...)
	}

	require.Len(t, sent, 1)
}

func TestWhatFailsTogetherIsOneMessageForEachProject(t *testing.T) {
	l := newLab(t, slackChannel("aaaaaaa1"))

	sent := l.run(5*time.Minute, down("p1", "web"), down("p1", "api"), down("p2", "shop"))

	require.Len(t, sent, 2)
	require.ElementsMatch(t, []string{"web", "api"}, resources(sent[0].Firing))
	require.Equal(t, []string{"shop"}, resources(sent[1].Firing))
}

func TestAResolvedMessageComesFiveMinutesAfterTheEndAndOnlyWhereItIsWanted(t *testing.T) {
	l := newLab(t, slackChannel("aaaaaaa1"), slackChannel("bbbbbbb2", func(c *Channel) { c.NotifyResolved = false }))
	require.Len(t, l.run(10*time.Minute, down("p1", "web")), 2)

	require.Empty(t, l.run(4*time.Minute), "an operator that restarts must not say that everything is over")
	sent := l.run(time.Hour)

	require.Len(t, sent, 1)
	require.Equal(t, "aaaaaaa1", sent[0].Channel.ID)
	require.Empty(t, sent[0].Firing)
	require.Equal(t, []string{"web"}, resources(sent[0].Resolved))
	require.Empty(t, l.tracker.Alerts, "and then it is forgotten")
	require.Empty(t, l.tracker.Groups)
}

func TestAProblemThatContinuesIsSentAgainEveryTwelveHours(t *testing.T) {
	l := newLab(t, slackChannel("aaaaaaa1"))
	require.Len(t, l.run(25*time.Hour, down("p1", "web")), 3)
}

func TestWhatNobodyCouldLookAtIsNotOver(t *testing.T) {
	l := newLab(t, slackChannel("aaaaaaa1"))
	require.Len(t, l.run(10*time.Minute, down("p1", "web")), 1)

	l.unknown = func(Alert) bool { return true }
	require.Empty(t, l.run(time.Hour))
	l.unknown = nil
	require.Len(t, l.run(10*time.Minute), 1)
}

func TestAMessageThatFailsIsTriedAgainLessAndLessAndThePageCanSayWhy(t *testing.T) {
	l := newLab(t, slackChannel("aaaaaaa1"))
	l.fail = errors.New("hooks.slack.com answered HTTP 500")

	tries := len(l.run(time.Hour, down("p1", "web")))
	require.Greater(t, tries, 10)
	require.Less(t, tries, 20)
	require.Equal(t, "hooks.slack.com answered HTTP 500", l.tracker.Problem("aaaaaaa1"))
	require.Empty(t, l.tracker.Problem("bbbbbbb2"))

	l.fail = nil
	require.Len(t, l.run(10*time.Minute, down("p1", "web")), 1)
	require.Empty(t, l.tracker.Problem("aaaaaaa1"))
}

func TestAChangeOfFiltersIsNotTheEndOfAProblem(t *testing.T) {
	l := newLab(t, slackChannel("aaaaaaa1"))
	require.Len(t, l.run(10*time.Minute, down("p1", "web")), 1)

	l.config.Channels[0].Projects = []string{"p2"}
	require.Empty(t, l.run(time.Hour, down("p1", "web")))
	require.Empty(t, l.run(time.Hour), "nor is its end this channel's to hear about any more")
}

func TestAPausedChannelIsToldNothingAndANewOneIsToldWhatIsAlreadyWrong(t *testing.T) {
	l := newLab(t, slackChannel("aaaaaaa1", func(c *Channel) { c.Disabled = true }))
	require.Empty(t, l.run(time.Hour, down("p1", "web")))

	l.config.Channels = append(l.config.Channels, slackChannel("bbbbbbb2"))
	require.Len(t, l.run(90*time.Second, down("p1", "web")), 1, "within about a minute")
}

func TestARestartNeitherRepeatsNorForgets(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	ctx := context.Background()
	l := newLab(t, slackChannel("aaaaaaa1"))
	require.Len(t, l.run(10*time.Minute, down("p1", "web")), 1)
	encoded, err := l.tracker.Encode()
	require.NoError(t, err)
	require.NotContains(t, encoded, "hooks.slack.com", "the address of a channel is a secret, and this is not one")
	require.NoError(t, SaveTracker(ctx, c, "geass-system", encoded))

	l.now = l.now.Add(time.Hour)
	l.tracker, err = LoadTracker(ctx, c, "geass-system", l.now)
	require.NoError(t, err)

	require.Len(t, l.tracker.Firing(), 1)
	require.Empty(t, l.run(4*time.Minute, down("p1", "web")), "it was told")
	require.Empty(t, l.run(4*time.Minute), "a deploy that failed is not one again until Geass has given up on it again")
	require.Len(t, l.run(10*time.Minute), 1, "and it is told when it is over")
}

func TestAStateThatCannotBeReadIsNoState(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	for _, stored := range []string{"", "{", "null", "{}", `{"alerts":{"a":null},"groups":{"b":null}}`} {
		c := fake.NewClientBuilder().WithScheme(scheme).Build()
		require.NoError(t, SaveTracker(context.Background(), c, "geass-system", stored))
		l := newLab(t, slackChannel("aaaaaaa1"))
		var err error
		l.tracker, err = LoadTracker(context.Background(), c, "geass-system", l.now)
		require.NoError(t, err)
		require.Len(t, l.run(time.Hour, down("p1", "web")), 1, stored)
	}
}

// A hosted channel hears exactly what the same channel would hear from Alertmanager.
func TestTheTrackerFiltersAsTheRoutesDo(t *testing.T) {
	channels := []Channel{
		slackChannel("aaaaaaa1"),
		slackChannel("bbbbbbb2", func(c *Channel) { c.Projects = []string{"p1"} }),
		slackChannel("ccccccc3", func(c *Channel) {
			c.Environments = []string{"production"}
			c.Events = []string{"deploy.failed", "node.unhealthy"}
		}),
		slackChannel("ddddddd4", func(c *Channel) { c.Org, c.Scope = "org-aaaaaaaa", []string{"p1"} }),
		slackChannel("eeeeeee5", func(c *Channel) { c.Org = "org-bbbbbbbb" }),
	}
	rendered := Render(Config{Channels: channels})
	heard := 0
	for _, kind := range Kinds {
		for _, project := range []string{"", "p1", "p2", "p11", NoProject} {
			for _, environment := range []string{"", "production", "staging"} {
				labels := problemLabels(kind.ID, project, environment)
				var want []string
				for _, channel := range channels {
					if Hears(channel, labels) {
						want = append(want, receiverName(channel.ID))
						heard++
					}
				}
				if project == NoProject {
					continue
				}
				require.Equal(t, receiversFor(t, rendered, labels), want, "%v", labels)
				require.False(t, Hears(channels[4], labels), "an organization with no projects hears nothing")
				if project != "p1" {
					require.False(t, Hears(channels[3], labels), "an organization hears of its own projects alone, and not of the servers: %v", labels)
				}
			}
		}
	}
	require.Positive(t, heard)
}
