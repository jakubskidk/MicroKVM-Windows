package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const (
	ping uint32 = iota + 1
	arm
	armed
	restore
	restored
	keyEvent
	mouseMove
	mouseButton
)
const port = "48762"

type packet struct {
	Kind    uint32
	A, B, C int32
}

func (p packet) bytes() []byte {
	b := make([]byte, 16)
	binary.LittleEndian.PutUint32(b, p.Kind)
	binary.LittleEndian.PutUint32(b[4:], uint32(p.A))
	binary.LittleEndian.PutUint32(b[8:], uint32(p.B))
	binary.LittleEndian.PutUint32(b[12:], uint32(p.C))
	return b
}
func readPacket(r io.Reader) (packet, error) {
	var b [16]byte
	_, e := io.ReadFull(r, b[:])
	if e != nil {
		return packet{}, e
	}
	return packet{binary.LittleEndian.Uint32(b[:]), int32(binary.LittleEndian.Uint32(b[4:])), int32(binary.LittleEndian.Uint32(b[8:])), int32(binary.LittleEndian.Uint32(b[12:]))}, nil
}
func private4(ip net.IP) bool { return ip.To4() != nil && ip.IsPrivate() }
func localNetworks() []*net.IPNet {
	var result []*net.IPNet
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && private4(n.IP) {
				result = append(result, n)
			}
		}
	}
	return result
}
func sameLAN(local, remote net.IP) bool {
	if !private4(local) || !private4(remote) {
		return false
	}
	for _, n := range localNetworks() {
		if n.IP.Equal(local) && n.Contains(remote) {
			return true
		}
	}
	return false
}

type session struct {
	inputChoice chan uint32
	c           net.Conn
	raw         net.Conn
	queue       chan packet
	done        chan struct{}
	once        sync.Once
	active      atomic.Bool
	revoked     atomic.Bool
	inputMu     sync.Mutex
	ack         chan packet
	expected    atomic.Uint32
}

func newSession(c net.Conn, raws ...net.Conn) *session {
	raw := c
	if len(raws) > 0 {
		raw = raws[0]
	}
	return &session{c: c, raw: raw, inputChoice: make(chan uint32, 1), queue: make(chan packet, 1024), done: make(chan struct{}), ack: make(chan packet, 8)}
}
func (s *session) revoke() {
	s.inputMu.Lock()
	s.revoked.Store(true)
	s.inputMu.Unlock()
}

func (s *session) dispatchInput(apply func() bool) bool {
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	return !s.revoked.Load() && apply()
}

func (s *session) close() {
	s.once.Do(func() {
		s.revoke()
		close(s.done)
		s.raw.Close()
	})
}
func (s *session) send(p packet) bool {
	select {
	case <-s.done:
		return false
	default:
	}
	select {
	case s.queue <- p:
		return true
	case <-s.done:
		return false
	default:
		s.close()
		return false
	}
}
func (s *session) writeLoop() {
	defer s.close()
	t := time.NewTicker(400 * time.Millisecond)
	defer t.Stop()
	for {
		var p packet
		select {
		case <-s.done:
			return
		case p = <-s.queue:
		case <-t.C:
			p = packet{Kind: ping}
		}
		s.c.SetWriteDeadline(time.Now().Add(time.Second))
		b := p.bytes()
		n, e := s.c.Write(b)
		if e != nil || n != len(b) {
			return
		}
	}
}
func (s *session) readLoop(handle func(packet) bool) {
	budget := frameBudget{}
	defer s.close()
	for {
		s.c.SetReadDeadline(time.Now().Add(2500 * time.Millisecond))
		p, e := readPacket(s.c)
		if e != nil {
			return
		}
		if !p.valid() || !budget.allow(time.Now()) || (p.Kind != ping && !handle(p)) {
			return
		}
	}
}
func (s *session) request(p packet, expected uint32, timeout time.Duration) error {
	if !s.expected.CompareAndSwap(0, expected) {
		return errors.New("Switch already in progress")
	}
	defer s.expected.Store(0)
	if !s.send(p) {
		return errors.New("Not connected")
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-s.done:
		return errors.New("Connection lost")
	case a := <-s.ack:
		if a.Kind != expected || a.A != 1 {
			return fmt.Errorf("Peer rejected command (%d)", a.Kind)
		}
		return nil
	case <-t.C:
		return errors.New("Peer did not reply")
	}
}

func (p packet) valid() bool {
	switch p.Kind {
	case ping, restore:
		return p.A == 0 && p.B == 0 && p.C == 0
	case arm:
		return p.A >= 1 && p.A <= 255 && p.B >= 1 && p.B <= 255 && p.A != p.B && p.C == 0
	case armed, restored:
		return (p.A == 0 || p.A == 1) && p.B == 0 && p.C == 0
	case keyEvent:
		return p.A >= 1 && p.A <= 255 && p.B >= 0 && p.B <= 255 && p.C >= 0 && p.C <= 3
	case mouseMove:
		return p.C == 0 && p.A >= -32768 && p.A <= 32768 && p.B >= -32768 && p.B <= 32768
	case mouseButton:
		if p.C != 0 {
			return false
		}
		switch p.A {
		case 2, 4, 8, 16, 32, 64:
			return p.B == 0
		case 128, 256:
			return p.B == 1 || p.B == 2
		case 0x800, 0x1000:
			return p.B >= -32768 && p.B <= 32767
		}
	}
	return false
}

type frameBudget struct {
	updated time.Time
	tokens  float64
}

func (b *frameBudget) allow(now time.Time) bool {
	const burst = 1024
	const perSecond = 12000
	if b.updated.IsZero() {
		b.tokens = burst
	} else {
		b.tokens = min(burst, b.tokens+now.Sub(b.updated).Seconds()*perSecond)
	}
	b.updated = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func (s *session) acknowledge(p packet) bool {
	if !s.expected.CompareAndSwap(p.Kind, 0) {
		return false
	}
	select {
	case s.ack <- p:
		return true
	default:
		return false
	}
}
