// Package apidocgen generates the /api/v1 OpenAPI 3.1 specification and
// Markdown API reference directly from the Go route metadata registry
// (apiv1.AllRoutes) and the reflected Go DTO structs it references.
package apidocgen

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/macheteHot/mingyu-server/internal/apiv1"
	"gopkg.in/yaml.v3"
)

const (
	generatedNotice = "GENERATED FILE - DO NOT EDIT BY HAND. Source of truth: internal/apiv1 route metadata and Go DTO types; regenerate with `go run ./cmd/apidoc-gen` or `make docs`."
	apiTitle        = "Mingyu Server /api/v1 API"
	apiSummary      = "First-party client API shared by iOS, Android, Web and future desktop/CLI clients."
)

// Artifact paths relative to the repository root.
const (
	ArtifactOpenAPIJSON = "internal/apidocs/openapi.json"
	ArtifactOpenAPIYAML = "docs/openapi.yaml"
	ArtifactMarkdown    = "docs/api-v1.md"
)

// Result is the complete generated documentation set from one route table.
type Result struct {
	Spec        map[string]any
	OpenAPIJSON []byte
	OpenAPIYAML []byte
	Markdown    []byte
	Warnings    []string
}

// Artifact is one generated file to write under the repository root.
type Artifact struct {
	Path    string
	Content []byte
}

// Artifacts returns the three generated files in a stable order.
func Artifacts(res *Result) []Artifact {
	return []Artifact{
		{Path: ArtifactOpenAPIJSON, Content: res.OpenAPIJSON},
		{Path: ArtifactOpenAPIYAML, Content: res.OpenAPIYAML},
		{Path: ArtifactMarkdown, Content: res.Markdown},
	}
}

// Diagnostic is one route metadata validation finding.
type Diagnostic struct {
	Level   string // "error" or "warning"
	Method  string
	Pattern string
	Field   string
	Message string
}

func (d Diagnostic) String() string {
	where := strings.TrimSpace(d.Method + " " + d.Pattern)
	if where == "" {
		where = "<route>"
	}
	if d.Field != "" {
		return where + " [" + d.Field + "]: " + d.Message
	}
	return where + ": " + d.Message
}

// Generate builds docs from apiv1.AllRoutes().
func Generate() (*Result, error) {
	return GenerateRoutes(apiv1.AllRoutes())
}

// GenerateRoutes builds docs from an explicit route table.
func GenerateRoutes(routes []apiv1.RouteSpec) (*Result, error) {
	diags := ValidateRoutes(routes)
	var errs, warnings []string
	for _, d := range diags {
		if d.Level == "error" {
			errs = append(errs, d.String())
		} else {
			warnings = append(warnings, d.String())
		}
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("apidocgen: route metadata validation failed:\n  - %s", strings.Join(errs, "\n  - "))
	}
	return generateValid(routes, warnings)
}

var validMethods = map[string]bool{
	http.MethodGet:     true,
	http.MethodPost:    true,
	http.MethodPut:     true,
	http.MethodPatch:   true,
	http.MethodDelete:  true,
	http.MethodHead:    true,
	http.MethodOptions: true,
}

func normalizeMethod(m string) string {
	return strings.ToUpper(strings.TrimSpace(m))
}

// normalizePattern converts a Go ServeMux path pattern into an OpenAPI path.
// It strips an optional leading method token and normalizes Go wildcard syntax
// ({name...}) to {name}. It returns the placeholder names in path order.
func normalizePattern(raw string) (string, []string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", nil, errors.New("empty pattern")
	}
	if sp := strings.IndexAny(p, " \t"); sp > 0 {
		if validMethods[strings.ToUpper(p[:sp])] {
			p = strings.TrimSpace(p[sp+1:])
		}
	}
	if !strings.HasPrefix(p, "/") {
		return "", nil, fmt.Errorf("pattern %q must start with /", raw)
	}
	var out strings.Builder
	var params []string
	seen := map[string]bool{}
	last := 0
	for i := 0; i < len(p); {
		if p[i] != '{' {
			i++
			continue
		}
		rel := strings.IndexByte(p[i:], '}')
		if rel < 0 {
			return "", nil, fmt.Errorf("unclosed { in pattern %q", raw)
		}
		inner := strings.TrimSpace(p[i+1 : i+rel])
		name := strings.TrimSpace(strings.TrimSuffix(inner, "..."))
		if name == "" {
			return "", nil, fmt.Errorf("empty path placeholder in pattern %q", raw)
		}
		if !seen[name] {
			seen[name] = true
			params = append(params, name)
		}
		out.WriteString(p[last:i])
		out.WriteString("{" + name + "}")
		i += rel + 1
		last = i
	}
	out.WriteString(p[last:])
	return out.String(), params, nil
}

