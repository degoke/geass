// Package apicompat finds the changes to the Geass API that would break a program written for an earlier release.
//
// A program sends requests and reads answers, so the two are held to opposite rules. What a request may say can only
// grow: a field stays, keeps its type, and does not become required. What an answer says can only grow too: a field that
// was promised stays, keeps its type, and is not made optional. A new operation, a new optional field of a request and a
// new field of an answer break nobody.
package apicompat

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Document is an OpenAPI description, as JSON decodes it.
type Document map[string]any

// Parse reads a description.
func Parse(raw []byte) (Document, error) {
	var doc Document
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("read the API description: %w", err)
	}
	if len(object(doc["paths"])) == 0 {
		return nil, fmt.Errorf("the API description has no operations")
	}
	return doc, nil
}

// The rules a change can break.
const (
	RuleOperationRemoved   = "operation-removed"
	RuleScopeChanged       = "scope-changed"
	RuleRequestRemoved     = "request-field-removed"
	RuleRequestType        = "request-type-changed"
	RuleRequestRequired    = "request-field-required"
	RuleReplyStatus        = "reply-status-changed"
	RuleReplyRemoved       = "reply-field-removed"
	RuleReplyType          = "reply-type-changed"
	RuleReplyOptional      = "reply-field-optional"
	RuleRequestClosed      = "request-closed"
	RuleRequestEnumSmaller = "request-enum-restricted"
)

// Violation is one change that breaks programs.
type Violation struct {
	// Operation is the method and path, such as "GET /apps/{name}".
	Operation string
	// Path is the field, such as "items[].name". It is empty for the operation as a whole.
	Path   string
	Rule   string
	Detail string
}

func (v Violation) String() string {
	at := v.Operation
	if v.Path != "" {
		at += " " + v.Path
	}
	return fmt.Sprintf("%s: %s [%s]", at, v.Detail, v.Rule)
}

var methods = []string{"get", "post", "put", "patch", "delete", "head"}

// Compare lists what in the current description would break a program written for the base.
func Compare(base, current Document) []Violation {
	c := &comparison{base: base, current: current}
	paths := object(base["paths"])
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		for _, method := range methods {
			before, ok := object(paths[path])[method]
			if !ok {
				continue
			}
			c.operation = strings.ToUpper(method) + " " + path
			after, ok := object(object(current["paths"])[path])[method]
			if !ok {
				c.add("", RuleOperationRemoved, "the operation is gone")
				continue
			}
			c.compareOperation(object(before), object(after))
		}
	}
	return c.violations
}

type comparison struct {
	base, current Document
	operation     string
	violations    []Violation
}

func (c *comparison) add(path, rule, detail string, args ...any) {
	c.violations = append(c.violations, Violation{Operation: c.operation, Path: path, Rule: rule, Detail: fmt.Sprintf(detail, args...)})
}

func (c *comparison) compareOperation(before, after map[string]any) {
	// A token that has the scope today keeps working only while the operation asks for the same one, or for none.
	if was, is := text(before["x-scope"]), text(after["x-scope"]); was != is && is != "" {
		c.add("", RuleScopeChanged, "it needed the scope %q and needs %q", was, is)
	}
	c.compareParameters(before, after)

	oldBody, newBody := bodySchema(before), bodySchema(after)
	switch {
	case oldBody == nil && newBody != nil:
		for _, name := range textList(newBody["required"]) {
			c.add(name, RuleRequestRequired, "a request has to say it now")
		}
	case oldBody != nil && newBody == nil:
		c.add("", RuleRequestRemoved, "it takes no body any more")
	case oldBody != nil:
		c.request("", oldBody, newBody, nil)
	}

	oldStatus, oldReply := success(before)
	newStatus, newReply := success(after)
	if oldStatus != newStatus {
		c.add("", RuleReplyStatus, "it answered %s and answers %s", oldStatus, newStatus)
	}
	if oldReply != nil {
		if newReply == nil {
			c.add("", RuleReplyRemoved, "the answer has no described body any more")
			return
		}
		c.reply("", oldReply, newReply, nil)
	}
}

func (c *comparison) compareParameters(before, after map[string]any) {
	parameters := func(operation map[string]any) map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, p := range list(operation["parameters"]) {
			if p := object(p); text(p["in"]) == "query" {
				out[text(p["name"])] = p
			}
		}
		return out
	}
	old, now := parameters(before), parameters(after)
	for _, name := range slices.Sorted(maps.Keys(old)) {
		found, ok := now[name]
		if !ok {
			c.add("?"+name, RuleRequestRemoved, "the query parameter is gone")
			continue
		}
		c.request("?"+name, object(old[name]["schema"]), object(found["schema"]), nil)
		if found["required"] == true && old[name]["required"] != true {
			c.add("?"+name, RuleRequestRequired, "a request has to say it now")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(now)) {
		if _, ok := old[name]; !ok && now[name]["required"] == true {
			c.add("?"+name, RuleRequestRequired, "a request has to say it now")
		}
	}
}

