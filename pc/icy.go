package main

// Many internet radio stations run old Shoutcast servers that answer
// "ICY 200 OK" instead of "HTTP/1.0 200 OK". Go's HTTP client rejects that,
// so every connection is wrapped: if a reply starts with "ICY ", it is
// rewritten to "HTTP/1.0 " before the HTTP client reads it.

import (
	"bytes"
	"context"
	"net"
	"time"
)

type icyConn struct {
	net.Conn
	checked bool
	pending []byte
}

func (c *icyConn) Read(p []byte) (int, error) {
	if len(c.pending) > 0 {
		n := copy(p, c.pending)
		c.pending = c.pending[n:]
		return n, nil
	}
	if c.checked {
		return c.Conn.Read(p)
	}
	buf := make([]byte, 4096)
	n, err := c.Conn.Read(buf)
	if n == 0 {
		return 0, err
	}
	c.checked = true
	data := buf[:n]
	if bytes.HasPrefix(data, []byte("ICY ")) {
		data = append([]byte("HTTP/1.0 "), data[4:]...)
	}
	m := copy(p, data)
	c.pending = data[m:]
	return m, nil
}

var baseDialer = &net.Dialer{Timeout: 12 * time.Second, KeepAlive: 30 * time.Second}

func icyDial(ctx context.Context, network, addr string) (net.Conn, error) {
	c, err := baseDialer.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	return &icyConn{Conn: c}, nil
}