// ValidateRoutes checks route metadata and returns errors for issues that make
// generation impossible or invalid, and warnings for documentation gaps.
func ValidateRoutes(routes []apiv1.RouteSpec) []Diagnostic {
	var diags []Diagnostic
	add := func(level, method, pattern, field, msg string) {
		diags = append(diags, Diagnostic{Level: level, Method: method, Pattern: pattern, Field: field, Message: msg})
	}
	seenRoute := map[string]bool{}
	for _, rs := range routes {
		method := normalizeMethod(rs.Method)
		rawPattern := strings.TrimSpace(rs.Pattern)
		wherePattern := rawPattern

		if method == "" {
			add("error", "", wherePattern, "Method", "Method is required")
		} else if !validMethods[method] {
			add("error", method, wherePattern, "Method", fmt.Sprintf("unsupported HTTP method %q", rs.Method))
		}

		path, placeholders, err := normalizePattern(rawPattern)
		if err != nil {
			add("error", method, wherePattern, "Pattern", err.Error())
			path = ""
		}
		if path != "" {
			key := method + " " + path
			if seenRoute[key] {
				add("error", method, path, "Pattern", "duplicate route method+pattern")
			}
			seenRoute[key] = true
		}

		if strings.TrimSpace(rs.Summary) == "" {
			add("warning", method, path, "Summary", "Summary is empty")
		}
		if strings.TrimSpace(rs.Description) == "" {
			add("warning", method, path, "Description", "Description is empty")
		}
		if strings.TrimSpace(rs.Tag) == "" {
			add("warning", method, path, "Tag", "Tag is empty; using \"Other\"")
		}
		switch rs.Auth {
		case apiv1.AuthPublic, apiv1.AuthUser, apiv1.AuthUserOrSigned:
		case "":
			add("error", method, path, "Auth", "Auth is required (public, user or userOrSigned)")
		default:
			add("error", method, path, "Auth", fmt.Sprintf("unsupported Auth %q", rs.Auth))
		}
		if rs.Handler == nil {
			add("error", method, path, "Handler", "Handler is nil")
		}

		declaredPath := map[string]apiv1.ParamSpec{}
		for i, p := range rs.PathParams {
			field := fmt.Sprintf("PathParams[%d]", i)
			name := strings.TrimSpace(p.Name)
			if name == "" {
				add("error", method, path, field, "ParamSpec.Name is required")
				continue
			}
			if _, dup := declaredPath[name]; dup {
				add("warning", method, path, field, fmt.Sprintf("duplicate path parameter %q", name))
			} else {
				declaredPath[name] = p
			}
			if strings.TrimSpace(p.Type) == "" {
				add("warning", method, path, field, fmt.Sprintf("path parameter %q has no Type; defaulting to string", name))
			} else if !isKnownParamType(p.Type) {
				add("warning", method, path, field, fmt.Sprintf("path parameter %q has unrecognized Type %q; treated as string", name, p.Type))
			}
			if strings.TrimSpace(p.Description) == "" {
				add("warning", method, path, field, fmt.Sprintf("path parameter %q has no Description", name))
			}
		}
		inPath := map[string]bool{}
		for _, name := range placeholders {
			inPath[name] = true
			if _, ok := declaredPath[name]; !ok {
				add("warning", method, path, "PathParams", fmt.Sprintf("path placeholder {%s} is not declared in PathParams; synthesized as required string", name))
			}
		}
		declaredNames := make([]string, 0, len(declaredPath))
		for name := range declaredPath {
			declaredNames = append(declaredNames, name)
		}
		sort.Strings(declaredNames)
		for _, name := range declaredNames {
			if !inPath[name] {
				add("warning", method, path, "PathParams", fmt.Sprintf("declared path parameter %q does not appear in Pattern and is ignored", name))
			}
		}

		querySeen := map[string]bool{}
		for i, p := range rs.QueryParams {
			field := fmt.Sprintf("QueryParams[%d]", i)
			name := strings.TrimSpace(p.Name)
			if name == "" {
				add("error", method, path, field, "ParamSpec.Name is required")
				continue
			}
			if querySeen[name] {
				add("warning", method, path, field, fmt.Sprintf("duplicate query parameter %q", name))
			}
			querySeen[name] = true
			if strings.TrimSpace(p.Type) == "" {
				add("warning", method, path, field, fmt.Sprintf("query parameter %q has no Type; defaulting to string", name))
			} else if !isKnownParamType(p.Type) {
				add("warning", method, path, field, fmt.Sprintf("query parameter %q has unrecognized Type %q; treated as string", name, p.Type))
			}
			if strings.TrimSpace(p.Description) == "" {
				add("warning", method, path, field, fmt.Sprintf("query parameter %q has no Description", name))
			}
		}

		if len(rs.ResponseTypes) == 0 {
			add("warning", method, path, "ResponseTypes", "no responses declared")
		}
		statusSeen := map[int]bool{}
		for i, rr := range rs.ResponseTypes {
			field := fmt.Sprintf("ResponseTypes[%d]", i)
			if rr.Status < 100 || rr.Status > 599 {
				add("error", method, path, field+".Status", fmt.Sprintf("invalid HTTP status %d", rr.Status))
			}
			if statusSeen[rr.Status] {
				add("error", method, path, field+".Status", fmt.Sprintf("duplicate response status %d", rr.Status))
			}
			statusSeen[rr.Status] = true
			if strings.TrimSpace(rr.Description) == "" {
				add("warning", method, path, field+".Description", fmt.Sprintf("response %d has no Description", rr.Status))
			}
			if rr.Type == nil && len(rr.OneOf) == 0 && rr.Status >= 200 && rr.Status < 300 &&
				rr.Status != http.StatusNoContent && rr.Status != http.StatusNotModified &&
				!looksBinaryRoute(rs, path) {
				add("warning", method, path, field+".Type", fmt.Sprintf("response %d has no DTO Type (body schema undocumented)", rr.Status))
			}
			if rr.Type != nil && reflect.TypeOf(rr.Type) == nil {
				add("warning", method, path, field+".Type", fmt.Sprintf("response %d Type has no reflect.Type", rr.Status))
			}
			for j, one := range rr.OneOf {
				if reflect.TypeOf(one) == nil {
					add("warning", method, path, fmt.Sprintf("%s.OneOf[%d]", field, j), fmt.Sprintf("response %d OneOf type has no reflect.Type", rr.Status))
				}
			}
		}
		if rs.RequestType != nil && reflect.TypeOf(rs.RequestType) == nil {
			add("warning", method, path, "RequestType", "RequestType has no reflect.Type")
		}
	}
	return diags
}

