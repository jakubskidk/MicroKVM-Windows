//go:build windows

package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var kernel = syscall.NewLazyDLL("kernel32.dll")
var user32 = systemDLL("user32.dll")
var dxva = systemDLL("dxva2.dll")
var crypt = systemDLL("crypt32.dll")
var getCursor = user32.NewProc("GetCursorPos")
var setCursor = user32.NewProc("SetCursorPos")
var sendInput = user32.NewProc("SendInput")
var enumMon = user32.NewProc("EnumDisplayMonitors")
var getCount = dxva.NewProc("GetNumberOfPhysicalMonitorsFromHMONITOR")
var getPhysical = dxva.NewProc("GetPhysicalMonitorsFromHMONITOR")
var destroyPhysical = dxva.NewProc("DestroyPhysicalMonitors")
var getVCP = dxva.NewProc("GetVCPFeatureAndVCPFeatureReply")
var setVCP = dxva.NewProc("SetVCPFeature")
var ddcMu sync.Mutex

func systemDLL(name string) *syscall.LazyDLL {
	var path [32768]uint16
	size, _, err := kernel.NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&path[0])), uintptr(len(path)))
	if size == 0 || size >= uintptr(len(path)) {
		panic(err)
	}
	return syscall.NewLazyDLL(filepath.Join(syscall.UTF16ToString(path[:size]), name))
}

const pcInput = 15
const laptopInput = 17

type physical struct {
	Handle      uintptr
	Description [128]uint16
}
type point struct{ X, Y int32 }
type mouseHook struct {
	Pt                point
	Data, Flags, Time uint32
	Extra             uintptr
}
type keyboardHook struct {
	VK, Scan, Flags, Time uint32
	Extra                 uintptr
}
type msg struct {
	Hwnd           uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	Pt             point
	Private        uint32
}

var enumerated [][]physical
var monitorCallback = syscall.NewCallback(func(h, dc, r, l uintptr) uintptr {
	var n uint32
	ok, _, _ := getCount.Call(h, uintptr(unsafe.Pointer(&n)))
	if ok == 0 || n == 0 || n > 32 {
		return 1
	}
	p := make([]physical, n)
	ok, _, _ = getPhysical.Call(h, uintptr(n), uintptr(unsafe.Pointer(&p[0])))
	if ok != 0 {
		enumerated = append(enumerated, p)
	}
	return 1
})

type monitorInputReading struct {
	handle uintptr
	name   string
	code   uint32
}

// Keep the physical handles open only for the duration of the supplied operation.
func withMonitorInputs(operation func([]monitorInputReading) error) error {
	ddcMu.Lock()
	defer ddcMu.Unlock()
	enumerated = nil
	ok, _, err := enumMon.Call(0, 0, monitorCallback, 0)
	all := enumerated
	enumerated = nil
	defer func() {
		for _, monitors := range all {
			destroyPhysical.Call(uintptr(len(monitors)), uintptr(unsafe.Pointer(&monitors[0])))
		}
	}()
	if ok == 0 {
		return fmt.Errorf("EnumDisplayMonitors: %v", err)
	}
	var readings []monitorInputReading
	for _, monitors := range all {
		for _, monitor := range monitors {
			var code uint32
			ok, _, _ := getVCP.Call(monitor.Handle, 0x60, 0, uintptr(unsafe.Pointer(&code)), 0)
			if ok != 0 {
				readings = append(readings, monitorInputReading{monitor.Handle, syscall.UTF16ToString(monitor.Description[:]), code})
			}
		}
	}
	return operation(readings)
}

func monitorInput(target uint32, write bool, allowed ...uint32) error {
	if len(allowed) == 0 {
		allowed = []uint32{pcInput, laptopInput}
	}
	return withMonitorInputs(func(readings []monitorInputReading) error {
		var selected monitorInputReading
		count := 0
		for _, reading := range readings {
			if !write || slices.Contains(allowed, reading.code) {
				selected = reading
				count++
			}
		}
		if count != 1 {
			return fmt.Errorf("DDC/CI: expected exactly one compatible monitor; found %d. Enable DDC/CI and verify input values", count)
		}
		if !write {
			fmt.Printf("DDC/CI OK: %s, input %d (decimal)\n", selected.name, selected.code)
			return nil
		}
		if selected.code == target {
			return nil
		}
		ok, _, err := setVCP.Call(selected.handle, 0x60, uintptr(target))
		if ok == 0 {
			return fmt.Errorf("SetVCPFeature(0x60, %d): %v", target, err)
		}
		return nil
	})
}

