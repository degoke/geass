package console

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/degoke/geass/pkg/audit"
)

// auditShutdown is how long a console that ends waits for its last audit records to be stored. With the 5 seconds that the
// server has to stop, it must fit in the 10 seconds that the pod has (config/control-plane-host/manager.yaml).
const auditShutdown = 4 * time.Second

// change is a route of the console's own that changes something, with the name its audit records have. Handler registers
// them from this list, so that none is without one. The rest are recorded by the organization's dashboard or by geass-auth,
// which the console sends them to.
type change struct {
	path, action string
	handle       http.HandlerFunc
}

func (c *Console) changes() []change {
	return []change{
		{"/console/join-tokens", "servers.join-command.create", c.newToken},
		{"/console/cluster", "organization.cluster.create", c.startCluster},
		{"/console/delete-organization", "organization.delete", c.deleteOrganization},
	}
}

// auditStore sends records to geass-auth as the organization they are for. The console may have new settings since.
type auditStore struct{ console atomic.Pointer[Console] }

func (s *auditStore) Append(ctx context.Context, organization string, records []audit.Record) error {
	c := s.console.Load()
	if c == nil {
		return errNoConsole
	}
	raw, err := json.Marshal(map[string]any{"records": records})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Config.AuthURL+"/internal/audit/append", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+KeyCredential(c.Config.AuthToken, organization))
	req.Header.Set(OrganizationHeader, organization)
	req.Header.Set(internalHeader, "1")
	resp, err := c.http().Do(req)
	if err != nil {
		return fmt.Errorf("ask geass-auth: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	switch resp.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusBadRequest:
		return audit.ErrRefused
	}
	return fmt.Errorf("geass-auth answered %s for the audit records", resp.Status)
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

// recorded handles a change and records it for the person's organization. A request without a person changes nothing.
func (c *Console) recorded(change change) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at, out := c.now(), &statusWriter{ResponseWriter: w}
		// Who it is is asked first: deleting an organization takes the person out of it.
		p, err := c.signedIn(r.Context(), r)
		change.handle(out, r)
		if err != nil || p.OrganizationID == "" || c.Audit == nil {
			return
		}
		status := out.status
		if status == 0 {
			status = http.StatusOK
		}
		c.Audit.Add(audit.Record{
			Time: at, Organization: p.OrganizationID, ActorType: audit.ActorUser, ActorID: p.UserID, Actor: p.Email, Channel: audit.ChannelDashboard,
			Action: change.action, Result: audit.ResultOf(status), Status: status, SourceIP: clientIP(r),
		})
	}
}

// recordJoin records that a server took a join command's script. The command is a secret, so the record only says that
// one was used, and from where.
func (c *Console) recordJoin(r *http.Request, organization string) {
	if c.Audit == nil {
		return
	}
	c.Audit.Add(audit.Record{
		Time: c.now(), Organization: organization, ActorType: audit.ActorToken, Actor: "Join command", Channel: audit.ChannelAPI,
		Action: "servers.join", TargetKind: "servers", Result: audit.Succeeded, Status: http.StatusOK, SourceIP: clientIP(r),
	})
}

var errNoConsole = errors.New("the console has no settings yet")
