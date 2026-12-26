package apidocgen

import (
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// schemaBuilder reflects Go DTO types into OpenAPI 3.1 component schemas.
// Named structs (including generic instantiations) become reusable component
// schemas; anonymous structs and composite types are inlined.
type schemaBuilder struct {
	schemas map[string]map[string]any
	byType  map[reflect.Type]string
	names   map[string]reflect.Type
}

func newSchemaBuilder() *schemaBuilder {
	return &schemaBuilder{
		schemas: map[string]map[string]any{},
		byType:  map[reflect.Type]string{},
		names:   map[string]reflect.Type{},
	}
}

var timeType = reflect.TypeOf(time.Time{})

// schemaForType returns an OpenAPI JSON Schema for the Go type t.
func (b *schemaBuilder) schemaForType(t reflect.Type) map[string]any {
	if t == nil {
		return map[string]any{}
	}
	if t == timeType {
		return map[string]any{"type": "string", "format": "date-time"}
	}
	switch t.Kind() {
	case reflect.Pointer:
		return nullableSchema(b.schemaForType(t.Elem()))
	case reflect.Interface:
		return map[string]any{}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int64, reflect.Uint, reflect.Uint64:
		return map[string]any{"type": "integer", "format": "int64"}
	case reflect.Int32, reflect.Uint32:
		return map[string]any{"type": "integer", "format": "int32"}
	case reflect.Int8, reflect.Int16, reflect.Uint8, reflect.Uint16:
		return map[string]any{"type": "integer"}
	case reflect.Float32:
		return map[string]any{"type": "number", "format": "float"}
	case reflect.Float64:
		return map[string]any{"type": "number", "format": "double"}
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Slice, reflect.Array:
		// encoding/json encodes byte slices as base64 strings.
		if t.Elem().Kind() == reflect.Uint8 {
			return map[string]any{"type": "string", "format": "byte"}
		}
		return map[string]any{"type": "array", "items": b.schemaForType(t.Elem())}
	case reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": b.schemaForType(t.Elem())}
	case reflect.Struct:
		if t.Name() != "" {
			return b.componentRef(t)
		}
		return b.structSchema(t)
	default:
		// Channels, funcs and unsafe pointers have no JSON representation.
		return map[string]any{}
	}
}

func (b *schemaBuilder) componentRef(t reflect.Type) map[string]any {
	if name, ok := b.byType[t]; ok {
		return map[string]any{"$ref": "#/components/schemas/" + name}
	}
	name := b.allocateName(t)
	b.byType[t] = name
	// Reserve the name before recursing so self-referential types terminate.
	b.schemas[name] = map[string]any{}
	b.schemas[name] = b.structSchema(t)
	return map[string]any{"$ref": "#/components/schemas/" + name}
}

func (b *schemaBuilder) allocateName(t reflect.Type) string {
	base := componentBaseName(t)
	if base == "" {
		base = "Object"
	}
	name := base
	for i := 2; ; i++ {
		existing, ok := b.names[name]
		if !ok || existing == t {
			b.names[name] = t
			return name
		}
		name = base + "_" + strconv.Itoa(i)
	}
}

// componentBaseName turns a named struct type into a friendly schema name.
// Generic instantiations include their type arguments, for example
// Paginated[apiv1.Song] becomes Paginated_Song.
func componentBaseName(t reflect.Type) string {
	name := t.Name()
	if name == "" {
		return "Object"
	}
	if idx := strings.IndexByte(name, '['); idx >= 0 {
		base := name[:idx]
		inner := strings.TrimSuffix(name[idx+1:], "]")
		args := splitTopLevel(inner, ',')
		out := []string{sanitizeSchemaPart(base)}
		for _, arg := range args {
			out = append(out, friendlyTypeArg(arg))
		}
		return strings.Join(out, "_")
	}
	return sanitizeSchemaPart(name)
}

func friendlyTypeArg(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "Any"
	}
	if strings.HasPrefix(s, "*") {
		return "Ptr" + friendlyTypeArg(s[1:])
	}
	if strings.HasPrefix(s, "[]") {
		return "Slice" + friendlyTypeArg(s[2:])
	}
	if strings.HasPrefix(s, "map[") {
		// Find the bracket that closes the map key.
		depth := 0
		end := -1
		for i := 4; i < len(s); i++ {
			switch s[i] {
			case '[':
				depth++
			case ']':
				if depth == 0 {
					end = i
				} else {
					depth--
				}
			}
			if end >= 0 {
				break
			}
		}
		if end > 4 {
			key := s[4:end]
			val := strings.TrimSpace(s[end+1:])
			return "Map" + friendlyTypeArg(key) + friendlyTypeArg(val)
		}
	}
	if i := strings.LastIndexByte(s, '/'); i >= 0 {
		s = s[i+1:]
	}
	if idx := strings.IndexByte(s, '['); idx >= 0 {
		base := s[:idx]
		if dot := strings.LastIndexByte(base, '.'); dot >= 0 {
			base = base[dot+1:]
		}
		inner := strings.TrimSuffix(s[idx+1:], "]")
		args := splitTopLevel(inner, ',')
		parts := []string{upperFirst(sanitizeSchemaPart(base))}
		for _, arg := range args {
			parts = append(parts, friendlyTypeArg(arg))
		}
		return strings.Join(parts, "_")
	}
	if dot := strings.LastIndexByte(s, '.'); dot >= 0 {
		s = s[dot+1:]
	}
	return upperFirst(sanitizeSchemaPart(s))
}

