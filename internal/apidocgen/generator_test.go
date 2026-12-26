package apidocgen

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/apiv1"
	"gopkg.in/yaml.v3"
)

var testHandler = func(*apiv1.Server, http.ResponseWriter, *http.Request) {}

func decodeJSONMap(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	return out
}

func asMap(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("expected object, got %T (%v)", v, v)
	}
	return m
}

func asSlice(t *testing.T, v any) []any {
	t.Helper()
	s, ok := v.([]any)
	if !ok {
		t.Fatalf("expected array, got %T (%v)", v, v)
	}
	return s
}

func lookup(t *testing.T, m map[string]any, keys ...string) any {
	t.Helper()
	var cur any = m
	for _, k := range keys {
		cm, ok := cur.(map[string]any)
		if !ok {
			t.Fatalf("lookup %v: %q parent is %T, not object", keys, k, cur)
		}
		cur, ok = cm[k]
		if !ok {
			t.Fatalf("lookup %v: key %q not found", keys, k)
		}
	}
	return cur
}

func TestGenerateCurrentRoutes(t *testing.T) {
	res, err := Generate()
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(res.OpenAPIJSON) == 0 || len(res.OpenAPIYAML) == 0 || len(res.Markdown) == 0 {
		t.Fatal("generated output must be non-empty")
	}

	spec := decodeJSONMap(t, res.OpenAPIJSON)
	if spec["openapi"] != "3.1.0" {
		t.Fatalf("openapi = %v, want 3.1.0", spec["openapi"])
	}
	if got := lookup(t, spec, "info", "title"); got != apiTitle {
		t.Fatalf("info.title = %v", got)
	}
	if got := lookup(t, spec, "info", "version"); got != apiv1.APIVersion {
		t.Fatalf("info.version = %v, want %v", got, apiv1.APIVersion)
	}
	if _, ok := spec["x-generated"]; !ok {
		t.Fatal("missing x-generated notice")
	}
	servers := asSlice(t, spec["servers"])
	if len(servers) == 0 || asMap(t, servers[0])["url"] != "/" {
		t.Fatalf("unexpected servers: %v", servers)
	}

	schemes := asMap(t, lookup(t, spec, "components", "securitySchemes"))
	for _, name := range []string{"bearerAuth", "apiKeyAuth", "cookieAuth"} {
		if _, ok := schemes[name]; !ok {
			t.Fatalf("missing security scheme %s", name)
		}
	}
	if got := asMap(t, schemes["apiKeyAuth"])["name"]; got != "X-API-Key" {
		t.Fatalf("apiKeyAuth name = %v", got)
	}
	if got := asMap(t, schemes["cookieAuth"])["name"]; got != "oms_session" {
		t.Fatalf("cookieAuth name = %v", got)
	}

	paths := asMap(t, spec["paths"])
	usedOpIDs := map[string]string{}
	for _, route := range apiv1.AllRoutes() {
		method := normalizeMethod(route.Method)
		path, placeholders, err := normalizePattern(route.Pattern)
		if err != nil {
			t.Fatalf("normalize %s %s: %v", route.Method, route.Pattern, err)
		}
		itemAny, ok := paths[path]
		if !ok {
			t.Fatalf("path %s missing from generated spec", path)
		}
		item := asMap(t, itemAny)
		opAny, ok := item[strings.ToLower(method)]
		if !ok {
			t.Fatalf("operation %s %s missing from generated spec", method, path)
		}
		op := asMap(t, opAny)
		opID, _ := op["operationId"].(string)
		if opID == "" {
			t.Fatalf("%s %s has empty operationId", method, path)
		}
		if prev, dup := usedOpIDs[opID]; dup {
			t.Fatalf("duplicate operationId %q for %s and %s %s", opID, prev, method, path)
		}
		usedOpIDs[opID] = method + " " + path

		// Every declared path placeholder must have a required string path parameter.
		params := []any{}
		if raw, ok := op["parameters"]; ok {
			params = asSlice(t, raw)
		}
		byInName := map[string]map[string]any{}
		for _, raw := range params {
			p := asMap(t, raw)
			key := p["in"].(string) + ":" + p["name"].(string)
			byInName[key] = p
		}
		for _, name := range placeholders {
			p, ok := byInName["path:"+name]
			if !ok {
				t.Fatalf("%s %s missing path parameter %s", method, path, name)
			}
			if p["required"] != true {
				t.Fatalf("%s %s path parameter %s not required", method, path, name)
			}
			if got := asMap(t, p["schema"])["type"]; got != "string" {
				t.Fatalf("%s %s path parameter %s schema type = %v", method, path, name, got)
			}
		}
		for _, qp := range route.QueryParams {
			if _, ok := byInName["query:"+qp.Name]; !ok {
				t.Fatalf("%s %s missing query parameter %s", method, path, qp.Name)
			}
		}
		if route.Auth == apiv1.AuthUserOrSigned {
			for _, name := range []string{"uid", "exp", "sig"} {
				if _, ok := byInName["query:"+name]; !ok {
					t.Fatalf("%s %s missing signed query parameter %s", method, path, name)
				}
			}
		}

		// Security: public is an explicit empty requirement list.
		sec := asSlice(t, op["security"])
		switch route.Auth {
		case apiv1.AuthPublic:
			if len(sec) != 0 {
				t.Fatalf("%s %s public security should be [], got %v", method, path, sec)
			}
		case apiv1.AuthUser, apiv1.AuthUserOrSigned:
			if len(sec) != 3 {
				t.Fatalf("%s %s security alternatives = %v, want 3", method, path, sec)
			}
		}

		// Response statuses must all be present.
		responses := asMap(t, op["responses"])
		for _, rr := range route.ResponseTypes {
			key := strconv.Itoa(rr.Status)
			respAny, ok := responses[key]
			if !ok {
				t.Fatalf("%s %s missing response %s", method, path, key)
			}
			resp := asMap(t, respAny)
			if _, ok := resp["description"]; !ok {
				t.Fatalf("%s %s response %s missing description", method, path, key)
			}
			if rr.Type != nil {
				content := asMap(t, resp["content"])
				media := asMap(t, content["application/json"])
				schema := asMap(t, media["schema"])
				if _, ok := schema["$ref"]; !ok {
					// Composite/inline response types are valid too.
					if len(schema) == 0 && reflect.TypeOf(rr.Type) != nil {
						t.Fatalf("%s %s response %s has empty schema", method, path, key)
					}
				}
			}
		}

		if route.RequestType != nil {
			body := asMap(t, op["requestBody"])
			content := asMap(t, body["content"])
			media := asMap(t, content["application/json"])
			schema := asMap(t, media["schema"])
			if len(schema) == 0 {
				t.Fatalf("%s %s request body has empty schema", method, path)
			}
		}
	}

	schemas := asMap(t, lookup(t, spec, "components", "schemas"))
	wantSchemas := []string{
		"Song", "Album", "PlaylistDetail", "SearchResponse", "LyricsResponse", "ErrorResponse",
		"Paginated_Song", "Paginated_ArtistSummary", "Paginated_PlaylistSummary",
		"ItemsTotal_Song", "ItemsOnly_Song", "FavoriteLists", "ErrorBody",
	}
	for _, name := range wantSchemas {
		if _, ok := schemas[name]; !ok {
			t.Errorf("missing reflected schema %s", name)
		}
	}
	// Every $ref anywhere in the spec must resolve to a component schema.
	checkRefs(t, spec, spec, schemas, "$")

	// Markdown must cover the generated endpoints and conceptual sections.
	md := string(res.Markdown)
	for _, want := range []string{
		"Generated from Go source", "DO NOT EDIT", "go run ./cmd/apidoc-gen",
		"## Endpoint index", "## Endpoints", "## Data models", "## Out of scope",
		"## Conventions", "### Authentication", "### Media and signed URLs",
		"### HTTP Range and media headers", "### Quality tiers", apiv1.CodeValidationFailed,
		"/api/v1/server/info", "/api/v1/songs/{id}/playback", "### Song",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q", want)
		}
	}
	for _, route := range apiv1.AllRoutes() {
		path, _, err := normalizePattern(route.Pattern)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(md, normalizeMethod(route.Method)+" "+path) {
			t.Errorf("markdown missing endpoint %s %s", route.Method, path)
		}
	}
}

