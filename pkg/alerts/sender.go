package alerts

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	htmltemplate "html/template"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"text/template"
	"time"

	"github.com/degoke/geass/pkg/webhooks"
)

// maxSlackText is how much of a message Slack is given: a server that takes hundreds of services with it is still one message.
const maxSlackText = 3500

// Sender posts messages to Slack and to mail servers itself, for a cluster whose operator runs outside it. Such an operator
// belongs to one customer and holds the address of no other customer's channel.
//
// The addresses are what customers typed, and the connection leaves from the management server. So every connection goes
// through the dialer that refuses private addresses at the moment it connects, and no redirect is followed.
type Sender struct {
	// HTTP posts to Slack; nil uses the client that webhooks are delivered with.
	HTTP *http.Client
	// Mail connects to the mail server; nil connects as webhooks do.
	Mail *SMTPChecker
}

// Message is what one channel is told at once: the alerts of one kind in one project and environment.
type Message struct {
	Channel  Channel
	Group    string
	Firing   []Alert
	Resolved []Alert
}

// messageAlerts and messageData have the names that Alertmanager gives the message templates.
type messageAlerts []Alert

func (a messageAlerts) in(state AlertState) []Alert {
	var out []Alert
	for _, alert := range a {
		if (alert.State == AlertResolved) == (state == AlertResolved) {
			out = append(out, alert)
		}
	}
	return out
}

func (a messageAlerts) Firing() []Alert   { return a.in(AlertFiring) }
func (a messageAlerts) Resolved() []Alert { return a.in(AlertResolved) }

type messageData struct {
	Status            string
	Alerts            messageAlerts
	CommonLabels      map[string]string
	CommonAnnotations map[string]string
}

func dataOf(message Message) messageData {
	data := messageData{Status: string(AlertResolved)}
	if len(message.Firing) > 0 {
		data.Status = string(AlertFiring)
	}
	for _, alert := range message.Firing {
		alert.State = AlertFiring
		data.Alerts = append(data.Alerts, alert)
	}
	for _, alert := range message.Resolved {
		alert.State = AlertResolved
		data.Alerts = append(data.Alerts, alert)
	}
	data.CommonLabels = common(data.Alerts, func(a Alert) map[string]string { return a.Labels })
	data.CommonAnnotations = common(data.Alerts, func(a Alert) map[string]string { return a.Annotations })
	return data
}

// common is what every alert of a message says alike.
func common(alerts []Alert, of func(Alert) map[string]string) map[string]string {
	out := map[string]string{}
	for i, alert := range alerts {
		values := of(alert)
		if i == 0 {
			maps.Copy(out, values)
			continue
		}
		for name, value := range out {
			if values[name] != value {
				delete(out, name)
			}
		}
	}
	return out
}

func fill(text string, data any) (string, error) {
	parsed, err := template.New("").Parse(text)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	err = parsed.Execute(&out, data)
	return out.String(), err
}

func fillHTML(text string, data any) (string, error) {
	parsed, err := htmltemplate.New("").Parse(text)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	err = parsed.Execute(&out, data)
	return out.String(), err
}

// Send delivers one message. The error is for the people who own the channel: it never has the channel's address in it.
func (s *Sender) Send(ctx context.Context, config Config, message Message) error {
	if _, reason := buildReceiver(config, message.Channel, "", "", false); reason != "" {
		return errors.New(reason)
	}
	data, base := dataOf(message), baseOf(config.DashboardURL)
	if message.Channel.Type == TypeEmail {
		return s.mail(ctx, *config.SMTP, message.Channel.Recipients, data, base)
	}
	return s.slack(ctx, message.Channel.SlackURL, data, base)
}

// SendTest sends a channel the test message, the way an alert goes.
func (s *Sender) SendTest(ctx context.Context, config Config, channel Channel) error {
	labels, annotations := testAlert(channel.ID, channel.Name)
	return s.Send(ctx, config, Message{Channel: channel, Firing: []Alert{{Labels: labels, Annotations: annotations}}})
}

