package device

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type allowedOrigin struct {
	scheme    string
	host      string
	port      string
	literalIP bool
}

// EgressProxy is a short-lived loopback HTTP/CONNECT proxy that enforces a
// strict manifest-declared connectOrigins allowlist for sandboxed plugins.
type EgressProxy struct {
	listener  net.Listener
	server    *http.Server
	transport *http.Transport
	port      int
	token     string
	allowed   []allowedOrigin
	mu        sync.Mutex
	closed    bool
	conns     map[net.Conn]struct{}
}

func StartEgressProxy(origins []string) (*EgressProxy, error) {
	parsed := parseAllowedOrigins(origins)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	rawTok := make([]byte, 16)
	_, _ = rand.Read(rawTok)
	tok := hex.EncodeToString(rawTok)

	p := &EgressProxy{
		listener: ln,
		port:     ln.Addr().(*net.TCPAddr).Port,
		token:    tok,
		allowed:  parsed,
		conns:    make(map[net.Conn]struct{}),
	}
	p.transport = &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return p.dialSafe(ctx, network, addr)
		},
	}
	p.server = &http.Server{
		Handler:           p,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = p.server.Serve(ln)
	}()
	return p, nil
}

func (p *EgressProxy) Port() int { return p.port }

func (p *EgressProxy) ProxyURL() string {
	return fmt.Sprintf("http://lever:%s@127.0.0.1:%d", p.token, p.port)
}

func (p *EgressProxy) Env() []string {
	u := p.ProxyURL()
	return []string{
		"HTTP_PROXY=" + u,
		"HTTPS_PROXY=" + u,
		"ALL_PROXY=" + u,
		"http_proxy=" + u,
		"https_proxy=" + u,
		"all_proxy=" + u,
		"NO_PROXY=",
		"no_proxy=",
	}
}

func (p *EgressProxy) Close() {
	if p == nil {
		return
	}
	_ = p.server.Close()
	_ = p.listener.Close()
	if p.transport != nil {
		p.transport.CloseIdleConnections()
	}
	p.mu.Lock()
	p.closed = true
	conns := make([]net.Conn, 0, len(p.conns))
	for c := range p.conns {
		conns = append(conns, c)
	}
	p.conns = nil
	p.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

func (p *EgressProxy) trackConn(c net.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.conns == nil {
		_ = c.Close()
		return false
	}
	p.conns[c] = struct{}{}
	return true
}

func (p *EgressProxy) untrackConn(c net.Conn) {
	p.mu.Lock()
	if p.conns != nil {
		delete(p.conns, c)
	}
	p.mu.Unlock()
	_ = c.Close()
}

func (p *EgressProxy) checkProxyAuth(r *http.Request) bool {
	hdr := r.Header.Get("Proxy-Authorization")
	if !strings.HasPrefix(hdr, "Basic ") {
		return false
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(hdr, "Basic "))
	if err != nil {
		return false
	}
	expected := "lever:" + p.token
	return subtle.ConstantTimeCompare(decoded, []byte(expected)) == 1
}

func normalizeSchemeHostPort(scheme, hostport string) (string, string) {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return strings.ToLower(strings.Trim(host, "[]")), port
}

func (p *EgressProxy) matchOrigin(scheme, hostport string) (allowedOrigin, bool) {
	if len(p.allowed) == 0 {
		return allowedOrigin{}, false
	}
	host, port := normalizeSchemeHostPort(scheme, hostport)
	for _, a := range p.allowed {
		if a.host == host && a.port == port && a.scheme == scheme {
			return a, true
		}
	}
	return allowedOrigin{}, false
}

// dialSafe prevents DNS-rebinding SSRF to loopback / link-local / unspecified
// addresses when a hostname (rather than an explicit literal IP) was allowlisted.
func (p *EgressProxy) dialSafe(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	trimmedHost := strings.ToLower(strings.Trim(host, "[]"))
	literalAllowed := false
	for _, a := range p.allowed {
		if a.literalIP && a.host == trimmedHost && a.port == port {
			literalAllowed = true
			break
		}
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, trimmedHost)
	if err != nil {
		return nil, err
	}
	var targetIP net.IP
	for _, ipa := range ips {
		ip := ipa.IP
		if !literalAllowed && (ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()) {
			continue
		}
		targetIP = ip
		break
	}
	if targetIP == nil {
		return nil, errors.New("resolved IP blocked by egress policy")
	}
	dialer := net.Dialer{Timeout: 10 * time.Second}
	return dialer.DialContext(ctx, network, net.JoinHostPort(targetIP.String(), port))
}

func (p *EgressProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !p.checkProxyAuth(r) {
		w.Header().Set("Proxy-Authenticate", `Basic realm="lever-egress"`)
		http.Error(w, "Proxy authentication required", http.StatusProxyAuthRequired)
		return
	}
	if r.Method == http.MethodConnect {
		if _, ok := p.matchOrigin("https", r.Host); !ok {
			http.Error(w, "Blocked by Lever plugin egress policy", http.StatusForbidden)
			return
		}
		host, port := normalizeSchemeHostPort("https", r.Host)
		targetConn, err := p.dialSafe(r.Context(), "tcp", net.JoinHostPort(host, port))
		if err != nil {
			http.Error(w, "Upstream dial failed", http.StatusBadGateway)
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			targetConn.Close()
			http.Error(w, "Hijacking unsupported", http.StatusInternalServerError)
			return
		}
		clientConn, _, err := hj.Hijack()
		if err != nil {
			targetConn.Close()
			return
		}
		if !p.trackConn(targetConn) {
			clientConn.Close()
			return
		}
		if !p.trackConn(clientConn) {
			p.untrackConn(targetConn)
			return
		}
		_, _ = clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
		go func() {
			defer p.untrackConn(targetConn)
			defer p.untrackConn(clientConn)
			_, _ = io.Copy(targetConn, clientConn)
		}()
		go func() {
			defer p.untrackConn(targetConn)
			defer p.untrackConn(clientConn)
			_, _ = io.Copy(clientConn, targetConn)
		}()
		return
	}

	if r.URL == nil || r.URL.Host == "" {
		http.Error(w, "Absolute URL required", http.StatusBadRequest)
		return
	}
	scheme := strings.ToLower(r.URL.Scheme)
	if scheme == "" {
		scheme = "http"
	}
	if _, ok := p.matchOrigin(scheme, r.URL.Host); !ok {
		http.Error(w, "Blocked by Lever plugin egress policy", http.StatusForbidden)
		return
	}
	outReq := r.Clone(r.Context())
	outReq.RequestURI = ""
	outReq.Header.Del("Proxy-Authorization")
	outReq.Header.Del("Proxy-Connection")
	resp, err := p.transport.RoundTrip(outReq)
	if err != nil {
		http.Error(w, "Upstream request failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for k, vals := range resp.Header {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func parseAllowedOrigins(origins []string) []allowedOrigin {
	out := make([]allowedOrigin, 0, len(origins))
	for _, raw := range origins {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.Host == "" {
			continue
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme != "http" && scheme != "https" {
			continue
		}
		host := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
		port := u.Port()
		if port == "" {
			if scheme == "https" {
				port = "443"
			} else {
				port = "80"
			}
		}
		out = append(out, allowedOrigin{
			scheme:    scheme,
			host:      host,
			port:      port,
			literalIP: net.ParseIP(host) != nil,
		})
	}
	return out
}
