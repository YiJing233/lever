package device

import (
	"context"
	"net"
	"testing"
)

func TestProbeVNCPort(t *testing.T) {
	startMock := func(banner string) int {
		t.Helper()
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				_, _ = conn.Write([]byte(banner))
				_ = conn.Close()
			}
		}()
		return ln.Addr().(*net.TCPAddr).Port
	}

	rfbPort := startMock("RFB 003.889\n")
	got := ProbeVNCPort(context.Background(), rfbPort)
	if !got.Listening || got.Banner != "RFB 003.889" {
		t.Fatalf("ProbeVNCPort(rfb) = %+v, want Listening=true Banner=RFB 003.889", got)
	}

	httpPort := startMock("HTTP/1.1 200 OK\r\n")
	if bad := ProbeVNCPort(context.Background(), httpPort); bad.Listening {
		t.Fatalf("ProbeVNCPort(http) = %+v, want Listening=false", bad)
	}

	if invalid := ProbeVNCPort(context.Background(), 0); invalid.Listening {
		t.Fatalf("ProbeVNCPort(0) = %+v, want Listening=false", invalid)
	}
}
