package client

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// AuditRecord is one entry of the audit log: who did what, and what came of it. It has no value that anyone sent.
type AuditRecord struct {
	ID          string    `json:"id"`
	Time        time.Time `json:"time"`
	ActorType   string    `json:"actorType"`
	ActorID     string    `json:"actorId,omitempty"`
	Actor       string    `json:"actor,omitempty"`
	Channel     string    `json:"channel,omitempty"`
	Action      string    `json:"action"`
	TargetKind  string    `json:"targetKind,omitempty"`
	Target      string    `json:"target,omitempty"`
	Project     string    `json:"project,omitempty"`
	Environment string    `json:"environment,omitempty"`
	Result      string    `json:"result"`
	Status      int       `json:"status,omitempty"`
	SourceIP    string    `json:"sourceIp,omitempty"`
	Fields      []string  `json:"fields,omitempty"`
	Detail      string    `json:"detail,omitempty"`
}

// AuditFilter says which records to read. A zero field matches every record.
type AuditFilter struct {
	From, To                       time.Time
	Actor, Action, Project, Result string
	// Limit is how many records a page has, up to 500. Cursor is the Cursor of the page before.
	Limit  int
	Cursor string
}

// AuditPage is a page of the audit log, newest first. Cursor is empty on the last.
type AuditPage struct {
	Items  []AuditRecord `json:"items"`
	Cursor string        `json:"cursor"`
}

func (f AuditFilter) values() url.Values {
	query := url.Values{}
	for name, value := range map[string]string{"actor": f.Actor, "action": f.Action, "project": f.Project, "result": f.Result, "cursor": f.Cursor} {
		if value != "" {
			query.Set(name, value)
		}
	}
	for name, value := range map[string]time.Time{"from": f.From, "to": f.To} {
		if !value.IsZero() {
			query.Set(name, value.UTC().Format(time.RFC3339))
		}
	}
	if f.Limit > 0 {
		query.Set("limit", strconv.Itoa(f.Limit))
	}
	return query
}

// AuditRecords reads a page of the audit log. It needs an admin.
func (c *Client) AuditRecords(ctx context.Context, filter AuditFilter) (AuditPage, error) {
	var page AuditPage
	err := c.Do(ctx, http.MethodGet, "/audit-records", filter.values(), nil, &page)
	return page, err
}

// ExportAuditRecords writes every record that the filter matches to w, as csv or jsonl.
func (c *Client) ExportAuditRecords(ctx context.Context, filter AuditFilter, format string, w io.Writer) error {
	filter.Limit, filter.Cursor = 0, ""
	query := filter.values()
	query.Set("format", format)
	req, err := c.newRequest(ctx, http.MethodGet, "/audit-records/export", query, nil)
	if err != nil {
		return err
	}
	// An export has as many pages as there are records: the context ends it, and not a timeout.
	client := *c.httpClient()
	client.Timeout = 0
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= http.StatusBadRequest {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return decodeError(resp.StatusCode, raw)
	}
	_, err = io.Copy(w, resp.Body)
	return err
}