func isKnownParamType(raw string) bool {
	t := strings.ToLower(strings.TrimSpace(raw))
	for {
		if strings.HasSuffix(t, "[]") {
			t = strings.TrimSuffix(t, "[]")
			continue
		}
		if strings.HasPrefix(t, "[]") {
			t = strings.TrimPrefix(t, "[]")
			continue
		}
		break
	}
	switch t {
	case "", "string", "str", "text",
		"integer", "int", "int32", "int64", "uint", "uint32", "uint64",
		"number", "float", "float32", "float64", "double",
		"boolean", "bool",
		"object", "map":
		return true
	}
	return false
}

func paramSchema(typeStr string) map[string]any {
	t := strings.ToLower(strings.TrimSpace(typeStr))
	if strings.HasSuffix(t, "[]") {
		return map[string]any{"type": "array", "items": paramSchema(strings.TrimSuffix(t, "[]"))}
	}
	if strings.HasPrefix(t, "[]") {
		return map[string]any{"type": "array", "items": paramSchema(strings.TrimPrefix(t, "[]"))}
	}
	switch t {
	case "integer", "int", "int64", "uint", "uint64":
		return map[string]any{"type": "integer"}
	case "int32", "uint32":
		return map[string]any{"type": "integer", "format": "int32"}
	case "number", "float", "float32":
		return map[string]any{"type": "number", "format": "float"}
	case "float64", "double":
		return map[string]any{"type": "number", "format": "double"}
	case "boolean", "bool":
		return map[string]any{"type": "boolean"}
	case "object", "map":
		return map[string]any{"type": "object"}
	default:
		return map[string]any{"type": "string"}
	}
}

