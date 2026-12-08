package multinode

import (
	"context"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	p "lever/internal/remoteproto"
)

// MobileBrowser exposes one authenticated loopback WebSocket proxy to a paired
// host's /peer/v1/browser-use/stream endpoint so native iOS/Android apps can
// render live shared-browser frames and send human-takeover input cleanly over
// either direct LAN or Hub relay.
type MobileBrowser struct{ loopbackSession }

type BrowserUseStreamRequest struct {
	Node   string `json:"node"`
	TabID  string `json:"tabId,omitempty"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

func (m *MobileBrowser) Open(dir *MobileDirectory, args BrowserUseStreamRequest) (string, error) {
	n := dir.node(args.Node)
	if n == nil {
		return "", errors.New("设备未配对")
	}
	st := n.Status()
	if !st.Online {
		return "", errors.New("设备离线")
	}
	if !st.Supports(p.FeaturePeer) {
		return "", errors.New("请升级电脑端 Lever 以使用共享浏览器")
	}
	if !st.AccessLevel.Allows(p.AccessWorkspace) {
		return "", errors.New("共享浏览器需要工作区访问权限")
	}
	tabID := strings.TrimSpace(args.TabID)
	if strings.ContainsAny(tabID, "/?#%\\") || strings.Contains(tabID, "..") {
		return "", errors.New("无效的标签页 ID")
	}
	w, h := args.Width, args.Height
	if w < 240 || w > 2560 {
		w = 1280
	}
	if h < 240 || h > 2560 {
		h = 800
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	host, token := ln.Addr().String(), p.Token()
	const route = "browser-use/stream"
	qv := url.Values{
		"width":  {strconv.Itoa(w)},
		"height": {strconv.Itoa(h)},
	}
	if tabID != "" {
		qv.Set("tabId", tabID)
	}
	query := qv.Encode()
	ctx, cancel := context.WithCancel(context.Background())
	var mu sync.Mutex
	claimed := false
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		valid := !claimed &&
			r.Method == "GET" &&
			r.URL.Path == "/browser-use" &&
			r.Host == host &&
			r.Header.Get("Origin") == "" &&
			strings.EqualFold(r.Header.Get("Upgrade"), "websocket") &&
			subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("token")), []byte(token)) == 1 &&
			dir.node(args.Node) == n
		if valid {
			claimed = true
		}
		mu.Unlock()
		if !valid {
			http.Error(w, "invalid browser-use stream handshake", http.StatusForbidden)
			return
		}
		r.URL.RawQuery = query
		defer m.CloseHost(host)
		p.ProxyPeer(w, r, route, func(out *http.Request) (*http.Response, error) {
			return n.Open(out.Context(), "GET", "/"+route+"?"+query, nil, out.Header)
		})
	})
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		MaxHeaderBytes:    16 << 10,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	m.serve(host, ln, server, cancel)
	time.AfterFunc(30*time.Second, func() {
		mu.Lock()
		defer mu.Unlock()
		if !claimed {
			claimed = true
			m.CloseHost(host)
		}
	})
	return "ws://" + host + "/browser-use?token=" + token, nil
}
