package sourcecfg

import (
	"path/filepath"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func useDynamicTestDefs(t *testing.T) {
	t.Helper()
	SetDynamic([]Definition{
		{Name: "alpha", Label: "Alpha", Prefix: "a", Plugin: true},
		{Name: "beta", Label: "Beta", Prefix: "b", Plugin: true},
	})
	t.Cleanup(func() { SetDynamic(nil) })
}

func TestDefaultSourceRoundTrip(t *testing.T) {
	useDynamicTestDefs(t)
	st := openTestStore(t)
	ctx := t.Context()
	if err := st.SetSetting(ctx, "source.alpha.proxy", "http://127.0.0.1:7890"); err != nil {
		t.Fatal(err)
	}
	cfg := Load(ctx, st)
	cfg.Enabled["alpha"] = true
	cfg.Enabled["beta"] = true
	cfg.Default = "beta"
	if err := Save(ctx, st, cfg); err != nil {
		t.Fatal(err)
	}

	got := Load(ctx, st)
	if got.Default != "beta" {
		t.Fatalf("Default = %q", got.Default)
	}
	if names := got.EnabledOrdered(); len(names) != 2 || names[0] != "beta" || names[1] != "alpha" {
		t.Fatalf("EnabledOrdered = %v", names)
	}
	if defs := got.Ordered(); defs[0].Name != "beta" {
		t.Fatalf("Ordered = %v", defs)
	}
	// Legacy per-source proxy settings are cleaned up on save.
	if raw, ok, err := st.Setting(ctx, "source.alpha.proxy"); err != nil || ok {
		t.Fatalf("legacy proxy setting = %q, %v, %v; want removed", raw, ok, err)
	}
}

func TestLoadMigratesLegacyOrder(t *testing.T) {
	useDynamicTestDefs(t)
	st := openTestStore(t)
	ctx := t.Context()
	if err := st.SetSetting(ctx, "source.alpha.order", "1"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, "source.beta.order", "0"); err != nil {
		t.Fatal(err)
	}
	if got := Load(ctx, st).Default; got != "beta" {
		t.Fatalf("migrated default = %q", got)
	}
}
