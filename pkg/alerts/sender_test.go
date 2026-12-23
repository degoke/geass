package alerts

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func webServiceDown() Alert {
	alert := down("p1", "web")
	alert.Labels[LabelPath] = "/projects/p1/apps/web"
	alert.Annotations["summary"] = "web (Morning Beach / production)"
	return alert
}

func slackServer(t *testing.T, status int) (*httptest.Server, *[]map[string]any) {
	t.Helper()
	posted := &[]map[string]any{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Attachments []map[string]any `json:"attachments"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		*posted = append(*posted, body.Attachments...)
		w.WriteHeader(status)
	}))
	t.Cleanup(server.Close)
	return server, posted
}

func TestASlackMessageSaysWhatIsWrongAndWhereAndLinksToIt(t *testing.T) {
	server, posted := slackServer(t, http.StatusOK)
	sender := &Sender{HTTP: server.Client()}
	channel := slackChannel("aaaaaaa1", func(c *Channel) { c.SlackURL = server.URL })
	config := Config{DashboardURL: "https://acme.example.com", Channels: []Channel{channel}}

	require.NoError(t, sender.Send(context.Background(), config, Message{Channel: channel, Firing: []Alert{webServiceDown()}}))
	require.NoError(t, sender.Send(context.Background(), config, Message{Channel: channel, Resolved: []Alert{webServiceDown()}}))
	require.NoError(t, sender.SendTest(context.Background(), config, channel))

	require.Len(t, *posted, 3)
	firing, resolved, test := (*posted)[0], (*posted)[1], (*posted)[2]
	require.Equal(t, "🔴 Service down", firing["title"])
	require.Equal(t, "https://acme.example.com/projects/p1/apps/web", firing["title_link"])
	require.Contains(t, firing["text"], "• web (Morning Beach / production)")
	require.Contains(t, firing["text"], "No replica.")
	require.Equal(t, "#d93f3f", firing["color"])
	require.Equal(t, "✅ Resolved: Service down", resolved["title"])
	require.Contains(t, resolved["text"], "(resolved)")
	require.Equal(t, "#2eb67d", resolved["color"])
	require.Contains(t, test["title"], "Test alert from Geass")
}

func TestASlackChannelThatRefusesIsExplainedWithoutItsAddress(t *testing.T) {
	for status, want := range map[int]string{http.StatusNotFound: "it is wrong, or it was removed", http.StatusBadGateway: "answered HTTP 502"} {
		server, _ := slackServer(t, status)
		channel := slackChannel("aaaaaaa1", func(c *Channel) { c.SlackURL = server.URL + "/services/SECRET" })
		err := (&Sender{HTTP: server.Client()}).SendTest(context.Background(), Config{}, channel)
		require.ErrorContains(t, err, want)
		require.NotContains(t, err.Error(), "SECRET")
	}
}

// The connection leaves from the management server, so an address there, or a redirect to one, is not for a customer to reach.
func TestACustomersAddressCannotReachThePrivateNetworkOfTheManagementServer(t *testing.T) {
	inside, posted := slackServer(t, http.StatusOK)
	channel := slackChannel("aaaaaaa1", func(c *Channel) { c.SlackURL = inside.URL + "/services/SECRET" })

	err := (&Sender{}).SendTest(context.Background(), Config{}, channel)

	require.ErrorContains(t, err, "refusing to connect")
	require.NotContains(t, err.Error(), "SECRET")
	require.Empty(t, *posted)

	smtp := &SMTP{Host: "127.0.0.1", Port: 25, Security: SecurityNone, From: "a@example.com"}
	email := Channel{ID: "bbbbbbb2", Type: TypeEmail, Recipients: []string{"b@example.com"}}
	require.ErrorContains(t, (&Sender{}).SendTest(context.Background(), Config{SMTP: smtp}, email), "refusing to connect")
}

func TestAnEmailIsSentToEveryRecipientWithATextAndAnHTMLPart(t *testing.T) {
	server := newFakeSMTP(t, func(f *fakeSMTP) {
		f.offerSTARTTLS, f.auth, f.user, f.pass, f.requireTLSForAuth = true, "PLAIN", "geass", "s3cret", true
	})
	settings := server.smtp(SecuritySTARTTLS)
	settings.PasswordSecret = SMTPSecretName
	channel := Channel{ID: "bbbbbbb2", Name: "mail", Type: TypeEmail, Recipients: []string{"a@example.com", "b@example.com"}}
	config := Config{SMTP: &settings, DashboardURL: "https://acme.example.com"}

	require.NoError(t, (&Sender{Mail: server.checker()}).Send(context.Background(), config, Message{Channel: channel, Firing: []Alert{webServiceDown()}}))

	require.Len(t, server.received(), 1)
	got := server.received()[0]
	require.Equal(t, "alerts@example.com", got.from)
	require.Equal(t, []string{"a@example.com", "b@example.com"}, got.to)
	message, err := mail.ReadMessage(strings.NewReader(got.data))
	require.NoError(t, err)
	require.Equal(t, "[Geass] Service down", message.Header.Get("Subject"))
	require.Equal(t, "auto-generated", message.Header.Get("Auto-Submitted"))
	_, params, err := mime.ParseMediaType(message.Header.Get("Content-Type"))
	require.NoError(t, err)
	parts := multipart.NewReader(message.Body, params["boundary"])
	for _, want := range []string{"• web (Morning Beach / production)", `<a href="https://acme.example.com/projects/p1/apps/web">`} {
		part, err := parts.NextPart()
		require.NoError(t, err)
		text, err := io.ReadAll(part)
		require.NoError(t, err)
		require.Contains(t, string(text), want)
	}
}

func TestARecipientThatTheMailServerRefusesIsNamed(t *testing.T) {
	server := newFakeSMTP(t, func(f *fakeSMTP) { f.rejectRcpt["gone@example.com"] = true })
	settings := server.smtp(SecurityNone)
	channel := Channel{ID: "bbbbbbb2", Type: TypeEmail, Recipients: []string{"gone@example.com"}}

	err := (&Sender{Mail: server.checker()}).SendTest(context.Background(), Config{SMTP: &settings}, channel)

	require.ErrorContains(t, err, "refused the recipient gone@example.com")
}

func TestAnOrganizationCannotSendMailThroughThePlatformsServer(t *testing.T) {
	server := newFakeSMTP(t, nil)
	settings := server.smtp(SecurityNone)
	channel := Channel{ID: "bbbbbbb2", Type: TypeEmail, Recipients: []string{"a@example.com"}, Org: "org-aaaaaaaa"}

	require.Error(t, (&Sender{Mail: server.checker()}).SendTest(context.Background(), Config{SMTP: &settings}, channel))
	require.Empty(t, server.received())
}
