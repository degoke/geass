// Command gensdk writes the parts of the Go and TypeScript SDKs that follow from the description of the API: the types,
// and one call for each operation. What is written by hand beside them is the client itself (sdk/go/client.go,
// sdk/typescript/src/client.ts) and the few calls that do more than one request.
//
//	go run ./hack/gensdk           # writes the files
//	go run ./hack/gensdk --check   # fails when they are not current
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func main() {
	check := flag.Bool("check", false, "fail when the files are not current, and write nothing")
	repo := flag.String("repo", ".", "the repository")
	flag.Parse()
	if err := run(*repo, *check); err != nil {
		fmt.Fprintln(os.Stderr, "gensdk:", err)
		os.Exit(1)
	}
}

func run(repo string, check bool) error {
	raw, err := os.ReadFile(filepath.Join(repo, "api/openapi/v1.json"))
	if err != nil {
		return err
	}
	api, err := readAPI(raw)
	if err != nil {
		return err
	}
	goFile, err := api.golang()
	if err != nil {
		return err
	}
	for path, content := range map[string][]byte{
		"sdk/go/api.gen.go":             goFile,
		"sdk/typescript/src/api.gen.ts": api.typescript(),
	} {
		path = filepath.Join(repo, path)
		if !check {
			if err := os.WriteFile(path, content, 0o644); err != nil {
				return err
			}
			continue
		}
		if kept, err := os.ReadFile(path); err != nil || !bytes.Equal(kept, content) {
			return fmt.Errorf("%s is not current: run make api-docs", path)
		}
	}
	return nil
}

// schema is the part of JSON Schema that the description uses.
type schema struct {
	Type        string             `json:"type"`
	Format      string             `json:"format"`
	Description string             `json:"description"`
	Ref         string             `json:"$ref"`
	AllOf       []*schema          `json:"allOf"`
	Items       *schema            `json:"items"`
	Properties  map[string]*schema `json:"properties"`
	Required    []string           `json:"required"`
	Nullable    bool               `json:"nullable"`
	// Additional is true, or the schema of the values.
	Additional json.RawMessage `json:"additionalProperties"`
}

func (s *schema) ref() string {
	if len(s.AllOf) == 1 {
		return s.AllOf[0].ref()
	}
	return s.Ref[strings.LastIndex(s.Ref, "/")+1:]
}

// values is the schema of a map's values, or nil when they can be anything.
func (s *schema) values() *schema {
	var out schema
	if len(s.Additional) == 0 || json.Unmarshal(s.Additional, &out) != nil || (out.Type == "" && out.ref() == "") {
		return nil
	}
	return &out
}

type content map[string]struct {
	Schema *schema `json:"schema"`
}

type operationDoc struct {
	Summary    string `json:"summary"`
	Scope      string `json:"x-scope"`
	Parameters []struct {
		Name        string  `json:"name"`
		In          string  `json:"in"`
		Required    bool    `json:"required"`
		Description string  `json:"description"`
		Schema      *schema `json:"schema"`
	} `json:"parameters"`
	RequestBody struct {
		Content content `json:"content"`
	} `json:"requestBody"`
	Responses map[string]struct {
		Content content `json:"content"`
	} `json:"responses"`
}

type field struct {
	name     string
	schema   *schema
	required bool
}

// operation is one call of the SDKs.
type operation struct {
	call
	method, path, summary, scope string
	// params are the path's parts that the caller gives, in order.
	params []string
	query  []field
	body   []field
	// open is whether the body takes fields that the description does not name.
	open bool
	// confirms is whether the request has to repeat the name of what it deletes.
	confirms bool
	reply    string
	stream   bool
}

type api struct {
	types      map[string]*schema
	operations []operation
}

func readAPI(raw []byte) (*api, error) {
	var doc struct {
		Paths      map[string]map[string]operationDoc `json:"paths"`
		Components struct {
			Schemas map[string]*schema `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	out := &api{types: doc.Components.Schemas}
	delete(out.types, "Error")
	unused := maps.Clone(calls)
	for _, path := range slices.Sorted(maps.Keys(doc.Paths)) {
		for _, method := range slices.Sorted(maps.Keys(doc.Paths[path])) {
			key := strings.ToUpper(method) + " " + path
			if slices.Contains(leftOut, key) {
				continue
			}
			named, ok := calls[key]
			if !ok {
				return nil, fmt.Errorf("%s has no name in the SDKs: add it to hack/gensdk/calls.go", key)
			}
			delete(unused, key)
			out.operations = append(out.operations, readOperation(named, strings.ToUpper(method), path, doc.Paths[path][method]))
		}
	}
	for key := range unused {
		return nil, fmt.Errorf("%s is in hack/gensdk/calls.go and not in the API", key)
	}
	slices.SortStableFunc(out.operations, func(a, b operation) int { return strings.Compare(a.service, b.service) })
	return out, nil
}

func readOperation(named call, method, path string, doc operationDoc) operation {
	op := operation{call: named, method: method, path: path, summary: doc.Summary, scope: doc.Scope}
	if body, ok := doc.RequestBody.Content["application/json"]; ok {
		op.open = len(body.Schema.Additional) > 0
		for _, name := range slices.Sorted(maps.Keys(body.Schema.Properties)) {
			if name == "confirmName" {
				op.confirms = true
				continue
			}
			op.body = append(op.body, field{name, body.Schema.Properties[name], slices.Contains(body.Schema.Required, name)})
		}
	}
	for _, p := range doc.Parameters {
		if p.In == "path" {
			op.params = append(op.params, p.Name)
			continue
		}
		// What can be said in both places is said in the body.
		if !slices.ContainsFunc(op.body, func(f field) bool { return f.name == p.Name }) {
			p.Schema.Description = p.Description
			op.query = append(op.query, field{p.Name, p.Schema, p.Required})
		}
	}
	for status, response := range doc.Responses {
		if !strings.HasPrefix(status, "2") {
			continue
		}
		for kind, body := range response.Content {
			op.stream = kind == "text/event-stream"
			op.reply = body.Schema.ref()
		}
	}
	return op
}

// about is the comment of an operation.
func (o operation) about() string {
	text := strings.TrimSuffix(o.summary, ".") + "."
	if o.scope != "" {
		text += " Scope: " + o.scope + "."
	}
	return text
}

func words(text string) string { return strings.Join(strings.Fields(text), " ") }

// paramsType is the type of what the caller can say, such as AppUpdateParams.
func (o operation) paramsType() string {
	return upperFirst(strings.TrimSuffix(o.service, "s")) + upperFirst(o.name) + "Params"
}

func upperFirst(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func lowerFirst(s string) string { return strings.ToLower(s[:1]) + s[1:] }
