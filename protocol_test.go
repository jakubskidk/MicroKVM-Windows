package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"net"
	"net/url"
	"testing"
	"time"
)

func TestPacketRoundtrip(t *testing.T) {
	p := packet{mouseMove, -100, 200, 0}
	q, e := readPacket(bytes.NewReader(p.bytes()))
	if e != nil || q != p {
		t.Fatalf("%+v %v", q, e)
	}
}
func TestHeartbeatAndRequest(t *testing.T) {
	a, b := net.Pipe()
	s, r := newSession(a), newSession(b)
	defer s.close()
	defer r.close()
	go s.writeLoop()
	go r.writeLoop()
	go s.readLoop(s.acknowledge)
	go r.readLoop(func(p packet) bool {
		if p.Kind == arm {
			return r.send(packet{Kind: armed, A: 1})
		}
		return false
	})
	if e := s.request(packet{Kind: arm, A: 15, B: 17}, armed, time.Second); e != nil {
		t.Fatal(e)
	}
	time.Sleep(900 * time.Millisecond)
	select {
	case <-s.done:
		t.Fatal("session dropped")
	default:
	}
	r.close()
	select {
	case <-s.done:
	case <-time.After(time.Second):
		t.Fatal("disconnect not detected")
	}
}

func TestRevokedSessionRejectsNewInput(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	s := newSession(a)
	defer s.close()
	entered, release := make(chan struct{}), make(chan struct{})
	applied := make(chan bool, 1)
	go func() {
		applied <- s.dispatchInput(func() bool { close(entered); <-release; return true })
	}()
	<-entered
	revoked := make(chan struct{})
	go func() { s.revoke(); close(revoked) }()
	close(release)
	if !<-applied {
		t.Fatal("in-flight input did not finish")
	}
	<-revoked
	if s.dispatchInput(func() bool { t.Error("input ran after revocation"); return true }) {
		t.Fatal("revoked session accepted input")
	}
}
func TestPrivateAddresses(t *testing.T) {
	for _, ip := range []string{"192.168.1.1", "10.10.1.2", "172.16.0.2"} {
		if !private4(net.ParseIP(ip)) {
			t.Fatal(ip)
		}
	}
	for _, ip := range []string{"8.8.8.8", "127.0.0.1", "169.254.1.2", "fd00::1"} {
		if private4(net.ParseIP(ip)) {
			t.Fatal(ip)
		}
	}
}

func TestMutualTLS(t *testing.T) {
	newPin := func(der []byte) *certPin {
		pin := pinOf(der)
		return &pin
	}
	makeKey := func(receiver bool) (*ecdsa.PrivateKey, []byte) {
		t.Helper()
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		cert, err := certificate(k, receiver)
		if err != nil {
			t.Fatal(err)
		}
		return k, cert
	}
	server, sc := makeKey(true)
	client, cc := makeKey(false)
	other, oc := makeKey(false)
	for _, tc := range []struct {
		name    string
		modify  func(*tls.Config, *tls.Config)
		success bool
	}{
		{"paired", func(_, _ *tls.Config) {}, true},
		{"unpaired client", func(_, cfg *tls.Config) {
			cfg.Certificates = []tls.Certificate{{Certificate: [][]byte{oc}, PrivateKey: other}}
		}, false},
		{"missing client certificate", func(_, cfg *tls.Config) { cfg.Certificates = nil }, false},
		{"unpaired server", func(_, cfg *tls.Config) {
			cfg.VerifyConnection = pinnedTLS(cc, client, pinOf(oc), false).VerifyConnection
		}, false},
		{"reconnect disabled", func(_, cfg *tls.Config) { cfg.NextProtos = []string{reconnectProtocol} }, false},
		{"reconnect enabled", func(r, cfg *tls.Config) {
			*r = *deviceTLS(sc, server, wireProtocol, newPin(cc), true, reconnectProtocol)
			*cfg = *deviceTLS(cc, client, reconnectProtocol, newPin(sc), false)
		}, true},
		{"reconnect with wrong device", func(r, cfg *tls.Config) {
			*r = *deviceTLS(sc, server, wireProtocol, newPin(cc), true, reconnectProtocol)
			*cfg = *deviceTLS(oc, other, reconnectProtocol, newPin(sc), false)
		}, false},
		{"wrong protocol", func(_, cfg *tls.Config) { cfg.NextProtos = []string{"microkvm-v1"} }, false},
		{"old TLS", func(_, cfg *tls.Config) { cfg.MinVersion, cfg.MaxVersion = tls.VersionTLS12, tls.VersionTLS12 }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := net.Pipe()
			defer a.Close()
			defer b.Close()
			a.SetDeadline(time.Now().Add(300 * time.Millisecond))
			b.SetDeadline(time.Now().Add(300 * time.Millisecond))
			r, c := pinnedTLS(sc, server, pinOf(cc), true), pinnedTLS(cc, client, pinOf(sc), false)
			tc.modify(r, c)
			done := make(chan error, 1)
			go func() { done <- tls.Server(a, r).Handshake() }()
			clientErr := tls.Client(b, c).Handshake()
			serverErr := <-done
			if (clientErr == nil && serverErr == nil) != tc.success {
				t.Errorf("TLS results: client %v, server %v", clientErr, serverErr)
			}
		})
	}
}

