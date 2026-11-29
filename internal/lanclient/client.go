// Package lanclient reads an explicitly shared Chat directly from its Host.
// Discovery only suggests an address. The signed grant pins the TLS identity.
package lanclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"lever/internal/bonjour"
	p "lever/internal/remoteproto"
)

const lanDialTimeout = 1500 * time.Millisecond

type route struct {
	address, token string
	grant          p.SignedGrant
}
type Client struct {
	Discover      func(context.Context, string) (string, error)
	DiscoverAddrs func(context.Context, string) ([]string, error)
	// A signed grant contains public identities. Only the native controller
	// holds the private key needed to use it after an app restart.
	LoadGrant         func(key string) string
	SaveGrant         func(key, token string)
	OnAddressResolved func(st p.ClientState, host, addr string)
	mu                sync.Mutex
	routes            map[string]route
	misses            map[string]time.Time
	staleSaved        map[string]bool
	transports        map[string]*http.Transport
}

func tlsConfig(pub []byte) *tls.Config {
	pinned := append([]byte(nil), pub...)
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		// The self-signed leaf is authenticated by its Hub-registered Ed25519 key.
		InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			_, err := p.PeerCertificate(cs, pinned)
			return err
		},
	}
}

func routeKey(st p.ClientState, host string) string {
	return st.Membership.Hub.ID + "/" + st.Membership.SpaceID + "/" + st.Membership.DeviceID + "/" + host
}

func (c *Client) RememberHost(st p.ClientState, host, token string) {
	s, err := p.ParseGrant(token)
	if err != nil || !s.Valid(st.Membership.Hub, host, st.Membership.SpaceID, s.Grant.Policy, time.Now()) || s.Grant.Controller.ID != st.Membership.DeviceID {
		return
	}
	key := routeKey(st, host)
	c.mu.Lock()
	r := c.routes[key]
	if r.grant.Grant.Policy > s.Grant.Policy || (r.grant.Grant.Policy == s.Grant.Policy && r.grant.Grant.Expires >= s.Grant.Expires-120) {
		c.mu.Unlock()
		return
	}
	r.grant, r.token = s, token
	if c.routes == nil {
		c.routes = make(map[string]route)
	}
	c.routes[key] = r
	c.mu.Unlock()
	if c.SaveGrant != nil {
		c.SaveGrant(key, token)
	}
}

// Forget drops grants and transports from an explicitly detached pairing.
func (c *Client) Forget(st p.ClientState) {
	prefix := st.Membership.Hub.ID + "/" + st.Membership.SpaceID + "/" + st.Membership.DeviceID + "/"
	var closed []*http.Transport
	c.mu.Lock()
	for key, r := range c.routes {
		if strings.HasPrefix(key, prefix) {
			poolKey := r.address + "|" + string(r.grant.Grant.Host.PublicKey)
			if tr := c.transports[poolKey]; tr != nil {
				closed = append(closed, tr)
				delete(c.transports, poolKey)
			}
			delete(c.routes, key)
			delete(c.misses, key)
			delete(c.staleSaved, key)
		}
	}
	c.mu.Unlock()
	for _, tr := range closed {
		tr.CloseIdleConnections()
	}
}

func (c *Client) NetworkChanged() {
	c.mu.Lock()
	clear(c.misses)
	clear(c.staleSaved)
	for key, r := range c.routes {
		r.address = ""
		c.routes[key] = r
	}
	transports := c.transports
	c.transports = nil
	c.mu.Unlock()
	for _, tr := range transports {
		tr.CloseIdleConnections()
	}
}

// ResetIdle closes idle pooled connections and clears discovery backoff without
// dropping verified routes, allowing foreground resume or manual refresh to
// recover cleanly from OS-suspended sockets.
func (c *Client) ResetIdle() {
	c.mu.Lock()
	clear(c.misses)
	clear(c.staleSaved)
	transports := make([]*http.Transport, 0, len(c.transports))
	for _, tr := range c.transports {
		transports = append(transports, tr)
	}
	c.mu.Unlock()
	for _, tr := range transports {
		tr.CloseIdleConnections()
	}
}

func (c *Client) ClearDiscoveryBackoff() {
	c.mu.Lock()
	clear(c.misses)
	clear(c.staleSaved)
	c.mu.Unlock()
}

