package ingest

import (
	"net"
	"sync"

	"github.com/Daries-info/Tonveil/pkg/utils"
)

// limited closes connections beyond the limits, so one address cannot take all
// places of a port and lock the DJ out.
type limited struct {
	net.Listener
	total, perAddress int

	mu   sync.Mutex
	open int
	byIP map[string]int
}

func limit(l net.Listener, total, perAddress int) net.Listener {
	return &limited{Listener: l, total: total, perAddress: perAddress, byIP: map[string]int{}}
}

func (l *limited) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		host, _, _ := net.SplitHostPort(c.RemoteAddr().String())
		host = utils.AddressBucket(host)
		l.mu.Lock()
		if l.open >= l.total || l.byIP[host] >= l.perAddress {
			l.mu.Unlock()
			_ = c.Close()
			continue
		}
		l.open++
		l.byIP[host]++
		l.mu.Unlock()
		return &counted{Conn: c, release: sync.OnceFunc(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.open--
			if l.byIP[host]--; l.byIP[host] == 0 {
				delete(l.byIP, host)
			}
		})}, nil
	}
}

type counted struct {
	net.Conn
	release func()
}

func (c *counted) Close() error {
	c.release()
	return c.Conn.Close()
}
