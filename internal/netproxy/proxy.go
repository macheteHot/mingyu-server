// Package netproxy builds HTTP clients and subprocess proxy settings from a
// per-source proxy URL (http, https, socks5 or socks5h).
package netproxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	xproxy "golang.org/x/net/proxy"
)

// Normalize validates and canonicalizes a proxy URL. An empty string means
// direct (or the process environment, for callers that preserve it).
func Normalize(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("代理地址格式不正确")
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
		u.Scheme = strings.ToLower(u.Scheme)
	default:
		return "", fmt.Errorf("代理地址只支持 http、https、socks5、socks5h")
	}
	if u.Hostname() == "" {
		return "", fmt.Errorf("代理地址缺少主机名")
	}
	if u.Port() == "" {
		return "", fmt.Errorf("代理地址需要包含端口")
	}
	if u.Path != "" && u.Path != "/" {
		return "", fmt.Errorf("代理地址不能包含路径")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("代理地址不能包含查询参数")
	}
	u.Path = ""
	u.RawPath = ""
	return u.String(), nil
}

func parse(raw string) (*url.URL, error) {
	norm, err := Normalize(raw)
	if err != nil {
		return nil, err
	}
	if norm == "" {
		return nil, nil
	}
	u, err := url.Parse(norm)
	if err != nil {
		return nil, err
	}
	return u, nil
}

// Transport returns a cloned transport configured for the proxy. An empty
// proxy preserves the default ProxyFromEnvironment behavior.
func Transport(raw string) (*http.Transport, error) {
	u, err := parse(raw)
	if err != nil {
		return nil, err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if u == nil {
		return tr, nil
	}
	switch u.Scheme {
	case "http", "https":
		tr.Proxy = http.ProxyURL(u)
	case "socks5", "socks5h":
		dialer, err := socksDialer(u)
		if err != nil {
			return nil, err
		}
		tr.Proxy = nil
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if cd, ok := dialer.(xproxy.ContextDialer); ok {
				return cd.DialContext(ctx, network, addr)
			}
			type result struct {
				conn net.Conn
				err  error
			}
			ch := make(chan result, 1)
			go func() {
				conn, err := dialer.Dial(network, addr)
				ch <- result{conn, err}
			}()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case res := <-ch:
				return res.conn, res.err
			}
		}
	}
	return tr, nil
}

func socksDialer(u *url.URL) (xproxy.Dialer, error) {
	var auth *xproxy.Auth
	if u.User != nil {
		password, _ := u.User.Password()
		auth = &xproxy.Auth{User: u.User.Username(), Password: password}
	}
	dialer, err := xproxy.SOCKS5("tcp", u.Host, auth, &net.Dialer{Timeout: 15 * time.Second})
	if err != nil {
		return nil, err
	}
	return dialer, nil
}

var (
	transportMu sync.Mutex
	transports  = map[string]*http.Transport{}
)

// Client returns an HTTP client for the configured proxy. Transports are
// cached per proxy URL so connection pools are reused across requests.
func Client(raw string, timeout time.Duration) (*http.Client, error) {
	norm, err := Normalize(raw)
	if err != nil {
		return nil, err
	}
	transportMu.Lock()
	tr := transports[norm]
	transportMu.Unlock()
	if tr == nil {
		built, err := Transport(norm)
		if err != nil {
			return nil, err
		}
		transportMu.Lock()
		if existing := transports[norm]; existing != nil {
			tr = existing
		} else {
			transports[norm] = built
			tr = built
		}
		transportMu.Unlock()
	}
	return &http.Client{Transport: tr, Timeout: timeout}, nil
}

// Env returns a copy of base with HTTP(S)/ALL proxy variables pointing at the
// local bridge for raw. An empty proxy leaves base untouched. The bridge makes
// every outbound HTTP client and subprocess shares one proxy implementation,
// including SOCKS5, without per-tool SOCKS dependencies.
func Env(base []string, raw string) ([]string, error) {
	norm, err := Normalize(raw)
	if err != nil {
		return nil, err
	}
	if norm == "" {
		return base, nil
	}
	local, err := LocalProxy(norm)
	if err != nil {
		return nil, err
	}
	overrides := map[string]string{
		"HTTP_PROXY":  local,
		"HTTPS_PROXY": local,
		"ALL_PROXY":   local,
		"http_proxy":  local,
		"https_proxy": local,
		"all_proxy":   local,
		"NO_PROXY":    "",
		"no_proxy":    "",
	}
	out := make([]string, 0, len(base)+len(overrides))
	for _, entry := range base {
		key, _, _ := strings.Cut(entry, "=")
		if _, replaced := overrides[key]; replaced {
			continue
		}
		out = append(out, entry)
	}
	for key, value := range overrides {
		out = append(out, key+"="+value)
	}
	return out, nil
}

// ClientOrEnv builds a client for raw, falling back to the default transport
// on an invalid value (Load already rejects invalid values).
func ClientOrEnv(raw string, timeout time.Duration) *http.Client {
	client, err := Client(raw, timeout)
	if err != nil {
		return &http.Client{Timeout: timeout}
	}
	return client
}

var errNoProxy = errors.New("no proxy configured")
