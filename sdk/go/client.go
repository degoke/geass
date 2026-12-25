// Package geass is the Go SDK of Geass. A program uses it to create projects, services, databases and buckets, to deploy
// templates, and to read status, logs and metrics.
//
//	client, err := geass.New("https://geass.example.com", os.Getenv("GEASS_TOKEN"))
//	project, err := client.Projects.Create(ctx, &geass.ProjectCreateParams{DisplayName: geass.Ptr("Customer 42")})
//	_, err = client.Templates.Deploy(ctx, "n8n", &geass.TemplateDeployParams{Project: project.Project, Environment: "production"})
//	_, err = client.Projects.Deploy(ctx, project.Project, &geass.ProjectDeployParams{Environment: "production"})
//
// Make the token in the dashboard, in Settings > Tokens, with only the scopes that the program needs.
package geass

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"math/rand/v2"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// SDKVersion is the version of this package, which is the version of the Geass release that it comes from.
const SDKVersion = "0.0.0-dev"

const (
	defaultTimeout = 60 * time.Second
	defaultRetries = 2
	maxRetryWait   = 30 * time.Second
	maxReply       = 64 << 20
)

// Client talks to a Geass. Its fields are the parts of the API: client.Apps, client.Templates. Use one for the whole
// program: it is safe for concurrent use.
type Client struct {
	services

	base         string
	token        string
	http         *http.Client
	organization string
	retries      int
	userAgent    string
}

// Option changes a new client.
type Option func(*Client)

// WithHTTPClient sends requests with this client. The default one gives up on a request after a minute.
func WithHTTPClient(client *http.Client) Option { return func(c *Client) { c.http = client } }

// WithOrganization says which organization to act in, for a person who is in more than one. A token has its own.
func WithOrganization(name string) Option { return func(c *Client) { c.organization = name } }

// WithRetries is how many times a request that failed for the moment is sent again. The default is 2.
func WithRetries(n int) Option { return func(c *Client) { c.retries = max(n, 0) } }

// New returns a client for the dashboard at an address such as https://geass.example.com. The address must be https,
// except on this computer, so that the token is not sent in the clear.
func New(address, token string, options ...Option) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(address), "/"))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("geass: %q is not the address of a dashboard, such as https://geass.example.com", address)
	}
	if u.Scheme == "http" && !isLocal(u.Hostname()) {
		return nil, errors.New("geass: the address must start with https://, or the token is sent in the clear")
	}
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("geass: a token is needed: make one in the dashboard, in Settings > Tokens")
	}
	c := &Client{
		base: strings.TrimSuffix(u.String(), "/api/v1") + "/api/v1", token: strings.TrimSpace(token),
		http: &http.Client{Timeout: defaultTimeout}, retries: defaultRetries, userAgent: "geass-go/" + SDKVersion,
	}
	for _, option := range options {
		option(c)
	}
	c.services = newServices(c)
	return c, nil
}

func isLocal(host string) bool {
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || host == "127.0.0.1" || host == "::1"
}

// Ptr is a pointer to a value, for the optional fields of a request.
func Ptr[T any](value T) *T { return &value }

// Error is what the API answers when it refuses a request.
type Error struct {
	// Status is the HTTP status.
	Status int
	// Code is the reason for a program, such as not_found or missing_scope.
	Code string
	// Message is the reason for a person.
	Message string
}

func (e *Error) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("geass: the API answered %d", e.Status)
	}
	return "geass: " + e.Message
}

// IsNotFound is whether an error says that the thing does not exist, or that the token cannot see it.
func IsNotFound(err error) bool { return hasStatus(err, http.StatusNotFound) }

// IsForbidden is whether an error says that the token cannot do this.
func IsForbidden(err error) bool { return hasStatus(err, http.StatusForbidden) }

// IsUnauthorized is whether an error says that the token is wrong, revoked or expired.
func IsUnauthorized(err error) bool { return hasStatus(err, http.StatusUnauthorized) }

func hasStatus(err error, status int) bool {
	var answer *Error
	return errors.As(err, &answer) && answer.Status == status
}

// call sends a request and reads the answer.
func call[T any](ctx context.Context, c *Client, method, path string, query url.Values, body any) (*T, error) {
	resp, err := c.send(ctx, c.http, method, path, query, body, "application/json")
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxReply))
	if err != nil {
		return nil, fmt.Errorf("geass: read the answer: %w", err)
	}
	out := new(T)
	if len(bytes.TrimSpace(raw)) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return nil, fmt.Errorf("geass: the answer is not what this version of the SDK knows: %w", err)
	}
	return out, nil
}

