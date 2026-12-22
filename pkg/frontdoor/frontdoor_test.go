package frontdoor

import (
	"errors"
	"testing"
	"time"
)

func TestSignAndVerify(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	key := Key("internal", "org-a")
	token, err := Sign(key, Claims{UserID: "u1", Email: "a@example.com", Organization: "org-a", Role: "admin"}, now)
	if err != nil {
		t.Fatal(err)
	}
	c, err := Verify(key, "org-a", token, now.Add(10*time.Second))
	if err != nil || c.Email != "a@example.com" || c.Role != "admin" {
		t.Fatalf("got %+v, %v", c, err)
	}

	cases := map[string]struct {
		key, org, token string
		at              time.Time
		want            error
	}{
		"another organization":        {key, "org-b", token, now, ErrOrganization},
		"key of another organization": {Key("internal", "org-b"), "org-a", token, now, ErrInvalid},
		"old token":                   {key, "org-a", token, now.Add(TTL + time.Minute), ErrExpired},
		"changed payload":             {key, "org-a", "x" + token, now, ErrInvalid},
		"no signature":                {key, "org-a", "abc", now, ErrInvalid},
		"no key":                      {"", "org-a", token, now, ErrInvalid},
	}
	for name, tc := range cases {
		if _, err := Verify(tc.key, tc.org, tc.token, tc.at); !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", name, err, tc.want)
		}
	}
}
