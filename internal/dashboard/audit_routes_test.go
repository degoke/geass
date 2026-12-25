package dashboard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// notMutations are the words that a dispatcher of writes knows and that change nothing: they send a browser to a page.
var notMutations = []string{"edit", "settings", "logs", "metrics", "deployments", "variables", "console", "networking", "runtime", "source", "edge"}

// A route that changes something has a name in auditRoutes. This reads the dispatchers in the code, so that a route added to
// one of them and not to auditRoutes fails here. It would still be recorded, as "unlisted".
func TestEveryRouteThatChangesSomethingHasAnAuditName(t *testing.T) {
	functions, constants := dashboardSource(t)
	literal := func(expr ast.Expr) (string, bool) {
		switch expr := expr.(type) {
		case *ast.BasicLit:
			if expr.Kind == token.STRING {
				value, err := strconv.Unquote(expr.Value)
				return value, err == nil
			}
		case *ast.Ident:
			value, ok := constants[expr.Name]
			return value, ok
		case *ast.BinaryExpr:
			if name, ok := expr.X.(*ast.Ident); ok && expr.Op == token.ADD {
				return constants[name.Name] + "/", constants[name.Name] != ""
			}
		}
		return "", false
	}
	named := func(route string) bool {
		route = strings.TrimPrefix(route, "/")
		_, listed := auditRoutes[route]
		return listed || auditNotRecorded[route]
	}

	families := map[string]string{} // the handler of a family of routes -> what its routes start with
	exact := 0
	ast.Inspect(functions["handleAPIMutation"], func(node ast.Node) bool {
		clause, ok := node.(*ast.CaseClause)
		if !ok {
			return true
		}
		for _, condition := range clause.List {
			ast.Inspect(condition, func(node ast.Node) bool {
				switch node := node.(type) {
				case *ast.BinaryExpr:
					if node.Op != token.EQL {
						return true
					}
					if route, ok := literal(node.Y); ok {
						exact++
						require.True(t, named(route), "%s changes something: name it in auditRoutes", route)
					}
				case *ast.CallExpr:
					if len(node.Args) != 2 {
						return true
					}
					prefix, ok := literal(node.Args[1])
					require.True(t, ok, "a prefix that this test cannot read")
					handler := clause.Body[0].(*ast.ExprStmt).X.(*ast.CallExpr).Fun.(*ast.SelectorExpr).Sel.Name
					families[handler] = strings.TrimPrefix(prefix, "/")
				}
				return true
			})
		}
		return true
	})
	require.Greater(t, exact, 15)
	require.Greater(t, len(families), 14)
	for route := range fixedSettingsMutations {
		require.True(t, named(route), "%s changes something: name it in auditRoutes", route)
	}

	for handler, prefix := range families {
		require.Contains(t, functions, handler)
		known := map[string]bool{}
		for route := range auditRoutes {
			if rest, ok := strings.CutPrefix(route, prefix); ok {
				for word := range strings.SplitSeq(rest, "/") {
					known[word] = true
				}
			}
		}
		check := func(expr ast.Expr) {
			if value, ok := literal(expr); ok && value != "" {
				for word := range strings.SplitSeq(strings.Trim(strings.TrimPrefix(value, "/"+prefix), "/"), "/") {
					require.True(t, known[word] || slices.Contains(notMutations, word), "%s in %s changes something: name its route in auditRoutes", word, handler)
				}
			}
		}
		ast.Inspect(functions[handler], func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.CaseClause:
				for _, expr := range node.List {
					check(expr)
				}
			case *ast.BinaryExpr:
				if index, ok := node.X.(*ast.IndexExpr); ok && node.Op == token.EQL {
					if list, ok := index.X.(*ast.Ident); ok && list.Name == "parts" {
						check(node.Y)
					}
				}
			}
			return true
		})
	}
}

func dashboardSource(t *testing.T) (functions map[string]*ast.FuncDecl, constants map[string]string) {
	t.Helper()
	paths, err := filepath.Glob("*.go")
	require.NoError(t, err)
	functions, constants = map[string]*ast.FuncDecl{}, map[string]string{}
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		require.NoError(t, err)
		ast.Inspect(file, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncDecl:
				functions[node.Name.Name] = node
			case *ast.ValueSpec:
				for i, name := range node.Names {
					if i < len(node.Values) {
						if value, ok := node.Values[i].(*ast.BasicLit); ok && value.Kind == token.STRING {
							constants[name.Name], _ = strconv.Unquote(value.Value)
						}
					}
				}
			}
			return true
		})
	}
	return functions, constants
}

func TestEveryOperationThatChangesSomethingHasAnAuditName(t *testing.T) {
	seen := 0
	for _, operation := range v1Operations {
		if operation.Method == http.MethodGet || auditNotRecorded[strings.TrimPrefix(operation.Path, "/")] {
			continue
		}
		seen++
		name := auditNameOfOperation(operation)
		require.NotEmpty(t, name, "%s %s", operation.Method, operation.Path)
		require.NotEqual(t, actionUnlisted, name, "%s %s: name its route in auditRoutes", operation.Method, operation.Path)
	}
	require.Greater(t, seen, 60)
}

func TestAuditActions(t *testing.T) {
	for _, tc := range []struct {
		method, path, query, action, kind, target string
	}{
		{"POST", "/api/apps/web/config/set", "", "apps.config.set", "apps", "web"},
		{"POST", "/api/apps/create", "", "apps.create", "apps", ""},
		{"POST", "/api/apps/web/", "", "apps.delete", "apps", "web"},
		{"POST", "/api/apps/web/delete", "", "apps.delete", "apps", "web"},
		{"POST", "/api/projects/p1/settings/save", "", "projects.update", "projects", "p1"},
		{"POST", "/api/orgs/acme/workspaces/dev/delete", "", "orgs.workspaces.delete", "orgs", "acme/dev"},
		{"POST", "/api/settings/addons/logging/save", "", "settings.addons.save", "settings", "logging"},
		{"POST", "/api/databases/main/query", "", "databases.query", "databases", "main"},
		{"POST", "/api/apps/gsw_abc_secret/deploy", "", "apps.deploy", "apps", ""},
		{"POST", "/api/not/there/yet", "", "unlisted", "", ""},
		{"DELETE", "/something", "", "unlisted", "", ""},
		{"POST", "/api/auth/token", "", "", "", ""},
		{"GET", "/api/v1/databases/main/connection", "reveal=true", "databases.connection.reveal", "databases", "main"},
		{"GET", "/api/v1/databases/main/connection", "reveal=1", "databases.connection.reveal", "databases", "main"},
		{"GET", "/api/v1/databases/main/connection", "", "", "", ""},
		{"GET", "/api/apps/web/console/ws", "session=s", "apps.console.open", "apps", "web"},
		{"GET", "/api/v1/audit-records/export", "", "audit-records.export", "audit-records", ""},
		{"GET", "/api/bootstrap", "", "", "", ""},
		{"GET", "/projects", "", "", "", ""},
	} {
		query, err := url.ParseQuery(tc.query)
		require.NoError(t, err)
		action := auditActionOf(tc.method, tc.path, query)
		if tc.action == "" {
			require.Nil(t, action, tc.path)
			continue
		}
		require.NotNil(t, action, tc.path)
		kind, target := action.targetOf(&auditEntry{})
		require.Equal(t, []string{tc.action, tc.kind, tc.target}, []string{action.name, kind, target}, tc.path)
	}
}
