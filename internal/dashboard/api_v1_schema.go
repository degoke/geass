package dashboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/audit"
	"github.com/degoke/geass/pkg/projectbundle"
	"github.com/degoke/geass/pkg/templates"
)

// v1SchemaNames are the public names of types whose Go name is not one: those that belong to other packages or to the
// dashboard's own routes. Every other type is named after itself, without the v1 in front.
var v1SchemaNames = map[reflect.Type]string{
	reflect.TypeFor[apiTokenView]():                    "Token",
	reflect.TypeFor[dashboardUserView]():               "User",
	reflect.TypeFor[v1Users]():                         "UserList",
	reflect.TypeFor[addonView]():                       "Addon",
	reflect.TypeFor[addonSettings]():                   "Addons",
	reflect.TypeFor[serverView]():                      "Server",
	reflect.TypeFor[v1ConnectionDetails]():             "DatabaseConnection",
	reflect.TypeFor[v1Connection]():                    "CloudConnection",
	reflect.TypeFor[audit.Record]():                    "AuditRecord",
	reflect.TypeFor[v1VersionReply]():                  "Version",
	reflect.TypeFor[v1AppStatusReply]():                "AppStatus",
	reflect.TypeFor[v1Resources]():                     "ResourceAmounts",
	reflect.TypeFor[v1Amounts]():                       "Amounts",
	reflect.TypeFor[geassv1alpha1.GeassNodePoolSize](): "PoolSize",
	reflect.TypeFor[templates.Resource]():              "TemplateItem",
	reflect.TypeFor[templates.Size]():                  "TemplateSize",
	reflect.TypeFor[templates.Trigger]():               "TemplateTrigger",
	reflect.TypeFor[templates.Variable]():              "TemplateVariable",
	reflect.TypeFor[templates.Reference]():             "TemplateReference",
	reflect.TypeFor[projectbundle.Manifest]():          "ProjectBundle",
	reflect.TypeFor[projectbundle.Entry]():             "BundleEntry",
	reflect.TypeFor[projectbundle.Item]():              "BundleItem",
	reflect.TypeFor[projectbundle.DataNote]():          "BundleData",
	reflect.TypeFor[projectbundle.Plan]():              "ImportPlan",
	reflect.TypeFor[projectbundle.Finding]():           "ImportFinding",
	reflect.TypeFor[projectbundle.Planned]():           "PlannedResource",
	reflect.TypeFor[v1ImportReply]():                   "ProjectImport",
	reflect.TypeFor[DashboardStreamEvent]():            "ChangeEvent",
	reflect.TypeFor[createdResource]():                 "CreatedResource",
}

// v1Schemas collects the named schemas that the OpenAPI document's answers refer to.
type v1Schemas struct {
	byName map[string]any
	types  map[string]reflect.Type
}

func newV1Schemas() *v1Schemas {
	return &v1Schemas{byName: map[string]any{}, types: map[string]reflect.Type{}}
}

func v1SchemaName(t reflect.Type) string {
	if name, ok := v1SchemaNames[t]; ok {
		return name
	}
	name := t.Name()
	if strings.HasPrefix(name, "v1Items[") {
		items, _ := t.FieldByName("Items")
		return v1SchemaName(items.Type.Elem()) + "List"
	}
	name = strings.TrimPrefix(name, "v1")
	return strings.ToUpper(name[:1]) + name[1:]
}

// of is the schema of a type: a reference for a struct, whose own schema is added to the document.
func (s *v1Schemas) of(t reflect.Type) map[string]any {
	switch t {
	case reflect.TypeFor[time.Time]():
		return map[string]any{schemaType: jsonString, "format": "date-time"}
	case reflect.TypeFor[v1Free]():
		return map[string]any{schemaType: jsonObject, "additionalProperties": true}
	}
	switch t.Kind() {
	case reflect.Pointer:
		return s.of(t.Elem())
	case reflect.String:
		return map[string]any{schemaType: jsonString}
	case reflect.Bool:
		return map[string]any{schemaType: jsonBoolean}
	case reflect.Int32, reflect.Int:
		return map[string]any{schemaType: jsonInteger, "format": "int32"}
	case reflect.Int64:
		return map[string]any{schemaType: jsonInteger, "format": "int64"}
	case reflect.Float64:
		return map[string]any{schemaType: "number", "format": "double"}
	case reflect.Slice:
		return map[string]any{schemaType: jsonArray, "items": s.of(t.Elem())}
	case reflect.Map:
		return map[string]any{schemaType: jsonObject, "additionalProperties": s.of(t.Elem())}
	case reflect.Struct:
		name := v1SchemaName(t)
		if known, ok := s.types[name]; ok && known != t {
			panic(fmt.Sprintf("two types are named %s in the API description: %s and %s", name, known, t))
		} else if !ok {
			s.types[name] = t
			s.byName[name] = s.object(t)
		}
		return map[string]any{"$ref": "#/components/schemas/" + name}
	}
	panic(fmt.Sprintf("%s cannot be described in the API description", t))
}

