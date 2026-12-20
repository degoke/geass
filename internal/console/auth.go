package console

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// person is who is signed in, as geass-auth says.
type person struct {
	Email          string
	OrganizationID string
	// Role is the person's role in the organization: owner, admin, or member.
	Role string
}

func (p person) canConnectServers() bool { return p.Role == "owner" || p.Role == "admin" }

// signedIn asks geass-auth who the request's session belongs to. Its cookie is on the console's host, which geass-auth
// shares.
func (c *Console) signedIn(ctx context.Context, r *http.Request) (person, error) {
	var session struct {
		User struct {
			Email string `json:"email"`
		} `json:"user"`
		Session struct {
			ActiveOrganizationID string `json:"activeOrganizationId"`
		} `json:"session"`
	}
	if err := c.authGet(ctx, r, "/auth/api/get-session", &session); err != nil {
		return person{}, err
	}
	if session.User.Email == "" {
		return person{}, errNoSession
	}
	p := person{Email: session.User.Email, OrganizationID: session.Session.ActiveOrganizationID}
	if p.OrganizationID == "" {
		return p, nil
	}
	var member struct {
		Role string `json:"role"`
	}
	err := c.authGet(ctx, r, "/auth/api/organization/get-active-member", &member)
	var refused *refusedError
	if errors.As(err, &refused) {
		// The session still names an organization the person was removed from or left.
		p.OrganizationID = ""
		return p, nil
	}
	if err != nil {
		return person{}, err
	}
	p.Role = member.Role
	return p, nil
}

func (c *Console) authGet(ctx context.Context, r *http.Request, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Config.AuthURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Cookie", r.Header.Get("Cookie"))
	req.Header.Set("X-Forwarded-For", clientIP(r))
	resp, err := c.http().Do(req)
	if err != nil {
		return fmt.Errorf("ask geass-auth: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return errNoSession
	}
	if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
		return &refusedError{status: resp.Status, path: path}
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("geass-auth answered %s for %s", resp.Status, path)
	}
	// A request with no session gets "null".
	if bytes.Equal(bytes.TrimSpace(body), []byte("null")) {
		return errNoSession
	}
	return json.Unmarshal(body, out)
}

type madeClient struct {
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	// CLIClientID is the command line's public client, and Resource the dashboard it gets access tokens for.
	CLIClientID string `json:"cliClientId"`
	Resource    string `json:"resource"`
}

// authClient asks geass-auth for a new sign-in client for a customer's dashboard at origin, as the person whose session
// cookie this is.
func (c *Console) authClient(ctx context.Context, r *http.Request, organizationID, origin string) (madeClient, error) {
	body, err := json.Marshal(map[string]string{"organizationId": organizationID, "origin": origin})
	if err != nil {
		return madeClient{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Config.AuthURL+"/internal/clients", bytes.NewReader(body))
	if err != nil {
		return madeClient{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Config.AuthToken)
	req.Header.Set(sessionCookieHeader, r.Header.Get("Cookie"))
	req.Header.Set(internalHeader, "1")
	req.Header.Set("X-Forwarded-For", clientIP(r))
	resp, err := c.http().Do(req)
	if err != nil {
		return madeClient{}, fmt.Errorf("ask geass-auth for a sign-in client: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return madeClient{}, fmt.Errorf("geass-auth answered %s for a sign-in client", resp.Status)
	}
	var made madeClient
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&made); err != nil {
		return madeClient{}, err
	}
	if made.ClientID == "" || made.ClientSecret == "" {
		return madeClient{}, fmt.Errorf("geass-auth made a sign-in client without an ID or a secret")
	}
	return made, nil
}

// refusedError is geass-auth refusing a request, as opposed to failing.
type refusedError struct{ status, path string }

func (e *refusedError) Error() string { return "geass-auth refused " + e.path + ": " + e.status }

// authDeleteOrganization has geass-auth delete the organization, as the owner whose session cookie the request carries.
func (c *Console) authDeleteOrganization(ctx context.Context, r *http.Request, organizationID, confirmName string) error {
	body, err := json.Marshal(map[string]string{"organizationId": organizationID, "confirmName": confirmName})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Config.AuthURL+"/internal/organizations/delete", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Config.AuthToken)
	req.Header.Set(sessionCookieHeader, r.Header.Get("Cookie"))
	req.Header.Set(internalHeader, "1")
	req.Header.Set("X-Forwarded-For", clientIP(r))
	resp, err := c.http().Do(req)
	if err != nil {
		return fmt.Errorf("ask geass-auth to delete the organization: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("geass-auth answered %s to deleting the organization", resp.Status)
	}
	return nil
}