func (c *Client) clearRouteAddress(key string, r route) {
	var stale *http.Transport
	c.mu.Lock()
	if current := c.routes[key]; current.address == r.address && current.token == r.token {
		current.address = ""
		c.routes[key] = current
	}
	if r.address != "" && len(r.grant.Grant.Host.PublicKey) > 0 {
		poolKey := r.address + "|" + string(r.grant.Grant.Host.PublicKey)
		if tr := c.transports[poolKey]; tr != nil {
			stale = tr
			delete(c.transports, poolKey)
		}
	}
	c.mu.Unlock()
	if stale != nil {
		stale.CloseIdleConnections()
	}
}

func (c *Client) pooledTransport(r route) *http.Transport {
	tKey := r.address + "|" + string(r.grant.Grant.Host.PublicKey)
	c.mu.Lock()
	if tr := c.transports[tKey]; tr != nil {
		c.mu.Unlock()
		return tr
	}
	dialer := &net.Dialer{Timeout: lanDialTimeout, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		DialContext:           dialer.DialContext,
		MaxIdleConns:          12,
		MaxIdleConnsPerHost:   6,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
		TLSClientConfig:       tlsConfig(r.grant.Grant.Host.PublicKey),
	}
	if c.transports == nil {
		c.transports = map[string]*http.Transport{}
	}
	c.transports[tKey] = tr
	c.mu.Unlock()
	return tr
}

func (c *Client) discoverAddrs(ctx context.Context, host string) ([]string, error) {
	if c.DiscoverAddrs != nil {
		return c.DiscoverAddrs(ctx, host)
	}
	if c.Discover != nil {
		addr, err := c.Discover(ctx, host)
		if err != nil {
			return nil, err
		}
		if addr == "" {
			return nil, errors.New("Host not on this LAN")
		}
		return []string{addr}, nil
	}
	return bonjour.DiscoverAddrs(ctx, host)
}

func verifyTLSAddr(ctx context.Context, addr string, pub []byte) error {
	dialer := tls.Dialer{
		NetDialer: &net.Dialer{Timeout: lanDialTimeout, KeepAlive: 30 * time.Second},
		Config:    tlsConfig(pub),
	}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	_ = conn.Close()
	return nil
}

func pickReachableAddr(ctx context.Context, addrs []string, pub []byte) (string, error) {
	if len(addrs) == 0 {
		return "", errors.New("Host not on this LAN")
	}
	if len(addrs) == 1 {
		return addrs[0], nil
	}
	probeCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	winner := make(chan string, 1)
	var (
		wg       sync.WaitGroup
		errMu    sync.Mutex
		firstErr error
	)
	for _, addr := range addrs {
		if addr == "" {
			continue
		}
		wg.Add(1)
		go func(candidate string) {
			defer wg.Done()
			if err := verifyTLSAddr(probeCtx, candidate, pub); err != nil {
				errMu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				errMu.Unlock()
				return
			}
			select {
			case winner <- candidate:
				cancel()
			default:
			}
		}(addr)
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case addr := <-winner:
		cancel()
		return addr, nil
	case <-done:
		select {
		case addr := <-winner:
			return addr, nil
		default:
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if firstErr != nil {
			return "", firstErr
		}
		return "", errors.New("Host not on this LAN")
	}
}

// resolveDirectAddr races Bonjour discovery against the saved LAN address using
// TLS 1.3 leaf-key verification so a blackholed address from a previous network
// never blocks discovery on the new LAN, while still succeeding immediately on
// networks where mDNS is disabled.
func (c *Client) resolveDirectAddr(ctx context.Context, key string, st p.ClientState, host string, pub []byte, forceDiscover, staleSaved bool) (string, error) {
	probeCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	winner := make(chan string, 1)
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		seen     = map[string]bool{}
		firstErr error
	)
	recordErr := func(err error) {
		if err == nil {
			return
		}
		mu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		mu.Unlock()
	}
	tryAddr := func(addr string, isSaved bool) {
		if addr == "" {
			return
		}
		mu.Lock()
		if seen[addr] {
			mu.Unlock()
			return
		}
		seen[addr] = true
		mu.Unlock()
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := verifyTLSAddr(probeCtx, addr, pub)
			if err == nil {
				if isSaved {
					c.mu.Lock()
					delete(c.staleSaved, key)
					c.mu.Unlock()
				}
				select {
				case winner <- addr:
					cancel()
				default:
				}
				return
			}
			if isSaved && probeCtx.Err() == nil {
				c.mu.Lock()
				if c.staleSaved == nil {
					c.staleSaved = map[string]bool{}
				}
				c.staleSaved[key] = true
				c.mu.Unlock()
			}
			recordErr(err)
		}()
	}

	saved := ""
	if st.LANAddr != "" && host == st.Membership.Hub.ID {
		saved = st.LANAddr
	}
	if saved != "" && !forceDiscover && !staleSaved {
		tryAddr(saved, true)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		addrs, err := c.discoverAddrs(probeCtx, host)
		if err != nil {
			recordErr(err)
			if saved != "" && !forceDiscover && staleSaved && probeCtx.Err() == nil {
				tryAddr(saved, true)
			}
			return
		}
		for _, addr := range addrs {
			tryAddr(addr, false)
		}
		if len(addrs) == 0 && saved != "" && !forceDiscover && staleSaved && probeCtx.Err() == nil {
			tryAddr(saved, true)
		}
	}()

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case addr := <-winner:
		cancel()
		return addr, nil
	case <-done:
		select {
		case addr := <-winner:
			return addr, nil
		default:
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if firstErr != nil {
			return "", firstErr
		}
		return "", errors.New("Host not on this LAN")
	}
}