func (s *v1Schemas) object(t reflect.Type) map[string]any {
	properties, required := map[string]any{}, []string{}
	for _, field := range v1JSONFields(t) {
		schema := s.of(field.Type)
		// A reference takes no other key beside it in OpenAPI 3.0, so what describes the field wraps it.
		if doc, isRef := field.Doc, schema["$ref"] != nil; isRef && (doc != "" || field.Nullable) {
			schema = map[string]any{"allOf": []any{schema}}
		}
		if field.Doc != "" {
			schema[schemaDescription] = field.Doc
		}
		if field.Nullable {
			schema["nullable"] = true
		}
		properties[field.Name] = schema
		if !field.Optional {
			required = append(required, field.Name)
		}
	}
	out := map[string]any{schemaType: jsonObject, "properties": properties}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}

type v1JSONField struct {
	Name     string
	Type     reflect.Type
	Doc      string
	Optional bool
	// Nullable is a field that is always sent and can be null.
	Nullable bool
}

// The words of a schema that are said often.
const (
	schemaType        = "type"
	schemaDescription = "description"
	formPassword      = "password"
	formDatabase      = "database"
)

func v1JSONFields(t reflect.Type) []v1JSONField {
	var fields []v1JSONField
	for field := range t.Fields() {
		name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
		if field.Anonymous && name == "" {
			fields = append(fields, v1JSONFields(field.Type)...)
			continue
		}
		if !field.IsExported() || name == "-" {
			continue
		}
		optional := strings.Contains(options, "omitempty") || strings.Contains(options, "omitzero")
		fields = append(fields, v1JSONField{
			Name: name, Type: field.Type, Doc: field.Tag.Get("doc"), Optional: optional,
			Nullable: !optional && field.Type.Kind() == reflect.Pointer,
		})
	}
	return fields
}

// v1NotInReplies are fields that the dashboard's own routes answer with and that are only for its pages.
var v1NotInReplies = map[string]bool{"button": true}

// v1ReplyProblem, when a test sets it, is told of an answer that does not fit what its operation declares.
var v1ReplyProblem func(operation string, err error)

// v1ProjectReply rebuilds an answer from the type its operation declares, so that a field that is not declared is never
// sent, whatever the handler wrote.
func v1ProjectReply(operation *v1Operation, body []byte) ([]byte, error) {
	value := reflect.New(reflect.TypeOf(operation.contract().Reply))
	if v1ReplyProblem != nil {
		if err := v1StrictReply(operation, body); err != nil {
			v1ReplyProblem(operation.Method+" "+operation.Path, err)
		}
	}
	if err := json.Unmarshal(body, value.Interface()); err != nil {
		return nil, err
	}
	fillEmpty(value.Elem())
	out, err := json.Marshal(value.Interface())
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// fillEmpty makes a list or map that is always sent an empty one and not null, which programs trip over.
func fillEmpty(value reflect.Value) {
	switch value.Kind() {
	case reflect.Pointer:
		if !value.IsNil() {
			fillEmpty(value.Elem())
		}
	case reflect.Slice:
		if value.IsNil() && value.CanSet() {
			value.Set(reflect.MakeSlice(value.Type(), 0, 0))
		}
		for i := range value.Len() {
			fillEmpty(value.Index(i))
		}
	case reflect.Map:
		if value.IsNil() && value.CanSet() {
			value.Set(reflect.MakeMap(value.Type()))
		}
	case reflect.Struct:
		if value.Type() == reflect.TypeFor[time.Time]() {
			return
		}
		for i := range value.NumField() {
			if value.Type().Field(i).IsExported() || value.Type().Field(i).Anonymous {
				fillEmpty(value.Field(i))
			}
		}
	}
}

// v1StrictReply is whether an answer has only the fields its type declares, and all of those that are always sent.
func v1StrictReply(operation *v1Operation, body []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var raw any
	if err := decoder.Decode(&raw); err != nil {
		return err
	}
	return v1Fits(raw, reflect.TypeOf(operation.contract().Reply), "")
}

func v1Fits(raw any, t reflect.Type, at string) error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if raw == nil {
		return nil
	}
	switch {
	case t == reflect.TypeFor[time.Time]() || t == reflect.TypeFor[v1Free]():
		return nil
	case t.Kind() == reflect.Slice:
		list, ok := raw.([]any)
		if !ok {
			return fmt.Errorf("%s is %T and not a list", at, raw)
		}
		for i, item := range list {
			if err := v1Fits(item, t.Elem(), fmt.Sprintf("%s[%d]", at, i)); err != nil {
				return err
			}
		}
	case t.Kind() == reflect.Map:
		object, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("%s is %T and not an object", at, raw)
		}
		for key, item := range object {
			if err := v1Fits(item, t.Elem(), at+"."+key); err != nil {
				return err
			}
		}
	case t.Kind() == reflect.Struct:
		object, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("%s is %T and not an object", at, raw)
		}
		known := map[string]bool{}
		for _, field := range v1JSONFields(t) {
			known[field.Name] = true
			item, sent := object[field.Name]
			if !sent && !field.Optional {
				return fmt.Errorf("%s.%s is always sent, and is missing", at, field.Name)
			}
			if err := v1Fits(item, field.Type, at+"."+field.Name); err != nil {
				return err
			}
		}
		for key := range object {
			if !known[key] && !v1NotInReplies[key] {
				return fmt.Errorf("%s.%s is sent and not declared", at, key)
			}
		}
	}
	return nil
}
