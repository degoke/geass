/*
Copyright 2026 Adegoke Adewoye. All rights reserved.
*/

package controller

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTheOperatorAsksGeassAuthForTheRolesCredentialsAsItsOrganization(t *testing.T) {
	expires := time.Date(2026, 12, 20, 21, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch {
		case r.URL.Path != "/internal/aws/assume-role" || r.Header.Get("X-Geass-Internal") != "1":
			w.WriteHeader(http.StatusNotFound)
		case r.Header.Get("Authorization") != "Bearer cred" || r.Header.Get("X-Geass-Organization") != "org1":
			w.WriteHeader(http.StatusUnauthorized)
		case body["roleArn"] == "arn:aws:iam::123456789012:role/denied":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"Geass could not assume the role"}`))
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"accessKeyId": "ASIA", "secretAccessKey": "s", "sessionToken": "t", "expiration": expires})
		}
	}))
	defer srv.Close()
	assume := assumeRoleAt(srv.URL, "org1", "cred", srv.Client())

	creds, err := assume(context.Background(), "arn:aws:iam::123456789012:role/geass")
	if err != nil {
		t.Fatal(err)
	}
	if creds.AccessKeyID != "ASIA" || creds.SessionToken != "t" || !creds.Expires.Equal(expires) {
		t.Errorf("credentials = %+v", creds)
	}
	if _, err := assume(context.Background(), "arn:aws:iam::123456789012:role/denied"); err == nil || !strings.Contains(err.Error(), "could not assume") {
		t.Errorf("a refused role: %v", err)
	}
	t.Setenv(envAuthURL, "")
	if AssumeRoleFromEnv() != nil {
		t.Error("an operator that is not a hosted customer's has no way to assume a role")
	}
}
