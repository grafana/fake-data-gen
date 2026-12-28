package graphite

import (
	"bufio"
	"context"
	"log"
	"net"
	"sync"
	"time"
)

const (
	dialTimeout = 5 * time.Second
	// redialInterval is the minimum time between connection attempts made by Emit.
	redialInterval = time.Second
	// writeTimeout bounds one write. It is long because carbon's flow control may pause a healthy connection.
	writeTimeout = 30 * time.Second
	// shutdownTimeout replaces writeTimeout once the context is cancelled, well inside docker stop's 10 s.
	shutdownTimeout = 2 * time.Second
)

// Sink writes carbon plaintext lines to a TCP address. It connects lazily and reconnects after errors. Emit drops
// lines while the destination is unreachable (the Node client behaved the same way via lazy-socket), EmitWait waits.
type Sink struct {
	Addr string

	ctx          context.Context // cancelling it stops connection attempts and shortens blocked writes
	writeTimeout time.Duration

	mu       sync.Mutex
	conn     net.Conn
	w        *bufio.Writer
	unhook   func() bool // detaches conn from ctx
	nextDial time.Time   // Emit does not dial before this time
	dropped  int         // lines dropped in the current outage
}

// NewSink returns a Sink for host:port that lives until ctx is cancelled. Close it to flush the last lines.
func NewSink(ctx context.Context, addr string) *Sink {
	return &Sink{Addr: addr, ctx: ctx, writeTimeout: writeTimeout}
}

// WaitReady blocks until a TCP connection can be made (graphite containers often start after this one).
func (s *Sink) WaitReady() error {
	waited := false
	for {
		s.mu.Lock()
		err := s.connectLocked()
		s.mu.Unlock()
		if err == nil {
			if waited { // a clean start stays quiet: several sinks connect at once and the next line already says "importing"
				log.Printf("connected to graphite at %s", s.Addr)
			}
			return nil
		}
		if s.ctx.Err() != nil {
			return s.ctx.Err()
		}
		log.Printf("waiting for graphite at %s: %v", s.Addr, err)
		waited = true
		select {
		case <-s.ctx.Done():
			return s.ctx.Err()
		case <-time.After(redialInterval):
		}
	}
}

func (s *Sink) connectLocked() error {
	if s.conn != nil {
		return nil
	}
	d := net.Dialer{Timeout: dialTimeout}
	c, err := d.DialContext(s.ctx, "tcp", s.Addr)
	if err != nil {
		return err
	}
	if s.dropped > 0 {
		log.Printf("graphite reconnected, %d lines were dropped", s.dropped)
		s.dropped = 0
	}
	s.conn = c
	s.w = bufio.NewWriterSize(deadlineWriter{s.ctx, c, s.writeTimeout}, 64<<10)
	// a write that is already blocked when ctx is cancelled must not hold up the shutdown
	s.unhook = context.AfterFunc(s.ctx, func() { _ = c.SetWriteDeadline(time.Now().Add(shutdownTimeout)) })
	return nil
}

// deadlineWriter gives every write to conn a deadline.
type deadlineWriter struct {
	ctx     context.Context
	conn    net.Conn
	timeout time.Duration
}

func (w deadlineWriter) Write(p []byte) (int, error) {
	_ = w.conn.SetWriteDeadline(time.Now().Add(w.timeout))
	// Checked after setting the deadline: if ctx is cancelled later than this, the AfterFunc shortens it.
	if w.ctx.Err() != nil {
		_ = w.conn.SetWriteDeadline(time.Now().Add(shutdownTimeout))
	}
	return w.conn.Write(p)
}

func (s *Sink) resetLocked() {
	if s.conn != nil {
		s.unhook()
		_ = s.conn.Close()
	}
	s.conn, s.w, s.unhook = nil, nil, nil
}

// Emit writes one line, or drops it while graphite is unreachable.
func (s *Sink) Emit(l Line) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		if s.ctx.Err() != nil {
			return
		}
		if time.Now().Before(s.nextDial) {
			s.dropped++
			return
		}
		if err := s.connectLocked(); err != nil {
			if s.dropped == 0 { // once per outage
				log.Printf("graphite connect: %v (dropping lines until it is back)", err)
			}
			s.dropped++
			s.nextDial = time.Now().Add(redialInterval)
			return
		}
	}
	if _, err := s.w.WriteString(l.String() + "\n"); err != nil {
		log.Printf("graphite write: %v", err)
		s.resetLocked()
	}
}

// EmitWait writes one line, first waiting for graphite when it is unreachable. The import uses it: dropping lines
// would lose the rest of the history during a short outage.
func (s *Sink) EmitWait(l Line) {
	if s.WaitReady() == nil {
		s.Emit(l)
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