func looksBinaryRoute(rs apiv1.RouteSpec, path string) bool {
	p := strings.ToLower(path)
	if strings.HasSuffix(p, "/avatar") || strings.Contains(p, "/covers/") ||
		strings.HasSuffix(p, "/cover") || strings.HasSuffix(p, "/stream") ||
		strings.HasSuffix(p, "/download") {
		return true
	}
	return strings.TrimSpace(rs.Tag) == apiv1.TagMedia
}

func binaryMediaType(rs apiv1.RouteSpec, path string, status int, desc string) string {
	if status != http.StatusOK && status != http.StatusPartialContent {
		return ""
	}
	p := strings.ToLower(path)
	if strings.HasSuffix(p, "/avatar") || strings.HasSuffix(p, "/cover") {
		return "image/jpeg"
	}
	if strings.HasSuffix(p, "/stream") || strings.HasSuffix(p, "/download") {
		return "audio/*"
	}
	if strings.Contains(p, "/covers/") {
		if strings.Contains(strings.ToLower(desc), "jpeg") || strings.Contains(strings.ToLower(desc), "image") {
			return "image/jpeg"
		}
		return "image/jpeg"
	}
	if strings.TrimSpace(rs.Tag) == apiv1.TagMedia {
		d := strings.ToLower(rs.Description + " " + desc)
		if strings.Contains(d, "jpeg") || strings.Contains(d, "image") {
			return "image/jpeg"
		}
		if strings.Contains(d, "audio") || strings.Contains(d, "stream") || strings.Contains(d, "download") {
			return "audio/*"
		}
	}
	return ""
}

func deriveResponseHeaders(rs apiv1.RouteSpec, path string, status int, desc string) map[string]any {
	headers := map[string]any{}
	add := func(name, typ, description string) {
		headers[name] = map[string]any{
			"description": description,
			"schema":      map[string]any{"type": typ},
		}
	}
	// Use the response description for error bodies; augment successful
	// responses with the route-level description where ETag/Range headers are
	// documented.
	respLower := strings.ToLower(desc)
	lower := respLower
	if (status >= 200 && status < 300) || status == http.StatusNotModified {
		lower = strings.ToLower(strings.TrimSpace(rs.Description) + " " + desc)
	}
	p := strings.ToLower(path)
	audio := strings.HasSuffix(p, "/stream") || strings.HasSuffix(p, "/download")
	rangeOK := status == http.StatusOK || status == http.StatusPartialContent

	if strings.Contains(lower, "etag") || strings.Contains(lower, "if-none-match") {
		add("ETag", "string", "Entity tag used for conditional requests")
	}
	if strings.Contains(lower, "last-modified") {
		add("Last-Modified", "string", "Last modification time (HTTP date)")
	}
	if audio || strings.Contains(lower, "range") {
		if rangeOK {
			add("Accept-Ranges", "string", "Advertises byte range support (bytes)")
			add("Content-Length", "integer", "Response body length in bytes when known")
		}
		if status == http.StatusPartialContent {
			add("Content-Range", "string", "Served byte range: bytes <start>-<end>/<total>")
		}
	}
	if audio && rangeOK {
		add("X-Mingyu-Format", "string", "Actual output container suffix (mp3, m4a, flac, ogg, ...)")
		add("X-Mingyu-BitRate", "integer", "Actual output bitrate in kbps when known")
		add("X-Mingyu-SampleRate", "integer", "Actual output sample rate in Hz when known")
		add("X-Mingyu-Size", "integer", "Total media size in bytes when known")
		add("X-Mingyu-Transcoded", "string", "\"true\" for transcoded output, otherwise \"false\"")
	}
	if status == http.StatusRequestedRangeNotSatisfiable {
		if _, ok := headers["Content-Range"]; !ok {
			add("Content-Range", "string", "Unsatisfiable byte range: bytes */<total>")
		}
	}
	if strings.Contains(lower, "location") && (status == http.StatusCreated || (status >= 300 && status < 400)) {
		add("Location", "string", "URL of the created or redirected resource")
	}
	if len(headers) == 0 {
		return nil
	}
	return headers
}

