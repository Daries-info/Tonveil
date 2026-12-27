package ingest

import (
	"net"
	"sync"
	"time"

	"github.com/Daries-info/Tonveil/pkg/utils"
)

// gate holds the connections of all DJ ports that are not logged in yet. An
// address gets few places, and when all are taken, the address with the most of
// them gives one up, so that nobody is locked out by others.
type gate struct {
	total, perAddress int
	// deadline ends a connection that did not log in within it.
	deadline time.Duration

	mu      sync.Mutex
	seq     uint64
	pending map[*gated]struct{}
	byIP    map[string]int
}

func newGate(total, perAddress int, deadline time.Duration) *gate {
	return &gate{total: total, perAddress: perAddress, deadline: deadline,
		pending: map[*gated]struct{}{}, byIP: map[string]int{}}
}

// gated is a connection that came through the gate.
type gated struct {
	net.Conn
	gate *gate
	addr string
	seq  uint64
	// checking and timer are guarded by gate.mu.
	checking bool
	timer    *time.Timer
}

func (c *gated) Close() error {
	c.gate.leave(c)
	return c.Conn.Close()
}

type gateListener struct {
	net.Listener
	gate *gate
}

func (g *gate) listen(l net.Listener) net.Listener { return gateListener{Listener: l, gate: g} }

func (l gateListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if admitted := l.gate.admit(c); admitted != nil {
			return admitted, nil
		}
		_ = c.Close()
	}
}

// admit gives a connection a place, or nil if there is none for it.
func (g *gate) admit(c net.Conn) *gated {
	host, _, _ := net.SplitHostPort(c.RemoteAddr().String())
	addr := utils.AddressBucket(host)
	g.mu.Lock()
	if g.byIP[addr] >= g.perAddress {
		g.mu.Unlock()
		return nil
	}
	var victim *gated
	if len(g.pending) >= g.total {
		if victim = g.victim(); victim == nil {
			g.mu.Unlock()
			return nil
		}
		g.remove(victim)
	}
	g.seq++
	admitted := &gated{Conn: c, gate: g, addr: addr, seq: g.seq}
	g.pending[admitted] = struct{}{}
	g.byIP[addr]++
	admitted.timer = time.AfterFunc(g.deadline, func() {
		if g.leave(admitted) {
			_ = admitted.Conn.Close()
		}
	})
	g.mu.Unlock()
	// Outside the lock: closing may take a moment.
	if victim != nil {
		_ = victim.Conn.Close()
	}
	return admitted
}

// victim is the oldest connection of the address with the most. One whose
// password is being checked stays.
func (g *gate) victim() *gated {
	var victim *gated
	for c := range g.pending {
		if c.checking {
			continue
		}
		if victim == nil || g.byIP[c.addr] > g.byIP[victim.addr] ||
			(g.byIP[c.addr] == g.byIP[victim.addr] && c.seq < victim.seq) {
			victim = c
		}
	}
	return victim
}

func (g *gate) remove(c *gated) bool {
	if _, ok := g.pending[c]; !ok {
		return false
	}
	delete(g.pending, c)
	if g.byIP[c.addr]--; g.byIP[c.addr] == 0 {
		delete(g.byIP, c.addr)
	}
	c.timer.Stop()
	return true
}

// leave gives the place back. It reports false if the connection had none any
// more: it was closed to make room, or took too long.
func (g *gate) leave(c *gated) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.remove(c)
}

// check marks a connection whose password is being checked, or ends the mark.
// It reports false if the connection lost its place.
func (g *gate) check(c *gated, checking bool) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.pending[c]; !ok {
		return false
	}
	c.checking = checking
	return true
}