func cursor() (point, bool) {
	var p point
	r, _, _ := getCursor.Call(uintptr(unsafe.Pointer(&p)))
	return p, r != 0
}
func centerCursor() {
	x, _, _ := user32.NewProc("GetSystemMetrics").Call(0)
	y, _, _ := user32.NewProc("GetSystemMetrics").Call(1)
	if x > 0 && y > 0 {
		setCursor.Call(x/2, y/2)
	}
}
func moveCursor(dx, dy int32) bool {
	if dx > 32768 || dx < -32768 || dy > 32768 || dy < -32768 {
		return false
	}
	p, ok := cursor()
	if !ok {
		return false
	}
	return sendCursor(p.X+dx, p.Y+dy)
}

// Windows x64 INPUT is 40 bytes, union begins at offset 8.
func injectKeyboard(vk, scan, flags uint32) bool {
	var b [40]byte
	binary.LittleEndian.PutUint32(b[:], 1)
	if scan != 0 {
		binary.LittleEndian.PutUint16(b[10:], uint16(scan))
		flags |= 8
	} else {
		binary.LittleEndian.PutUint16(b[8:], uint16(vk))
	}
	binary.LittleEndian.PutUint32(b[12:], flags)
	r, _, _ := sendInput.Call(1, uintptr(unsafe.Pointer(&b[0])), 40)
	return r == 1
}
func injectMouse(flags, data uint32) bool {
	var b [40]byte
	binary.LittleEndian.PutUint32(b[16:], data)
	binary.LittleEndian.PutUint32(b[20:], flags)
	r, _, _ := sendInput.Call(1, uintptr(unsafe.Pointer(&b[0])), 40)
	return r == 1
}

type keyID struct{ vk, scan, extended uint32 }
type receiverInput struct {
	keys    map[keyID]bool
	buttons map[uint32]uint32
}

func newReceiverInput() *receiverInput {
	return &receiverInput{make(map[keyID]bool), make(map[uint32]uint32)}
}
func (r *receiverInput) apply(p packet) bool {
	switch p.Kind {
	case keyEvent:
		if p.A < 1 || p.A > 255 || p.B < 0 || p.B > 255 || p.C < 0 || p.C > 3 {
			return false
		}
		k := keyID{uint32(p.A), uint32(p.B), uint32(p.C) & 1}
		if k.scan != 0 {
			k.vk = 0
		}
		if p.C&2 != 0 && !r.keys[k] {
			return true
		}
		if p.C&2 == 0 && !r.keys[k] && len(r.keys) >= 32 {
			return false
		}
		if !injectKeyboard(k.vk, k.scan, uint32(p.C)) {
			return false
		}
		if p.C&2 != 0 {
			delete(r.keys, k)
		} else {
			r.keys[k] = true
		}
		return true
	case mouseMove:
		return moveCursor(p.A, p.B)
	case mouseButton:
		f, d := uint32(p.A), uint32(p.B)
		switch f {
		case 2, 4, 8, 16, 32, 64:
			if d != 0 {
				return false
			}
		case 128, 256:
			if d != 1 && d != 2 {
				return false
			}
		case 0x800, 0x1000:
			if p.B < -32768 || p.B > 32767 {
				return false
			}
		default:
			return false
		}
		if !injectMouse(f, d) {
			return false
		}
		switch f {
		case 2, 8, 32:
			r.buttons[f*2] = 0
		case 4, 16, 64:
			delete(r.buttons, f)
		case 128:
			r.buttons[256|d<<16] = d
		case 256:
			delete(r.buttons, 256|d<<16)
		}
		return true
	}
	return false
}

