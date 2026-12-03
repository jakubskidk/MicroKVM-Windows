package main

import (
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/url"
	"slices"
	"sync"
	"time"
)

const wireProtocol = "microkvm-v2"
const reconnectProtocol = "microkvm-v2-reconnect"
const sessionLifetime = 12 * time.Hour
const totpSecretSize = 20

func certificate(key crypto.Signer, receiver bool) ([]byte, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	serial.Add(serial, big.NewInt(1))
	now := time.Now()
	usage := x509.ExtKeyUsageClientAuth
	if receiver {
		usage = x509.ExtKeyUsageServerAuth
	}
	tpl := &x509.Certificate{SerialNumber: serial, NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(5, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}}
	return x509.CreateCertificate(rand.Reader, tpl, tpl, key.Public(), key)
}

type certPin [16]byte

func pinOf(der []byte) certPin {
	sum := sha256.Sum256(der)
	return certPin(sum[:16])
}
func pinnedTLS(der []byte, key crypto.Signer, peer certPin, receiver bool) *tls.Config {
	return deviceTLS(der, key, wireProtocol, &peer, receiver)
}

func deviceTLS(der []byte, key crypto.Signer, protocol string, peer *certPin, receiver bool, additional ...string) *tls.Config {
	protocols := append([]string{protocol}, additional...)
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13,
		NextProtos: protocols, SessionTicketsDisabled: true,
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		VerifyConnection: func(cs tls.ConnectionState) error {
			if !slices.Contains(protocols, cs.NegotiatedProtocol) || len(cs.PeerCertificates) != 1 || cs.DidResume {
				return errors.New("Unsupported or unauthenticated connection")
			}
			cert := cs.PeerCertificates[0]
			got := pinOf(cert.Raw)
			now := time.Now()
			if (peer != nil && subtle.ConstantTimeCompare(got[:], peer[:]) != 1) || now.Before(cert.NotBefore) || now.After(cert.NotAfter) || cert.KeyUsage != x509.KeyUsageDigitalSignature {
				return errors.New("Paired certificate verification failed")
			}
			usage := x509.ExtKeyUsageServerAuth
			if receiver {
				usage = x509.ExtKeyUsageClientAuth
			}
			if len(cert.ExtKeyUsage) != 1 || cert.ExtKeyUsage[0] != usage {
				return errors.New("Unexpected device role")
			}
			return nil
		},
	}
	if receiver {
		cfg.ClientAuth = tls.RequireAnyClientCert
	} else {
		// VerifyConnection checks the pinned identity for sessions. Pairing uses
		// OPAQUE with the TLS channel binding before trusting a certificate.
		cfg.InsecureSkipVerify = true
	}
	return cfg
}

func enrollmentURI(secret []byte, label string) string {
	q := url.Values{
		"secret": {base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret)},
		"issuer": {"MicroKVM"}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"},
	}
	return (&url.URL{Scheme: "otpauth", Host: "totp", Path: "/MicroKVM:" + label, RawQuery: q.Encode()}).String()
}

func otp(secret []byte, step int64) string {
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac := hmac.New(sha1.New, secret)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	i := sum[len(sum)-1] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[i:i+4])&0x7fffffff)%1000000)
}

func validCode(code string) bool {
	if len(code) != 6 {
		return false
	}
	for i := range len(code) {
		if code[i] < '0' || code[i] > '9' {
			return false
		}
	}
	return true
}

type otpGate struct {
	mu       sync.Mutex
	secret   []byte
	last     int64
	next     time.Time
	failures int
	commit   func(int64) error
}

type otpResult byte

const (
	otpRejected otpResult = iota
	otpAccepted
	otpRateLimited
	otpStorageFailed
	otpDisconnected // Local result, never sent.
)

func (g *otpGate) revoke() {
	g.mu.Lock()
	defer g.mu.Unlock()
	clear(g.secret)
	g.secret = nil
}

func (g *otpGate) authorize(code string, now time.Time) otpResult {
	g.mu.Lock()
	defer g.mu.Unlock()
	if now.Before(g.next) {
		return otpRateLimited
	}
	step := now.Unix() / 30
	if len(g.secret) == totpSecretSize && step > 0 && validCode(code) {
		for _, candidate := range []int64{step, step - 1} {
			if candidate > g.last && hmac.Equal([]byte(otp(g.secret, candidate)), []byte(code)) {
				if g.commit(candidate) != nil {
					return otpStorageFailed
				}
				g.last = candidate
				g.failures = 0
				return otpAccepted
			}
		}
	}
	g.failures = min(g.failures+1, 5)
	g.next = now.Add(time.Duration(1<<g.failures) * time.Second)
	return otpRejected
}

// Reconnect is allowed only after a recent OTP and a fresh, pinned mutual TLS
// handshake. The original OTP remains the fixed end of the trust window.
func (g *otpGate) reconnectDeadline(now time.Time) time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.secret) != totpSecretSize || g.last <= 0 || g.last > now.Unix()/30 {
		return time.Time{}
	}
	expires := time.Unix(g.last*30, 0).Add(sessionLifetime)
	if !now.Before(expires) {
		return time.Time{}
	}
	return expires
}

func serverAuthorize(rw io.ReadWriter, gate *otpGate) otpResult {
	var code [6]byte
	if _, err := io.ReadFull(rw, code[:]); err != nil {
		return otpDisconnected
	}
	result := gate.authorize(string(code[:]), time.Now())
	clear(code[:])
	if n, err := rw.Write([]byte{byte(result)}); err != nil || n != 1 {
		return otpDisconnected
	}
	return result
}

func clientAuthorize(rw io.ReadWriter, code string) otpResult {
	if !validCode(code) {
		return otpRejected
	}
	if n, err := io.WriteString(rw, code); err != nil || n != 6 {
		return otpDisconnected
	}
	var result [1]byte
	_, err := io.ReadFull(rw, result[:])
	if err != nil || otpResult(result[0]) > otpStorageFailed {
		return otpDisconnected
	}
	return otpResult(result[0])
}