// stream follows server-sent events until the loop or the context ends.
func stream[T any](ctx context.Context, c *Client, path string, query url.Values) iter.Seq2[*T, error] {
	return func(yield func(*T, error) bool) {
		// A stream has no end of its own, so the context is its only time limit.
		client := *c.http
		client.Timeout = 0
		resp, err := c.send(ctx, &client, http.MethodGet, path, query, nil, "text/event-stream")
		if err != nil {
			yield(nil, err)
			return
		}
		defer func() { _ = resp.Body.Close() }()
		lines := bufio.NewScanner(resp.Body)
		lines.Buffer(make([]byte, 0, 64<<10), 4<<20)
		for lines.Scan() {
			data, ok := strings.CutPrefix(lines.Text(), "data:")
			if !ok {
				continue
			}
			item := new(T)
			if err := json.Unmarshal([]byte(strings.TrimSpace(data)), item); err != nil {
				yield(nil, fmt.Errorf("geass: the answer is not what this version of the SDK knows: %w", err))
				return
			}
			if !yield(item, nil) {
				return
			}
		}
		if err := errors.Join(ctx.Err(), lines.Err()); err != nil {
			yield(nil, err)
		}
	}
}

// send makes a request, again if it failed for the moment, and answers a success only.
func (c *Client) send(ctx context.Context, client *http.Client, method, path string, query url.Values, body any, accept string) (*http.Response, error) {
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return nil, fmt.Errorf("geass: %w", err)
		}
	}
	target := c.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("geass: %w", err)
		}
		if raw != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Accept", accept)
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("User-Agent", c.userAgent)
		if c.organization != "" {
			req.Header.Set("X-Geass-Organization", c.organization)
		}
		resp, err := client.Do(req)
		if err == nil && resp.StatusCode < http.StatusBadRequest {
			return resp, nil
		}
		wait := backoff(attempt)
		again := attempt < c.retries && ctx.Err() == nil
		if err != nil {
			err = fmt.Errorf("geass: %w", err)
			again = again && method == http.MethodGet
		} else {
			again = again && canRetry(method, resp.StatusCode)
			if after, asked := retryAfter(resp); asked {
				wait = after
			}
			err = readError(resp)
		}
		if !again || wait > maxRetryWait {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(wait):
		}
	}
}

// canRetry is whether sending the same request again is safe. A write that was turned away for coming too often did
// nothing. After any other failure of a write, nobody knows, and a second one could make a second project.
func canRetry(method string, status int) bool {
	switch status {
	case http.StatusTooManyRequests:
		return true
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return method == http.MethodGet
	}
	return false
}

func backoff(attempt int) time.Duration {
	wait := 500 * time.Millisecond << min(attempt, 5)
	return wait/2 + rand.N(wait/2)
}

func retryAfter(resp *http.Response) (time.Duration, bool) {
	seconds, err := strconv.Atoi(resp.Header.Get("Retry-After"))
	return time.Duration(seconds) * time.Second, err == nil && seconds >= 0
}

func readError(resp *http.Response) error {
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var answer struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if json.Unmarshal(raw, &answer) != nil {
		// What is not JSON is not from Geass: it is from something in between, and its page is no message.
		answer.Error = ""
	}
	return &Error{Status: resp.StatusCode, Code: answer.Code, Message: answer.Error}
}

// bodyOf is the parameters as a body. No parameters is an empty body, not null.
func bodyOf[T any](params *T) any {
	if params == nil {
		return struct{}{}
	}
	return params
}

// queryOf is the parameters as a query, by their url tags.
func queryOf[T any](params *T) url.Values {
	out := url.Values{}
	if params == nil {
		return out
	}
	v := reflect.ValueOf(params).Elem()
	for i := range v.NumField() {
		name, option, _ := strings.Cut(v.Type().Field(i).Tag.Get("url"), ",")
		value := v.Field(i)
		if value.Kind() == reflect.Pointer {
			if value.IsNil() {
				continue
			}
			value = value.Elem()
		} else if option == "omitempty" && value.IsZero() {
			continue
		}
		out.Set(name, fmt.Sprint(value.Interface()))
	}
	return out
}

func withExtra(raw []byte, extra map[string]any) ([]byte, error) {
	if len(extra) == 0 {
		return raw, nil
	}
	fields := map[string]any{}
	for name, value := range extra {
		fields[name] = value
	}
	// What has a field of its own is said there.
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	return json.Marshal(fields)
}