func checkRefs(t *testing.T, root any, node any, schemas map[string]any, path string) {
	t.Helper()
	switch v := node.(type) {
	case map[string]any:
		if ref, ok := v["$ref"].(string); ok {
			name := strings.TrimPrefix(ref, "#/components/schemas/")
			if name == ref || schemas[name] == nil {
				t.Errorf("unresolved $ref %q at %s", ref, path)
			}
		}
		for k, child := range v {
			checkRefs(t, root, child, schemas, path+"."+k)
		}
	case []any:
		for i, child := range v {
			checkRefs(t, root, child, schemas, path+"["+strconv.Itoa(i)+"]")
		}
	}
}

func TestJSONYAMLEquivalenceAndDeterminism(t *testing.T) {
	res1, err := Generate()
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	res2, err := Generate()
	if err != nil {
		t.Fatalf("Generate second time: %v", err)
	}
	if string(res1.OpenAPIJSON) != string(res2.OpenAPIJSON) {
		t.Fatal("JSON output is not deterministic")
	}
	if string(res1.OpenAPIYAML) != string(res2.OpenAPIYAML) {
		t.Fatal("YAML output is not deterministic")
	}
	if string(res1.Markdown) != string(res2.Markdown) {
		t.Fatal("Markdown output is not deterministic")
	}
	// JSON ends with newline and is indented.
	if !strings.HasSuffix(string(res1.OpenAPIJSON), "}\n") {
		t.Fatal("JSON should end with a trailing newline")
	}
	if !strings.Contains(string(res1.OpenAPIYAML), "openapi: 3.1.0") {
		t.Fatalf("YAML missing openapi version:\n%s", firstLines(string(res1.OpenAPIYAML), 5))
	}

	var fromJSON any
	if err := json.Unmarshal(res1.OpenAPIJSON, &fromJSON); err != nil {
		t.Fatalf("JSON unmarshal: %v", err)
	}
	var fromYAML any
	if err := yaml.Unmarshal(res1.OpenAPIYAML, &fromYAML); err != nil {
		t.Fatalf("YAML unmarshal: %v", err)
	}
	yamlAsJSON, err := json.Marshal(fromYAML)
	if err != nil {
		t.Fatalf("marshal YAML value: %v", err)
	}
	var normalizedYAML any
	if err := json.Unmarshal(yamlAsJSON, &normalizedYAML); err != nil {
		t.Fatalf("decode normalized YAML: %v", err)
	}
	if !reflect.DeepEqual(fromJSON, normalizedYAML) {
		t.Fatal("JSON and YAML documents are not semantically equivalent")
	}

	arts := Artifacts(res1)
	if len(arts) != 3 {
		t.Fatalf("expected 3 artifacts, got %d", len(arts))
	}
	wantPaths := []string{ArtifactOpenAPIJSON, ArtifactOpenAPIYAML, ArtifactMarkdown}
	for i, a := range arts {
		if a.Path != wantPaths[i] {
			t.Errorf("artifact %d path = %s, want %s", i, a.Path, wantPaths[i])
		}
		if len(a.Content) == 0 {
			t.Errorf("artifact %s empty", a.Path)
		}
	}
	if string(arts[0].Content) != string(res1.OpenAPIJSON) ||
		string(arts[1].Content) != string(res1.OpenAPIYAML) ||
		string(arts[2].Content) != string(res1.Markdown) {
		t.Fatal("artifact contents do not match Result fields")
	}
}

func firstLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}

func TestSchemaReflectionRequiredNames(t *testing.T) {
	routes := []apiv1.RouteSpec{
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/test/entities",
			Summary:     "Reflect DTO roots",
			Description: "Test route",
			Tag:         apiv1.TagLibrary,
			Auth:        apiv1.AuthUser,
			Handler:     testHandler,
			RequestType: apiv1.CreatePlaylistRequest{},
			ResponseTypes: []apiv1.ResponseSpec{
				{Status: 200, Type: apiv1.PlaylistDetail{}, Description: "Playlist detail"},
				{Status: 400, Type: apiv1.ErrorResponse{}, Description: "Error"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/test/more",
			Summary:     "Reflect more DTO roots",
			Description: "Test route",
			Tag:         apiv1.TagLibrary,
			Auth:        apiv1.AuthUser,
			Handler:     testHandler,
			ResponseTypes: []apiv1.ResponseSpec{
				{Status: 200, Type: apiv1.SearchResponse{}, Description: "Search"},
				{Status: 201, Type: apiv1.LyricsResponse{}, Description: "Lyrics"},
				{Status: 202, Type: apiv1.Paginated[apiv1.Song]{}, Description: "Paginated songs"},
				{Status: 203, Type: apiv1.ItemsTotal[apiv1.Album]{}, Description: "Albums"},
				{Status: 204, Type: nil, Description: "No content"},
				{Status: 206, Type: apiv1.Paginated[apiv1.ArtistSummary]{}, Description: "Artists"},
				{Status: 207, Type: apiv1.Paginated[apiv1.PlaylistSummary]{}, Description: "Playlists"},
				{Status: 208, Type: apiv1.AlbumDetail{}, Description: "Album detail"},
				{Status: 209, Type: apiv1.ItemsTotal[apiv1.Song]{}, Description: "Songs total"},
				{Status: 210, Type: apiv1.ItemsOnly[apiv1.Song]{}, Description: "Songs only"},
			},
		},
	}
	res, err := GenerateRoutes(routes)
	if err != nil {
		t.Fatalf("GenerateRoutes: %v", err)
	}
	spec := decodeJSONMap(t, res.OpenAPIJSON)
	schemas := asMap(t, lookup(t, spec, "components", "schemas"))
	for _, name := range []string{
		"Song", "Album", "PlaylistDetail", "SearchResponse", "LyricsResponse", "ErrorResponse", "ErrorBody",
		"Paginated_Song", "ItemsTotal_Album", "Paginated_ArtistSummary", "Paginated_PlaylistSummary",
		"ItemsTotal_Song", "ItemsOnly_Song", "SearchResultItem", "CreatePlaylistRequest",
	} {
		if _, ok := schemas[name]; !ok {
			t.Errorf("missing schema %s", name)
		}
	}
	if _, ok := schemas["Paginated[github.com/macheteHot/mingyu-server/internal/apiv1.Song]"]; ok {
		t.Fatal("unfriendly raw generic schema name leaked")
	}

	song := asMap(t, schemas["Song"])
	songProps := asMap(t, song["properties"])
	if got := asMap(t, songProps["id"])["type"]; got != "string" {
		t.Fatalf("Song.id type = %v", got)
	}
	required := schemaRequired(song)
	if !required["id"] || !required["bitDepth"] {
		t.Fatalf("Song required fields unexpected: %v", required)
	}
	bitDepth := asMap(t, songProps["bitDepth"])
	types := asSlice(t, bitDepth["type"])
	if len(types) != 2 || types[0] != "integer" || types[1] != "null" {
		t.Fatalf("Song.bitDepth nullable type = %v", types)
	}

	// omitempty field must be optional; pointer without omitempty is required and nullable.
	layer := asMap(t, schemas["LyricLayer"])
	if schemaRequired(layer)["cueLines"] {
		t.Fatal("LyricLayer.cueLines has omitempty and must not be required")
	}
	entry := asMap(t, schemas["PlaylistEntry"])
	entryProps := asMap(t, entry["properties"])
	songProp := asMap(t, entryProps["song"])
	anyOf := asSlice(t, songProp["anyOf"])
	if len(anyOf) != 2 || asMap(t, anyOf[0])["$ref"] != "#/components/schemas/Song" || asMap(t, anyOf[1])["type"] != "null" {
		t.Fatalf("PlaylistEntry.song nullable ref = %v", songProp)
	}
	if !schemaRequired(entry)["song"] {
		t.Fatal("PlaylistEntry.song has no omitempty and should be required (nullable)")
	}

	item := asMap(t, schemas["SearchResultItem"])
	itemProps := asMap(t, item["properties"])
	if len(asMap(t, itemProps["item"])) != 0 {
		t.Fatalf("SearchResultItem.item (any) should be an empty schema, got %v", itemProps["item"])
	}

	paginatedSong := asMap(t, schemas["Paginated_Song"])
	props := asMap(t, paginatedSong["properties"])
	items := asMap(t, props["items"])
	if items["type"] != "array" {
		t.Fatalf("Paginated_Song.items type = %v", items["type"])
	}
	if asMap(t, items["items"])["$ref"] != "#/components/schemas/Song" {
		t.Fatalf("Paginated_Song.items.items = %v", items["items"])
	}
	for _, f := range []string{"items", "total", "offset", "limit"} {
		if !schemaRequired(paginatedSong)[f] {
			t.Errorf("Paginated_Song.%s should be required", f)
		}
	}

	// Markdown data models include reflected model sections and fields.
	md := string(res.Markdown)
	for _, want := range []string{"### Song", "### Paginated_Song", "### ErrorResponse", "`bitDepth`", "| `items` |"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q", want)
		}
	}
}

