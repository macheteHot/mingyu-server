package sourcecfg

import (
	"path/filepath"
	"strings"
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

func TestDefaultSourceAndProxyRoundTrip(t *testing.T) {
	useDynamicTestDefs(t)
	st := openTestStore(t)
	ctx := t.Context()
	cfg := Load(ctx, st)
	cfg.Enabled["alpha"] = true
	cfg.Enabled["beta"] = true
	cfg.Default = "beta"
	cfg.Proxy["alpha"] = " http://user:pass@127.0.0.1:7890 "
	cfg.Proxy["beta"] = "socks5h://127.0.0.1:1080"
	if err := Save(ctx, st, cfg); err != nil {
		t.Fatal(err)
	}

	got := Load(ctx, st)
	if got.Default != "beta" {
		t.Fatalf("Default = %q", got.Default)
	}
	if got.Proxy["alpha"] != "http://user:pass@127.0.0.1:7890" || got.Proxy["beta"] != "socks5h://127.0.0.1:1080" {
		t.Fatalf("Proxy = %#v", got.Proxy)
	}
	if names := got.EnabledOrdered(); len(names) != 2 || names[0] != "beta" || names[1] != "alpha" {
		t.Fatalf("EnabledOrdered = %v", names)
	}
	if defs := got.Ordered(); defs[0].Name != "beta" {
		t.Fatalf("Ordered = %v", defs)
	}
	if p := ProxyFor(ctx, st, "alpha"); p != "http://user:pass@127.0.0.1:7890" {
		t.Fatalf("ProxyFor = %q", p)
	}
	if p := ProxyFor(ctx, st, "beta"); p != "socks5h://127.0.0.1:1080" {
		t.Fatalf("ProxyFor = %q", p)
	}

	cfg.Proxy["alpha"] = ""
	if err := Save(ctx, st, cfg); err != nil {
		t.Fatal(err)
	}
	if p := ProxyFor(ctx, st, "alpha"); p != "" {
		t.Fatalf("cleared proxy = %q", p)
	}
}

func TestSaveRejectsInvalidProxy(t *testing.T) {
	useDynamicTestDefs(t)
	st := openTestStore(t)
	cfg := Default()
	cfg.Enabled["alpha"] = true
	cfg.Proxy["alpha"] = "127.0.0.1:7890"
	if err := Save(t.Context(), st, cfg); err == nil || !strings.Contains(err.Error(), "代理") {
		t.Fatalf("Save error = %v", err)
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
