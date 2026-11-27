// Package listen serves TLS and plain http on one socket, so the admin
// screen, the web app and the TVs can share a single port.
package listen

import (
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"time"
)

// tlsHandshake is the first byte of every TLS record that starts a handshake;
// no http request line begins with it.
const tlsHandshake = 0x16

type result struct {
	conn net.Conn
	err  error
}

type sniffer struct {
	net.Listener
	tlsConfig func() *tls.Config
	peek      time.Duration
	results   chan result
	done      chan struct{}
	closeOnce sync.Once
}

// Sniff wraps l so that Accept returns a *tls.Conn for connections whose first
// byte starts a TLS handshake while tlsConfig returns a config, and a plain
// connection otherwise. http.Server then does the handshake itself, which gives
// it HTTP/2 and fills in r.TLS. A TLS client while tlsConfig returns nil, and a
// client that sends nothing within peek, are closed and never returned. The
// peek happens off the accept loop, so a silent client blocks nobody else.
func Sniff(l net.Listener, tlsConfig func() *tls.Config, peek time.Duration) net.Listener {
	s := &sniffer{
		Listener:  l,
		tlsConfig: tlsConfig,
		peek:      peek,
		results:   make(chan result),
		done:      make(chan struct{}),
	}
	go s.loop()
	return s
}

func (s *sniffer) loop() {
	for {
		c, err := s.Listener.Accept()
		if err != nil {
			select {
			case <-s.done:
				return
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				// The inner listener is gone, so Accept must say so for good.
				s.closeOnce.Do(func() { close(s.done) })
				return
			}
			// Anything else may be transient (EMFILE, say): pass it on so
			// http.Server can back off, and keep accepting.
			if !s.send(result{err: err}) {
				return
			}
			continue
		}
		go s.classify(c)
	}
}

// send hands r to Accept, or reports false when the listener was closed first.
func (s *sniffer) send(r result) bool {
	select {
	case s.results <- r:
		return true
	case <-s.done:
		return false
	}
}

func (s *sniffer) classify(c net.Conn) {
	c.SetReadDeadline(time.Now().Add(s.peek))
	var b [1]byte
	if _, err := c.Read(b[:]); err != nil {
		c.Close()
		return
	}
	c.SetReadDeadline(time.Time{})
	out := net.Conn(&replayConn{Conn: c, first: b[0], pending: true})
	if b[0] == tlsHandshake {
		cfg := s.tlsConfig()
		if cfg == nil {
			c.Close()
			return
		}
		out = tls.Server(out, cfg)
	}
	if !s.send(result{conn: out}) {
		out.Close()
	}
}

func (s *sniffer) Accept() (net.Conn, error) {
	select {
	case r := <-s.results:
		return r.conn, r.err
	case <-s.done:
		return nil, net.ErrClosed
	}
}

func (s *sniffer) Close() error {
	var err error
	s.closeOnce.Do(func() {
		close(s.done)
		err = s.Listener.Close()
	})
	return err
}

// replayConn returns the byte that was peeked before reading on from the
// connection.
type replayConn struct {
	net.Conn
	first   byte
	pending bool
}

func (c *replayConn) Read(p []byte) (int, error) {
	if c.pending && len(p) > 0 {
		c.pending = false
		p[0] = c.first
		return 1, nil
	}
	return c.Conn.Read(p)
}