func (c *Client) ensureHubGrant(ctx context.Context, key string, st p.ClientState, host string, r *route) error {
	var out struct {
		Grant string `json:"grant"`
	}
	if err := st.Do(ctx, "GET", st.SpacePath()+"/devices/"+url.PathEscape(host)+"/lan", nil, &out); err != nil {
		return err
	}
	s, err := p.ParseGrant(out.Grant)
	if err != nil || !s.Valid(st.Membership.Hub, host, st.Membership.SpaceID, s.Grant.Policy, time.Now()) || s.Grant.Controller.ID != st.Membership.DeviceID {
		return errors.New("invalid Hub authorization for LAN")
	}
	r.token, r.grant = out.Grant, s
	if c.SaveGrant != nil {
		c.SaveGrant(key, out.Grant)
	}
	return nil
}

func (c *Client) readRoute(ctx context.Context, st p.ClientState, host string, renew, forceDiscover bool) (route, bool, error) {
	key := routeKey(st, host)
	c.mu.Lock()
	r := c.routes[key]
	staleSaved := c.staleSaved[key]
	c.mu.Unlock()

	if r.token == "" && !renew {
		token := st.DirectGrant
		if token == "" && c.LoadGrant != nil {
			token = c.LoadGrant(key)
		}
		s, err := p.ParseGrant(token)
		if err == nil && s.Authentic(st.Membership.Hub, host, st.Membership.SpaceID) && s.Grant.Controller.ID == st.Membership.DeviceID {
			r.token, r.grant = token, s
		}
	}
	if st.IsDirect() && (r.token == "" || renew) {
		if r.token == "" {
			return route{}, false, errors.New("缺少局域网直连凭证，请重新扫码配对")
		}
		return route{}, false, errors.New("电脑端已撤销此设备的局域网授权")
	}

	discovered := false
	if r.address == "" || forceDiscover {
		discovered = true
		if st.IsDirect() {
			address, err := c.resolveDirectAddr(ctx, key, st, host, r.grant.Grant.Host.PublicKey, forceDiscover, staleSaved)
			if err != nil {
				return route{}, discovered, err
			}
			r.address = address
		} else {
			useCooldown := !forceDiscover && c.Discover == nil && c.DiscoverAddrs == nil
			if useCooldown {
				c.mu.Lock()
				until := c.misses[key]
				c.mu.Unlock()
				if time.Now().Before(until) {
					return route{}, false, errors.New("LAN discovery cooling down")
				}
			}
			addrs, err := c.discoverAddrs(ctx, host)
			if err != nil || len(addrs) == 0 {
				if useCooldown {
					c.mu.Lock()
					if c.misses == nil {
						c.misses = map[string]time.Time{}
					}
					c.misses[key] = time.Now().Add(15 * time.Second)
					c.mu.Unlock()
				}
				if err == nil {
					err = errors.New("Host not on this LAN")
				}
				return route{}, discovered, err
			}
			if r.token == "" || renew {
				if err := c.ensureHubGrant(ctx, key, st, host, &r); err != nil {
					return route{}, discovered, err
				}
				renew = false
			}
			address, err := pickReachableAddr(ctx, addrs, r.grant.Grant.Host.PublicKey)
			if err != nil {
				if useCooldown {
					c.mu.Lock()
					if c.misses == nil {
						c.misses = map[string]time.Time{}
					}
					c.misses[key] = time.Now().Add(15 * time.Second)
					c.mu.Unlock()
				}
				return route{}, discovered, err
			}
			r.address = address
		}
	}
	if !st.IsDirect() && (r.token == "" || renew) {
		if err := c.ensureHubGrant(ctx, key, st, host, &r); err != nil {
			return route{}, discovered, err
		}
	}
	c.mu.Lock()
	if c.routes == nil {
		c.routes = map[string]route{}
	}
	c.routes[key] = r
	c.mu.Unlock()
	if discovered && st.IsDirect() && host == st.Membership.Hub.ID && r.address != "" && r.address != st.LANAddr && c.OnAddressResolved != nil {
		c.OnAddressResolved(st, host, r.address)
	}
	return r, discovered, nil
}
func (c *Client) exchange(ctx context.Context, st p.ClientState, host, method, path string, body []byte, out any) error {
	r, discovered, err := c.readRoute(ctx, st, host, false, false)
	if err != nil {
		return err
	}
	err = c.direct(ctx, st, r, method, path, body, out)
	var response *p.HTTPError
	if errors.As(err, &response) && response.Status == 403 && response.Message == "LAN authorization expired or revoked" {
		if st.IsDirect() || response.Revoked {
			return err
		}
		fresh, _, renewErr := c.readRoute(ctx, st, host, true, false)
		if renewErr != nil {
			return err
		}
		r = fresh
		err = c.direct(ctx, st, r, method, path, body, out)
	}
	if err != nil && !errors.As(err, &response) {
		c.clearRouteAddress(routeKey(st, host), r)
		// If a saved or cached IP/port failed (e.g. Host restarted on a new port
		// or changed Wi-Fi IP), fall back to Bonjour discovery once.
		if (st.IsDirect() || method == http.MethodGet) && !discovered && ctx.Err() == nil {
			if fresh, _, discErr := c.readRoute(ctx, st, host, false, true); discErr == nil && fresh.address != r.address {
				r = fresh
				err = c.direct(ctx, st, r, method, path, body, out)
				if err == nil {
					return nil
				}
				if !errors.As(err, &response) {
					c.clearRouteAddress(routeKey(st, host), r)
				}
			}
		}
	}
	return err
}

