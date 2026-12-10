package terminal

import (
	"context"
	"time"
)

type terminalWrite struct {
	viewer *Viewer
	data   []byte
}

func (s *Session) enqueueResizeLocked(size Size) {
	if size.Cols == 0 || size.Rows == 0 {
		return
	}
	sz := size
	s.pendingResize = &sz
	select {
	case s.resizeCh <- struct{}{}:
	default:
	}
}

// claimControlLocked promotes a control viewer and saves the pre-takeover size
// when a mobile client takes control from a desktop viewport.
func (s *Session) claimControlLocked(v *Viewer, applyResize bool) {
	if v.clientType == "mobile" && s.restoreSize.Cols == 0 {
		if s.controller != nil && s.controller.clientType == "desktop" && s.controller.requestedSize.Cols > 0 {
			s.restoreSize = s.controller.requestedSize
		} else if s.size.Cols > 0 {
			s.restoreSize = s.size
		}
	} else if v.clientType == "desktop" {
		s.restoreSize = Size{}
	}
	s.controller = v
	if applyResize && v.requestedSize.Cols > 0 && v.requestedSize != s.size {
		s.enqueueResizeLocked(v.requestedSize)
	}
}

// releaseControllerLocked restores PTY dimensions when a controlling viewer
// detaches or switches to observe mode.
func (s *Session) releaseControllerLocked(v *Viewer) {
	if s.controller != v {
		return
	}
	s.controller = nil
	var next *Viewer
	for candidate := range s.viewers {
		if candidate.mode != "control" {
			continue
		}
		if next == nil || (candidate.clientType == "desktop" && next.clientType != "desktop") {
			next = candidate
		}
	}
	if next != nil {
		s.controller = next
		if next.clientType == "desktop" {
			s.restoreSize = Size{}
		}
		if next.requestedSize.Cols > 0 && next.requestedSize != s.size {
			s.enqueueResizeLocked(next.requestedSize)
		}
		return
	}
	if v.clientType == "mobile" && s.restoreSize.Cols > 0 {
		restore := s.restoreSize
		s.restoreSize = Size{}
		if restore != s.size {
			s.enqueueResizeLocked(restore)
		}
	}
}

// Input writes interactive bytes from a control viewer to the PTY, applying
// context-aware backpressure rather than disconnecting on large pastes.
func (s *Session) Input(ctx context.Context, v *Viewer, data []byte) bool {
	s.mu.Lock()
	_, attached := s.viewers[v]
	mode := v.mode
	s.mu.Unlock()
	if !attached {
		return false
	}
	if mode != "control" {
		return true
	}
	select {
	case <-ctx.Done():
		return false
	case <-s.Closing:
		return false
	case <-s.done:
		return false
	case <-v.kicked:
		return false
	case s.input <- terminalWrite{viewer: v, data: data}:
		return true
	}
}

// ResizeFor coalesces viewport resizes via a latest-wins slot so rapid window
// drags never overflow or drop the WebSocket connection.
func (s *Session) ResizeFor(v *Viewer, cols, rows int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, attached := s.viewers[v]; !attached {
		return false
	}
	v.requestedSize = Size{Cols: cols, Rows: rows}
	if v.mode != "control" {
		return true
	}
	s.claimControlLocked(v, true)
	return true
}

// SetMode switches an attached viewer between "control" and "observe" modes.
func (s *Session) SetMode(v *Viewer, mode string) (Size, bool) {
	next := normalizeMode(mode)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, attached := s.viewers[v]; !attached {
		return Size{}, false
	}
	if v.mode == next {
		return s.size, true
	}
	v.mode = next
	if next == "control" {
		s.claimControlLocked(v, true)
	} else {
		s.releaseControllerLocked(v)
	}
	return s.size, true
}

func (s *Session) drainPendingResize() {
	s.mu.Lock()
	sz := s.pendingResize
	s.pendingResize = nil
	s.mu.Unlock()
	if sz != nil {
		s.record(nil, *sz)
	}
}

func (s *Session) writeInput() {
	for {
		// Always prioritize the latest coalesced resize before writing bytes.
		select {
		case <-s.resizeCh:
			s.drainPendingResize()
			continue
		default:
		}
		select {
		case <-s.Closing:
			return
		case <-s.done:
			return
		case <-s.resizeCh:
			s.drainPendingResize()
		case w := <-s.input:
			select {
			case <-w.viewer.kicked:
				continue
			default:
			}
			s.mu.Lock()
			s.updatedAt = time.Now()
			s.mu.Unlock()
			buf := w.data
			for len(buf) > 0 {
				n, err := s.Pty.Write(buf)
				if err != nil || n <= 0 {
					break
				}
				buf = buf[n:]
			}
		}
	}
}
