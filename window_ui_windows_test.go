package main

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	qrcode "github.com/skip2/go-qrcode"
)

func TestNativeWindowLayouts(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	invoke(user32, "SetThreadDpiAwarenessContext", ^uintptr(3))
	w := &window{instance: invoke(kernel, "GetModuleHandleW", 0), dpi: 96, state: "role"}
	class := wide("MicroKVMNativeLayoutTest")
	wc := winClass{procedure: wndProc, instance: w.instance, class: class}
	if invoke(user32, "RegisterClassW", uintptr(unsafe.Pointer(&wc))) == 0 {
		t.Skip("Win32 window registration unavailable")
	}
	old := ui
	ui = w
	defer func() { ui = old; invoke(user32, "UnregisterClassW", uintptr(unsafe.Pointer(class)), w.instance) }()
	w.hwnd = invoke(user32, "CreateWindowExW", 0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(wide("MicroKVM UI test"))), mainWindowStyle, 0, 0, 450, 350, 0, 0, w.instance, 0)
	if w.hwnd == 0 {
		t.Skip("Native windows unavailable")
	}
	defer invoke(user32, "DestroyWindow", w.hwnd)
	defer func() {
		for _, h := range w.icons {
			invoke(user32, "DestroyIcon", h)
		}
		for _, h := range []uintptr{w.font, w.titleFont, w.emphasisFont, w.brush, w.panelBrush, w.fieldBrush, w.pairBrush} {
			if h != 0 {
				invoke(gdi, "DeleteObject", h)
			}
		}
	}()
	w.theme()
	w.fontForDPI()
	for _, name := range []string{"mouse", "locked", "signal3", "menuGrid", "phone", "checkmark", "home", "larger", "minus", "stop", "exitRight", "next", "warning", "information"} {
		if w.iconFor(iconStyle{name, 24, rgb(0xFFFFFF), rgb(0x2851B4), true}) == 0 {
			t.Fatalf("could not create Win32 icon %s from bundled asset", name)
		}
	}
	shots := os.Getenv("MICROKVM_UI_CAPTURE_DIR")
	check := func(name string, step int) {
		t.Helper()
		w.render()
		var client rect
		invoke(user32, "GetClientRect", w.hwnd, uintptr(unsafe.Pointer(&client)))
		if w.step != step {
			t.Fatalf("%s: got step %d, want %d", name, w.step, step)
		}
		if w.title != 0 {
			var size point
			dc := invoke(user32, "GetDC", w.hwnd)
			old := invoke(gdi, "SelectObject", dc, w.titleFont)
			title := syscall.StringToUTF16(readText(w.title))
			invoke(gdi, "GetTextExtentPoint32W", dc, uintptr(unsafe.Pointer(&title[0])), uintptr(len(title)-1), uintptr(unsafe.Pointer(&size)))
			invoke(gdi, "SelectObject", dc, old)
			invoke(user32, "ReleaseDC", w.hwnd, dc)
			if size.X > int32(w.scale(377)) {
				t.Errorf("%s: heading is clipped", name)
			}
		}
		for i, child := range w.controls {
			if child == 0 {
				t.Fatalf("%s: control %d could not be created", name, i)
			}
			var r rect
			invoke(user32, "GetWindowRect", child, uintptr(unsafe.Pointer(&r)))
			invoke(user32, "MapWindowPoints", 0, w.hwnd, uintptr(unsafe.Pointer(&r)), 2)
			if r.left < 0 || r.top < 0 || r.right > client.right || r.bottom > client.bottom {
				t.Errorf("%s: control %q outside window: %+v in %+v", name, readText(child), r, client)
			}
		}
		if shots != "" {
			// Use documentation-only addresses and labels in the public previews.
			if w.state == "network" {
				invoke(user32, "SendMessageW", w.local, 0x14b, 0, 0)
				invoke(user32, "SendMessageW", w.local, 0x143, 0, uintptr(unsafe.Pointer(wide("Ethernet — 192.168.1.10"))))
				invoke(user32, "SendMessageW", w.local, 0x14e, 0, 0)
				setText(w.peer, "192.168.1.11")
			}
			captureNativeSurface(t, w, client, filepath.Join(shots, name+".png"))
		}
	}
	check("01-role", 1)
	if invoke(user32, "SendMessageW", w.role, 0x147, 0, 0) != 0 {
		t.Fatal("Controller should be the default role in the native selector")
	}
	invoke(user32, "SendMessageW", w.role, 0x14e, 1, 0)
	if invoke(user32, "SendMessageW", w.role, 0x147, 0, 0) != 1 {
		t.Fatal("Receiver should be selectable in the native selector")
	}
	w.state = "network"
	check("02-network", 2)
	w.state = "pair"
	check("03-controller", 3)
	w.config.Receiver = true
	w.state = "pattern"
	w.pairPattern = [patternLength]byte{2, 4, 7, 0, 11, 9}
	w.pairMessage = "Listening on TCP 48762 for the Controller."
	check("03-receiver", 3)
	w.state = "pair-approved"
	w.config.Peer = "192.168.1.10"
	check("03-approve", 3)
	w.state = "enroll"
	w.enrollLabel = "Receiver ABC123"
	qrPayload := enrollmentURI([]byte("12345678901234567890"), w.enrollLabel)
	if shots != "" {
		qrPayload = "MicroKVM demonstration only. Scan the QR shown in the Receiver application during setup."
	}
	qr, err := qrcode.New(qrPayload, qrcode.Medium)
	if err != nil {
		t.Fatal(err)
	}
	w.qr = qr.Bitmap()
	check("04-authenticator", 4)
	w.qr = nil
	w.config.Receiver = false
	w.state = "ready"
	w.statusText = "Disconnected. Enter an Authenticator code to connect."
	check("05-connect", 5)
	w.statusText = "Authenticated. Controller active. Press F12 to switch."
	check("06-ready", 6)
	if !strings.Contains(readText(w.guide), "Hold F12 to choose an input") {
		t.Fatal("Controller should explain how to switch after connecting")
	}
	w.config.Receiver = true
	w.statusText = "Authenticated. Remote control is inactive."
	check("06-receiver-ready", 6)
	if readText(w.statusLead) != "Connected" || !strings.Contains(readText(w.guide), "On the Controller, press F12") {
		t.Fatal("Receiver should confirm the connection and show where to press F12")
	}
	w.config.Receiver = false
	w.statusText = "Authenticated. Controller active. Press F12 to switch."
	w.widget = true
	w.applyWindowMode()
	check("widget", 0)
	if w.width != widgetWidth || w.height != widgetHeight || invoke(user32, "GetWindowLongPtrW", w.hwnd, ^uintptr(19))&8 == 0 ||
		invoke(user32, "GetWindowLongPtrW", w.hwnd, ^uintptr(15))&mainWindowStyle != 0 {
		t.Fatal("widget should be compact, captionless and marked always on top by Windows")
	}
	if readText(w.disconnect) != "Disconnect" || readText(w.hideButton) != "Minimize to tray" {
		t.Fatal("the compact widget should preserve accessible action names")
	}
	if count := invoke(user32, "SendMessageW", w.widgetTooltips, 0x40d, 0, 0); w.widgetTooltips == 0 || count != 4 {
		t.Fatalf("widget has %d tooltip targets, want 4 (tooltip window created: %t)", count, w.widgetTooltips != 0)
	}
	for _, sample := range []struct {
		client point
		hit    uintptr
	}{{point{X: 2, Y: 20}, 2}, {point{X: 59, Y: 20}, 1}} {
		screen := sample.client
		invoke(user32, "ClientToScreen", w.hwnd, uintptr(unsafe.Pointer(&screen)))
		packed := uintptr(uint16(screen.X)) | uintptr(uint16(screen.Y))<<16
		if hit := invoke(user32, "SendMessageW", w.hwnd, 0x84, 0, packed); hit != sample.hit {
			t.Errorf("widget hit test at %v returned %d, want %d", sample.client, hit, sample.hit)
		}
	}
	w.config.Receiver = true
	w.shownText = "Remote control ACTIVE. Press Ctrl+Alt+F12 to disconnect."
	if !w.receiverActive() || !strings.Contains(displayState(w.shownText).label, "active") {
		t.Fatal("Receiver should advertise live remote control")
	}
	w.config.Receiver = false
	w.widget = false
	w.applyWindowMode()
	oldFonts := [3]uintptr{w.font, w.titleFont, w.emphasisFont}
	w.dpi = 144
	w.fontForDPI()
	check("06-ready-150", 6)
	w.widget = true
	w.applyWindowMode()
	check("widget-150", 0)
	w.widget = false
	w.applyWindowMode()
	for _, h := range oldFonts {
		if h != 0 {
			invoke(gdi, "DeleteObject", h)
		}
	}
	w.state = "role"
	check("01-role-150", 1)
	w.state = "network"
	check("02-network-150", 2)
	help, err := w.createMonitorHelp()
	if err != nil {
		t.Fatal(err)
	}
	if invoke(user32, "GetWindowTextLengthW", help.instructions, 0, 0) < 750 {
		t.Error("the separate monitor help window is missing its guide")
	}
	var helpBounds rect
	invoke(user32, "GetClientRect", help.hwnd, uintptr(unsafe.Pointer(&helpBounds)))
	for _, child := range []uintptr{help.heading, help.instructions, help.result, help.read, help.close} {
		var bounds rect
		invoke(user32, "GetWindowRect", child, uintptr(unsafe.Pointer(&bounds)))
		invoke(user32, "MapWindowPoints", 0, help.hwnd, uintptr(unsafe.Pointer(&bounds)), 2)
		if bounds.left < 0 || bounds.top < 0 || bounds.right > helpBounds.right || bounds.bottom > helpBounds.bottom {
			t.Errorf("monitor help control outside its window: %+v in %+v", bounds, helpBounds)
		}
	}
	invoke(user32, "DestroyWindow", help.hwnd)
	w.state = "pair"
	check("03-controller-150", 3)
	w.state = "enroll"
	w.qr = qr.Bitmap()
	check("04-authenticator-150", 4)
	w.qr = nil
	w.state = "ready"
	w.statusText = "Disconnected. Enter an Authenticator code to connect."
	check("05-connect-150", 5)

	wasInteractive := interactive.Load()
	defer interactive.Store(wasInteractive)
	invoke(user32, "SendMessageW", w.hwnd, 0x218, 4, 0)
	check("reconnect-controller", 5)
	if readText(w.title) != "5. Reconnect" || !strings.Contains(readText(w.status), "Wake and unlock the Receiver") ||
		!strings.Contains(readText(w.guide), "Click Connect") {
		t.Fatal("Controller should show both reconnection steps after sleep")
	}
	w.config.Receiver = true
	check("reconnect-receiver", 5)
	if readText(w.statusLead) != "Disconnected after sleep" || !strings.Contains(readText(w.status), "Unlock Windows") ||
		!strings.Contains(readText(w.guide), "Listening resumes") {
		t.Fatal("Receiver should show what to do on each PC after sleep")
	}
}

