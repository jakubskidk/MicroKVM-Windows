package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"net"
	"strings"
	"testing"
	"time"
)

func TestProfileLockExcludesSecondHandle(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	closeLock, err := lockProfile()
	if err != nil {
		t.Fatal(err)
	}
	if other, err := lockProfile(); err == nil {
		other()
		closeLock()
		t.Fatal("a second process handle could use the same profile")
	}
	closeLock()
	reopened, err := lockProfile()
	if err != nil {
		t.Fatal(err)
	}
	reopened()
}

func TestStoppedEngineCannotPublishSession(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	s := newSession(a)
	defer s.close()
	wasInteractive := interactive.Swap(true)
	defer interactive.Store(wasInteractive)
	ctx, cancel := context.WithCancel(context.Background())
	e := engine{cancel: cancel}
	e.stop()
	if e.publishSession(ctx, s) {
		current.CompareAndSwap(s, nil)
		t.Fatal("stopped engine published a session")
	}
}

type peerAddressConn struct {
	net.Conn
	address net.Addr
}

func (c peerAddressConn) RemoteAddr() net.Addr { return c.address }

func TestConfiguredPeer(t *testing.T) {
	c := configuration{Peer: "192.0.2.10"}
	expected := peerAddressConn{address: &net.TCPAddr{IP: net.ParseIP(c.Peer), Port: 40000}}
	unknown := peerAddressConn{address: &net.TCPAddr{IP: net.ParseIP("192.0.2.11"), Port: 40000}}
	if !c.configuredPeer(expected) || c.configuredPeer(unknown) {
		t.Fatal("Receiver peer admission did not match the configured address")
	}
}

func TestMonitorReadingUsesReportedValue(t *testing.T) {
	report := formatMonitorReadings([]monitorInputReading{{name: "  Display One ", code: 17}, {name: "Display Two", code: 27}})
	if !strings.Contains(report, "Display One: 17 (hex 0x11)") || !strings.Contains(report, "Display Two: 27 (hex 0x1B)") {
		t.Fatal("monitor report should show the exact decimal and hexadecimal codes")
	}
	if !strings.Contains(formatMonitorReadings(nil), "No display reported") {
		t.Fatal("missing input should explain the next step")
	}
}

func TestWindowsDPAPIConfiguration(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := certificate(private, true)
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	c := configuration{Version: 2, Receiver: true, ControllerInput: 15, ReceiverInput: 17, Cert: cert, Key: key}
	if err = saveConfig(c); err != nil {
		t.Fatal(err)
	}
	c.PeerPin = certPin{1, 2, 3}
	if err = saveConfig(c); err != nil {
		t.Fatal(err)
	}
	pending, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if pending.PeerPin != c.PeerPin || pending.Paired || pending.canAuthorize() {
		t.Fatal("could not recover peer approval while TOTP enrollment is pending")
	}
	c.Secret = []byte("12345678901234567890")
	if err = saveConfig(c); err != nil {
		t.Fatal(err)
	}
	pending, err = loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !pending.canAuthorize() || pending.Paired || pending.LastStep != 0 {
		t.Fatal("local QR confirmation must permit listening and still require the Controller's first code")
	}
	gate := pending.authenticationGate()
	step := time.Now().Unix() / 30
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	a.SetDeadline(time.Now().Add(time.Second))
	b.SetDeadline(time.Now().Add(time.Second))
	done := make(chan otpResult, 1)
	go func() { done <- serverAuthorize(a, gate) }()
	if got := clientAuthorize(b, otp(c.Secret, step)); got != otpAccepted || <-done != otpAccepted {
		t.Fatal("could not finish Receiver enrollment from the Controller")
	}
	saved, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if saved.LastStep != step || !bytes.Equal(saved.Secret, c.Secret) || !saved.Paired {
		t.Fatal("could not reload durable authentication state")
	}
	if _, closeSigner, err := saved.signer(); err != nil {
		t.Fatal(err)
	} else {
		closeSigner()
	}
}

func TestSessionExpiryAndEmergency(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	s := newSession(a)
	remote.Store(true)
	defer remote.Store(false)
	go watchSession(context.Background(), configuration{}, s, time.Now().Add(10*time.Millisecond))
	select {
	case <-s.done:
	case <-time.After(time.Second):
		t.Fatal("expired session remained open")
	}
	if remote.Load() {
		t.Fatal("expired session left local input suppressed")
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := engine{cancel: cancel}
	remote.Store(true)
	e.stop()
	if remote.Load() || ctx.Err() == nil {
		t.Fatal("emergency stop did not restore local input and cancel I/O")
	}
}

func TestTPMProvider(t *testing.T) {
	signer, err := createTPM()
	if err != nil {
		t.Fatal(err)
	}
	if signer == nil {
		t.Skip("TPM ECDSA provider unavailable")
	}
	defer signer.close()
	defer func() {
		if err := signer.remove(); err != nil {
			t.Error(err)
		}
	}()
	cert, err := certificate(signer, true)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(cert)
	if err != nil {
		t.Fatal(err)
	}
	if err = parsed.CheckSignature(parsed.SignatureAlgorithm, parsed.RawTBSCertificate, parsed.Signature); err != nil {
		t.Fatal(err)
	}
	reopened, err := openTPM(signer.name)
	if err != nil {
		t.Fatal(err)
	}
	reopened.close()
}
