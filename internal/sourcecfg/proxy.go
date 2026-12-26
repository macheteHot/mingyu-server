package sourcecfg

import (
	"context"

	"github.com/macheteHot/mingyu-server/internal/netproxy"
	"github.com/macheteHot/mingyu-server/internal/store"
)

// ProxyKey is the setting key holding one source's proxy URL.
func ProxyKey(name string) string { return "source." + name + ".proxy" }

// NormalizeProxy validates a proxy URL (http, https, socks5, socks5h).
func NormalizeProxy(raw string) (string, error) { return netproxy.Normalize(raw) }

// ProxyFor returns a source's current proxy URL. An empty string means direct.
func ProxyFor(ctx context.Context, st *store.Store, name string) string {
	if st == nil {
		return ""
	}
	v, _, err := st.Setting(ctx, ProxyKey(name))
	if err != nil {
		return ""
	}
	norm, err := netproxy.Normalize(v)
	if err != nil {
		return ""
	}
	return norm
}
