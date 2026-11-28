package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"syscall"
	"time"
)

const pairingWindow = 2 * time.Minute
const pairingHandshake = 8 * time.Second
const pairingApprovalWindow = 90 * time.Second

type pairingEvent struct {
	pin      certPin
	approval bool
	status   string
	err      error
}

type pairingJob struct {
	cancel  context.CancelFunc
	approve chan struct{}
	events  chan pairingEvent
}

func startPairing(c configuration, p [patternLength]byte, wake func()) *pairingJob {
	ctx, cancel := context.WithCancel(context.Background())
	job := &pairingJob{cancel: cancel, approve: make(chan struct{}, 1), events: make(chan pairingEvent, 8)}
	send := func(event pairingEvent) { job.events <- event; wake() }
	go func() {
		defer cancel()
		defer clear(p[:])
		pin, err := pairDevice(ctx, c, p[:], job.approve,
			func(status string) { send(pairingEvent{status: status}) },
			func() { send(pairingEvent{approval: true}) })
		send(pairingEvent{pin: pin, err: err})
	}()
	return job
}

func pairDevice(ctx context.Context, c configuration, p []byte, approved <-chan struct{}, report func(string), requestApproval func()) (certPin, error) {
	var none certPin
	if !interactive.Load() || !desktopReady() {
		return none, errors.New("Pairing requires an unlocked Windows desktop.")
	}
	if err := c.checkRoute(); err != nil {
		return none, err
	}
	patternCtx, cancelPattern := context.WithTimeout(ctx, pairingWindow)
	defer cancelPattern()
	signer, closeKey, err := c.signer()
	if err != nil {
		return none, errors.New("Could not open this computer’s device certificate.")
	}
	defer closeKey()
	cfg := deviceTLS(c.Cert, signer, pairingProtocol, nil, c.Receiver)
	var raw net.Conn
	if c.Receiver {
		listener, err := c.listen(patternCtx)
		if err != nil {
			if errors.Is(err, syscall.Errno(10048)) {
				return none, fmt.Errorf("TCP %s is already in use. Close the other MicroKVM instance.", port)
			}
			return none, fmt.Errorf("Could not listen on TCP %s at the selected LAN address.", port)
		}
		defer listener.Close()
		stop := context.AfterFunc(patternCtx, func() { listener.Close() })
		defer stop()
		report(fmt.Sprintf("Listening on TCP %s for the Controller.", port))
		for patternCtx.Err() == nil {
			candidate, err := listener.Accept()
			if err != nil {
				return none, fmt.Errorf("No Controller connected to TCP %s before the pattern expired.", port)
			}
			// Ignore other source addresses before accepting the one permitted attempt.
			if c.configuredPeer(candidate) {
				raw = candidate
				break
			}
			candidate.Close()
		}
		listener.Close()
	} else {
		report(fmt.Sprintf("Connecting to the Receiver on TCP %s…", port))
		dialCtx, cancel := context.WithTimeout(patternCtx, 5*time.Second)
		raw, err = c.dial(dialCtx)
		cancel()
		if err != nil {
			return none, pairingDialError(err)
		}
	}
	if raw == nil {
		return none, pairingRejected
	}
	defer raw.Close()
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	if !c.matches(raw) {
		return none, errors.New("TCP connected, but the selected LAN route or peer address changed.")
	}
	patternDeadline, _ := patternCtx.Deadline()
	handshakeDeadline := time.Now().Add(pairingHandshake)
	if patternDeadline.Before(handshakeDeadline) {
		handshakeDeadline = patternDeadline
	}
	if raw.SetDeadline(handshakeDeadline) != nil {
		return none, errors.New("The TCP connection closed before the TLS handshake.")
	}
	report("TCP connected. Checking TLS and the pairing pattern…")
	var conn *tls.Conn
	if c.Receiver {
		conn = tls.Server(raw, cfg)
	} else {
		conn = tls.Client(raw, cfg)
	}
	if conn.HandshakeContext(patternCtx) != nil {
		return none, errors.New("TCP connected, but TLS pairing failed. Check that both computers use the same MicroKVM version.")
	}
	opaqueCfg, err := pairingConfig(conn)
	if err != nil {
		return none, pairingRejected
	}
	if c.Receiver {
		err = authenticatePatternReceiver(conn, opaqueCfg, p)
	} else {
		err = authenticatePatternController(conn, opaqueCfg, p)
	}
	clear(p)
	if patternCtx.Err() != nil {
		return none, errors.New("The pattern expired before it was verified. Generate a new pattern.")
	}
	if err != nil {
		return none, errors.New("The pairing pattern could not be verified. Generate a new pattern and try again.")
	}
	cancelPattern()
	pin := pinOf(conn.ConnectionState().PeerCertificates[0].Raw)
	if pin == pinOf(c.Cert) || pin == (certPin{}) {
		return none, pairingRejected
	}
	approvalCtx, cancelApproval := context.WithTimeout(ctx, pairingApprovalWindow)
	defer cancelApproval()
	deadline, _ := approvalCtx.Deadline()
	if conn.SetDeadline(deadline) != nil {
		return none, errors.New("The connection closed before local approval.")
	}
	if c.Receiver {
		requestApproval()
		select {
		case <-approvalCtx.Done():
			return none, errors.New("Local approval expired. Generate a new pattern and try again.")
		case <-approved:
		}
	}
	if approvalCtx.Err() != nil || !interactive.Load() || !desktopReady() || !c.matches(raw) {
		return none, errors.New("The desktop or selected LAN became unavailable during approval.")
	}
	if c.Receiver {
		report("Confirming approval with the Controller…")
	} else {
		report("Pattern verified. On the Receiver, select Approve device.")
	}
	if err := exchangePairingApproval(conn, c.Receiver); err != nil {
		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			return none, errors.New("The other computer did not confirm approval within 90 seconds. Generate a new pattern.")
		}
		return none, errors.New("The computers did not confirm approval. Keep both windows open and try a new pattern.")
	}
	if approvalCtx.Err() != nil || !interactive.Load() || !desktopReady() || !c.matches(raw) {
		return none, errors.New("The desktop or selected LAN changed before pairing could be saved.")
	}
	return pin, nil
}

func pairingDialError(err error) error {
	switch {
	case errors.Is(err, syscall.Errno(10061)):
		return fmt.Errorf("Receiver refused TCP %s. Select Show pattern on the Receiver first.", port)
	case errors.Is(err, syscall.WSAEACCES):
		return fmt.Errorf("Windows denied the connection to TCP %s. Check the approved network policy.", port)
	case errors.Is(err, syscall.Errno(10049)):
		return errors.New("The selected local LAN address is no longer available.")
	default:
		return fmt.Errorf("Could not reach the Receiver on TCP %s. Check both LAN addresses and the approved firewall policy.", port)
	}
}
