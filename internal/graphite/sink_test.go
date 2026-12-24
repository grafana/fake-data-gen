package graphite

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"log"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/grafana/fake-data-gen/internal/dataset"
)

func listen(t *testing.T, addr string) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln
}

func captureLog(t *testing.T) *bytes.Buffer {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &buf
}

func TestImportStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n := 0
	emit := func(Line) {
		if n++; n == 10 {
			cancel()
		}
	}
	f := fileWith(10, "sum", []int{10, 10, 10}, dataset.Series{Target: "a", Datapoints: []dataset.Point{pt(1, 0), pt(2, 10)}},
		dataset.Series{Target: "b", Datapoints: []dataset.Point{pt(1, 0), pt(2, 10)}})
	if err := Import(ctx, emit, []dataset.File{f}, "0.9", 3, importClock()); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if n != 10 {
		t.Fatalf("%d lines were written, want none after the 10th", n)
	}
}

func TestSinkEmitBacksOffAndLogsOncePerOutage(t *testing.T) {
	buf := captureLog(t)
	ln := listen(t, "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()

	s := NewSink(context.Background(), addr)
	for i := 0; i < 200; i++ {
		s.Emit(Line{"a", 1, 1})
	}
	s.nextDial = time.Time{} // a second attempt in the same outage
	s.Emit(Line{"a", 1, 1})
	if n := strings.Count(buf.String(), "\n"); n != 1 {
		t.Fatalf("%d log lines, want 1:\n%s", n, buf)
	}

	listen(t, addr)
	s.nextDial = time.Time{}
	s.Emit(Line{"a", 1, 1})
	if s.conn == nil || !strings.Contains(buf.String(), "reconnected, 201 lines were dropped") {
		t.Fatalf("no reconnect:\n%s", buf)
	}
	s.Close()
}

func TestSinkEmitWaitDoesNotDrop(t *testing.T) {
	captureLog(t)
	ln := listen(t, "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()

	s := NewSink(context.Background(), addr)
	done := make(chan struct{})
	go func() { s.EmitWait(Line{"a", 1, 1}); s.Close(); close(done) }()
	time.Sleep(100 * time.Millisecond)
	c, err := listen(t, addr).Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if got, err := bufio.NewReader(c).ReadString('\n'); err != nil || got != "a 1 1\n" {
		t.Fatalf("got %q, %v", got, err)
	}
	<-done
}

// stalledSink returns a connected Sink whose peer never reads.
func stalledSink(t *testing.T, ctx context.Context) *Sink {
	t.Helper()
	s := NewSink(ctx, listen(t, "127.0.0.1:0").Addr().String())
	if err := s.WaitReady(); err != nil {
		t.Fatal(err)
	}
	return s
}

// fill emits until the connection is reset, and returns how long that took.
func fill(t *testing.T, s *Sink) time.Duration {
	t.Helper()
	start := time.Now()
	l := Line{strings.Repeat("a", 60<<10), 1, 1}
	for i := 0; i < 10000; i++ {
		s.Emit(l)
		s.mu.Lock()
		gone := s.conn == nil
		s.mu.Unlock()
		if gone {
			return time.Since(start)
		}
	}
	t.Fatal("the stalled connection never timed out")
	return 0
}

func TestSinkWriteTimesOutOnStalledPeer(t *testing.T) {
	captureLog(t)
	s := NewSink(context.Background(), listen(t, "127.0.0.1:0").Addr().String())
	s.writeTimeout = 200 * time.Millisecond
	if err := s.WaitReady(); err != nil {
		t.Fatal(err)
	}
	if d := fill(t, s); d > 5*time.Second {
		t.Fatalf("took %v", d)
	}
}

func TestSinkCancelUnblocksStalledWrite(t *testing.T) {
	captureLog(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := stalledSink(t, ctx)
	time.AfterFunc(300*time.Millisecond, cancel)
	if d := fill(t, s); d > shutdownTimeout+3*time.Second {
		t.Fatalf("shutdown took %v with a %v write timeout", d, writeTimeout)
	}
}
