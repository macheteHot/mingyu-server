package plugin

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Discover new constants too, so adding a capability cannot silently bypass the test.
func TestProtocolDocumentation(t *testing.T) {
	want := map[string][]string{}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			d, ok := decl.(*ast.GenDecl)
			if !ok || d.Tok != token.CONST {
				continue
			}
			for _, spec := range d.Specs {
				v := spec.(*ast.ValueSpec)
				for i, name := range v.Names {
					for prefix, group := range map[string]string{"Cap": "Capability", "Code": "ErrorCode", "ConfigType": "ConfigType"} {
						if !strings.HasPrefix(name.Name, prefix) {
							continue
						}
						if i >= len(v.Values) {
							t.Fatalf("missing literal for %s", name)
						}
						lit, ok := v.Values[i].(*ast.BasicLit)
						if !ok || lit.Kind != token.STRING {
							t.Fatalf("expected string literal for %s", name)
						}
						value, err := strconv.Unquote(lit.Value)
						if err != nil {
							t.Fatal(err)
						}
						want[group] = append(want[group], value)
					}
				}
			}
		}
	}
	read := func(path string) []byte {
		b, err := os.ReadFile(filepath.Join("..", "..", "docs", path))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	check := func(path, group string, got, expected []string) {
		slices.Sort(got)
		slices.Sort(expected)
		if len(expected) == 0 || !slices.Equal(got, expected) {
			t.Errorf("%s %s: got %v, want %v", path, group, got, expected)
		}
	}
	var schema struct {
		Defs map[string]struct {
			Enum       []string                   `json:"enum"`
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"$defs"`
	}
	const path = "schema/plugin-v1.schema.json"
	if err := json.Unmarshal(read(path), &schema); err != nil {
		t.Fatal(err)
	}
	for group, values := range want {
		check(path, group, schema.Defs[group].Enum, values)
	}
	for _, model := range []any{Manifest{}, ConfigField{}, ConfigOption{}, Track{}, LyricsResult{}, MetadataResult{}, Error{}, HealthResult{}} {
		typ := reflect.TypeOf(model)
		var fields, properties []string
		for i := 0; i < typ.NumField(); i++ {
			key, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
			if key != "-" {
				fields = append(fields, key)
			}
		}
		for key := range schema.Defs[typ.Name()].Properties {
			properties = append(properties, key)
		}
		check(path, typ.Name(), properties, fields)
	}
	rows := regexp.MustCompile("(?m)^\\| `([^`]+)` \\|")
	typeList := regexp.MustCompile("(?s)`type`[ (（]+([^）)]+)[）)]")
	inline := regexp.MustCompile("`([^`]+)`")
	for _, doc := range []string{"plugin-protocol.md", "plugin-protocol.zh-CN.md", "plugin-development.md", "plugin-development.zh-CN.md"} {
		body := read(doc)
		var caps, codes, types []string
		for _, row := range rows.FindAllSubmatch(body, -1) {
			key := string(row[1])
			if strings.Contains(key, ".") {
				caps = append(caps, key)
			} else {
				codes = append(codes, key)
			}
		}
		if list := typeList.FindSubmatch(body); list != nil {
			for _, item := range inline.FindAllSubmatch(list[1], -1) {
				types = append(types, string(item[1]))
			}
		}
		check(doc, "Capability", caps, want["Capability"])
		check(doc, "ErrorCode", codes, want["ErrorCode"])
		check(doc, "ConfigType", types, want["ConfigType"])
	}
}
