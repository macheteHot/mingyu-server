package netproxy

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNormalize(t *testing.T) {
	valid := map[string]string{
		"http://127.0.0.1:7890":            "http://127.0.0.1:7890",
		"https://proxy.local:8443":         "https://proxy.local:8443",
		"socks5://user:pass@10.0.0.1:1080": "socks5://user:pass@10.0.0.1:1080",
		" SOCKS5H://127.0.0.1:1080/ ":      "socks5h://127.0.0.1:1080",
		"":                                 "",
	}
	for in, want := range valid {
		got, err := Normalize(in)
		if err != nil || got != want {
			t.Errorf("Normalize(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"127.0.0.1:7890",
		"ftp://127.0.0.1:21",
		"http://127.0.0.1",
		"http://127.0.0.1:7890/path",
		"socks5://:1080",
	} {
		if _, err := Normalize(in); err == nil {
			t.Errorf("Normalize(%q) accepted an invalid proxy", in)
		}
	}
}

type testHTTPProxy struct {
	server *httptest.Server
	hits   atomic.Int32
	auth   string
}

func newTestHTTPProxy(t *testing.T) *testHTTPProxy {
	t.Helper()
	p := &testHTTPProxy{}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p.auth != "" && r.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte(p.auth)) {
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		p.hits.Add(1)
		if r.Method == http.MethodConnect {
			up, err := net.DialTimeout("tcp", r.Host, 5*time.Second)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			hj, ok := w.(http.Hijacker)
			if !ok {
				_ = up.Close()
				http.Error(w, "no hijack", http.StatusInternalServerError)
				return
			}
			client, buf, err := hj.Hijack()
			if err != nil {
				_ = up.Close()
				return
			}
			_, _ = buf.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
			_ = buf.Flush()
			go func() {
				_, _ = io.Copy(up, client)
				_ = up.Close()
			}()
			_, _ = io.Copy(client, up)
			_ = client.Close()
			return
		}
		out := r.Clone(context.Background())
		out.RequestURI = ""
		if out.URL.Scheme == "" {
			out.URL.Scheme = "http"
		}
		if out.URL.Host == "" {
			out.URL.Host = r.Host
		}
		resp, err := transport.RoundTrip(out)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for key, values := range resp.Header {
			for _, v := range values {
				w.Header().Add(key, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	t.Cleanup(p.server.Close)
	return p
}

type testSOCKSProxy struct {
	ln       net.Listener
	hits     atomic.Int32
	auth     string // "user:pass" or empty
	stopOnce sync.Once
}

func newTestSOCKSProxy(t *testing.T, auth string) *testSOCKSProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &testSOCKSProxy{ln: ln, auth: auth}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go p.handle(conn)
		}
	}()
	t.Cleanup(p.close)
	return p
}

func (p *testSOCKSProxy) close() {
	p.stopOnce.Do(func() { _ = p.ln.Close() })
}

func (p *testSOCKSProxy) url(scheme string) string {
	host := p.ln.Addr().String()
	if p.auth != "" {
		return scheme + "://" + p.auth + "@" + host
	}
	return scheme + "://" + host
}

func (p *testSOCKSProxy) handle(conn net.Conn) {
	defer conn.Close()
	br := bufio.NewReader(conn)
	head := make([]byte, 2)
	if _, err := io.ReadFull(br, head); err != nil || head[0] != 5 {
		return
	}
	methods := make([]byte, int(head[1]))
	if _, err := io.ReadFull(br, methods); err != nil {
		return
	}
	if p.auth != "" {
		if _, err := conn.Write([]byte{5, 2}); err != nil {
			return
		}
		ver, err := br.ReadByte()
		if err != nil || ver != 1 {
			return
		}
		ulen, err := br.ReadByte()
		if err != nil {
			return
		}
		user := make([]byte, int(ulen))
		if _, err := io.ReadFull(br, user); err != nil {
			return
		}
		plen, err := br.ReadByte()
		if err != nil {
			return
		}
		pass := make([]byte, int(plen))
		if _, err := io.ReadFull(br, pass); err != nil {
			return
		}
		if string(user)+":"+string(pass) == p.auth {
			_, _ = conn.Write([]byte{1, 0})
		} else {
			_, _ = conn.Write([]byte{1, 1})
			return
		}
	} else {
		if _, err := conn.Write([]byte{5, 0}); err != nil {
			return
		}
	}
	req := make([]byte, 4)
	if _, err := io.ReadFull(br, req); err != nil || req[0] != 5 || req[1] != 1 {
		return
	}
	var host string
	switch req[3] {
	case 1:
		ip := make([]byte, 4)
		if _, err := io.ReadFull(br, ip); err != nil {
			return
		}
		host = net.IP(ip).String()
	case 3:
		n, err := br.ReadByte()
		if err != nil {
			return
		}
		name := make([]byte, int(n))
		if _, err := io.ReadFull(br, name); err != nil {
			return
		}
		host = string(name)
	case 4:
		ip := make([]byte, 16)
		if _, err := io.ReadFull(br, ip); err != nil {
			return
		}
		host = net.IP(ip).String()
	default:
		return
	}
	portBytes := make([]byte, 2)
	if _, err := io.ReadFull(br, portBytes); err != nil {
		return
	}
	target := net.JoinHostPort(host, fmt.Sprint(binary.BigEndian.Uint16(portBytes)))
	up, err := net.DialTimeout("tcp", target, 5*time.Second)
	if err != nil {
		_, _ = conn.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer up.Close()
	p.hits.Add(1)
	_, _ = conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	go func() {
		_, _ = io.Copy(up, br)
		if tc, ok := up.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	_, _ = io.Copy(conn, up)
}

func TestClientThroughHTTPAndSOCKSProxies(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "through-proxy")
	}))
	defer target.Close()

	httpProxy := newTestHTTPProxy(t)
	httpProxy.auth = "user:pass"
	socksProxy := newTestSOCKSProxy(t, "")
	socksAuthProxy := newTestSOCKSProxy(t, "alice:secret")

	cases := []struct {
		name    string
		proxy   string
		counter *atomic.Int32
	}{
		{"http-auth", "http://user:pass@" + strings.TrimPrefix(httpProxy.server.URL, "http://"), &httpProxy.hits},
		{"socks5", socksProxy.url("socks5"), &socksProxy.hits},
		{"socks5h-auth", socksAuthProxy.url("socks5h"), &socksAuthProxy.hits},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := tc.counter.Load()
			client, err := Client(tc.proxy, 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := client.Get(target.URL)
			if err != nil {
				t.Fatalf("GET through proxy: %v", err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if string(body) != "through-proxy" {
				t.Fatalf("body = %q", body)
			}
			if tc.counter.Load() <= before {
				t.Fatal("request did not pass through the proxy")
			}
		})
	}
}

func TestBridgeHandlesHTTPAndTLSThroughProxies(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "plain-ok")
	}))
	defer plain.Close()
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "tls-ok")
	}))
	defer tlsSrv.Close()

	httpProxy := newTestHTTPProxy(t)
	httpProxy.auth = "u:p"
	socksProxy := newTestSOCKSProxy(t, "")

	cases := []struct {
		name  string
		proxy string
		hits  *atomic.Int32
	}{
		{"http-upstream", "http://u:p@" + strings.TrimPrefix(httpProxy.server.URL, "http://"), &httpProxy.hits},
		{"socks-upstream", socksProxy.url("socks5"), &socksProxy.hits},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			local, err := LocalProxy(tc.proxy)
			if err != nil {
				t.Fatal(err)
			}
			localURL, err := url.Parse(local)
			if err != nil {
				t.Fatal(err)
			}
			env, err := Env([]string{"PATH=/bin", "HTTP_PROXY=http://old:1", "NO_PROXY=*"}, tc.proxy)
			if err != nil {
				t.Fatal(err)
			}
			joined := strings.Join(env, "\n")
			if !strings.Contains(joined, "HTTP_PROXY="+local) || !strings.Contains(joined, "HTTPS_PROXY="+local) ||
				strings.Contains(joined, "old:1") || strings.Contains(joined, "NO_PROXY=*") {
				t.Fatalf("proxy env = %q", joined)
			}
			client := &http.Client{
				Timeout: 5 * time.Second,
				Transport: &http.Transport{
					Proxy:           http.ProxyURL(localURL),
					TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
				},
			}
			for _, u := range []string{plain.URL, tlsSrv.URL} {
				before := tc.hits.Load()
				resp, err := client.Get(u)
				if err != nil {
					t.Fatalf("GET %s through bridge: %v", u, err)
				}
				_, _ = io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if tc.hits.Load() <= before {
					t.Fatalf("GET %s did not reach the upstream proxy", u)
				}
			}
		})
	}
	CloseBridges()
}
