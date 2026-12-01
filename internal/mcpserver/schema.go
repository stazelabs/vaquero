package mcpserver

import (
	"encoding/json"
	"reflect"
	"strings"
)

// schemaOf is the input schema of a tool's argument type, inferred as the
// SDK infers it (a pointer or slice also takes null; a field without
// omitempty is required; no other properties; the jsonschema tag is the
// description), plus an enum from an `enum:"a,b"` tag, which the SDK's
// inference doesn't read. Only argument types with enums need it.
func schemaOf[T any]() json.RawMessage {
	b, err := json.Marshal(schemaFor(reflect.TypeFor[T]()))
	if err != nil {
		panic("mcpserver: schema: " + err.Error())
	}
	return b
}

func schemaFor(t reflect.Type) map[string]any {
	null := false
	for t.Kind() == reflect.Pointer {
		null, t = true, t.Elem()
	}
	s := map[string]any{}
	typ := ""
	switch t.Kind() {
	case reflect.Bool:
		typ = "boolean"
	case reflect.Int, reflect.Int64:
		typ = "integer"
	case reflect.String:
		typ = "string"
	case reflect.Slice:
		null = true
		typ = "array"
		s["items"] = schemaFor(t.Elem())
	case reflect.Struct:
		typ = "object"
		props := map[string]any{}
		var required []string
		for _, f := range reflect.VisibleFields(t) {
			if f.Anonymous || !f.IsExported() {
				continue
			}
			name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "-" {
				continue
			}
			if name == "" {
				name = f.Name
			}
			p := schemaFor(f.Type)
			if d := f.Tag.Get("jsonschema"); d != "" {
				p["description"] = d
			}
			if e := f.Tag.Get("enum"); e != "" {
				p["enum"] = strings.Split(e, ",")
			}
			props[name] = p
			if !strings.Contains(opts, "omitempty") {
				required = append(required, name)
			}
		}
		s["properties"] = props
		if len(required) > 0 {
			s["required"] = required
		}
		s["additionalProperties"] = false
	default:
		panic("mcpserver: schema: unsupported kind " + t.Kind().String())
	}
	if null {
		s["type"] = []string{"null", typ}
	} else {
		s["type"] = typ
	}
	return s
}