// ---------------------------------------------------------------------------
// Internal documentation model
// ---------------------------------------------------------------------------

type resolvedParam struct {
	Name        string
	In          string
	Required    bool
	Type        string
	Description string
	Schema      map[string]any
}

type responseInfo struct {
	Status      int
	Description string
	Schema      map[string]any
	MediaType   string
	MediaTypes  []string
	Headers     map[string]any
	HeaderNames []string
}

type routeDoc struct {
	Spec          apiv1.RouteSpec
	Method        string
	Path          string
	OperationID   string
	Tag           string
	PathParams    []resolvedParam
	QueryParams   []resolvedParam
	RequestSchema map[string]any
	Responses     []responseInfo
}

type tagDoc struct {
	Name        string
	Description string
}

type docModel struct {
	routes      []routeDoc
	tags        []tagDoc
	schemaNames []string
	schemas     map[string]any
	warnings    []string
}

func resolveParam(p apiv1.ParamSpec, in string, required bool) resolvedParam {
	schema := paramSchema(p.Type)
	if len(p.Enum) > 0 {
		values := make([]any, 0, len(p.Enum))
		for _, v := range p.Enum {
			values = append(values, v)
		}
		schema["enum"] = values
	}
	return resolvedParam{
		Name:        strings.TrimSpace(p.Name),
		In:          in,
		Required:    required,
		Type:        strings.TrimSpace(p.Type),
		Description: strings.TrimSpace(p.Description),
		Schema:      schema,
	}
}

func handlerShortName(h any) string {
	if h == nil {
		return ""
	}
	v := reflect.ValueOf(h)
	if !v.IsValid() || v.Kind() != reflect.Func || v.IsNil() {
		return ""
	}
	fn := runtime.FuncForPC(v.Pointer())
	if fn == nil {
		return ""
	}
	name := strings.TrimSuffix(fn.Name(), "-fm")
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		name = name[i+1:]
	}
	return name
}

func makeOperationID(method, handlerName, path string, used map[string]int) string {
	m := strings.ToLower(method)
	base := strings.TrimPrefix(handlerName, "handle")
	upper := strings.ToUpper(method)
	if strings.HasSuffix(base, upper) && len(base) > len(upper) {
		base = strings.TrimSuffix(base, upper)
	}
	base = strings.TrimSpace(base)
	if base == "" || strings.HasPrefix(base, "func") {
		base = pathOperationBase(path)
	}
	candidate := sanitizeOperationID(m + upperFirst(base))
	if used[candidate] == 0 {
		used[candidate] = 1
		return candidate
	}
	alt := sanitizeOperationID(m + upperFirst(pathOperationBase(path)))
	if alt != candidate && used[alt] == 0 {
		used[alt] = 1
		return alt
	}
	for i := 2; ; i++ {
		c := candidate + "_" + strconv.Itoa(i)
		if used[c] == 0 {
			used[c] = 1
			return c
		}
	}
}

func pathOperationBase(path string) string {
	p := strings.TrimSpace(path)
	for _, prefix := range []string{"/api/v1", "/api"} {
		if strings.HasPrefix(p, prefix) {
			p = strings.TrimPrefix(p, prefix)
			break
		}
	}
	parts := strings.Split(p, "/")
	var out strings.Builder
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.HasPrefix(part, "{") && strings.HasSuffix(part, "}") {
			name := strings.TrimSuffix(strings.TrimPrefix(part, "{"), "}")
			name = strings.TrimSuffix(name, "...")
			out.WriteString("By")
			out.WriteString(upperFirst(sanitizeSchemaPart(name)))
			continue
		}
		for _, piece := range strings.FieldsFunc(part, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r)
		}) {
			out.WriteString(upperFirst(piece))
		}
	}
	if out.Len() == 0 {
		return "Root"
	}
	return out.String()
}

func upperFirst(s string) string {
	if s == "" {
		return ""
	}
	runes := []rune(s)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

func sanitizeOperationID(s string) string {
	var b strings.Builder
	for i, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			b.WriteRune(r)
		} else if i > 0 && b.Len() > 0 {
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return "operation"
	}
	return out
}

func securityForAuth(auth apiv1.AuthMode) []any {
	if auth == apiv1.AuthPublic {
		return []any{}
	}
	return []any{
		map[string]any{"bearerAuth": []any{}},
		map[string]any{"apiKeyAuth": []any{}},
		map[string]any{"cookieAuth": []any{}},
	}
}