func TestComponentNaming(t *testing.T) {
	cases := []struct {
		typ  reflect.Type
		want string
	}{
		{reflect.TypeOf(apiv1.Paginated[apiv1.Song]{}), "Paginated_Song"},
		{reflect.TypeOf(apiv1.ItemsTotal[apiv1.Song]{}), "ItemsTotal_Song"},
		{reflect.TypeOf(apiv1.ItemsOnly[apiv1.Song]{}), "ItemsOnly_Song"},
		{reflect.TypeOf(apiv1.Paginated[apiv1.ArtistSummary]{}), "Paginated_ArtistSummary"},
		{reflect.TypeOf(apiv1.Paginated[apiv1.PlaylistSummary]{}), "Paginated_PlaylistSummary"},
	}
	for _, tc := range cases {
		if got := componentBaseName(tc.typ); got != tc.want {
			t.Errorf("componentBaseName(%v) = %q, want %q", tc.typ, got, tc.want)
		}
	}
	argCases := map[string]string{
		"github.com/macheteHot/mingyu-server/internal/apiv1.Song":            "Song",
		"*github.com/macheteHot/mingyu-server/internal/apiv1.Song":           "PtrSong",
		"[]github.com/macheteHot/mingyu-server/internal/apiv1.Song":          "SliceSong",
		"map[string]github.com/macheteHot/mingyu-server/internal/apiv1.Song": "MapStringSong",
	}
	for raw, want := range argCases {
		if got := friendlyTypeArg(raw); got != want {
			t.Errorf("friendlyTypeArg(%q) = %q, want %q", raw, got, want)
		}
	}
}