func (c *Client) HostInfo(ctx context.Context, st p.ClientState, host string) (p.Device, error) {
	var d p.Device
	err := c.exchange(ctx, st, host, http.MethodGet, "/host", nil, &d)
	return d, err
}

func (c *Client) UnpairDirect(ctx context.Context, st p.ClientState, host string) error {
	var ok bool
	return c.exchange(ctx, st, host, http.MethodPost, "/unpair", nil, &ok)
}

func (c *Client) direct(ctx context.Context, st p.ClientState, r route, method, path string, body []byte, out any) error {
	tr := c.pooledTransport(r)
	client, req, err := signedLANRequest(ctx, st, r, tr, method, path, body, 20*time.Second)
	if err != nil {
		return err
	}
	return p.Exchange(client, req, out)
}

// OpenPeer keeps a streaming response on its authenticated route. Writes are
// never retried after an ambiguous transport failure.
func (c *Client) OpenPeer(ctx context.Context, st p.ClientState, host, method, path string, body []byte, headers http.Header) (*http.Response, error) {
	r, discovered, err := c.readRoute(ctx, st, host, false, false)
	if err != nil {
		return nil, err
	}
	client, req, err := signedLANRequest(ctx, st, r, nil, method, path, body, 0)
	if err != nil {
		return nil, err
	}
	p.CopyPeerRequest(req.Header, headers, req.URL.Path)
	resp, err := client.Do(req)
	if err != nil && ctx.Err() == nil {
		c.clearRouteAddress(routeKey(st, host), r)
		if !discovered && method == http.MethodGet && headers.Get("Upgrade") == "" {
			if fresh, _, discErr := c.readRoute(ctx, st, host, false, true); discErr == nil && fresh.address != r.address {
				retryClient, retryReq, reqErr := signedLANRequest(ctx, st, fresh, nil, method, path, body, 0)
				if reqErr == nil {
					p.CopyPeerRequest(retryReq.Header, headers, retryReq.URL.Path)
					resp, err = retryClient.Do(retryReq)
					if err != nil && ctx.Err() == nil {
						c.clearRouteAddress(routeKey(st, host), fresh)
					}
				}
			}
		}
	}
	return resp, err
}
func signedLANRequest(ctx context.Context, st p.ClientState, r route, pooled *http.Transport, method, path string, body []byte, timeout time.Duration) (*http.Client, *http.Request, error) {
	tr := pooled
	if tr == nil {
		dialer := &net.Dialer{Timeout: lanDialTimeout, KeepAlive: 30 * time.Second}
		tr = &http.Transport{
			DialContext:       dialer.DialContext,
			DisableKeepAlives: true,
			TLSClientConfig:   tlsConfig(r.grant.Grant.Host.PublicKey),
		}
	}
	client := http.Client{Timeout: timeout, CheckRedirect: p.Client.CheckRedirect, Transport: tr}
	u, err := url.ParseRequestURI(path)
	if err != nil {
		return nil, nil, err
	}
	u.Scheme = "https"
	u.Host = r.address
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	p.Sign(req, r.token, st.Key, body)
	return &client, req, nil
}