// Correct X-button release flags (map key includes button number).
func (r *receiverInput) releaseAll() {
	for k := range r.keys {
		injectKeyboard(k.vk, k.scan, k.extended|2)
	}
	for f, d := range r.buttons {
		injectMouse(f&0xffff, d)
	}
	clear(r.keys)
	clear(r.buttons)
}

type blob struct {
	size uint32
	data *byte
}

func protect(data []byte, decrypt bool) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("Empty secret")
	}
	in := blob{uint32(len(data)), &data[0]}
	var out blob
	proc := "CryptProtectData"
	if decrypt {
		proc = "CryptUnprotectData"
	}
	r, _, e := crypt.NewProc(proc).Call(uintptr(unsafe.Pointer(&in)), 0, 0, 0, 0, 1, uintptr(unsafe.Pointer(&out)))
	if r == 0 {
		return nil, e
	}
	defer kernel.NewProc("LocalFree").Call(uintptr(unsafe.Pointer(out.data)))
	result := unsafe.Slice(out.data, int(out.size))
	defer clear(result)
	return append([]byte(nil), result...), nil
}

func sendCursor(x, y int32) bool {
	metric := user32.NewProc("GetSystemMetrics")
	read := func(i int) int64 { n, _, _ := metric.Call(uintptr(i)); return int64(int32(n)) }
	left, top, width, height := read(76), read(77), read(78), read(79)
	if width < 2 || height < 2 {
		return false
	}
	px := min(max(int64(x)-left, 0), width-1)
	py := min(max(int64(y)-top, 0), height-1)
	var b [40]byte
	binary.LittleEndian.PutUint32(b[8:], uint32((px*65536+width-1)/width))
	binary.LittleEndian.PutUint32(b[12:], uint32((py*65536+height-1)/height))
	binary.LittleEndian.PutUint32(b[20:], 0xc001) // absolute virtual desktop movement
	r, _, _ := sendInput.Call(1, uintptr(unsafe.Pointer(&b[0])), 40)
	return r == 1
}

var openInputDesktop = user32.NewProc("OpenInputDesktop")
var desktopInfo = user32.NewProc("GetUserObjectInformationW")
var closeDesktop = user32.NewProc("CloseDesktop")

func desktopReady() bool {
	desk, _, _ := openInputDesktop.Call(0, 0, 1)
	if desk == 0 {
		return false
	}
	defer closeDesktop.Call(desk)
	var name [32]uint16
	var needed uint32
	ok, _, _ := desktopInfo.Call(desk, 2, uintptr(unsafe.Pointer(&name[0])), 64, uintptr(unsafe.Pointer(&needed)))
	return ok != 0 && syscall.UTF16ToString(name[:]) == "Default"
}

func requestMonitorInput(s *session, request uint32) {
	if s == nil || s != current.Load() || !interactive.Load() || s.revoked.Load() {
		return
	}
	select {
	case s.inputChoice <- request:
	default:
	}
}

