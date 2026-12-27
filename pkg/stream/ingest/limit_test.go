package ingest

import (
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestConnectionLimitPerAddress(t *testing.T) {
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := limit(inner, 10, 2)
	defer l.Close()
	accepted := make(chan net.Conn, 10)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			accepted <- c
		}
	}()
	dial := func() net.Conn {
		c, err := net.Dial("tcp", inner.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	take := func() net.Conn {
		select {
		case c := <-accepted:
			return c
		case <-time.After(5 * time.Second):
			t.Fatal("not accepted")
			return nil
		}
	}

	dial()
	first := take()
	dial()
	take()
	third := dial()
	_ = third.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := third.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("a third connection must be closed: %v", err)
	}
	// A closed connection frees its place, closing twice only once.
	_ = first.Close()
	_ = first.Close()
	dial()
	take()
}

// remote is a connection from an address that notes whether it was closed.
type remote struct {
	net.Conn
	addr   string
	closed atomic.Bool
}

func (r *remote) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP(r.addr), Port: 1}
}

func (r *remote) Close() error {
	r.closed.Store(true)
	return nil
}

func TestGate(t *testing.T) {
	g := newGate(5, 3, time.Hour)
	from := func(addr string) (*remote, *gated) {
		r := &remote{addr: addr}
		return r, g.admit(r)
	}
	many := make([]*remote, 3)
	kept := make([]*gated, 3)
	for i := range many {
		many[i], kept[i] = from("10.0.0.1")
	}
	if _, fourth := from("10.0.0.1"); fourth != nil {
		t.Fatal("an address got more than its places")
	}
	two, _ := from("10.0.0.2")
	three, _ := from("10.0.0.3")

	// Full: the address with the most gives up its oldest, but not one whose
	// password is being checked.
	if !g.check(kept[0], true) {
		t.Fatal("lost its place")
	}
	if _, dj := from("10.0.0.4"); dj == nil {
		t.Fatal("no place for a new address")
	}
	if many[0].closed.Load() || !many[1].closed.Load() || many[2].closed.Load() ||
		two.closed.Load() || three.closed.Load() {
		t.Error("closed the wrong connection")
	}
	if g.leave(kept[1]) || g.check(kept[1], true) {
		t.Error("a closed connection still has a place")
	}
	if !g.leave(kept[2]) || g.leave(kept[2]) {
		t.Error("a place is given back once")
	}

	// Every place in a password check: the new one is turned away.
	g = newGate(1, 3, time.Hour)
	_, only := from("10.0.0.1")
	g.check(only, true)
	if _, next := from("10.0.0.2"); next != nil {
		t.Error("took the place of a password check")
	}
}

func TestGateDeadline(t *testing.T) {
	g := newGate(2, 2, 20*time.Millisecond)
	r := &remote{addr: "10.0.0.1"}
	c := g.admit(r)
	for deadline := time.Now().Add(5 * time.Second); !r.closed.Load(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("not closed")
		}
	}
	if g.leave(c) {
		t.Error("still has a place")
	}
}