// TryArchive falls back at the caller using the identical shared resource ID.
func (c *Client) TryArchive(ctx context.Context, st p.ClientState, method, path string) (json.RawMessage, bool) {
	if method != "GET" || !st.Membership.Role.Controls() {
		return nil, false
	}
	u, err := url.ParseRequestURI(path)
	if err != nil {
		return nil, false
	}
	host, ok := strings.CutPrefix(u.Path, st.SpacePath()+"/archive/")
	if !ok || host == "" || strings.Contains(host, "/") {
		return nil, false
	}
	key := routeKey(st, host)
	c.mu.Lock()
	wait := c.misses[key]
	c.mu.Unlock()
	if time.Now().Before(wait) {
		return nil, false
	}
	var out json.RawMessage
	if err = c.exchange(ctx, st, host, "GET", "/archive?"+u.Query().Encode(), nil, &out); err != nil {
		c.mu.Lock()
		if c.misses == nil {
			c.misses = map[string]time.Time{}
		}
		c.misses[key] = time.Now().Add(12 * time.Second)

		c.mu.Unlock()
		return nil, false
	}
	return out, true
}

// A negative acknowledgement is authoritative. A lost connection can retry a
// shared command at its Hub with the same ID. Private traffic stays on LAN.
func (c *Client) TryCommand(ctx context.Context, st p.ClientState, input []byte) (json.RawMessage, bool, error) {
	var i p.Intent
	if err := p.Decode(input, &i); err != nil {
		return nil, true, err
	}
	i.ActorUserID = st.Membership.UserID
	i.OriginDeviceID = st.Membership.DeviceID
	cmd := p.LANCommand{HubID: st.Membership.Hub.ID, SpaceID: st.Membership.SpaceID, Intent: i}
	cmd.Sign(st.Key)
	body, _ := json.Marshal(cmd)
	var out json.RawMessage
	err := c.exchange(ctx, st, i.DeviceID, "POST", "/commands", body, &out)
	var failure *p.HTTPError
	return out, err == nil || i.Private || errors.As(err, &failure) && failure.Status >= 400 && failure.Status < 500, err
}