func (s *Sender) slack(ctx context.Context, target string, data messageData, base string) error {
	attachment := map[string]any{"mrkdwn_in": []string{"fallback", "pretext", "text"}, "footer": "Geass"}
	for field, text := range map[string]string{
		"color": slackColor(), "title": slackTitle(), "title_link": slackLink(base), "text": slackText(), "fallback": slackFallback,
	} {
		value, err := fill(text, data)
		if err != nil {
			return fmt.Errorf("could not write the message: %w", err)
		}
		if runes := []rune(value); len(runes) > maxSlackText {
			value = string(runes[:maxSlackText]) + "…"
		}
		attachment[field] = value
	}
	body, err := json.Marshal(map[string]any{"attachments": []any{attachment}})
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return errors.New("the Slack webhook URL is not valid")
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "Geass-Alerts/1")
	httpClient := s.HTTP
	if httpClient == nil {
		httpClient = webhooks.NewHTTPClient()
	}
	response, err := httpClient.Do(request)
	if err != nil {
		// The error's text has the URL in it, which is the secret.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return fmt.Errorf("could not reach %s: %w", SlackHost(target), err)
	}
	defer func() { _ = response.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	switch {
	case response.StatusCode < 300:
		return nil
	case response.StatusCode == http.StatusForbidden, response.StatusCode == http.StatusNotFound, response.StatusCode == http.StatusGone:
		return fmt.Errorf("%s refused the webhook URL (HTTP %d): it is wrong, or it was removed", SlackHost(target), response.StatusCode)
	}
	return fmt.Errorf("%s answered HTTP %d", SlackHost(target), response.StatusCode)
}

func (s *Sender) mail(ctx context.Context, server SMTP, recipients []string, data messageData, base string) error {
	body, err := mailBody(server.From, recipients, data, base, time.Now())
	if err != nil {
		return fmt.Errorf("could not write the message: %w", err)
	}
	return s.Mail.send(ctx, server, recipients, body)
}

// mailBody is the whole message, headers and all, with a plain text part and an HTML part.
func mailBody(from string, recipients []string, data messageData, base string, now time.Time) ([]byte, error) {
	sender, err := ParseAddress(from)
	if err != nil {
		return nil, err
	}
	subject, err := fill(emailSubject(), data)
	if err != nil {
		return nil, err
	}
	text, err := fill(emailText(base), data)
	if err != nil {
		return nil, err
	}
	html, err := fillHTML(emailHTML(base), data)
	if err != nil {
		return nil, err
	}

	id := make([]byte, 12)
	_, _ = rand.Read(id)
	_, domain, _ := strings.Cut(sender.Address, "@")
	var out bytes.Buffer
	parts := multipart.NewWriter(&out)
	for _, header := range [][2]string{
		{"From", sender.String()},
		{"To", strings.Join(recipients, ", ")},
		{"Subject", mime.QEncoding.Encode("utf-8", strings.Join(strings.Fields(subject), " "))},
		{"Date", now.UTC().Format(time.RFC1123Z)},
		{"Message-ID", "<" + hex.EncodeToString(id) + "@" + domain + ">"},
		{"Auto-Submitted", "auto-generated"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "multipart/alternative; boundary=" + parts.Boundary()},
	} {
		fmt.Fprintf(&out, "%s: %s\r\n", header[0], header[1])
	}
	out.WriteString("\r\n")
	for _, part := range [][2]string{{"text/plain", text}, {"text/html", html}} {
		writer, err := parts.CreatePart(textproto.MIMEHeader{
			"Content-Type": {part[0] + "; charset=utf-8"}, "Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return nil, err
		}
		encoded := quotedprintable.NewWriter(writer)
		if _, err := encoded.Write([]byte(part[1])); err != nil {
			return nil, err
		}
		if err := encoded.Close(); err != nil {
			return nil, err
		}
	}
	if err := parts.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
