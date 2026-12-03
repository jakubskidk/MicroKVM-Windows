package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

var current atomic.Pointer[session]
var remote atomic.Bool
var notice = make(chan string, 8)
var interactive atomic.Bool

type engine struct {
	mu       sync.Mutex
	cancel   context.CancelFunc
	finished chan struct{}
	notify   func(string)
	gate     *otpGate
}

func (e *engine) stop() {
	remote.Store(false)
	e.mu.Lock()
	defer e.mu.Unlock()
	remote.Store(false)
	if s := current.Load(); s != nil {
		s.revoke()
	}
	if e.cancel != nil {
		e.cancel()
	}
}

func (e *engine) running() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.finished == nil {
		return false
	}
	select {
	case <-e.finished:
		return false
	default:
		return true
	}
}

func (e *engine) wait(timeout time.Duration) {
	e.mu.Lock()
	done := e.finished
	e.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

func (e *engine) start(c configuration, code string) error {
	if !c.canAuthorize() || !interactive.Load() || !desktopReady() {
		return errors.New("An unlocked Windows desktop and completed pairing are required")
	}
	if err := c.checkRoute(); err != nil {
		return err
	}
	if !c.Receiver && code != "" && !validCode(code) {
		return errors.New("Enter the six-digit Authenticator code")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.finished != nil {
		select {
		case <-e.finished:
		default:
			return errors.New("Wait for the previous connection to close")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	e.finished = make(chan struct{})
	if c.Receiver && e.gate == nil {
		e.gate = c.authenticationGate()
	}
	go func(done chan struct{}, gate *otpGate) {
		defer close(done)
		defer cancel()
		defer remote.Store(false)
		e.run(ctx, c, code, gate)
	}(e.finished, e.gate)
	return nil
}

func (e *engine) forgetGate() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.gate != nil {
		e.gate.revoke()
		e.gate = nil
	}
}

func (e *engine) run(ctx context.Context, c configuration, code string, gate *otpGate) {
	signer, closeSigner, err := c.signer()
	if err != nil {
		e.notify("Blocked. " + err.Error())
		return
	}
	defer closeSigner()
	cfg := pinnedTLS(c.Cert, signer, c.PeerPin, c.Receiver)
	if c.Receiver && reconnectEnabled() {
		cfg = deviceTLS(c.Cert, signer, wireProtocol, &c.PeerPin, true, reconnectProtocol)
	}
	if !c.Receiver && code == "" {
		cfg = deviceTLS(c.Cert, signer, reconnectProtocol, &c.PeerPin, false)
	}
	if !c.Receiver {
		e.notify("Awaiting authentication…")
		dialCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		raw, err := c.dial(dialCtx)
		cancel()
		if err != nil {
			e.notify("Disconnected. Make sure the Receiver is listening.")
			return
		}
		e.connection(ctx, c, cfg, raw, code, nil)
		return
	}
	listener, err := c.listen(ctx)
	if err != nil {
		e.notify("Blocked. Could not listen on the chosen LAN address.")
		return
	}
	defer listener.Close()
	stop := context.AfterFunc(ctx, func() { listener.Close() })
	defer stop()
	routeCheck := time.NewTicker(2 * time.Second)
	defer routeCheck.Stop()
	e.notify("Awaiting the paired Controller.")
	for ctx.Err() == nil {
		if c.checkRoute() != nil {
			e.notify("Blocked. The selected LAN route changed.")
			return
		}
		for ctx.Err() == nil {
			select {
			case <-routeCheck.C:
				if c.checkRoute() != nil {
					e.notify("Blocked. The selected LAN route changed.")
					return
				}
			default:
			}
			listener.(*net.TCPListener).SetDeadline(time.Now().Add(2 * time.Second))
			raw, err := listener.Accept()
			if err == nil {
				if !c.configuredPeer(raw) {
					raw.Close()
					continue
				}
				e.connection(ctx, c, cfg, raw, "", gate)
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Second):
				}
				break
			}
			if timeout, ok := err.(net.Error); !ok || !timeout.Timeout() {
				return
			}
		}
	}
}

func (e *engine) connection(ctx context.Context, c configuration, cfg *tls.Config, raw net.Conn, code string, gate *otpGate) {
	defer raw.Close()
	cancelIO := context.AfterFunc(ctx, func() { raw.Close() })
	defer cancelIO()
	if ctx.Err() != nil || !interactive.Load() || !desktopReady() || !c.matches(raw) {
		if !c.Receiver && ctx.Err() == nil {
			e.notify("Blocked. The selected LAN or desktop is no longer available.")
		}
		return
	}
	// Bound the whole TLS and authentication exchange, including partial messages.
	if raw.SetDeadline(time.Now().Add(5*time.Second)) != nil {
		return
	}
	var conn *tls.Conn
	if c.Receiver {
		conn = tls.Server(raw, cfg)
	} else {
		conn = tls.Client(raw, cfg)
	}
	if conn.HandshakeContext(ctx) != nil {
		if !c.Receiver {
			if code == "" {
				e.notify("Blocked. Quick reconnect unavailable. Enter a fresh Authenticator code and try again.")
			} else {
				e.notify("Blocked. Device identity could not be verified.")
			}
		}
		return
	}
	var auth otpResult
	expires := time.Now().Add(sessionLifetime)
	if conn.ConnectionState().NegotiatedProtocol == reconnectProtocol {
		if c.Receiver {
			expires = gate.reconnectDeadline(time.Now())
			if !expires.IsZero() {
				auth = otpAccepted
			}
			if _, err := conn.Write([]byte{byte(auth)}); err != nil {
				return
			}
		} else {
			var status [1]byte
			if _, err := io.ReadFull(conn, status[:]); err != nil || otpResult(status[0]) != otpAccepted {
				e.notify("Blocked. Quick reconnect unavailable. Enter a fresh Authenticator code and try again.")
				return
			}
			auth = otpAccepted
		}
	} else if c.Receiver {
		auth = serverAuthorize(conn, gate)
	} else {
		auth = clientAuthorize(conn, code)
	}
	if auth != otpAccepted {
		if ctx.Err() == nil {
			switch auth {
			case otpStorageFailed:
				e.notify("Blocked. The Receiver could not save authentication.")
			case otpRateLimited:
				e.notify("Blocked. Wait for a new code and try again.")
			case otpDisconnected:
				e.notify("Disconnected during Authenticator verification.")
			default:
				e.notify("Blocked. Code rejected. Check both clocks and try a fresh code.")
			}
		}
		return
	}
	if ctx.Err() != nil || !interactive.Load() || !desktopReady() || conn.SetDeadline(time.Time{}) != nil {
		return
	}
	s := newSession(conn, raw)
	if !e.publishSession(ctx, s) {
		return
	}
	defer current.CompareAndSwap(s, nil)
	defer s.close()
	go s.writeLoop()
	go watchSession(ctx, c, s, expires)
	if c.Receiver {
		e.receive(c, s, expires)
		if ctx.Err() == nil {
			e.notify("Awaiting the paired Controller.")
		}
	} else {
		e.control(ctx, c, s)
		e.notify("Disconnected. Click Connect to retry. If the picture stays on the Receiver, use the monitor menu.")
	}
}

func (e *engine) publishSession(ctx context.Context, s *session) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if ctx.Err() != nil || !interactive.Load() {
		return false
	}
	return current.CompareAndSwap(nil, s)
}