func TestThirdMonitorInputCode(t *testing.T) {
	config := configuration{ControllerInput: 15, ReceiverInput: 17}
	for _, test := range []struct{ value, want uint32 }{
		{0, 0}, {15, 0}, {17, 0}, {256, 0}, {18, 18}, {255, 255},
	} {
		if got := validThirdInput(config, test.value); got != test.want {
			t.Errorf("third input %d = %d, want %d", test.value, got, test.want)
		}
	}
}

func captureNativeSurface(t *testing.T, w *window, r rect, path string) {
	t.Helper()
	width, height := int(r.right), int(r.bottom)
	spec := dibHeader{size: 40, width: int32(width), height: -int32(height), planes: 1, bits: 32}
	var bits *uint32
	bitmap := invoke(gdi, "CreateDIBSection", 0, uintptr(unsafe.Pointer(&spec)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	dc := invoke(gdi, "CreateCompatibleDC", 0)
	if bitmap == 0 || dc == 0 || bits == nil {
		t.Fatal("could not draw native window surface")
	}
	defer invoke(gdi, "DeleteObject", bitmap)
	defer invoke(gdi, "DeleteDC", dc)
	old := invoke(gdi, "SelectObject", dc, bitmap)
	defer invoke(gdi, "SelectObject", dc, old)
	w.paintSurface(dc)
	for _, child := range w.controls {
		if invoke(user32, "GetWindowLongPtrW", child, ^uintptr(15))&0x10000000 == 0 {
			continue
		}
		var bounds rect
		invoke(user32, "GetWindowRect", child, uintptr(unsafe.Pointer(&bounds)))
		invoke(user32, "MapWindowPoints", 0, w.hwnd, uintptr(unsafe.Pointer(&bounds)), 2)
		saved := invoke(gdi, "SaveDC", dc)
		invoke(gdi, "SetViewportOrgEx", dc, uintptr(bounds.left), uintptr(bounds.top), 0)
		invoke(gdi, "IntersectClipRect", dc, 0, 0, uintptr(bounds.right-bounds.left), uintptr(bounds.bottom-bounds.top))
		invoke(user32, "SendMessageW", child, 0x317, dc, 0x1e)
		captureNativeField(w, child, dc, bounds.right-bounds.left, bounds.bottom-bounds.top)
		invoke(gdi, "RestoreDC", dc, saved)
	}
	invoke(gdi, "GdiFlush")
	frame := image.NewNRGBA(image.Rect(0, 0, width, height))
	for i, pixel := range unsafe.Slice(bits, width*height) {
		j := i * 4
		frame.Pix[j], frame.Pix[j+1], frame.Pix[j+2], frame.Pix[j+3] = byte(pixel>>16), byte(pixel>>8), byte(pixel), 255
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err = png.Encode(f, frame); err != nil {
		t.Fatal(err)
	}
}

// Hidden Win32 windows may omit edit and selected combo text from WM_PRINT.
// Use their actual text and selection with the active window's theme in previews.
func captureNativeField(w *window, child, dc uintptr, width, height int32) {
	var className [32]uint16
	invoke(user32, "GetClassNameW", child, uintptr(unsafe.Pointer(&className[0])), uintptr(len(className)))
	area := rect{right: width, bottom: height}
	switch syscall.UTF16ToString(className[:]) {
	case "Edit":
		w.box(dc, &area, w.palette.button, w.palette.border, 3)
		area.left = int32(w.scale(9))
		area.right -= int32(w.scale(8))
		value := readText(child)
		ink := w.palette.ink
		if child == w.code {
			value, ink = "6-digit code", w.palette.muted
		}
		old := invoke(gdi, "SelectObject", dc, w.font)
		invoke(gdi, "SetBkMode", dc, 1)
		invoke(gdi, "SetTextColor", dc, ink)
		invoke(user32, "DrawTextW", dc, uintptr(unsafe.Pointer(wide(value))), ^uintptr(0), uintptr(unsafe.Pointer(&area)), 0x8824)
		invoke(gdi, "SelectObject", dc, old)
	case "ComboBox":
		area.left, area.top = 1, 1
		area.right -= int32(w.scale(23))
		area.bottom--
		item := uint32(invoke(user32, "SendMessageW", child, 0x147, 0, 0))
		w.drawComboItem(&drawItem{item: item, state: 0x1000, hwnd: child, dc: dc, bounds: area})
	}
}