func authAlternatives() []any {
	return []any{
		map[string]any{"bearerAuth": []any{}},
		map[string]any{"apiKeyAuth": []any{}},
		map[string]any{"cookieAuth": []any{}},
	}
}

var tagDescriptions = map[string]string{
	apiv1.TagServer:    "Server discovery, version and capabilities.",
	apiv1.TagAuth:      "Authentication, token exchange and revocation.",
	apiv1.TagMe:        "Current user profile and avatar.",
	apiv1.TagMedia:     "Playback decisions, signed URLs and media bytes.",
	apiv1.TagLibrary:   "Artists, albums, songs and genres.",
	apiv1.TagPlaylists: "Playlist listing, detail and entry management.",
	apiv1.TagFavorites: "Starred songs, albums and artists.",
	apiv1.TagSearch:    "Library/online search, source status and share resolution.",
	apiv1.TagLyrics:    "Timed lyric layers.",
	apiv1.TagPlayback:  "Playback heartbeats and scrobble events.",
	apiv1.TagHome:      "Aggregated per-user home snapshot.",
}

func generateValid(routes []apiv1.RouteSpec, warnings []string) (*Result, error) {
	b := newSchemaBuilder()
	usedOpIDs := map[string]int{}
	paths := map[string]any{}
	var routeDocs []routeDoc
	var tagOrder []string
	seenTags := map[string]bool{}

	for _, rs := range routes {
		method := normalizeMethod(rs.Method)
		path, placeholders, err := normalizePattern(rs.Pattern)
		if err != nil {
			return nil, err
		}
		tag := strings.TrimSpace(rs.Tag)
		if tag == "" {
			tag = "Other"
		}
		if !seenTags[tag] {
			seenTags[tag] = true
			tagOrder = append(tagOrder, tag)
		}
		opID := makeOperationID(method, handlerShortName(rs.Handler), path, usedOpIDs)

		declaredPath := map[string]apiv1.ParamSpec{}
		for _, p := range rs.PathParams {
			name := strings.TrimSpace(p.Name)
			if name == "" {
				continue
			}
			if _, exists := declaredPath[name]; !exists {
				declaredPath[name] = p
			}
		}
		var pathParams []resolvedParam
		for _, name := range placeholders {
			if p, ok := declaredPath[name]; ok {
				pathParams = append(pathParams, resolveParam(p, "path", true))
			} else {
				pathParams = append(pathParams, resolvedParam{
					Name:        name,
					In:          "path",
					Required:    true,
					Type:        "string",
					Description: "Path parameter",
					Schema:      paramSchema("string"),
				})
			}
		}

		var queryParams []resolvedParam
		querySeen := map[string]bool{}
		for _, p := range rs.QueryParams {
			name := strings.TrimSpace(p.Name)
			if name == "" || querySeen[name] {
				continue
			}
			querySeen[name] = true
			queryParams = append(queryParams, resolveParam(p, "query", p.Required))
		}
		if rs.Auth == apiv1.AuthUserOrSigned {
			for _, sp := range []apiv1.ParamSpec{
				{Name: "uid", Type: "string", Description: "Signed media user id"},
				{Name: "exp", Type: "integer", Description: "Signed media expiry (Unix seconds)"},
				{Name: "sig", Type: "string", Description: "Signed media HMAC signature"},
			} {
				if querySeen[sp.Name] {
					continue
				}
				querySeen[sp.Name] = true
				queryParams = append(queryParams, resolveParam(sp, "query", false))
			}
		}

		var requestSchema map[string]any
		if rs.RequestType != nil {
			requestSchema = b.schemaForType(reflect.TypeOf(rs.RequestType))
		}

		var responses []responseInfo
		for _, rr := range rs.ResponseTypes {
			desc := strings.TrimSpace(rr.Description)
			if desc == "" {
				desc = http.StatusText(rr.Status)
			}
			info := responseInfo{Status: rr.Status, Description: desc}
			if rr.Type != nil {
				info.Schema = b.schemaForType(reflect.TypeOf(rr.Type))
				info.MediaType = "application/json"
			} else if len(rr.OneOf) > 0 {
				options := make([]any, 0, len(rr.OneOf))
				for _, one := range rr.OneOf {
					options = append(options, b.schemaForType(reflect.TypeOf(one)))
				}
				info.Schema = map[string]any{"oneOf": options}
				info.MediaType = "application/json"
			} else if len(rr.MediaTypes) > 0 {
				info.Schema = map[string]any{"type": "string", "format": "binary"}
				info.MediaTypes = append([]string(nil), rr.MediaTypes...)
			} else if media := binaryMediaType(rs, path, rr.Status, desc); media != "" {
				info.Schema = map[string]any{"type": "string", "format": "binary"}
				info.MediaType = media
			}
			info.Headers = deriveResponseHeaders(rs, path, rr.Status, desc)
			if len(info.Headers) > 0 {
				info.HeaderNames = sortedStringKeys(info.Headers)
			}
			responses = append(responses, info)
		}
		sort.SliceStable(responses, func(i, j int) bool {
			return responses[i].Status < responses[j].Status
		})

		op := map[string]any{
			"operationId": opID,
			"tags":        []any{tag},
			"responses":   buildResponsesObject(responses),
		}
		if s := strings.TrimSpace(rs.Summary); s != "" {
			op["summary"] = s
		}
		if d := strings.TrimSpace(rs.Description); d != "" {
			op["description"] = d
		}
		paramsAny := make([]any, 0, len(pathParams)+len(queryParams))
		for _, p := range pathParams {
			paramsAny = append(paramsAny, paramObject(p))
		}
		for _, p := range queryParams {
			paramsAny = append(paramsAny, paramObject(p))
		}
		if len(paramsAny) > 0 {
			op["parameters"] = paramsAny
		}
		if requestSchema != nil {
			op["requestBody"] = map[string]any{
				"required": true,
				"content": map[string]any{
					"application/json": map[string]any{"schema": requestSchema},
				},
			}
		}
		op["security"] = securityForAuth(rs.Auth)

		item, _ := paths[path].(map[string]any)
		if item == nil {
			item = map[string]any{}
			paths[path] = item
		}
		item[strings.ToLower(method)] = op

		routeDocs = append(routeDocs, routeDoc{
			Spec:          rs,
			Method:        method,
			Path:          path,
			OperationID:   opID,
			Tag:           tag,
			PathParams:    pathParams,
			QueryParams:   queryParams,
			RequestSchema: requestSchema,
			Responses:     responses,
		})
	}

	tagsAny := make([]any, 0, len(tagOrder))
	tagDocs := make([]tagDoc, 0, len(tagOrder))
	for _, name := range tagOrder {
		desc := tagDescriptions[name]
		t := map[string]any{"name": name}
		if desc != "" {
			t["description"] = desc
		}
		tagsAny = append(tagsAny, t)
		tagDocs = append(tagDocs, tagDoc{Name: name, Description: desc})
	}

	schemaNames := make([]string, 0, len(b.schemas))
	for name := range b.schemas {
		schemaNames = append(schemaNames, name)
	}
	sort.Strings(schemaNames)
	componentSchemas := make(map[string]any, len(b.schemas))
	for name, schema := range b.schemas {
		componentSchemas[name] = schema
	}

	infoDesc := strings.Join([]string{
		"Generated from Go route metadata (`internal/apiv1.AllRoutes()`) and reflected Go DTO types. " +
			"DO NOT EDIT the generated OpenAPI document or Markdown by hand; regenerate with `go run ./cmd/apidoc-gen` (or `make docs`).",
		"**Base path:** `/api/v1`",
		"**Authentication:** `Authorization: Bearer <token>`, `X-API-Key: <token>`, a same-origin Web session cookie (`oms_session`), or short-lived signed media URLs (`uid`, `exp`, `sig`) for media endpoints.",
		"**Errors:** non-2xx JSON responses use `{\"error\":{\"code\",\"message\",\"details\"}}`.",
	}, "\n\n")

	spec := map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":       apiTitle,
			"version":     apiv1.APIVersion,
			"summary":     apiSummary,
			"description": infoDesc,
		},
		"servers": []any{
			map[string]any{"url": "/", "description": "Same origin"},
		},
		"tags":  tagsAny,
		"paths": paths,
		"components": map[string]any{
			"schemas": componentSchemas,
			"securitySchemes": map[string]any{
				"bearerAuth": map[string]any{
					"type":         "http",
					"scheme":       "bearer",
					"bearerFormat": "opaque API token",
					"description":  "Authorization: Bearer <token>. Preferred for native apps, SDKs and scripts.",
				},
				"apiKeyAuth": map[string]any{
					"type":        "apiKey",
					"in":          "header",
					"name":        "X-API-Key",
					"description": "X-API-Key: <token>. Alternative to the Authorization bearer header.",
				},
				"cookieAuth": map[string]any{
					"type":        "apiKey",
					"in":          "cookie",
					"name":        "oms_session",
					"description": "Same-origin Mingyu Web session cookie. Cross-site cookie-authenticated requests are rejected with 403 cross_site_request.",
				},
			},
		},
		"security":    authAlternatives(),
		"x-generated": generatedNotice,
	}

	jsonBytes, err := EncodeJSON(spec)
	if err != nil {
		return nil, fmt.Errorf("apidocgen: encode OpenAPI JSON: %w", err)
	}
	yamlBytes, err := EncodeYAML(jsonBytes)
	if err != nil {
		return nil, fmt.Errorf("apidocgen: encode OpenAPI YAML: %w", err)
	}

	model := &docModel{
		routes:      routeDocs,
		tags:        tagDocs,
		schemaNames: schemaNames,
		schemas:     componentSchemas,
		warnings:    warnings,
	}
	return &Result{
		Spec:        spec,
		OpenAPIJSON: jsonBytes,
		OpenAPIYAML: yamlBytes,
		Markdown:    renderMarkdown(model),
		Warnings:    warnings,
	}, nil
}

