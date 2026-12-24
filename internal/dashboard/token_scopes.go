package dashboard

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/degoke/geass/pkg/apitokens"
)

// codeMissingScope is the error code of a request that a token's scopes do not cover.
const codeMissingScope = "missing_scope"

func refuseToken(w http.ResponseWriter, status int, code, message string) bool {
	writeJSON(w, status, map[string]string{dashboardLiteralError: message, jsonKeyCode: code})
	return false
}

// allowScopedToken decides whether a scoped token may make a request, and writes the refusal itself. It says yes only to
// an operation of the v1 API that names a scope the token holds, so whatever else the dashboard serves, and whatever is
// added to it without a scope, is refused. Which projects the token reaches is decided by the tenant it acts for
// (tenantLimit); what is refused here is what a token with a part of a project cannot ask of the whole.
func (s *Server) allowScopedToken(w http.ResponseWriter, r *http.Request, record *apitokens.Record) bool {
	forbidden := func(message string) bool { return refuseToken(w, http.StatusForbidden, "forbidden", message) }
	if !record.Scoped() || record.Scope != apitokens.ScopeWorkspace {
		return forbidden("this token's limits cannot be read")
	}
	if _, scoped := s.Client.(*tenantClient); record.Limited() && !scoped {
		return forbidden("this server cannot limit a token to projects")
	}
	call := v1CallOf(r)
	if call == nil {
		return forbidden("a token with scopes reaches only the operations of /api/v1")
	}
	contract := call.operation.contract()
	missing := func(scope string) bool {
		return refuseToken(w, http.StatusForbidden, codeMissingScope, "this token does not have the scope "+scope)
	}
	switch {
	case contract.Scope == "" || contract.Scope == noScopedToken:
		return forbidden("a token with scopes cannot do this")
	case contract.Scope != anyToken && !record.Has(contract.Scope):
		return missing(contract.Scope)
	}
	// The body of a write is a form by now, except for the files of a project's export and import.
	if err := r.ParseForm(); err != nil {
		return refuseToken(w, http.StatusBadRequest, "invalid_request", "could not read the request")
	}
	if isDashboardWriteMethod(r) {
		for field, values := range r.Form {
			if !contract.OpenBody && !call.documents(field) {
				return refuseToken(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("%q is not a field of this operation", field))
			}
			if scope, ok := contract.FieldScopes[field]; ok && !record.Has(scope) && slices.ContainsFunc(values, func(v string) bool { return !falseWord(v) }) {
				return missing(scope)
			}
		}
	}
	if !record.Limited() {
		return true
	}
	return s.allowPartOfProjects(w, r, record, call)
}

// allowPartOfProjects is allowScopedToken for a token that is limited to projects.
func (s *Server) allowPartOfProjects(w http.ResponseWriter, r *http.Request, record *apitokens.Record, call *v1Call) bool {
	forbidden := func(message string) bool { return refuseToken(w, http.StatusForbidden, "forbidden", message) }
	path, limit := call.operation.Path, limitOfToken(record)
	if r.Method == http.MethodPost && (path == "/projects" || path == "/projects/import") && !record.OnlyCreated {
		return forbidden("a token that is limited to projects cannot create one")
	}
	if !strings.HasPrefix(path, "/projects/{name}") {
		return true
	}
	project := call.params[pathNameParam]
	allowed, all := limit.environments(project)
	if all || path == "/projects/{name}" && !isDashboardWriteMethod(r) {
		return true
	}
	if call.operation.contract().WholeProject {
		return forbidden(errPartOfProject.Error())
	}
	// A read or a deploy of a project says which environment it means, or it means all of them.
	values := r.Form[formEnvironment]
	if len(values) == 0 || slices.ContainsFunc(values, func(v string) bool { return !slices.Contains(allowed, strings.TrimSpace(v)) }) {
		return forbidden("this token is limited to some environments of the project: send environment as one of " + strings.Join(allowed, ", "))
	}
	return true
}

// documents is whether the API describes a field of the operation's body, its query or its path.
func (c *v1Call) documents(field string) bool {
	named := func(f v1Field) bool { return f.Name == field }
	// The id of what is deleted goes from the path into the form.
	return slices.ContainsFunc(c.operation.Fields, named) || slices.ContainsFunc(c.operation.contract().Query, named) ||
		c.params[field] != "" || (field == formUsername && c.params[pathNameParam] != "")
}

func falseWord(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "false", "0", "no", "off":
		return true
	}
	return false
}