func installHooks(emergency func()) (func(), error) {
	setHook := user32.NewProc("SetWindowsHookExW")
	next := user32.NewProc("CallNextHookEx")
	unhook := user32.NewProc("UnhookWindowsHookEx")
	pass := func(code, w, l uintptr) uintptr { r, _, _ := next.Call(0, code, w, l); return r }
	held := map[uint32]bool{}
	heldMouse := map[uint32]bool{}
	forwarded := map[uint32]bool{}
	sentMouse := map[uint32]bool{}
	var f12Down bool
	var f12Timer *time.Timer
	var f12Session *session
	kb := syscall.NewCallback(func(code, w uintptr, k *keyboardHook) uintptr {
		l := uintptr(unsafe.Pointer(k))
		if int32(code) < 0 {
			return pass(code, w, l)
		}
		if k.Flags&0x10 != 0 {
			return pass(code, w, l)
		}
		up := k.Flags&0x80 != 0
		if k.VK == 0x7b {
			if up && f12Down {
				f12Down = false
				if f12Timer != nil && f12Timer.Stop() {
					requestMonitorInput(f12Session, switchInput)
				}
				f12Timer = nil
				f12Session = nil
				return 1
			}
			if f12Down {
				return 1
			}
			if up {
				return pass(code, w, l)
			}
			ctrl := held[0x11] || held[0xa2] || held[0xa3]
			alt := held[0x12] || held[0xa4] || held[0xa5]
			if ctrl && alt {
				f12Down = true
				emergency()
				return 1
			}
			s := current.Load()
			if s == nil || !interactive.Load() {
				return pass(code, w, l)
			}
			f12Down = true
			if remote.Load() || (len(held) == 0 && len(heldMouse) == 0) {
				f12Session = s
				f12Timer = time.AfterFunc(450*time.Millisecond, func() { requestMonitorInput(s, chooseInput) })
			} else {
				select {
				case notice <- "Release other keys and buttons, then press F12.":
				default:
				}
			}
			return 1
		}
		previouslyHeld := held[k.VK]
		wasForwarded := forwarded[k.VK]
		if up {
			delete(held, k.VK)
			delete(forwarded, k.VK)
		} else {
			held[k.VK] = true
		}
		if remote.Load() && interactive.Load() && (!previouslyHeld || wasForwarded) && (!up || wasForwarded) {
			f := int32(k.Flags & 1)
			if up {
				f |= 2
			}
			if forward(packet{keyEvent, int32(k.VK), int32(k.Scan), f}) {
				if !up {
					forwarded[k.VK] = true
				}
				return 1
			}
		}
		if wasForwarded {
			return 1
		}
		return pass(code, w, l)
	})
	ms := syscall.NewCallback(func(code, w uintptr, m *mouseHook) uintptr {
		l := uintptr(unsafe.Pointer(m))
		if int32(code) < 0 {
			return pass(code, w, l)
		}
		if m.Flags&1 != 0 {
			return pass(code, w, l)
		}
		if w == 0x200 && remote.Load() && interactive.Load() {
			p, ok := cursor()
			if !ok {
				emergency()
				return pass(code, w, l)
			}
			dx, dy := m.Pt.X-p.X, m.Pt.Y-p.Y
			if dx == 0 && dy == 0 || forward(packet{mouseMove, dx, dy, 0}) {
				return 1
			}
			return pass(code, w, l)
		}
		var f, d uint32
		switch w {
		case 0x201:
			f = 2
		case 0x202:
			f = 4
		case 0x204:
			f = 8
		case 0x205:
			f = 16
		case 0x207:
			f = 32
		case 0x208:
			f = 64
		case 0x20b:
			f = 128
			d = m.Data >> 16
		case 0x20c:
			f = 256
			d = m.Data >> 16
		case 0x20a:
			f = 0x800
			d = uint32(int32(int16(m.Data >> 16)))
		case 0x20e:
			f = 0x1000
			d = uint32(int32(int16(m.Data >> 16)))
		default:
			return pass(code, w, l)
		}
		down := f == 2 || f == 8 || f == 32 || f == 128
		wheel := f >= 0x800
		id := f | d<<16
		if down {
			id = (f * 2) | d<<16
		}
		wasForwarded := sentMouse[id]
		if down {
			heldMouse[id] = true
		} else if !wheel {
			delete(heldMouse, id)
			delete(sentMouse, id)
		}
		if remote.Load() && interactive.Load() && (wheel || down || wasForwarded) && forward(packet{mouseButton, int32(f), int32(d), 0}) {
			if down {
				sentMouse[id] = true
			}
			return 1
		}
		if wasForwarded {
			return 1
		}
		return pass(code, w, l)
	})
	module, _, _ := kernel.NewProc("GetModuleHandleW").Call(0)
	h1, _, err := setHook.Call(13, kb, module, 0)
	if h1 == 0 {
		return nil, fmt.Errorf("Keyboard hook: %w", err)
	}
	h2, _, err := setHook.Call(14, ms, module, 0)
	if h2 == 0 {
		unhook.Call(h1)
		return nil, fmt.Errorf("Mouse hook: %w", err)
	}
	return func() { unhook.Call(h2); unhook.Call(h1) }, nil
}
