package graphite

import (
	"bufio"
	"context"
	"log"
	"net"
	"sync"
	"time"
)

// Sink writes carbon plaintext lines to a TCP address. It connects lazily and reconnects after errors, dropping
// lines while the destination is unreachable (the Node client behaved the same way via lazy-socket).
type Sink struct {
	Addr string

	mu   sync.Mutex
	conn net.Conn
	w    *bufio.Writer
}

// NewSink returns a Sink for host:port.
func NewSink(addr string) *Sink { return &Sink{Addr: addr} }

// WaitReady blocks until a TCP connection can be made (graphite containers often start after this one).
func (s *Sink) WaitReady(ctx context.Context) error {
	for {
		s.mu.Lock()
		err := s.connectLocked()
		s.mu.Unlock()
		if err == nil {
			return nil
		}
		log.Printf("waiting for graphite at %s: %v", s.Addr, err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func (s *Sink) connectLocked() error {
	if s.conn != nil {
		return nil
	}
	c, err := net.DialTimeout("tcp", s.Addr, 5*time.Second)
	if err != nil {
		return err
	}
	s.conn = c
	s.w = bufio.NewWriterSize(c, 64<<10)
	return nil
}

func (s *Sink) resetLocked() {
	if s.conn != nil {
		_ = s.conn.Close()
	}
	s.conn, s.w = nil, nil
}

// Emit writes one line.
func (s *Sink) Emit(l Line) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.connectLocked(); err != nil {
		log.Printf("graphite connect: %v", err)
		return
	}
	if _, err := s.w.WriteString(l.String() + "\n"); err != nil {
		log.Printf("graphite write: %v", err)
		s.resetLocked()
	}
}

// Flush sends buffered lines.
func (s *Sink) Flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.w == nil {
		return
	}
	if err := s.w.Flush(); err != nil {
		log.Printf("graphite flush: %v", err)
		s.resetLocked()
	}
}

// Close flushes and closes the connection.
func (s *Sink) Close() {
	s.Flush()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resetLocked()
}
