package dashboard

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/degoke/geass/pkg/audit"
)

const (
	auditPageSize   = 100
	auditPageMost   = 500
	auditExportPage = 500
	auditFilterMost = 320
)

const (
	auditFormatCSV  = "csv"
	auditFormatJSON = "jsonl"
)

// auditReader is the audit log that a request may read, and the records it asks for. Only an admin reads it: a viewer, an
// observer token and a project token may not.
func (s *Server) auditReader(w http.ResponseWriter, r *http.Request) (store *remoteTokens, query auditQuery, ok bool) {
	if !s.v1Caller(r).workspaceAdmin() {
		writeV1Error(w, http.StatusForbidden, "only an admin can read the audit log")
		return nil, query, false
	}
	if store = s.remote(); store == nil {
		writeV1Error(w, http.StatusConflict, "this cluster writes its audit records to the operator's log")
		return nil, query, false
	}
	given := r.URL.Query()
	query = auditQuery{
		Actor: given.Get("actor"), Action: given.Get("action"), Project: given.Get(formProject), Result: given.Get("result"),
		Cursor: given.Get("cursor"), Limit: auditPageSize,
	}
	for _, value := range []string{query.Actor, query.Action, query.Project, query.Cursor} {
		if len(value) > auditFilterMost {
			writeV1Error(w, http.StatusBadRequest, "the filter is too long")
			return nil, query, false
		}
	}
	if query.Result != "" && !slices.Contains([]string{audit.Succeeded, audit.Failed, audit.Refused}, query.Result) {
		writeV1Error(w, http.StatusBadRequest, "result is succeeded, failed or refused")
		return nil, query, false
	}
	for field, target := range map[string]*string{"from": &query.From, "to": &query.To} {
		value := given.Get(field)
		if value == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339, value)
		if err != nil {
			writeV1Error(w, http.StatusBadRequest, field+" is a time such as 2026-01-31T15:04:05Z")
			return nil, query, false
		}
		*target = at.UTC().Format(time.RFC3339Nano)
	}
	if value := given.Get("limit"); value != "" {
		limit, err := strconv.Atoi(value)
		if err != nil || limit < 1 || limit > auditPageMost {
			writeV1Error(w, http.StatusBadRequest, "limit is 1 to "+strconv.Itoa(auditPageMost))
			return nil, query, false
		}
		query.Limit = limit
	}
	return store, query, true
}

// v1AuditRecords serves GET /api/v1/audit-records, newest first.
func (s *Server) v1AuditRecords(w http.ResponseWriter, r *http.Request) {
	store, query, ok := s.auditReader(w, r)
	if !ok {
		return
	}
	page, ok := s.auditPageOrError(w, r, store, query)
	if !ok {
		return
	}
	if page.Records == nil {
		page.Records = []audit.Record{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"items": page.Records, "cursor": page.Cursor})
}

func (s *Server) auditPageOrError(w http.ResponseWriter, r *http.Request, store *remoteTokens, query auditQuery) (auditPage, bool) {
	page, status, err := store.auditPage(r.Context(), query)
	if err == nil {
		return page, true
	}
	if status == http.StatusBadRequest {
		writeV1Error(w, http.StatusBadRequest, "the filter or the cursor is not valid")
		return page, false
	}
	ctrllog.FromContext(r.Context()).Error(err, "Could not read the audit log")
	writeV1Error(w, http.StatusBadGateway, "could not read the audit log")
	return page, false
}

// v1AuditExport serves GET /api/v1/audit-records/export: every record that the filters match, newest first. A page that
// cannot be read cuts the connection, so that a part of the log is never taken for all of it.
func (s *Server) v1AuditExport(w http.ResponseWriter, r *http.Request) {
	store, query, ok := s.auditReader(w, r)
	if !ok {
		return
	}
	format := r.URL.Query().Get("format")
	if format == "" {
		format = auditFormatCSV
	}
	if format != auditFormatCSV && format != auditFormatJSON {
		writeV1Error(w, http.StatusBadRequest, "format is csv or jsonl")
		return
	}
	query.Limit, query.Cursor = auditExportPage, ""
	page, ok := s.auditPageOrError(w, r, store, query)
	if !ok {
		return
	}
	contentType := "text/csv; charset=utf-8"
	if format == auditFormatJSON {
		contentType = "application/x-ndjson"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="audit-log-`+time.Now().UTC().Format(time.DateOnly)+"."+format+`"`)
	w.Header().Set("Cache-Control", "no-store")

	lines, table := json.NewEncoder(w), csv.NewWriter(w)
	if format == auditFormatCSV {
		_ = table.Write(auditColumns)
	}
	for {
		for i := range page.Records {
			var err error
			if format == auditFormatCSV {
				err = table.Write(auditRow(&page.Records[i]))
			} else {
				err = lines.Encode(&page.Records[i])
			}
			if err != nil {
				return
			}
		}
		table.Flush()
		if page.Cursor == "" {
			return
		}
		query.Cursor = page.Cursor
		var err error
		if page, _, err = store.auditPage(r.Context(), query); err != nil {
			ctrllog.FromContext(r.Context()).Error(err, "Could not export the audit log")
			panic(http.ErrAbortHandler)
		}
	}
}

var auditColumns = []string{"time", "actor", "actorType", "actorId", "channel", "action", "targetKind", "target", formProject, formEnvironment,
	"result", "status", "sourceIp", "fields", "detail", "id"}

func auditRow(record *audit.Record) []string {
	status := ""
	if record.Status != 0 {
		status = strconv.Itoa(record.Status)
	}
	row := []string{record.Time.UTC().Format(time.RFC3339Nano), record.Actor, record.ActorType, record.ActorID, record.Channel, record.Action,
		record.TargetKind, record.Target, record.Project, record.Environment, record.Result, status, record.SourceIP,
		strings.Join(record.Fields, " "), record.Detail, record.ID}
	for i := range row {
		row[i] = csvText(row[i])
	}
	return row
}

// csvText is a cell that a spreadsheet shows as text. One that starts as a formula does would be run.
func csvText(cell string) string {
	if cell != "" && strings.ContainsRune("=+-@\t\r\n", rune(cell[0])) {
		return "'" + cell
	}
	return cell
}