func TestReconnectDeadline(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	gate := otpGate{secret: []byte("12345678901234567890"), commit: func(int64) error { return nil }}
	if expiry := gate.reconnectDeadline(now); !expiry.IsZero() {
		t.Fatalf("reconnect before first OTP: %v", expiry)
	}
	if result := gate.authorize(otp(gate.secret, now.Unix()/30), now); result != otpAccepted {
		t.Fatalf("OTP result %d", result)
	}
	want := now.Add(sessionLifetime)
	for _, moment := range []time.Time{now, now.Add(time.Hour), want.Add(-time.Second)} {
		if expiry := gate.reconnectDeadline(moment); !expiry.Equal(want) {
			t.Fatalf("reconnect at %v expires at %v, want %v", moment, expiry, want)
		}
	}
	for _, moment := range []time.Time{want, now.Add(-time.Minute)} {
		if expiry := gate.reconnectDeadline(moment); !expiry.IsZero() {
			t.Fatalf("unexpected reconnect at %v", moment)
		}
	}
	gate.revoke()
	if expiry := gate.reconnectDeadline(now); !expiry.IsZero() {
		t.Fatal("revoked pairing may reconnect")
	}
}

func TestOTPStandardAndReplay(t *testing.T) {
	secret := []byte("12345678901234567890") // RFC 6238 Appendix B test vector
	for _, tc := range []struct {
		unix int64
		code string
	}{{59, "287082"}, {1111111109, "081804"}, {1234567890, "005924"}, {20000000000, "353130"}} {
		if got := otp(secret, tc.unix/30); got != tc.code {
			t.Errorf("time %d: %s", tc.unix, got)
		}
	}
	now := time.Unix(1234567890, 0)
	step := now.Unix() / 30
	saved := int64(0)
	commit := func(s int64) error { saved = s; return nil }
	gate := &otpGate{secret: secret, commit: commit}
	if gate.authorize(otp(secret, step), now) != otpAccepted || saved != step || gate.authorize(otp(secret, step), now) != otpRejected {
		t.Fatal("acceptance or replay protection failed")
	}
	restarted := &otpGate{secret: secret, last: saved, commit: commit}
	if restarted.authorize(otp(secret, step), now.Add(30*time.Second)) != otpRejected {
		t.Fatal("accepted replay after restart")
	}
	if restarted.authorize(otp(secret, step+1), now.Add(31*time.Second)) != otpRateLimited {
		t.Fatal("accepted code during backoff")
	}
	if restarted.authorize(otp(secret, step+1), now.Add(33*time.Second)) != otpAccepted {
		t.Fatal("did not accept fresh code after backoff")
	}
	broken := &otpGate{secret: secret, commit: func(int64) error { return errors.New("storage unavailable") }}
	if broken.authorize(otp(secret, step), now) != otpStorageFailed {
		t.Fatal("accepted code without a durable replay marker")
	}
}

func TestEnrollmentURI(t *testing.T) {
	label := "Receiver ABC123"
	u, err := url.Parse(enrollmentURI([]byte("12345678901234567890"), label))
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "otpauth" || u.Host != "totp" || u.Path != "/MicroKVM:"+label {
		t.Fatal("Authenticator enrollment URI has an unexpected label")
	}
	q := u.Query()
	if q.Get("issuer") != "MicroKVM" || q.Get("algorithm") != "SHA1" || q.Get("digits") != "6" ||
		q.Get("period") != "30" || q.Get("secret") != "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ" {
		t.Fatal("Authenticator enrollment URI has unexpected TOTP settings")
	}
}

func TestOTPWireReportsStorageFailure(t *testing.T) {
	secret := []byte("12345678901234567890")
	gate := &otpGate{secret: secret, commit: func(int64) error { return errors.New("test storage failure") }}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	a.SetDeadline(time.Now().Add(time.Second))
	b.SetDeadline(time.Now().Add(time.Second))
	done := make(chan otpResult, 1)
	go func() { done <- serverAuthorize(a, gate) }()
	if got := clientAuthorize(b, otp(secret, time.Now().Unix()/30)); got != otpStorageFailed {
		t.Fatalf("Controller got result %d for an unsaved code", got)
	}
	if <-done != otpStorageFailed {
		t.Fatal("Receiver authorized an unsaved code")
	}
}

func TestFrameLimits(t *testing.T) {
	for _, p := range []packet{{Kind: 0}, {Kind: ping, C: 1}, {Kind: keyEvent, A: 256}, {Kind: arm, A: 17, B: 17}, {Kind: mouseButton, A: 128, B: 3}, {Kind: mouseMove, B: 32769}, {Kind: restored, A: 3}} {
		if p.valid() {
			t.Errorf("invalid frame accepted: %+v", p)
		}
	}
	var budget frameBudget
	now := time.Now()
	for range 1024 {
		if !budget.allow(now) {
			t.Fatal("burst dropped prematurely")
		}
	}
	if budget.allow(now) || !budget.allow(now.Add(time.Millisecond)) {
		t.Fatal("rate budget did not enforce or recover")
	}
}

func FuzzReadPacket(f *testing.F) {
	f.Add(packet{Kind: arm, A: 15, B: 17}.bytes())
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		r := bytes.NewReader(b)
		p, err := readPacket(r)
		if len(b) < 16 && err == nil {
			t.Fatal("short frame accepted")
		}
		if len(b) >= 16 && (err != nil || !bytes.Equal(p.bytes(), b[:16]) || r.Len() != len(b)-16) {
			t.Fatal("invalid frame boundary")
		}
		_ = p.valid()
	})
}
