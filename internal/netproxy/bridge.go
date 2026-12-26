package netproxy

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type bridge struct {
	server *http.Server
}

var (
	bridgeMu sync.Mutex
	bridges  = map[string]*bridge{}
)

// LocalProxy returns a local HTTP proxy URL that tunnels every connection
// through raw. Bridges are cached per proxy URL and live for the process
// lifetime.
func LocalProxy(raw string) (string, error) {
	norm, err := Normalize(raw)
	if err != nil {
		return "", err
	}
	if norm == "" {
		return "", errNoProxy
	}
	bridgeMu.Lock()
	defer bridgeMu.Unlock()
	if existing, ok := bridges[norm]; ok {
		return "http://" + existing.server.Addr, nil
	}
	u, err := url.Parse(norm)
	if err != nil {
		return "", err
	}
	tr, err := Transport(norm)
	if err != nil {
		return "", err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	srv := &http.Server{
		ReadHeaderTimeout: 15 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodConnect {
				serveConnect(w, r, u, norm)
				return
			}
			serveForward(w, r, tr)
		}),
	}
	srv.Addr = ln.Addr().String()
	bridges[norm] = &bridge{server: srv}
	go func() { _ = srv.Serve(ln) }()
	return "http://" + srv.Addr, nil
}

// CloseBridges stops every local bridge (used by tests).
func CloseBridges() {
	bridgeMu.Lock()
	defer bridgeMu.Unlock()
	for key, b := range bridges {
		_ = b.server.Close()
		delete(bridges, key)
	}
}

func serveForward(w http.ResponseWriter, r *http.Request, tr *http.Transport) {
	out := r.Clone(r.Context())
	out.RequestURI = ""
	if out.URL.Scheme == "" {
		out.URL.Scheme = "http"
	}
	if out.URL.Host == "" {
		out.URL.Host = r.Host
	}
	for _, h := range []string{"Proxy-Connection", "Proxy-Authorization", "Connection", "Keep-Alive", "Te", "Trailer", "Upgrade"} {
		out.Header.Del(h)
	}
	resp, err := tr.RoundTrip(out)
	if err != nil {
		http.Error(w, "proxy error: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for key, values := range resp.Header {
		switch strings.ToLower(key) {
		case "connection", "keep-alive", "proxy-authenticate", "transfer-encoding", "upgrade":
			continue
		}
		for _, v := range values {
			w.Header().Add(key, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func serveConnect(w http.ResponseWriter, r *http.Request, u *url.URL, norm string) {
	target := r.Host
	if target == "" {
		target = r.URL.Host
	}
	upstream, err := dialUpstream(u, norm, target)
	if err != nil {
		http.Error(w, "proxy connect failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		_ = upstream.Close()
		http.Error(w, "hijack unsupported", http.StatusInternalServerError)
		return
	}
	client, buf, err := hijacker.Hijack()
	if err != nil {
		_ = upstream.Close()
		return
	}
	if _, err := buf.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		_ = client.Close()
		_ = upstream.Close()
		return
	}
	if err := buf.Flush(); err != nil {
		_ = client.Close()
		_ = upstream.Close()
		return
	}
	clientReader := io.Reader(client)
	if buf.Reader.Buffered() > 0 {
		clientReader = buf.Reader
	}
	go func() {
		_, _ = io.Copy(upstream, clientReader)
		if tc, ok := upstream.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	_, _ = io.Copy(client, upstream)
	_ = upstream.Close()
	_ = client.Close()
}

func dialUpstream(u *url.URL, norm, target string) (net.Conn, error) {
	switch u.Scheme {
	case "socks5", "socks5h":
		dialer, err := socksDialer(u)
		if err != nil {
			return nil, err
		}
		return dialer.Dial("tcp", target)
	case "http", "https":
		conn, err := dialProxyTCP(u)
		if err != nil {
			return nil, err
		}
		host := u.Hostname()
		port := u.Port()
		if port == "" {
			if u.Scheme == "https" {
				port = "443"
			} else {
				port = "80"
			}
		}
		_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
		req := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n", target, target)
		if u.User != nil {
			password, _ := u.User.Password()
			token := base64.StdEncoding.EncodeToString([]byte(u.User.Username() + ":" + password))
			req += "Proxy-Authorization: Basic " + token + "\r\n"
		}
		req += "\r\n"
		if _, err := io.WriteString(conn, req); err != nil {
			_ = conn.Close()
			return nil, err
		}
		br := bufio.NewReader(conn)
		resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			_ = conn.Close()
			return nil, fmt.Errorf("proxy CONNECT %s: HTTP %d", host, resp.StatusCode)
		}
		_ = conn.SetDeadline(time.Time{})
		if br.Buffered() > 0 {
			return &bufferedConn{Conn: conn, r: br}, nil
		}
		return conn, nil
	default:
		_ = norm
		return nil, fmt.Errorf("unsupported proxy scheme %q", u.Scheme)
	}
}

func dialProxyTCP(u *url.URL) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	if u.Scheme == "https" {
		raw, err := dialer.DialContext(context.Background(), "tcp", u.Host)
		if err != nil {
			return nil, err
		}
		cfg := &tls.Config{ServerName: u.Hostname(), MinVersion: tls.VersionTLS12}
		tlsConn := tls.Client(raw, cfg)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = raw.Close()
			return nil, err
		}
		return tlsConn, nil
	}
	return dialer.DialContext(context.Background(), "tcp", u.Host)
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }
