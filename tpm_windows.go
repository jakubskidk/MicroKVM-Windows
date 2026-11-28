package main

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/asn1"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
	"syscall"
	"unsafe"
)

var ncrypt = systemDLL("ncrypt.dll")

func wide(s string) *uint16 {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		panic(err)
	}
	return p
}

const silentKey = 0x40

type cngError uint32

func (e cngError) Error() string { return fmt.Sprintf("Windows key provider error 0x%08X", uint32(e)) }

type tpmSigner struct {
	handle uintptr
	name   string
	pub    *ecdsa.PublicKey
}

func newProvider() (uintptr, error) {
	var provider uintptr
	status, _, _ := ncrypt.NewProc("NCryptOpenStorageProvider").Call(uintptr(unsafe.Pointer(&provider)), uintptr(unsafe.Pointer(wide("Microsoft Platform Crypto Provider"))), 0)
	if status != 0 {
		return 0, cngError(status)
	}
	return provider, nil
}
func createTPM() (*tpmSigner, error) {
	provider, err := newProvider()
	// Windows reports unavailable hardware or unsupported provider with these statuses.
	if err == cngError(0x80090030) || err == cngError(0x80090029) || err == cngError(0x8028400f) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer ncrypt.NewProc("NCryptFreeObject").Call(provider)
	var random [16]byte
	if _, err = rand.Read(random[:]); err != nil {
		return nil, err
	}
	name := "MicroKVM-" + hex.EncodeToString(random[:])
	s := &tpmSigner{name: name}
	status, _, _ := ncrypt.NewProc("NCryptCreatePersistedKey").Call(provider, uintptr(unsafe.Pointer(&s.handle)), uintptr(unsafe.Pointer(wide("ECDSA_P256"))), uintptr(unsafe.Pointer(wide(name))), 0, silentKey)
	if status != 0 {
		if status == 0x80090029 || status == 0x80090030 || status == 0x8028400f {
			return nil, nil
		}
		return nil, cngError(status)
	}
	status, _, _ = ncrypt.NewProc("NCryptFinalizeKey").Call(s.handle, silentKey)
	if status != 0 {
		s.remove()
		s.close()
		if status == 0x80090029 || status == 0x80090030 || status == 0x8028400f {
			return nil, nil
		}
		return nil, cngError(status)
	}
	if err = s.readPublic(); err != nil {
		s.remove()
		s.close()
		return nil, err
	}
	return s, nil
}
func openTPM(name string) (*tpmSigner, error) {
	decoded, err := hex.DecodeString(name[min(len(name), 9):])
	if err != nil || len(decoded) != 16 || len(name) != 41 || name[:9] != "MicroKVM-" {
		return nil, errors.New("Invalid TPM key name")
	}
	provider, err := newProvider()
	if err != nil {
		return nil, err
	}
	defer ncrypt.NewProc("NCryptFreeObject").Call(provider)
	s := &tpmSigner{name: name}
	status, _, _ := ncrypt.NewProc("NCryptOpenKey").Call(provider, uintptr(unsafe.Pointer(&s.handle)), uintptr(unsafe.Pointer(wide(name))), 0, silentKey)
	if status != 0 {
		return nil, cngError(status)
	}
	if err = s.readPublic(); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}
func (s *tpmSigner) readPublic() error {
	var blob [72]byte
	var size uint32
	status, _, _ := ncrypt.NewProc("NCryptExportKey").Call(s.handle, 0, uintptr(unsafe.Pointer(wide("ECCPUBLICBLOB"))), 0, uintptr(unsafe.Pointer(&blob[0])), uintptr(len(blob)), uintptr(unsafe.Pointer(&size)), silentKey)
	if status != 0 {
		return cngError(status)
	}
	if size != 72 || binary.LittleEndian.Uint32(blob[:4]) != 0x31534345 || binary.LittleEndian.Uint32(blob[4:8]) != 32 {
		return errors.New("Invalid TPM public key")
	}
	s.pub = &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(blob[8:40]), Y: new(big.Int).SetBytes(blob[40:])}
	if !s.pub.Curve.IsOnCurve(s.pub.X, s.pub.Y) {
		return errors.New("Invalid TPM public key coordinates")
	}
	return nil
}
func (s *tpmSigner) Public() crypto.PublicKey { return s.pub }
func (s *tpmSigner) Sign(_ io.Reader, digest []byte, opts crypto.SignerOpts) ([]byte, error) {
	if opts.HashFunc() != crypto.SHA256 || len(digest) != 32 {
		return nil, errors.New("Unsupported TPM signature digest")
	}
	var sig [64]byte
	var size uint32
	status, _, _ := ncrypt.NewProc("NCryptSignHash").Call(s.handle, 0, uintptr(unsafe.Pointer(&digest[0])), uintptr(len(digest)), uintptr(unsafe.Pointer(&sig[0])), uintptr(len(sig)), uintptr(unsafe.Pointer(&size)), silentKey)
	if status != 0 {
		return nil, cngError(status)
	}
	if size != 64 {
		return nil, errors.New("Invalid TPM signature size")
	}
	return asn1.Marshal(struct{ R, S *big.Int }{new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])})
}
func (s *tpmSigner) close() {
	if s.handle != 0 {
		ncrypt.NewProc("NCryptFreeObject").Call(s.handle)
		s.handle = 0
	}
}
func (s *tpmSigner) remove() error {
	// The Platform Crypto Provider rejects NCRYPT_SILENT_FLAG for deletion.
	status, _, _ := ncrypt.NewProc("NCryptDeleteKey").Call(s.handle, 0)
	if status != 0 {
		return cngError(status)
	}
	s.handle = 0
	return nil
}