// ---------------------------------------------------------------------------
// Local types for reflection edge cases
// ---------------------------------------------------------------------------

type TestBase struct {
	Base    string `json:"base"`
	BaseOpt string `json:"baseOpt,omitempty"`
}

type TestComposite struct {
	TestBase
	Own    string `json:"own"`
	Hidden string `json:"-"`
	//nolint:unused
	unexported string
}

type TestTaggedEmbed struct {
	TestBase `json:"inner"`
	Extra    string `json:"extra"`
}

type TestRecursive struct {
	Name     string            `json:"name"`
	Parent   *TestRecursive    `json:"parent,omitempty"`
	Children []TestRecursive   `json:"children"`
	Meta     map[string]any    `json:"meta"`
	Payload  any               `json:"payload"`
	At       time.Time         `json:"at"`
	Raw      []byte            `json:"raw"`
	Maybe    *string           `json:"maybe"`
	OmitPtr  *int              `json:"omitPtr,omitempty"`
	Flag     bool              `json:"flag,omitempty"`
	StrNum   int               `json:"strNum,string"`
	Strs     []string          `json:"strs,omitempty"`
	MapOfAny map[string]string `json:"mapOfAny"`
}

func TestReflectionEdgeCases(t *testing.T) {
	routes := []apiv1.RouteSpec{
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/test/composite",
			Summary:     "Composite",
			Description: "Composite",
			Tag:         apiv1.TagLibrary,
			Auth:        apiv1.AuthPublic,
			Handler:     testHandler,
			ResponseTypes: []apiv1.ResponseSpec{
				{Status: 200, Type: TestComposite{}, Description: "Composite"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/test/tagged-embed",
			Summary:     "Tagged embed",
			Description: "Tagged embed",
			Tag:         apiv1.TagLibrary,
			Auth:        apiv1.AuthPublic,
			Handler:     testHandler,
			ResponseTypes: []apiv1.ResponseSpec{
				{Status: 200, Type: TestTaggedEmbed{}, Description: "Tagged embed"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/test/recursive",
			Summary:     "Recursive",
			Description: "Recursive",
			Tag:         apiv1.TagLibrary,
			Auth:        apiv1.AuthPublic,
			Handler:     testHandler,
			ResponseTypes: []apiv1.ResponseSpec{
				{Status: 200, Type: TestRecursive{}, Description: "Recursive"},
			},
		},
	}
	res, err := GenerateRoutes(routes)
	if err != nil {
		t.Fatalf("GenerateRoutes: %v", err)
	}
	spec := decodeJSONMap(t, res.OpenAPIJSON)
	schemas := asMap(t, lookup(t, spec, "components", "schemas"))

	composite := asMap(t, schemas["TestComposite"])
	compProps := asMap(t, composite["properties"])
	for _, f := range []string{"base", "baseOpt", "own"} {
		if _, ok := compProps[f]; !ok {
			t.Errorf("composite missing flattened field %q", f)
		}
	}
	if _, ok := compProps["Hidden"]; ok {
		t.Error("json:\"-\" field should be skipped")
	}
	if _, ok := compProps["unexported"]; ok {
		t.Error("unexported field should be skipped")
	}
	if _, ok := compProps["TestBase"]; ok {
		t.Error("anonymous embedded struct should be flattened")
	}
	compReq := schemaRequired(composite)
	if !compReq["base"] || !compReq["own"] {
		t.Errorf("composite required fields = %v", compReq)
	}
	if compReq["baseOpt"] {
		t.Error("omitempty embedded field should not be required")
	}

	tagged := asMap(t, schemas["TestTaggedEmbed"])
	taggedProps := asMap(t, tagged["properties"])
	if asMap(t, taggedProps["inner"])["$ref"] != "#/components/schemas/TestBase" {
		t.Errorf("tagged anonymous embed should be a named property, got %v", taggedProps["inner"])
	}

	rec := asMap(t, schemas["TestRecursive"])
	props := asMap(t, rec["properties"])
	req := schemaRequired(rec)
	for _, f := range []string{"name", "children", "meta", "payload", "at", "raw", "maybe", "strNum", "mapOfAny"} {
		if !req[f] {
			t.Errorf("TestRecursive.%s should be required", f)
		}
	}
	for _, f := range []string{"parent", "omitPtr", "flag", "strs"} {
		if req[f] {
			t.Errorf("TestRecursive.%s should be optional (omitempty)", f)
		}
	}
	if got := asMap(t, props["at"])["type"]; got != "string" {
		t.Errorf("time.Time type = %v", got)
	}
	if got := asMap(t, props["at"])["format"]; got != "date-time" {
		t.Errorf("time.Time format = %v", got)
	}
	if got := asMap(t, props["raw"]); got["type"] != "string" || got["format"] != "byte" {
		t.Errorf("[]byte schema = %v", got)
	}
	if got := asMap(t, props["meta"]); got["type"] != "object" || len(asMap(t, got["additionalProperties"])) != 0 {
		t.Errorf("map[string]any schema = %v", got)
	}
	if got := asMap(t, props["payload"]); len(got) != 0 {
		t.Errorf("any schema should be empty, got %v", got)
	}
	if got := asMap(t, props["mapOfAny"]); got["type"] != "object" || asMap(t, got["additionalProperties"])["type"] != "string" {
		t.Errorf("map[string]string schema = %v", got)
	}
	if got := asMap(t, props["maybe"]); got["type"] == nil {
		t.Errorf("nullable string should use type array: %v", got)
	}
	maybeTypes := asSlice(t, asMap(t, props["maybe"])["type"])
	if len(maybeTypes) != 2 || maybeTypes[0] != "string" || maybeTypes[1] != "null" {
		t.Errorf("*string nullable type = %v", maybeTypes)
	}
	parent := asMap(t, props["parent"])
	parentAny := asSlice(t, parent["anyOf"])
	if asMap(t, parentAny[0])["$ref"] != "#/components/schemas/TestRecursive" ||
		asMap(t, parentAny[1])["type"] != "null" {
		t.Errorf("*TestRecursive schema = %v", parent)
	}
	children := asMap(t, props["children"])
	if children["type"] != "array" || asMap(t, children["items"])["$ref"] != "#/components/schemas/TestRecursive" {
		t.Errorf("[]TestRecursive schema = %v", children)
	}
	if got := asMap(t, props["strNum"])["type"]; got != "string" {
		t.Errorf("json:\",string\" field type = %v, want string", got)
	}
}

func TestSyntheticParamsBinaryHeadersAndWarnings(t *testing.T) {
	routes := []apiv1.RouteSpec{
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/media/{thingId}/stream",
			Summary:     "Stream thing",
			Description: "Returns audio bytes with ETag, Last-Modified and Range support.",
			Tag:         apiv1.TagMedia,
			Auth:        apiv1.AuthUserOrSigned,
			Handler:     testHandler,
			QueryParams: []apiv1.ParamSpec{
				{Name: "quality", Type: "string", Description: "Quality tier"},
				{Name: "count", Type: "integer", Description: "Count"},
				{Name: "uid", Type: "string", Description: "Declared uid"},
			},
			ResponseTypes: []apiv1.ResponseSpec{
				{Status: 200, Type: nil, Description: "Audio stream with ETag, Last-Modified and Range support"},
				{Status: 206, Type: nil, Description: "Partial audio content with Content-Range"},
				{Status: 401, Type: apiv1.ErrorResponse{}, Description: "Unauthorized"},
			},
		},
		{
			Method:  http.MethodGet,
			Pattern: "/api/v1/test/incomplete",
			Tag:     "",
			Auth:    apiv1.AuthPublic,
			Handler: testHandler,
			ResponseTypes: []apiv1.ResponseSpec{
				{Status: 204, Type: nil, Description: ""},
			},
		},
	}
	res, err := GenerateRoutes(routes)
	if err != nil {
		t.Fatalf("GenerateRoutes: %v", err)
	}
	if len(res.Warnings) == 0 {
		t.Fatal("expected warnings for incomplete route metadata and synthesized params")
	}
	warningText := strings.Join(res.Warnings, "\n")
	if !strings.Contains(warningText, "synthesized") {
		t.Errorf("warnings should mention synthesized path param: %s", warningText)
	}
	if !strings.Contains(warningText, "Summary is empty") || !strings.Contains(warningText, "Tag is empty") {
		t.Errorf("warnings missing metadata gaps: %s", warningText)
	}

	spec := decodeJSONMap(t, res.OpenAPIJSON)
	op := asMap(t, lookup(t, spec, "paths", "/api/v1/media/{thingId}/stream", "get"))
	params := asSlice(t, op["parameters"])
	seen := map[string]map[string]any{}
	for _, raw := range params {
		p := asMap(t, raw)
		seen[p["in"].(string)+":"+p["name"].(string)] = p
	}
	thing, ok := seen["path:thingId"]
	if !ok {
		t.Fatal("synthesized path parameter missing")
	}
	if thing["required"] != true {
		t.Fatal("synthesized path parameter must be required")
	}
	if seen["query:uid"]["description"] != "Declared uid" {
		t.Errorf("declared uid should be kept, got %v", seen["query:uid"])
	}
	for _, name := range []string{"exp", "sig"} {
		if _, ok := seen["query:"+name]; !ok {
			t.Errorf("synthesized signed param %s missing", name)
		}
	}
	// uid must not be duplicated by signed-param synthesis.
	countUID := 0
	for _, raw := range params {
		p := asMap(t, raw)
		if p["in"] == "query" && p["name"] == "uid" {
			countUID++
		}
	}
	if countUID != 1 {
		t.Errorf("uid parameter count = %d, want 1", countUID)
	}
	if asMap(t, seen["query:count"]["schema"])["type"] != "integer" {
		t.Errorf("count schema = %v", seen["query:count"]["schema"])
	}

	responses := asMap(t, op["responses"])
	r200 := asMap(t, responses["200"])
	content := asMap(t, r200["content"])
	media := asMap(t, content["audio/*"])
	if asMap(t, media["schema"])["format"] != "binary" {
		t.Errorf("binary media schema = %v", media["schema"])
	}
	headers := asMap(t, r200["headers"])
	for _, h := range []string{"ETag", "Last-Modified", "Accept-Ranges", "Content-Length", "X-Mingyu-Format", "X-Mingyu-Transcoded"} {
		if _, ok := headers[h]; !ok {
			t.Errorf("missing response header %s", h)
		}
	}
	r206 := asMap(t, responses["206"])
	headers206 := asMap(t, r206["headers"])
	for _, h := range []string{"Content-Range", "Accept-Ranges", "X-Mingyu-Format"} {
		if _, ok := headers206[h]; !ok {
			t.Errorf("206 response missing header %s", h)
		}
	}

	// Incomplete route still generates docs, using Other tag and explicit markers.
	md := string(res.Markdown)
	for _, want := range []string{
		"### Other", "/api/v1/test/incomplete",
		"not documented in route metadata", "Description not provided in route metadata.",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing incomplete metadata marker %q", want)
		}
	}
}

func TestValidationErrors(t *testing.T) {
	cases := []struct {
		name   string
		routes []apiv1.RouteSpec
		want   string
	}{
		{
			name: "nil handler",
			routes: []apiv1.RouteSpec{{
				Method: http.MethodGet, Pattern: "/api/v1/x", Summary: "x", Description: "x",
				Tag: apiv1.TagLibrary, Auth: apiv1.AuthPublic, Handler: nil,
				ResponseTypes: []apiv1.ResponseSpec{{Status: 204, Description: "ok"}},
			}},
			want: "Handler is nil",
		},
		{
			name: "missing method",
			routes: []apiv1.RouteSpec{{
				Pattern: "/api/v1/x", Summary: "x", Description: "x",
				Tag: apiv1.TagLibrary, Auth: apiv1.AuthPublic, Handler: testHandler,
				ResponseTypes: []apiv1.ResponseSpec{{Status: 204, Description: "ok"}},
			}},
			want: "Method is required",
		},
		{
			name: "invalid auth",
			routes: []apiv1.RouteSpec{{
				Method: http.MethodGet, Pattern: "/api/v1/x", Summary: "x", Description: "x",
				Tag: apiv1.TagLibrary, Auth: apiv1.AuthMode("bogus"), Handler: testHandler,
				ResponseTypes: []apiv1.ResponseSpec{{Status: 204, Description: "ok"}},
			}},
			want: "unsupported Auth",
		},
		{
			name: "duplicate route",
			routes: []apiv1.RouteSpec{
				{
					Method: http.MethodGet, Pattern: "/api/v1/x", Summary: "x", Description: "x",
					Tag: apiv1.TagLibrary, Auth: apiv1.AuthPublic, Handler: testHandler,
					ResponseTypes: []apiv1.ResponseSpec{{Status: 204, Description: "ok"}},
				},
				{
					Method: http.MethodGet, Pattern: "/api/v1/x", Summary: "x", Description: "x",
					Tag: apiv1.TagLibrary, Auth: apiv1.AuthPublic, Handler: testHandler,
					ResponseTypes: []apiv1.ResponseSpec{{Status: 204, Description: "ok"}},
				},
			},
			want: "duplicate route",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := GenerateRoutes(tc.routes); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("GenerateRoutes error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestNormalizePatternAndOperationID(t *testing.T) {
	path, params, err := normalizePattern("GET /api/v1/songs/{id}/lyrics")
	if err != nil {
		t.Fatal(err)
	}
	if path != "/api/v1/songs/{id}/lyrics" || len(params) != 1 || params[0] != "id" {
		t.Fatalf("normalizePattern = %q %v", path, params)
	}
	path, params, err = normalizePattern("/api/v1/files/{path...}")
	if err != nil {
		t.Fatal(err)
	}
	if path != "/api/v1/files/{path}" || len(params) != 1 || params[0] != "path" {
		t.Fatalf("wildcard normalizePattern = %q %v", path, params)
	}
	used := map[string]int{}
	id1 := makeOperationID("GET", "handleServerInfo", "/api/v1/server/info", used)
	id2 := makeOperationID("POST", "handleServerInfo", "/api/v1/server/info", used)
	if id1 != "getServerInfo" || id2 != "postServerInfo" {
		t.Fatalf("operation IDs = %q, %q", id1, id2)
	}
	// Colliding handler names fall back deterministically to path-derived IDs.
	id3 := makeOperationID("GET", "handleServerInfo", "/api/v1/other/path", used)
	if id3 == id1 || id3 == "" {
		t.Fatalf("collision operation ID = %q", id3)
	}
	if !strings.HasPrefix(id3, "get") {
		t.Fatalf("path-derived operation ID = %q", id3)
	}
}
