package device

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// VNCProbe describes whether a loopback TCP port serves an RFB (VNC) greeting.
type VNCProbe struct {
	Listening bool
	Banner    string
}

// ProbeVNCPort dials 127.0.0.1:<port> briefly and reads the initial RFB version
// banner (e.g. "RFB 003.889" for macOS Screen Sharing).
func ProbeVNCPort(ctx context.Context, port int) VNCProbe {
	if port < 1 || port > 65535 {
		return VNCProbe{}
	}
	pCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(pCtx, "tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return VNCProbe{}
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 32)
	n, err := conn.Read(buf)
	if n == 0 && err != nil {
		return VNCProbe{}
	}
	line, _, _ := strings.Cut(string(buf[:n]), "\n")
	line = strings.TrimRight(line, "\r\n ")
	if !strings.HasPrefix(line, "RFB ") {
		return VNCProbe{}
	}
	var clean strings.Builder
	for _, r := range line {
		if r >= 0x20 && r <= 0x7e {
			clean.WriteRune(r)
		}
	}
	return VNCProbe{Listening: true, Banner: clean.String()}
}

// BridgeWebSocketToLoopback connects a WebSocket stream to a loopback TCP port
// on 127.0.0.1:<port> and relays raw binary frames in both directions until
// either peer closes or ctx is cancelled.
func BridgeWebSocketToLoopback(ctx context.Context, ws *websocket.Conn, port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("invalid loopback port %d", port)
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	defer conn.Close()

	// Disable per-message size cap for binary streaming (e.g. Vite bundles, SSH).
	ws.SetReadLimit(16 << 20)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	errCh := make(chan error, 2)

	// WS -> TCP
	go func() {
		defer func() {
			if tc, ok := conn.(*net.TCPConn); ok {
				_ = tc.CloseWrite()
			}
		}()
		for {
			_, data, err := ws.Read(ctx)
			if err != nil {
				errCh <- err
				return
			}
			if len(data) == 0 {
				continue
			}
			if _, err := conn.Write(data); err != nil {
				errCh <- err
				return
			}
		}
	}()

	// TCP -> WS
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, err := conn.Read(buf)
			if n > 0 {
				if wErr := ws.Write(ctx, websocket.MessageBinary, buf[:n]); wErr != nil {
					errCh <- wErr
					return
				}
			}
			if err != nil {
				if err == io.EOF {
					errCh <- nil
				} else {
					errCh <- err
				}
				return
			}
		}
	}()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-errCh:
		cancel()
		return err
	}
}
