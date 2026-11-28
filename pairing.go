package main

import (
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"math/big"

	"github.com/bytemare/opaque"
)

const pairingProtocol = "microkvm-pair-v2"
const patternLength = 6

var blockNames = [...]string{"Sun", "Moon", "Star", "Cloud", "Leaf", "Snow", "Wave", "Flame", "Heart", "Ring", "Diamond", "Square"}
var pairingRejected = errors.New("Pairing failed. Generate a new pattern on the Receiver and try again.")

func newPattern() ([patternLength]byte, error) {
	var p [patternLength]byte
	for i := range p {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(blockNames))))
		if err != nil {
			return p, err
		}
		p[i] = byte(n.Int64())
	}
	return p, nil
}

func pairingConfig(conn *tls.Conn) (*opaque.Configuration, error) {
	state := conn.ConnectionState()
	// RFC 9266 channel binding covers the TLS handshake and both certificates.
	binding, err := state.ExportKeyingMaterial("EXPORTER-Channel-Binding", nil, 32)
	if err != nil {
		return nil, err
	}
	cfg := opaque.DefaultConfiguration()
	cfg.Context = append([]byte(pairingProtocol+"\x00"), binding...)
	clear(binding)
	return cfg, nil
}

func writePairingFrame(w io.Writer, p []byte) error {
	if len(p) == 0 || len(p) > 512 {
		return pairingRejected
	}
	var buf [514]byte
	binary.BigEndian.PutUint16(buf[:2], uint16(len(p)))
	copy(buf[2:], p)
	n, err := w.Write(buf[:2+len(p)])
	if err == nil && n != 2+len(p) {
		return io.ErrShortWrite
	}
	return err
}

func readPairingFrame(r io.Reader) ([]byte, error) {
	var size [2]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint16(size[:])
	if n == 0 || n > 512 {
		return nil, pairingRejected
	}
	data := make([]byte, n)
	_, err := io.ReadFull(r, data)
	return data, err
}

// Called only after OPAQUE authenticates the TLS channel on both devices.
func exchangePairingApproval(conn io.ReadWriter, receiver bool) error {
	const approved, received, complete = 1, 2, 3
	send := func(code byte) error { return writePairingFrame(conn, []byte{code}) }
	expect := func(code byte) error {
		answer, err := readPairingFrame(conn)
		if err != nil {
			return err
		}
		if len(answer) != 1 || answer[0] != code {
			return errors.New("unexpected pairing confirmation")
		}
		return nil
	}
	if receiver {
		if err := send(approved); err != nil {
			return err
		}
		if err := expect(received); err != nil {
			return err
		}
		return send(complete)
	}
	if err := expect(approved); err != nil {
		return err
	}
	if err := send(received); err != nil {
		return err
	}
	return expect(complete)
}

func opaqueIdentities() (client, server []byte) {
	return []byte("MicroKVM Controller"), []byte("MicroKVM Receiver")
}

// Registration is local on the Receiver because it generates the pattern.
// Only the standard OPAQUE login messages go over the network.
func registerPattern(cfg *opaque.Configuration, p []byte) (*opaque.Server, *opaque.ClientRecord, error) {
	clientID, serverID := opaqueIdentities()
	server, err := cfg.Server()
	if err != nil {
		return nil, nil, err
	}
	registration, err := cfg.Client()
	if err != nil {
		return nil, nil, err
	}
	private, public := cfg.KeyGen()
	material := &opaque.ServerKeyMaterial{Identity: serverID, PrivateKey: private, PublicKeyBytes: public.Encode(), OPRFGlobalSeed: cfg.GenerateOPRFSeed()}
	if err = server.SetKeyMaterial(material); err != nil {
		return nil, nil, err
	}
	req, err := registration.RegistrationInit(p)
	if err != nil {
		return nil, nil, err
	}
	credID := opaque.RandomBytes(32)
	resp, err := server.RegistrationResponse(req, credID, nil)
	if err != nil {
		return nil, nil, err
	}
	record, export, err := registration.RegistrationFinalize(resp, clientID, serverID)
	clear(export)
	if err != nil {
		return nil, nil, err
	}
	return server, &opaque.ClientRecord{CredentialIdentifier: credID, ClientIdentity: clientID, RegistrationRecord: record}, nil
}

func authenticatePatternReceiver(conn io.ReadWriter, cfg *opaque.Configuration, p []byte) error {
	server, record, err := registerPattern(cfg, p)
	if err != nil {
		return err
	}
	raw, err := readPairingFrame(conn)
	if err != nil {
		return err
	}
	first, err := server.Deserialize.KE1(raw)
	if err != nil {
		return err
	}
	second, output, err := server.GenerateKE2(first, record)
	if err != nil {
		return err
	}
	defer clear(output.SessionSecret)
	if err = writePairingFrame(conn, second.Serialize()); err != nil {
		return err
	}
	raw, err = readPairingFrame(conn)
	if err != nil {
		return err
	}
	final, err := server.Deserialize.KE3(raw)
	if err != nil {
		return err
	}
	return server.LoginFinish(final, output.ClientMAC)
}

func authenticatePatternController(conn io.ReadWriter, cfg *opaque.Configuration, p []byte) error {
	client, err := cfg.Client()
	if err != nil {
		return err
	}
	first, err := client.GenerateKE1(p)
	if err != nil {
		return err
	}
	if err = writePairingFrame(conn, first.Serialize()); err != nil {
		return err
	}
	raw, err := readPairingFrame(conn)
	if err != nil {
		return err
	}
	second, err := client.Deserialize.KE2(raw)
	if err != nil {
		return err
	}
	clientID, serverID := opaqueIdentities()
	final, session, export, err := client.GenerateKE3(second, clientID, serverID)
	clear(session)
	clear(export)
	if err != nil {
		return err
	}
	return writePairingFrame(conn, final.Serialize())
}
