package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/degoke/geass/pkg/client"
)

// oauthLogin is a sign-in at a hosted cluster's geass-auth: an access token for the dashboard, and what renews it.
type oauthLogin struct {
	Access, Refresh string
	Expires         *time.Time
	TokenEndpoint   string
	ClientID        string
	Resource        string
}

// refreshBefore is how long before an access token expires the command line renews it.
const refreshBefore = time.Minute

// oauthHTTP is the client for geass-auth's OAuth endpoints.
var oauthHTTP = &http.Client{Timeout: 30 * time.Second}

type oauthError struct {
	Code        string `json:"error"`
	Description string `json:"error_description"`
}

func (e *oauthError) Error() string {
	if e.Description != "" {
		return e.Description
	}
	return e.Code
}

// oauthPost posts a form to an OAuth endpoint and decodes the answer into out, or returns its OAuth error.
func oauthPost(ctx context.Context, endpoint string, form url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := oauthHTTP.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		problem := &oauthError{}
		if json.Unmarshal(body, problem) == nil && problem.Code != "" {
			return problem
		}
		// A rate limit says the same as slow_down: ask less often.
		if resp.StatusCode == http.StatusTooManyRequests {
			return &oauthError{Code: "slow_down", Description: "too many requests"}
		}
		return fmt.Errorf("%s answered %s", endpoint, resp.Status)
	}
	return json.Unmarshal(body, out)
}

type oauthTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
}

func (r oauthTokenResponse) login(p client.DeviceProvider, now time.Time, previousRefresh string) oauthLogin {
	login := oauthLogin{Access: r.AccessToken, Refresh: r.RefreshToken, TokenEndpoint: p.Token, ClientID: p.ClientID, Resource: p.Resource}
	if login.Refresh == "" {
		login.Refresh = previousRefresh
	}
	if r.ExpiresIn > 0 {
		expires := now.Add(time.Duration(r.ExpiresIn) * time.Second)
		login.Expires = &expires
	}
	return login
}

// providerDeviceLogin signs in with OAuth device authorization (RFC 8628) at geass-auth: the person approves the code
// there, signed in to their Geass account.
func (a *App) providerDeviceLogin(ctx context.Context, p client.DeviceProvider, noBrowser bool) (oauthLogin, error) {
	var code struct {
		DeviceCode              string `json:"device_code"`
		UserCode                string `json:"user_code"`
		VerificationURI         string `json:"verification_uri"`
		VerificationURIComplete string `json:"verification_uri_complete"`
		ExpiresIn               int    `json:"expires_in"`
		Interval                int    `json:"interval"`
	}
	err := oauthPost(ctx, p.DeviceAuthorization, url.Values{
		"client_id": {p.ClientID}, "scope": {"openid email profile offline_access"}, "resource": {p.Resource},
	}, &code)
	if err != nil {
		return oauthLogin{}, fmt.Errorf("could not start the sign-in: %w", err)
	}
	verify, complete := absoluteTo(p.Issuer, code.VerificationURI), absoluteTo(p.Issuer, code.VerificationURIComplete)
	if complete == "" {
		complete = verify + "?user_code=" + url.QueryEscape(code.UserCode)
	}
	a.note("To sign in, open:\n\n    %s\n\nand check that the code is  %s", verify, code.UserCode)
	if !noBrowser && a.OpenBrowser != nil && a.Interactive() {
		if err := a.OpenBrowser(complete); err != nil {
			a.note("(could not open the browser: %v)", err)
		}
	}
	a.note("\nWaiting for approval...")

	interval := time.Duration(max(code.Interval, 1)) * time.Second
	ctx, cancel := context.WithTimeout(ctx, time.Duration(max(code.ExpiresIn, 60))*time.Second)
	defer cancel()
	for {
		a.Sleep(interval)
		var token oauthTokenResponse
		err := oauthPost(ctx, p.Token, url.Values{
			"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "device_code": {code.DeviceCode}, "client_id": {p.ClientID},
		}, &token)
		var problem *oauthError
		switch {
		case err == nil:
			return token.login(p, time.Now(), ""), nil
		case errors.As(err, &problem) && problem.Code == "authorization_pending":
		case errors.As(err, &problem) && problem.Code == "slow_down":
			interval += 5 * time.Second
		case errors.As(err, &problem) && problem.Code == "access_denied":
			return oauthLogin{}, &exitError{ExitDenied, errors.New("the sign-in was refused")}
		case errors.As(err, &problem) && problem.Code == "expired_token":
			return oauthLogin{}, &exitError{ExitTimeout, errors.New("the sign-in expired; run `geass login` again")}
		case errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil:
			return oauthLogin{}, &exitError{ExitTimeout, errors.New("the sign-in was not approved in time; run `geass login` again")}
		default:
			return oauthLogin{}, err
		}
	}
}

// absoluteTo makes a link that geass-auth gives relative to its issuer absolute.
func absoluteTo(issuer, link string) string {
	if link == "" {
		return ""
	}
	base, err := url.Parse(issuer)
	if err != nil {
		return link
	}
	ref, err := url.Parse(link)
	if err != nil {
		return link
	}
	return base.ResolveReference(ref).String()
}

// renewIfDue renews a saved geass-auth login whose access token expires within refreshBefore. It reports whether it
// changed the login, which the caller then saves.
func renewIfDue(ctx context.Context, saved *Context, now time.Time) (bool, error) {
	if saved.RefreshToken == "" || saved.TokenEndpoint == "" {
		return false, nil
	}
	if saved.TokenExpiresAt != nil && saved.TokenExpiresAt.Sub(now) > refreshBefore {
		return false, nil
	}
	var token oauthTokenResponse
	err := oauthPost(ctx, saved.TokenEndpoint, url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {saved.RefreshToken}, "client_id": {saved.ClientID}, "resource": {saved.Resource},
	}, &token)
	if err != nil {
		return false, &exitError{ExitDenied, fmt.Errorf("the sign-in to %s has ended (%v): run `geass login --url %s`", saved.URL, err, saved.URL)}
	}
	login := token.login(client.DeviceProvider{Token: saved.TokenEndpoint, ClientID: saved.ClientID, Resource: saved.Resource}, now, saved.RefreshToken)
	saved.Token, saved.RefreshToken, saved.TokenExpiresAt = login.Access, login.Refresh, login.Expires
	return true, nil
}
