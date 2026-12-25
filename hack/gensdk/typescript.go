package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

func tsType(s *schema) string {
	base := func() string {
		if ref := s.ref(); ref != "" {
			return ref
		}
		switch s.Type {
		case "string":
			return "string"
		case "integer", "number":
			return "number"
		case "boolean":
			return "boolean"
		case "array":
			return "Array<" + tsType(s.Items) + ">"
		case "object":
			if values := s.values(); values != nil {
				return "Record<string, " + tsType(values) + ">"
			}
			return "Record<string, unknown>"
		}
		return "unknown"
	}()
	if s.Nullable {
		return base + " | null"
	}
	return base
}

func tsInterface(out *strings.Builder, name, about string, fields []field, open bool) {
	fmt.Fprintf(out, "/** %s */\nexport interface %s {\n", words(about), name)
	for _, f := range fields {
		about := words(f.schema.Description)
		if f.schema.Format == "date-time" {
			about = strings.TrimPrefix(about+". An ISO 8601 time", ". ")
		}
		if about != "" {
			fmt.Fprintf(out, "  /** %s */\n", strings.ReplaceAll(about, "*/", "*\\/"))
		}
		mark := "?"
		if f.required {
			mark = ""
		}
		fmt.Fprintf(out, "  %s%s: %s;\n", f.name, mark, tsType(f.schema))
	}
	if open {
		out.WriteString("  /** More fields, such as the provider's own settings. */\n  [field: string]: unknown;\n")
	}
	out.WriteString("}\n\n")
}

func (a *api) typescript() []byte {
	out := &strings.Builder{}
	fmt.Fprintf(out, "// %s\n\nimport type { RequestOptions, Transport } from \"./transport.js\";\n\n", generatedNotice)
	for _, name := range slices.Sorted(maps.Keys(a.types)) {
		s := a.types[name]
		about := s.Description
		if about == "" {
			about = "Part of what the API answers."
		}
		tsInterface(out, name, about, fieldsOf(s), false)
	}
	for _, op := range a.operations {
		if fields := append(slices.Clone(op.query), op.body...); len(fields) > 0 || op.open {
			tsInterface(out, op.paramsType(), "What `"+strings.TrimPrefix(op.service+"."+op.name, ".")+"` can be told.", fields, op.open)
		}
	}
	for _, service := range append([]string{""}, a.services()...) {
		name, about := "RootApi", "The calls that are on the client itself."
		if service != "" {
			name, about = upperFirst(service)+"Api", "The calls about "+spaced(service)+"."
		}
		fmt.Fprintf(out, "/** %s */\nexport class %s {\n  constructor(protected readonly transport: Transport) {}\n", about, name)
		for _, op := range a.operations {
			if op.service == service {
				op.typescript(out)
			}
		}
		out.WriteString("}\n\n")
	}
	return []byte(strings.TrimSpace(out.String()) + "\n")
}

func (o operation) typescript(out *strings.Builder) {
	var arguments []string
	for _, p := range o.params {
		arguments = append(arguments, p+": string")
	}
	fields := append(slices.Clone(o.query), o.body...)
	request := ""
	if len(fields) > 0 || o.open {
		optional := " = {}"
		if slices.ContainsFunc(fields, func(f field) bool { return f.required }) {
			optional = ""
		}
		arguments = append(arguments, "params: "+o.paramsType()+optional)
		request = "body: params"
		if len(o.query) > 0 {
			request = "query: params"
		}
	}
	if o.confirms {
		request = "body: { confirmName: " + o.params[0] + " }"
	}
	arguments = append(arguments, "options?: RequestOptions")
	path := o.path
	for _, p := range o.params {
		path = strings.ReplaceAll(path, "{"+p+"}", "${encodeURIComponent("+p+")}")
	}
	visibility := ""
	if o.inner {
		visibility = "protected "
	}
	fmt.Fprintf(out, "\n  /** %s */\n", words(o.about()))
	if o.stream {
		fmt.Fprintf(out, "  %s%s(%s): AsyncGenerator<%s, void, undefined> {\n    return this.transport.stream<%s>(`%s`, { %s }, options);\n  }\n", visibility, o.name, strings.Join(arguments, ", "), o.reply, o.reply, path, request)
		return
	}
	fmt.Fprintf(out, "  %s%s(%s): Promise<%s> {\n    return this.transport.request<%s>(%q, `%s`, { %s }, options);\n  }\n", visibility, o.name, strings.Join(arguments, ", "), o.reply, o.reply, o.method, path, request)
}