func watchSession(ctx context.Context, c configuration, s *session, expires time.Time) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	expiry := time.NewTimer(time.Until(expires))
	defer expiry.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-ctx.Done():
			remote.Store(false)
			s.close()
			return
		case <-expiry.C:
			remote.Store(false)
			s.close()
			return
		case <-tick.C:
			if !interactive.Load() || !desktopReady() || c.checkRoute() != nil {
				remote.Store(false)
				s.close()
				return
			}
		}
	}
}

func (e *engine) receive(c configuration, s *session, expires time.Time) {
	input := newReceiverInput()
	e.notify("Authenticated. Remote control is inactive.")
	s.readLoop(func(p packet) bool {
		if s.revoked.Load() || !interactive.Load() || !time.Now().Before(expires) {
			return false
		}
		select {
		case <-s.done:
			return false
		default:
		}
		switch p.Kind {
		case arm:
			if s.active.Load() || !desktopReady() {
				return false
			}
			c.ControllerInput, c.ReceiverInput = uint32(p.A), uint32(p.B)
			s.active.Store(true)
			e.notify("Remote control ACTIVE. Press Ctrl+Alt+F12 to disconnect.")
			postInputToast(inputReceiver)
			return s.send(packet{Kind: armed, A: 1})
		case restore:
			if !s.active.Load() {
				return false
			}
			input.releaseAll()
			e.notify("Authenticated. Remote control is inactive.")
			if err := monitorInput(c.ControllerInput, true, c.ControllerInput, c.ReceiverInput); err != nil {
				e.notify("Authenticated. Select the Controller input on the monitor if needed.")
				return s.send(packet{Kind: restored})
			}
			s.active.Store(false)
			return s.send(packet{Kind: restored, A: 1})
		case keyEvent, mouseMove, mouseButton:
			return s.dispatchInput(func() bool {
				return s.active.Load() && interactive.Load() && time.Now().Before(expires) && desktopReady() && input.apply(p)
			})
		default:
			return false
		}
	})
	input.releaseAll()
	if s.active.Swap(false) {
		_ = monitorInput(c.ControllerInput, true, c.ControllerInput, c.ReceiverInput)
	}
}