func paramObject(p resolvedParam) map[string]any {
	obj := map[string]any{
		"name":     p.Name,
		"in":       p.In,
		"required": p.Required,
		"schema":   p.Schema,
	}
	if p.Description != "" {
		obj["description"] = p.Description
	}
	return obj
}

func buildResponsesObject(responses []responseInfo) map[string]any {
	out := map[string]any{}
	for _, r := range responses {
		obj := map[string]any{"description": r.Description}
		if r.Schema != nil {
			mediaTypes := r.MediaTypes
			if len(mediaTypes) == 0 {
				media := r.MediaType
				if media == "" {
					media = "application/json"
				}
				mediaTypes = []string{media}
			}
			content := make(map[string]any, len(mediaTypes))
			for _, media := range mediaTypes {
				content[media] = map[string]any{"schema": r.Schema}
			}
			obj["content"] = content
		}
		if len(r.Headers) > 0 {
			obj["headers"] = r.Headers
		}
		out[strconv.Itoa(r.Status)] = obj
	}
	return out
}

// EncodeJSON renders v as deterministic, HTML-unescaped, indented JSON with a
// trailing newline.
func EncodeJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// EncodeYAML renders the JSON document as deterministic YAML using the same
// value tree so JSON and YAML stay semantically identical.
func EncodeYAML(jsonBytes []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(jsonBytes))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	node, err := jsonValueToYAMLNode(v)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(node); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func jsonValueToYAMLNode(v any) (*yaml.Node, error) {
	switch tv := v.(type) {
	case nil:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}, nil
	case map[string]any:
		node := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		keys := make([]string, 0, len(tv))
		for k := range tv {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			keyNode, err := scalarYAMLNode(k)
			if err != nil {
				return nil, err
			}
			valNode, err := jsonValueToYAMLNode(tv[k])
			if err != nil {
				return nil, err
			}
			node.Content = append(node.Content, keyNode, valNode)
		}
		return node, nil
	case []any:
		node := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, item := range tv {
			child, err := jsonValueToYAMLNode(item)
			if err != nil {
				return nil, err
			}
			node.Content = append(node.Content, child)
		}
		return node, nil
	case json.Number:
		s := tv.String()
		var val any
		if strings.ContainsAny(s, ".eE") {
			f, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return nil, err
			}
			val = f
		} else {
			i, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				return nil, err
			}
			val = i
		}
		return scalarYAMLNode(val)
	default:
		return scalarYAMLNode(tv)
	}
}

func scalarYAMLNode(v any) (*yaml.Node, error) {
	node := &yaml.Node{}
	if err := node.Encode(v); err != nil {
		return nil, err
	}
	return node, nil
}
