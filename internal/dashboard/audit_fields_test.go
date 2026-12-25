package dashboard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var formHelpers = regexp.MustCompile(`^(FormValue|PostFormValue|firstFormValue|intFromForm|form(Int|Bool|Flag|FlagSet|HasValue|NonEmpty))$`)

// A record names the fields that were sent, of those Geass has. A field that a handler reads and this list lacks would be
// said to be "(other)".
func TestEveryFormFieldIsNamedInARecord(t *testing.T) {
	paths, err := filepath.Glob("*.go")
	require.NoError(t, err)
	var files []*ast.File
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		require.NoError(t, err)
		files = append(files, file)
	}
	constants := map[string]string{}
	for _, file := range files {
		ast.Inspect(file, func(node ast.Node) bool {
			if spec, ok := node.(*ast.ValueSpec); ok {
				for i, name := range spec.Names {
					if i < len(spec.Values) {
						if literal, ok := spec.Values[i].(*ast.BasicLit); ok && literal.Kind == token.STRING {
							constants[name.Name], _ = strconv.Unquote(literal.Value)
						}
					}
				}
			}
			return true
		})
	}
	found := map[string]bool{}
	for _, file := range files {
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			name := ""
			switch function := call.Fun.(type) {
			case *ast.SelectorExpr:
				name = function.Sel.Name
			case *ast.Ident:
				name = function.Name
			}
			if !formHelpers.MatchString(name) {
				return true
			}
			for _, arg := range call.Args {
				switch arg := arg.(type) {
				case *ast.BasicLit:
					if arg.Kind == token.STRING {
						field, _ := strconv.Unquote(arg.Value)
						found[field] = true
					}
				case *ast.Ident:
					if field, ok := constants[arg.Name]; ok {
						found[field] = true
					}
				}
			}
			return true
		})
	}
	require.Greater(t, len(found), 150, "the fields are found in the code")
	for _, operation := range v1Operations {
		for _, field := range operation.Fields {
			found[field.Name] = true
		}
	}
	var missing []string
	for field := range found {
		if field != "" && !auditFieldNames[field] && !auditFieldsLeftOut[field] {
			missing = append(missing, field)
		}
	}
	slices.Sort(missing)
	require.Empty(t, missing, "add these to auditFieldNames")
}