func (e *engine) control(ctx context.Context, c configuration, s *session) {
	go s.readLoop(s.acknowledge)
	defer func() {
		remote.Store(false)
		if s.active.Swap(false) {
			if monitorInput(c.ControllerInput, true, c.ControllerInput, c.ReceiverInput) != nil {
				e.notify("Disconnected. Use the monitor menu to select the Controller input.")
			}
		}
	}()
	var thirdActive uint32
	defer func() {
		if thirdActive != 0 && monitorInput(c.ControllerInput, true, c.ControllerInput, c.ReceiverInput, thirdActive) != nil {
			e.notify("Disconnected. Use the monitor menu to select the Controller input.")
		}
	}()
	e.notify("Authenticated. Controller active. Press F12 to switch.")
	for {
		select {
		case <-s.done:
			return
		case <-ctx.Done():
			return
		case message := <-notice:
			e.notify(message)
		case choice := <-s.inputChoice:
			if ctx.Err() != nil || !interactive.Load() || !desktopReady() || s.revoked.Load() {
				return
			}
			selected := inputController
			if remote.Load() {
				selected = inputReceiver
			} else if thirdActive != 0 {
				selected = inputThird
			}
			if choice == switchInput {
				choice = inputController
				if selected == inputController {
					choice = inputReceiver
				}
			}
			if selected == inputReceiver && choice != inputReceiver {
				if !e.switchControl(ctx, c, s) {
					return
				}
			}
			if thirdActive != 0 && choice != inputThird {
				if err := monitorInput(c.ControllerInput, true, c.ControllerInput, c.ReceiverInput, thirdActive); err != nil {
					e.notify("Blocked. Select the Controller input using the monitor menu, then press F12.")
					continue
				}
				thirdActive = 0
				e.notify("Authenticated. Controller active.")
				postInputToast(inputController)
			}
			switch choice {
			case chooseInput:
				postInputMessage(wmInputPicker, selected)
			case inputReceiver:
				if selected != inputReceiver && !e.switchControl(ctx, c, s) {
					return
				}
			case inputThird:
				third := thirdInput(c)
				if third == 0 || thirdActive != 0 {
					continue
				}
				postInputToast(inputThird)
				if err := monitorInput(third, true, c.ControllerInput, c.ReceiverInput); err != nil {
					e.notify("Authenticated. Controller active. Third input could not be selected.")
					postInputToast(inputSwitchFailed)
					continue
				}
				thirdActive = third
				e.notify("Authenticated. Third input selected. Press F12 to return.")
			}
		}
	}
}

func (e *engine) switchControl(ctx context.Context, c configuration, s *session) bool {
	if remote.Swap(false) {
		if s.request(packet{Kind: restore}, restored, 4*time.Second) != nil {
			s.close()
			return false
		}
		s.active.Store(false)
		e.notify("Authenticated. Controller active.")
		postInputToast(inputController)
		return true
	}
	if s.request(packet{Kind: arm, A: int32(c.ControllerInput), B: int32(c.ReceiverInput)}, armed, 2*time.Second) != nil {
		s.close()
		return false
	}
	s.active.Store(true)
	select {
	case <-s.done:
		return false
	default:
	}
	centerCursor()
	if err := monitorInput(c.ReceiverInput, true, c.ControllerInput, c.ReceiverInput); err != nil {
		s.close()
		e.notify(fmt.Sprintf("Blocked. Monitor switch failed: %v", err))
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if ctx.Err() != nil || !interactive.Load() {
		return false
	}
	select {
	case <-s.done:
		return false
	default:
		remote.Store(true)
		e.notify("Authenticated. Receiver active. Press F12 to return.")
		return true
	}
}

func forward(p packet) bool {
	s := current.Load()
	if s == nil || s.revoked.Load() || !s.send(p) {
		remote.Store(false)
		return false
	}
	return true
}
