// Package frontdoor is the short-lived token that the console, the front door of hosted Geass, gives a customer's
// dashboard with each request: who is asking, for which organization, and with which role.
package frontdoor

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	// Header carries the token from the front door to the dashboard.
	Header = "X-Geass-Front-Door"
	// EnvKey is the dashboard's key for checking tokens.
	EnvKey = "GEASS_FRONT_DOOR_KEY"
	// TTL is how long a token is valid.
	TTL = time.Minute
	// skew is how far the clocks of the front door and the dashboard may differ.
	skew = 30 * time.Second
)

// ViaToken says that the person sent an access token, as the command line does.
const ViaToken = "token"

// Claims are what a token says.
type Claims struct {
	UserID       string `json:"sub"`
	Email        string `json:"email"`
	Organization string `json:"org"`
	// Role is the person's role in the organization: owner, admin, or member.
	Role string `json:"role"`
	// Via is ViaToken for a person who sent an access token, and empty for one in a browser.
	Via      string `json:"via,omitempty"`
	IssuedAt int64  `json:"iat"`
	Expires  int64  `json:"exp"`
}

var (
	ErrInvalid      = errors.New("the front door token is not valid")
	ErrExpired      = errors.New("the front door token has expired")
	ErrOrganization = errors.New("the front door token is for another organization")
)

// Key is the key of one organization's tokens. It is made from the console's internal token, so the console needs no
// list of keys, and a key for one organization is no use for another.
func Key(internalToken, organizationID string) string {
	mac := hmac.New(sha256.New, []byte(internalToken))
	mac.Write([]byte("front-door:" + organizationID))
	return hex.EncodeToString(mac.Sum(nil))
}

// Sign makes a token valid for TTL from now.
func Sign(key string, c Claims, now time.Time) (string, error) {
	c.IssuedAt, c.Expires = now.Unix(), now.Add(TTL).Unix()
	body, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(body)
	return payload + "." + base64.RawURLEncoding.EncodeToString(mac(key, payload)), nil
}

// Verify checks a token for organizationID.
func Verify(key, organizationID, token string, now time.Time) (Claims, error) {
	payload, signature, ok := strings.Cut(token, ".")
	if !ok || key == "" {
		return Claims{}, ErrInvalid
	}
	got, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil || !hmac.Equal(got, mac(key, payload)) {
		return Claims{}, ErrInvalid
	}
	body, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return Claims{}, ErrInvalid
	}
	var c Claims
	if err := json.Unmarshal(body, &c); err != nil || c.UserID == "" || c.Organization == "" {
		return Claims{}, ErrInvalid
	}
	if c.Organization != organizationID {
		return Claims{}, ErrOrganization
	}
	if now.Unix() > c.Expires+int64(skew.Seconds()) || c.IssuedAt > now.Add(skew).Unix() || c.Expires-c.IssuedAt > int64(TTL.Seconds()) {
		return Claims{}, ErrExpired
	}
	return c, nil
}

func mac(key, payload string) []byte {
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte(payload))
	return m.Sum(nil)
}
