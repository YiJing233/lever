package device

import (
	"context"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/coder/websocket"
)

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