// Local handles native-only resources before the caller considers Hub transport.
func (c *Client) Local(ctx context.Context, st p.ClientState, method, path string, body []byte) (json.RawMessage, bool, error) {
	if !st.Membership.Role.Controls() {
		return nil, false, nil
	}
	if method == http.MethodPost && path == st.SpacePath()+"/commands" {
		return c.TryCommand(ctx, st, body)
	}
	if method == http.MethodPost && path == st.SpacePath()+"/read" {
		var in p.ReadSync
		if err := p.Decode(body, &in); err != nil {
			return nil, true, err
		}
		if in.DeviceID == "" {
			return nil, st.IsDirect(), errors.New("missing deviceId")
		}
		var out json.RawMessage
		err := c.exchange(ctx, st, in.DeviceID, http.MethodPost, "/read", body, &out)
		if err == nil {
			return out, true, nil
		}
		return nil, st.IsDirect(), err
	}
	if method == http.MethodPost && path == st.SpacePath()+"/cleared" {
		var in p.ClearSync
		if err := p.Decode(body, &in); err != nil {
			return nil, true, err
		}
		if in.DeviceID == "" {
			return nil, st.IsDirect(), errors.New("missing deviceId")
		}
		var out json.RawMessage
		err := c.exchange(ctx, st, in.DeviceID, http.MethodPost, "/cleared", body, &out)
		if err == nil {
			return out, true, nil
		}
		return nil, st.IsDirect(), err
	}
	u, err := url.ParseRequestURI(path)
	if err != nil {
		return nil, true, err
	}
	if method == http.MethodGet {
		suffix := strings.TrimPrefix(u.Path, st.SpacePath()+"/")
		parts := strings.Split(suffix, "/")
		if len(parts) == 3 && (parts[0] == "private-commands" || parts[0] == "commands") && parts[1] != "" && len(parts[2]) == 36 {
			var out json.RawMessage
			err := c.exchange(ctx, st, parts[1], "GET", "/commands/"+url.PathEscape(parts[2]), nil, &out)
			return out, err == nil || parts[0] == "private-commands", err
		}
		if len(parts) == 3 && parts[0] == "avatars" && parts[1] != "" && len(parts[2]) == 64 {
			var out json.RawMessage
			err := c.exchange(ctx, st, parts[1], "GET", "/avatars/"+url.PathEscape(parts[2]), nil, &out)
			return out, true, err
		}
		if len(parts) == 4 && parts[0] == "runs" && parts[1] != "" && parts[2] != "" && parts[3] == "steps" {
			var out json.RawMessage
			err := c.exchange(ctx, st, parts[1], "GET", "/runs/"+url.PathEscape(parts[2])+"/steps", nil, &out)
			return out, true, err
		}
		if len(parts) == 2 && parts[0] == "composer-meta" && parts[1] != "" {
			q := url.Values{}
			for _, key := range []string{"agent", "chat", "session", "provider"} {
				if val := u.Query().Get(key); val != "" {
					q.Set(key, val)
				}
			}
			var out json.RawMessage
			err := c.exchange(ctx, st, parts[1], "GET", "/composer-meta?"+q.Encode(), nil, &out)
			return out, true, err
		}
	}
	if method == http.MethodPut {
		suffix := strings.TrimPrefix(u.Path, st.SpacePath()+"/")
		parts := strings.Split(suffix, "/")
		if len(parts) == 2 && parts[0] == "starred-models" && parts[1] != "" {
			var out json.RawMessage
			err := c.exchange(ctx, st, parts[1], http.MethodPut, "/starred-models", body, &out)
			return out, true, err
		}
	}
	if method == http.MethodPost {
		suffix := strings.TrimPrefix(u.Path, st.SpacePath()+"/")
		parts := strings.Split(suffix, "/")
		if len(parts) == 2 && parts[0] == "attachments" && parts[1] != "" {
			var out json.RawMessage
			err := c.exchange(ctx, st, parts[1], http.MethodPost, "/attachments", body, &out)
			return out, true, err
		}
	}
	if host, ok := strings.CutPrefix(u.Path, st.SpacePath()+"/private-archive/"); ok {
		if method != http.MethodGet || host == "" || strings.Contains(host, "/") {
			return nil, true, errors.New("invalid private archive request")
		}
		q := url.Values{}
		for _, key := range []string{"chat", "session", "before", "limit"} {
			if val := u.Query().Get(key); val != "" {
				q.Set(key, val)
			}
		}
		var out json.RawMessage
		err := c.exchange(ctx, st, host, "GET", "/private?"+q.Encode(), nil, &out)
		return out, true, err
	}
	out, handled := c.TryArchive(ctx, st, method, path)
	return out, handled, nil
}