func splitTopLevel(s string, sep byte) []string {
	var parts []string
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '[', '(', '{':
			depth++
		case ']', ')', '}':
			if depth > 0 {
				depth--
			}
		default:
			if s[i] == sep && depth == 0 {
				parts = append(parts, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	parts = append(parts, strings.TrimSpace(s[start:]))
	return parts
}

func sanitizeSchemaPart(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	lastUnderscore := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			if r == '_' && lastUnderscore {
				continue
			}
			b.WriteRune(r)
			lastUnderscore = r == '_'
		} else {
			if !lastUnderscore && b.Len() > 0 {
				b.WriteByte('_')
				lastUnderscore = true
			}
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "Any"
	}
	return out
}

func (b *schemaBuilder) structSchema(t reflect.Type) map[string]any {
	props := map[string]any{}
	var required []string
	reqSet := map[string]bool{}
	stack := map[reflect.Type]bool{}
	b.collectFields(t, props, &required, reqSet, false, stack)
	schema := map[string]any{"type": "object"}
	if len(props) > 0 {
		schema["properties"] = props
	}
	if len(required) > 0 {
		reqAny := make([]any, len(required))
		for i, name := range required {
			reqAny[i] = name
		}
		schema["required"] = reqAny
	}
	return schema
}

func (b *schemaBuilder) collectFields(t reflect.Type, props map[string]any, required *[]string, reqSet map[string]bool, forceOptional bool, stack map[reflect.Type]bool) {
	if stack[t] {
		return
	}
	stack[t] = true
	defer delete(stack, t)

	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" {
			continue // unexported field
		}
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		tagName := ""
		var tagOpts []string
		if tag != "" {
			parts := strings.Split(tag, ",")
			tagName = parts[0]
			tagOpts = parts[1:]
		}
		omitempty := false
		for _, opt := range tagOpts {
			if opt == "omitempty" {
				omitempty = true
			}
		}

		// Anonymous embedded structs without an explicit JSON name are
		// flattened into the parent object, matching encoding/json.
		if f.Anonymous && tagName == "" {
			ft := f.Type
			isPtr := ft.Kind() == reflect.Pointer
			base := ft
			if isPtr {
				base = ft.Elem()
			}
			if base.Kind() == reflect.Struct {
				b.collectFields(base, props, required, reqSet, forceOptional || isPtr || omitempty, stack)
				continue
			}
		}

		name := tagName
		if name == "" {
			name = f.Name
		}
		if name == "" || name == "-" {
			continue
		}
		fieldSchema := b.schemaForType(f.Type)
		for _, opt := range tagOpts {
			if opt == "string" {
				if typ, ok := fieldSchema["type"].(string); ok {
					if typ == "integer" || typ == "number" || typ == "boolean" {
						clone := cloneSchemaMap(fieldSchema)
						clone["type"] = "string"
						fieldSchema = clone
					}
				}
			}
		}
		if _, exists := props[name]; exists {
			continue // keep the outer/first field on JSON name conflict
		}
		props[name] = fieldSchema
		if !omitempty && !forceOptional && !reqSet[name] {
			reqSet[name] = true
			*required = append(*required, name)
		}
	}
}

// nullableSchema wraps base in an OpenAPI 3.1 nullable representation.
// Primitive/composite schemas use a type array with "null"; $ref schemas use
// anyOf with a null member (a $ref cannot have sibling type keywords).
func nullableSchema(base map[string]any) map[string]any {
	if len(base) == 0 {
		return map[string]any{}
	}
	if _, ok := base["$ref"]; ok {
		return map[string]any{
			"anyOf": []any{
				cloneSchemaMap(base),
				map[string]any{"type": "null"},
			},
		}
	}
	if anyOf, ok := base["anyOf"].([]any); ok {
		for _, item := range anyOf {
			if m, ok := item.(map[string]any); ok {
				if t, _ := m["type"].(string); t == "null" {
					return cloneSchemaMap(base)
				}
			}
		}
		items := append([]any{}, anyOf...)
		items = append(items, map[string]any{"type": "null"})
		clone := cloneSchemaMap(base)
		clone["anyOf"] = items
		return clone
	}
	switch tv := base["type"].(type) {
	case string:
		clone := cloneSchemaMap(base)
		clone["type"] = []any{tv, "null"}
		return clone
	case []any:
		clone := cloneSchemaMap(base)
		types := append([]any{}, tv...)
		found := false
		for _, item := range types {
			if s, ok := item.(string); ok && s == "null" {
				found = true
			}
		}
		if !found {
			types = append(types, "null")
		}
		clone["type"] = types
		return clone
	default:
		return map[string]any{
			"anyOf": []any{
				cloneSchemaMap(base),
				map[string]any{"type": "null"},
			},
		}
	}
}

func cloneSchemaMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func sortedStringKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