func (c *comparison) request(path string, before, after map[string]any, seen []string) {
	before, after, seen, done := c.resolve(before, after, seen)
	if done {
		return
	}
	if !sameType(before, after) {
		c.add(path, RuleRequestType, "it was %s and is %s", typeOf(before), typeOf(after))
		return
	}
	if allowed := list(after["enum"]); len(allowed) > 0 {
		was := list(before["enum"])
		if len(was) == 0 {
			c.add(path, RuleRequestEnumSmaller, "any value was taken, and now only some are")
		}
		for _, value := range was {
			if !slices.Contains(allowed, value) {
				c.add(path, RuleRequestEnumSmaller, "%v is not taken any more", value)
			}
		}
	}
	if before["additionalProperties"] != nil && after["additionalProperties"] == nil {
		c.add(path, RuleRequestClosed, "it took any field, and does not any more")
	}
	if items := object(before["items"]); items != nil {
		c.request(path+"[]", items, object(after["items"]), seen)
	}
	old, now := object(before["properties"]), object(after["properties"])
	for _, name := range slices.Sorted(maps.Keys(old)) {
		if _, ok := now[name]; !ok {
			c.add(join(path, name), RuleRequestRemoved, "the field is gone")
			continue
		}
		c.request(join(path, name), object(old[name]), object(now[name]), seen)
	}
	wasRequired := textList(before["required"])
	for _, name := range textList(after["required"]) {
		if !slices.Contains(wasRequired, name) {
			c.add(join(path, name), RuleRequestRequired, "a request has to say it now")
		}
	}
}

func (c *comparison) reply(path string, before, after map[string]any, seen []string) {
	before, after, seen, done := c.resolve(before, after, seen)
	if done {
		return
	}
	if !sameType(before, after) {
		c.add(path, RuleReplyType, "it was %s and is %s", typeOf(before), typeOf(after))
		return
	}
	if items := object(before["items"]); items != nil {
		c.reply(path+"[]", items, object(after["items"]), seen)
	}
	if values := object(before["additionalProperties"]); values != nil {
		c.reply(path+"{}", values, object(after["additionalProperties"]), seen)
	}
	old, now := object(before["properties"]), object(after["properties"])
	stillRequired := textList(after["required"])
	required := textList(before["required"])
	for _, name := range slices.Sorted(maps.Keys(old)) {
		at := join(path, name)
		if _, ok := now[name]; !ok {
			c.add(at, RuleReplyRemoved, "the field is gone")
			continue
		}
		if slices.Contains(required, name) && !slices.Contains(stillRequired, name) {
			c.add(at, RuleReplyOptional, "it was always sent, and now it can be missing")
		}
		c.reply(at, object(old[name]), object(now[name]), seen)
	}
}

// resolve follows the references of both sides. done is whether the pair is being compared already, further up: a type
// that holds itself has no end.
func (c *comparison) resolve(before, after map[string]any, seen []string) (_, _ map[string]any, _ []string, done bool) {
	old, oldName := deref(c.base, before)
	now, newName := deref(c.current, after)
	if oldName == "" && newName == "" {
		return old, now, seen, false
	}
	pair := oldName + "=" + newName
	return old, now, append(slices.Clip(seen), pair), slices.Contains(seen, pair)
}

func deref(doc Document, schema map[string]any) (map[string]any, string) {
	// A reference with something said beside it is wrapped in an allOf of one.
	if all := list(schema["allOf"]); len(all) == 1 {
		schema = object(all[0])
	}
	ref := text(schema["$ref"])
	if ref == "" {
		return schema, ""
	}
	name := ref[strings.LastIndex(ref, "/")+1:]
	return object(object(object(doc["components"])["schemas"])[name]), name
}

func sameType(before, after map[string]any) bool {
	return typeOf(before) == typeOf(after) && before["nullable"] == after["nullable"]
}

func typeOf(schema map[string]any) string {
	kind := cmp.Or(text(schema["type"]), "anything")
	if format := text(schema["format"]); format != "" {
		kind += " (" + format + ")"
	}
	return kind
}

func success(operation map[string]any) (status string, schema map[string]any) {
	responses := object(operation["responses"])
	for _, code := range slices.Sorted(maps.Keys(responses)) {
		if strings.HasPrefix(code, "2") {
			return code, contentSchema(object(responses[code]))
		}
	}
	return "nothing", nil
}

func bodySchema(operation map[string]any) map[string]any {
	return contentSchema(object(operation["requestBody"]))
}

func contentSchema(holder map[string]any) map[string]any {
	return object(object(object(holder["content"])["application/json"])["schema"])
}

func join(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

func object(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}

func text(v any) string {
	s, _ := v.(string)
	return s
}

func textList(v any) []string {
	items := list(v)
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, text(item))
	}
	return out
}
