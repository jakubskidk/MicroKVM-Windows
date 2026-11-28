package main

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

type configuration struct {
	Version                        int
	Receiver                       bool
	Local, Peer                    string
	Interface                      int
	InterfaceName                  string
	ControllerInput, ReceiverInput uint32
	Cert                           []byte
	Key                            []byte
	TPM                            string
	PeerPin                        certPin
	Paired                         bool
	Secret                         []byte
	LastStep                       int64
}

func (c configuration) canAuthorize() bool {
	if c.PeerPin == (certPin{}) {
		return false
	}
	if c.Receiver {
		// Pending enrollment can listen only after the Receiver saved the QR secret.
		return len(c.Secret) == totpSecretSize
	}
	return c.Paired
}

func (c configuration) authenticationGate() *otpGate {
	return &otpGate{secret: append([]byte(nil), c.Secret...), last: c.LastStep, commit: func(step int64) error {
		c.Paired, c.LastStep = true, step
		return saveConfig(c)
	}}
}

func configPath() (string, error) {
	base := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(base) {
		return "", errors.New("Windows Local AppData is unavailable")
	}
	return filepath.Join(base, "MicroKVM", "identity-v2.dat"), nil
}

// An exclusive file handle also covers other Windows sessions using this profile.
func lockProfile() (func(), error) {
	path, err := configPath()
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	name, err := syscall.UTF16PtrFromString(filepath.Join(dir, "profile.lock"))
	if err != nil {
		return nil, err
	}
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		if errors.Is(err, syscall.Errno(32)) {
			return nil, errors.New("MicroKVM is already using this Windows profile")
		}
		return nil, err
	}
	return func() { syscall.CloseHandle(handle) }, nil
}
func loadConfig() (configuration, error) {
	var c configuration
	path, err := configPath()
	if err != nil {
		return c, err
	}
	f, err := os.Open(path)
	if err != nil {
		return c, err
	}
	defer f.Close()
	encrypted, err := io.ReadAll(io.LimitReader(f, 32769))
	if err != nil {
		return c, err
	}
	if len(encrypted) > 32768 {
		return c, errors.New("Saved settings exceed the maximum size")
	}
	raw, err := protect(encrypted, true)
	if err != nil {
		return c, err
	}
	defer clear(raw)
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err = d.Decode(&c); err != nil {
		return c, err
	}
	if d.Decode(new(any)) != io.EOF || c.Version != 2 || len(c.Cert) == 0 || (len(c.Key) == 0) == (c.TPM == "") || c.ControllerInput == 0 || c.ReceiverInput == 0 || c.ControllerInput > 255 || c.ReceiverInput > 255 || c.ControllerInput == c.ReceiverInput || (c.Paired && !c.canAuthorize()) || (len(c.Secret) != 0 && (!c.Receiver || !c.canAuthorize())) {
		return c, errors.New("Invalid saved settings")
	}
	return c, nil
}
func saveConfig(c configuration) error {
	path, err := configPath()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	defer clear(raw)
	encrypted, err := protect(raw, false)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "identity-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(encrypted)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	from, _ := syscall.UTF16PtrFromString(f.Name())
	to, _ := syscall.UTF16PtrFromString(path)
	ok, _, callErr := kernel.NewProc("MoveFileExW").Call(uintptr(unsafe.Pointer(from)), uintptr(unsafe.Pointer(to)), 9)
	if ok == 0 {
		return callErr
	}
	return nil
}
func makeIdentity(c *configuration) error {
	signer, err := createTPM()
	if err != nil {
		return err
	}
	if signer != nil {
		defer signer.close()
		c.Cert, err = certificate(signer, c.Receiver)
		if err != nil {
			signer.remove()
			return err
		}
		c.TPM = signer.name
		return nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	c.Cert, err = certificate(key, c.Receiver)
	if err != nil {
		return err
	}
	c.Key, err = x509.MarshalPKCS8PrivateKey(key)
	return err
}
func (c configuration) signer() (crypto.Signer, func(), error) {
	var key crypto.Signer
	var closeKey = func() {}
	if c.TPM != "" {
		tpm, err := openTPM(c.TPM)
		if err != nil {
			return nil, closeKey, err
		}
		key, closeKey = tpm, tpm.close
	} else {
		private, err := x509.ParsePKCS8PrivateKey(c.Key)
		if err != nil {
			return nil, closeKey, err
		}
		var ok bool
		key, ok = private.(*ecdsa.PrivateKey)
		if !ok {
			return nil, closeKey, errors.New("Invalid saved signing key")
		}
	}
	cert, err := x509.ParseCertificate(c.Cert)
	if err == nil {
		var pub []byte
		pub, err = x509.MarshalPKIXPublicKey(key.Public())
		if err == nil && !bytes.Equal(pub, cert.RawSubjectPublicKeyInfo) {
			err = errors.New("Saved certificate and signing key do not match")
		}
	}
	if err != nil {
		closeKey()
		return nil, func() {}, err
	}
	return key, closeKey, nil
}
