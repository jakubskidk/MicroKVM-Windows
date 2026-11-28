package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"net"
	"testing"
	"time"
)

func TestPatternPairing(t *testing.T) {
	makeKey := func(receiver bool) (*ecdsa.PrivateKey, []byte) {
		t.Helper()
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		cert, err := certificate(key, receiver)
		if err != nil {
			t.Fatal(err)
		}
		return key, cert
	}
	receiverKey, receiverCert := makeKey(true)
	controllerKey, controllerCert := makeKey(false)
	for _, tt := range []struct {
		name                       string
		wrongPattern, wrongBinding bool
	}{
		{name: "matching pattern and channel"},
		{name: "wrong pattern", wrongPattern: true},
		{name: "different channel binding", wrongBinding: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			b, err := net.DialTimeout("tcp4", listener.Addr().String(), time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			a, err := listener.Accept()
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			deadline := time.Now().Add(3 * time.Second)
			a.SetDeadline(deadline)
			b.SetDeadline(deadline)
			receiver := tls.Server(a, deviceTLS(receiverCert, receiverKey, pairingProtocol, nil, true))
			controller := tls.Client(b, deviceTLS(controllerCert, controllerKey, pairingProtocol, nil, false))
			clientPattern := []byte{0, 8, 2, 10, 0, 11}
			receiverPattern := bytes.Clone(clientPattern)
			if tt.wrongPattern {
				clientPattern[0] = 1
			}
			done := make(chan error, 1)
			go func() {
				defer a.Close()
				if err := receiver.Handshake(); err != nil {
					done <- err
					return
				}
				cfg, err := pairingConfig(receiver)
				if err == nil {
					err = authenticatePatternReceiver(receiver, cfg, receiverPattern)
				}
				if err == nil {
					err = exchangePairingApproval(receiver, true)
				}
				done <- err
			}()
			if err := controller.Handshake(); err != nil {
				t.Fatal(err)
			}
			cfg, err := pairingConfig(controller)
			if err != nil {
				t.Fatal(err)
			}
			if tt.wrongBinding {
				cfg.Context[len(cfg.Context)-1] ^= 1
			}
			clientErr := authenticatePatternController(controller, cfg, clientPattern)
			if clientErr == nil {
				clientErr = exchangePairingApproval(controller, false)
			}
			b.Close()
			serverErr := <-done
			success := !tt.wrongPattern && !tt.wrongBinding
			if success && (clientErr != nil || serverErr != nil) || !success && (clientErr == nil || serverErr == nil) {
				t.Fatalf("success %v: Controller %v, Receiver %v", success, clientErr, serverErr)
			}
		})
	}
}

func TestPairingApprovalRejectsDifferentReply(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	a.SetDeadline(time.Now().Add(time.Second))
	b.SetDeadline(time.Now().Add(time.Second))
	done := make(chan error, 1)
	go func() { done <- exchangePairingApproval(a, true) }()
	if _, err := readPairingFrame(b); err != nil {
		t.Fatal(err)
	}
	if err := writePairingFrame(b, []byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil {
		t.Fatal("Receiver accepted an approval without the Controller's receipt")
	}
}

func TestPairingApprovalRejectsInterruptedExchange(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	a.SetDeadline(time.Now().Add(time.Second))
	b.SetDeadline(time.Now().Add(time.Second))
	done := make(chan error, 1)
	go func() { done <- exchangePairingApproval(a, false) }()
	if err := writePairingFrame(b, []byte{1}); err != nil {
		b.Close()
		t.Fatal(err)
	}
	if _, err := readPairingFrame(b); err != nil {
		b.Close()
		t.Fatal(err)
	}
	b.Close()
	if err := <-done; err == nil {
		t.Fatal("Controller completed pairing without final confirmation")
	}
}

func TestPairingFrameBounds(t *testing.T) {
	for _, input := range [][]byte{{}, {0, 0}, {2, 1}, {0, 2, 0}} {
		if _, err := readPairingFrame(bytes.NewReader(input)); err == nil {
			t.Errorf("accepted invalid frame: %v", input)
		}
	}
	var buf bytes.Buffer
	payload := bytes.Repeat([]byte{1}, 512)
	if err := writePairingFrame(&buf, payload); err != nil {
		t.Fatal(err)
	}
	got, err := readPairingFrame(&buf)
	if err != nil || !bytes.Equal(payload, got) {
		t.Fatal("invalid pairing frame round trip")
	}
}

func TestNewPairingPattern(t *testing.T) {
	p, err := newPattern()
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range p {
		if int(b) >= len(blockNames) {
			t.Fatalf("invalid block index: %d", b)
		}
	}
}
