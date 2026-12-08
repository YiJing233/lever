package tunnelmux

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	// StdioBannerPrefix marks the single-line JSON readiness record written by
	// `lever serve --stdio` right before switching stdout to SMUX framing.
	StdioBannerPrefix = "LEVER_STDIO_V1 "

	maxStdioPreambleLines = 64
	maxStdioLineBytes     = 8 << 10
)

// StdioHandshake is sent by `lever serve --stdio` before binary SMUX begins.
type StdioHandshake struct {
	Version int    `json:"version"`
	NodeID  string `json:"nodeId"`
	Addr    string `json:"addr"`
}

// WriteStdioHandshake emits the readiness banner line to w.
func WriteStdioHandshake(w io.Writer, hs StdioHandshake) error {
	if hs.Version == 0 {
		hs.Version = 1
	}
	raw, err := json.Marshal(hs)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s%s\n", StdioBannerPrefix, raw)
	return err
}

// ReadStdioHandshake scans lines from r until it finds StdioBannerPrefix
// (ignoring stray login/shell profile lines before the banner) and returns a
// reader positioned at the very first SMUX byte after the newline.
func ReadStdioHandshake(r io.Reader) (*bufio.Reader, StdioHandshake, error) {
	br := bufio.NewReaderSize(r, 32*1024)
	var hs StdioHandshake
	for i := 0; i < maxStdioPreambleLines; i++ {
		line, err := readBoundedLine(br, maxStdioLineBytes)
		if err != nil {
			return nil, hs, err
		}
		trimmed := strings.TrimRight(line, "\r\n")
		if payload, ok := strings.CutPrefix(trimmed, StdioBannerPrefix); ok {
			if err := json.Unmarshal([]byte(payload), &hs); err != nil {
				return nil, hs, fmt.Errorf("invalid stdio handshake: %w", err)
			}
			if hs.Version != 1 || hs.NodeID == "" {
				return nil, hs, errors.New("unsupported stdio handshake version or empty nodeId")
			}
			return br, hs, nil
		}
	}
	return nil, hs, errors.New("stdio handshake banner not received")
}

func readBoundedLine(br *bufio.Reader, limit int) (string, error) {
	var b strings.Builder
	for {
		chunk, isPrefix, err := br.ReadLine()
		if len(chunk) > 0 {
			if b.Len()+len(chunk) > limit {
				return "", errors.New("stdio handshake line too long")
			}
			b.Write(chunk)
		}
		if err != nil {
			return b.String(), err
		}
		if !isPrefix {
			return b.String(), nil
		}
	}
}

type stdioAddr string

func (a stdioAddr) Network() string { return "stdio" }
func (a stdioAddr) String() string  { return string(a) }

// stdioConn adapts a reader/writer pair (e.g. os.Stdin/os.Stdout or SSH child
// pipes) to net.Conn so tunnelmux.NewSMUXClient / NewSMUXServer can run on it.
type stdioConn struct {
	r       io.Reader
	w       io.Writer
	closeFn func() error
	name    string
	once    sync.Once
	closed  chan struct{}
}

// NewStdioConn wraps r and w into a net.Conn suitable for SMUX multiplexing.
func NewStdioConn(r io.Reader, w io.Writer, name string, closeFn func() error) net.Conn {
	if name == "" {
		name = "stdio"
	}
	return &stdioConn{
		r:       r,
		w:       w,
		closeFn: closeFn,
		name:    name,
		closed:  make(chan struct{}),
	}
}

func (c *stdioConn) Read(p []byte) (int, error)  { return c.r.Read(p) }
func (c *stdioConn) Write(p []byte) (int, error) { return c.w.Write(p) }

func (c *stdioConn) Close() error {
	var err error
	c.once.Do(func() {
		close(c.closed)
		if c.closeFn != nil {
			err = c.closeFn()
		}
	})
	return err
}

func (c *stdioConn) LocalAddr() net.Addr                { return stdioAddr(c.name) }
func (c *stdioConn) RemoteAddr() net.Addr               { return stdioAddr(c.name) }
func (c *stdioConn) SetDeadline(_ time.Time) error      { return nil }
func (c *stdioConn) SetReadDeadline(_ time.Time) error  { return nil }
func (c *stdioConn) SetWriteDeadline(_ time.Time) error { return nil }
