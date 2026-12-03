package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	wmCommand        = 0x111
	wmStatus         = 0x8001
	wmTray           = 0x8002
	wmPairing        = 0x8003
	idProceed        = 100
	idDisconnect     = 101
	idRevoke         = 102
	idExit           = 103
	idWidget         = 104
	idCode           = 105
	idReset          = 106
	idBack           = 107
	idOpenMain       = 110
	idHideTray       = 111
	idMenu           = 112
	idMonitorHelp    = 113
	idAutostart      = 114
	idReconnect      = 115
	idConfigureInput = 116
	wmInputPicker    = 0x8008
	wmInputToast     = 0x8009
)

var gdi = systemDLL("gdi32.dll")
var shell = systemDLL("shell32.dll")
var wts = systemDLL("wtsapi32.dll")
var dwm = systemDLL("dwmapi.dll")
var commonControls = systemDLL("comctl32.dll")
var ui *window
var wndProc = syscall.NewCallback(dispatch)

type rect struct{ left, top, right, bottom int32 }
type winClass struct {
	style                         uint32
	procedure                     uintptr
	extraClass, extraWindow       int32
	instance, icon, cursor, brush uintptr
	menu, class                   *uint16
}
type paint struct {
	dc                   uintptr
	erase                int32
	bounds               rect
	restore, incremental int32
	reserved             [32]byte
}
type trayData struct {
	size               uint32
	window             uintptr
	id, flags, message uint32
	icon               uintptr
	tip                [128]uint16
	state, mask        uint32
	info               [256]uint16
	version            uint32
	title              [64]uint16
	infoFlags          uint32
	guid               [16]byte
	balloon            uintptr
}

type window struct {
	hwnd, instance, icon, font, brush    uintptr
	titleFont, emphasisFont, panelBrush  uintptr
	fieldBrush                           uintptr
	title, statusLead, guide, hideButton uintptr
	widgetTooltips                       uintptr
	widgetTipText                        [4]*uint16
	palette                              palette
	contrast                             bool
	mutedLabels                          map[uintptr]bool
	emphasisLabels                       map[uintptr]bool
	icons                                map[iconStyle]uintptr
	hero                                 string
	step                                 int
	mainPosition, widgetPosition         rect
	trayVersion                          bool
	setupConnect                         bool
	reconnectAfterSleep                  bool
	resumeListen, listenRequested        bool
	resumeAttempts                       int
	inputPopup, inputToast               uintptr
	inputEditor                          uintptr
	pickerSession                        *session
	help                                 *monitorHelp
	controls                             []uintptr
	layout                               [][4]int
	width, height                        int
	status, action, disconnect, code     uintptr
	role, local, peer, dp, hdmi          uintptr
	pairStatus, firstBlock, pairBrush    uintptr
	pairTiles                            map[uintptr]bool
	pairPattern                          [patternLength]byte
	pairCount                            int
	pairJob                              *pairingJob
	pairMessage                          string
	choices                              []lanChoice
	state                                string
	config                               configuration
	qr                                   [][]bool
	enrollSecret                         []byte
	enrollLabel                          string
	engine                               engine
	unhook                               func()
	statusMu                             sync.Mutex
	statusText                           string
	shownText                            string
	dpi                                  int
	widget                               bool
	trayReady                            bool
	taskbarCreated                       uintptr
}

//go:uintptrescapes
func invoke(dll *syscall.LazyDLL, name string, args ...uintptr) uintptr {
	a, _, _ := dll.NewProc(name).Call(args...)
	return a
}

func (w *window) alert(message string, flags uintptr) uintptr {
	p, t := wide(message), wide("MicroKVM")
	return invoke(user32, "MessageBoxW", w.hwnd, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(t)), flags)
}
func (w *window) notify(message string) {
	w.statusMu.Lock()
	w.statusText = message
	w.statusMu.Unlock()
	invoke(user32, "PostMessageW", w.hwnd, wmStatus, 0, 0)
}
func (w *window) update() {
	w.statusMu.Lock()
	message := w.statusText
	w.statusMu.Unlock()
	if w.reconnectAfterSleep {
		message = "Disconnected after sleep."
	}
	w.shownText = message
	w.updateDashboard()
	invoke(user32, "InvalidateRect", w.hwnd, 0, 0)
}
func setText(h uintptr, s string) {
	p := wide(s)
	invoke(user32, "SetWindowTextW", h, uintptr(unsafe.Pointer(p)))
}
func readText(h uintptr) string {
	var buf [128]uint16
	invoke(user32, "GetWindowTextW", h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	s := syscall.UTF16ToString(buf[:])
	clear(buf[:])
	return s
}
func (w *window) scale(v int) uintptr { return uintptr(v * w.dpi / 96) }
func (w *window) theme() {
	var hc struct {
		size, flags uint32
		scheme      uintptr
	}
	hc.size = uint32(unsafe.Sizeof(hc))
	w.contrast = invoke(user32, "SystemParametersInfoW", 0x42, uintptr(hc.size), uintptr(unsafe.Pointer(&hc)), 0) != 0 && hc.flags&1 != 0
	w.applyPalette()
	setWindowChrome(w.hwnd, w.palette, w.contrast)
	if w.help != nil {
		w.help.theme()
	}
}

func (w *window) applyPalette() {
	w.palette = colors(w.contrast)
	if w.brush != 0 {
		invoke(gdi, "DeleteObject", w.brush)
	}
	w.brush = invoke(gdi, "CreateSolidBrush", w.palette.backdrop)
	if w.panelBrush != 0 {
		invoke(gdi, "DeleteObject", w.panelBrush)
	}
	w.panelBrush = invoke(gdi, "CreateSolidBrush", w.palette.panel)
	if w.fieldBrush != 0 {
		invoke(gdi, "DeleteObject", w.fieldBrush)
	}
	w.fieldBrush = invoke(gdi, "CreateSolidBrush", w.palette.button)
	if w.pairBrush != 0 {
		invoke(gdi, "DeleteObject", w.pairBrush)
	}
	w.pairBrush = invoke(gdi, "CreateSolidBrush", w.palette.accent)
	invoke(user32, "InvalidateRect", w.hwnd, 0, 0)
}
func (w *window) fontForDPI() {
	face := wide("Segoe UI")
	font := func(size, weight int) uintptr {
		return invoke(gdi, "CreateFontW", uintptr(-int(w.scale(size))), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
	}
	w.font, w.titleFont, w.emphasisFont = font(16, 400), font(25, 600), font(17, 600)
}
func (w *window) control(class, label string, style uintptr, x, y, width, height int, id uintptr) uintptr {
	c, t := wide(class), wide(label)
	hwnd := invoke(user32, "CreateWindowExW", 0, uintptr(unsafe.Pointer(c)), uintptr(unsafe.Pointer(t)), style|0x50000000, w.scale(x), w.scale(y), w.scale(width), w.scale(height), w.hwnd, id, w.instance, 0)
	w.controls = append(w.controls, hwnd)
	w.layout = append(w.layout, [4]int{x, y, width, height})
	invoke(user32, "SendMessageW", hwnd, 0x30, w.font, 1)
	return hwnd
}
func (w *window) label(t string, y int) { w.control("STATIC", t, 0, 27, y, 416, 24, 0) }
func (w *window) edit(t string, x, y, width int, limit, id uintptr, password bool) uintptr {
	style := uintptr(0x00810080)
	if password {
		style |= 0x20
	}
	h := w.control("EDIT", t, style, x, y, width, 27, id)
	invoke(user32, "SendMessageW", h, 0xc5, limit, 0)
	return h
}
func (w *window) button(t string, x, y, width int, id uintptr) uintptr {
	style := uintptr(0x1000b)
	return w.control("BUTTON", t, style, x, y, width, 32, id)
}
func (w *window) combo(items []string, y int) uintptr {
	h := w.control("COMBOBOX", "", 0x10213|0x200000, 27, y, 418, 220, 0)
	for _, s := range items {
		p := wide(s)
		invoke(user32, "SendMessageW", h, 0x143, 0, uintptr(unsafe.Pointer(p)))
	}
	invoke(user32, "SendMessageW", h, 0x14e, 0, 0)
	return h
}
func (w *window) resize(width, height int) {
	w.width, w.height = width, height
	r := rect{right: int32(w.scale(width)), bottom: int32(w.scale(height))}
	frameDPI := invoke(user32, "GetDpiForWindow", w.hwnd)
	if frameDPI == 0 {
		frameDPI = uintptr(w.dpi)
	}
	invoke(user32, "AdjustWindowRectExForDpi", uintptr(unsafe.Pointer(&r)), w.windowStyle(), 0, w.extendedStyle(), frameDPI)
	invoke(user32, "SetWindowPos", w.hwnd, 0, 0, 0, uintptr(r.right-r.left), uintptr(r.bottom-r.top), 0x16)
}
func (w *window) render() {
	if w.widgetTooltips != 0 {
		invoke(user32, "DestroyWindow", w.widgetTooltips)
		w.widgetTooltips = 0
		w.widgetTipText = [4]*uint16{}
	}
	for _, c := range w.controls {
		invoke(user32, "DestroyWindow", c)
	}
	w.controls = nil
	w.layout = nil
	w.status, w.action, w.disconnect, w.code = 0, 0, 0, 0
	w.title, w.statusLead, w.guide, w.hideButton = 0, 0, 0, 0
	w.role, w.local = 0, 0
	w.hero, w.step = "", 0
	w.mutedLabels, w.emphasisLabels = make(map[uintptr]bool), make(map[uintptr]bool)
	w.pairStatus = 0
	w.firstBlock = 0
	w.pairTiles = nil
	switch w.state {
	case "role":
		w.resize(mainWidth, 257)
		w.header(1, "Choose this computer’s role", "mouse")
		w.label("Select the role for this computer.", 88)
		w.role = w.combo([]string{"Controller (Sender)", "Receiver"}, 116)
		w.firstBlock = w.role
		w.note("Controller: keyboard and mouse are plugged in here.", 159)
		w.note("Receiver: gets remote keyboard and mouse input.", 183)
		w.action = w.button("Continue", 332, 211, 113, idProceed)
	case "network":
		height := 310
		if !w.config.Receiver {
			height = 367
		}
		w.resize(mainWidth, height)
		w.header(2, "Choose your network", "signal3")
		w.label("Network adapter on this computer", 86)
		w.choices = lanChoices()
		labels := make([]string, 0, len(w.choices))
		for _, c := range w.choices {
			labels = append(labels, c.name+" — "+c.ip)
		}
		w.local = w.combo(labels, 114)
		w.firstBlock = w.local
		w.label("Other computer’s IPv4 address", 160)
		w.peer = w.edit("", 27, 187, 418, 15, 0, false)
		if !w.config.Receiver {
			w.control("STATIC", "Monitor input codes", 0, 27, 229, 234, 24, 0)
			w.button("Input code help", 273, 223, 172, idMonitorHelp)
			w.control("STATIC", "Controller", 0, 27, 256, 135, 22, 0)
			w.control("STATIC", "Receiver", 0, 239, 256, 135, 22, 0)
			w.dp = w.edit("15", 27, 281, 194, 3, 0, false)
			w.hdmi = w.edit("17", 239, 281, 206, 3, 0, false)
		} else {
			w.button("Input code help", 27, 221, 172, idMonitorHelp)
		}
		w.action = w.button("Continue", 332, height-45, 113, idProceed)
		w.button("Back", 27, height-45, 88, idBack)
	case "pair", "pattern", "pair-approved", "pair-wait":
		w.renderPairing()
	case "enroll":
		w.resize(mainWidth, 456)
		w.header(4, "Set up your Authenticator", "phone")
		w.label("1. Scan the QR with your phone.", 85)
		w.note("Authenticator entry: "+w.enrollLabel, 347)
		w.label("2. Confirm here, then enter the code on the Controller.", 377)
		w.action = w.button("I scanned the QR", 276, 410, 169, idProceed)
		w.button("Reset setup", 27, 410, 119, idReset)
	case "ready":
		w.renderDashboard()
	case "blocked":
		w.resize(mainWidth, 188)
		w.header(0, "Could not open settings", "warning")
		w.label("Reset pairing to set up this computer again.", 94)
		w.button("Reset pairing", 27, 140, 128, idReset)
		w.button("Exit", 337, 140, 108, idExit)
	}
	if w.code != 0 {
		invoke(user32, "SetFocus", w.code)
	} else if w.firstBlock != 0 {
		invoke(user32, "SetFocus", w.firstBlock)
	} else if w.action != 0 {
		invoke(user32, "SetFocus", w.action)
	} else if next := invoke(user32, "GetNextDlgTabItem", w.hwnd, 0, 0); next != 0 {
		invoke(user32, "SetFocus", next)
	}
	invoke(user32, "InvalidateRect", w.hwnd, 0, 1)
}

func (w *window) next() error {
	c := w.config
	switch w.state {
	case "role":
		c.Receiver = invoke(user32, "SendMessageW", w.role, 0x147, 0, 0) == 1
		c.ControllerInput, c.ReceiverInput = pcInput, laptopInput
		c.Version = 2
		w.config = c
		w.state = "network"
	case "network":
		index := invoke(user32, "SendMessageW", w.local, 0x147, 0, 0)
		if index >= uintptr(len(w.choices)) {
			return errors.New("Select a trusted LAN interface")
		}
		selected := w.choices[index]
		c.Local, c.Peer = selected.ip, strings.TrimSpace(readText(w.peer))
		c.Interface, c.InterfaceName = selected.index, selected.name
		if err := c.checkRoute(); err != nil {
			return err
		}
		if !c.Receiver {
			dp, err := strconv.ParseUint(readText(w.dp), 10, 8)
			hdmi, otherErr := strconv.ParseUint(readText(w.hdmi), 10, 8)
			if err != nil || otherErr != nil || dp == 0 || hdmi == 0 || dp == hdmi {
				return errors.New("Enter two different monitor input values from 1 to 255")
			}
			c.ControllerInput, c.ReceiverInput = uint32(dp), uint32(hdmi)
		}
		if err := makeIdentity(&c); err != nil {
			return err
		}
		if err := saveConfig(c); err != nil {
			if c.TPM != "" {
				if key, openErr := openTPM(c.TPM); openErr == nil {
					key.remove()
					key.close()
				}
			}
			return err
		}
		w.config = c
		w.state = "pair"
	case "pair", "pair-approved":
		return w.pairProceed()
	case "enroll":
		return w.confirmEnrollment()
	case "ready":
		code := ""
		if !c.Receiver {
			code = readText(w.code)
			setText(w.code, "")
		}
		if err := w.engine.start(c, code); err != nil {
			return err
		}
		w.reconnectAfterSleep = false
		w.listenRequested = c.Receiver
		return nil
	}
	w.render()
	return nil
}

func (w *window) ready() error {
	w.state = "ready"
	w.reconnectAfterSleep = false
	if !w.config.Receiver && w.unhook == nil {
		unhook, err := installHooks(w.emergency)
		if err != nil {
			interactive.Store(false)
			w.render()
			return err
		}
		w.unhook = unhook
	}
	w.notify("Disconnected. Click Connect, or enter a fresh Authenticator code.")
	if w.config.Receiver {
		w.notify("Disconnected. Start listening on the trusted LAN.")
		if err := w.engine.start(w.config, ""); err != nil {
			w.notify("Blocked. " + err.Error())
		} else {
			w.listenRequested = true
		}
	}
	w.render()
	return nil
}
func (w *window) emergency() {
	w.resumeListen, w.listenRequested = false, false
	w.reconnectAfterSleep = false
	invoke(user32, "KillTimer", w.hwnd, resumeTimer)
	w.closeInputWindows()
	if w.pairJob != nil {
		w.clearPairing()
		w.state = "pair"
		w.pairMessage = "Pairing stopped. Generate a new pattern to try again."
		invoke(user32, "PostMessageW", w.hwnd, wmPairing, 1, 0)
	}
	w.engine.stop()
	w.notify("Disconnected. Local control restored. Check the monitor input.")
}
func (w *window) reset(revoke bool) {
	question := "Reset local settings and create a new device identity?"
	if revoke {
		question = "Revoke the device now? Both computers must confirm a new pairing."
	}
	if w.alert(question, 0x124) != 6 {
		return
	}
	w.emergency()
	w.clearPairing()
	w.engine.forgetGate()
	c := w.config
	if revoke {
		c.Paired, c.PeerPin, c.Secret, c.LastStep = false, certPin{}, nil, 0
		if err := saveConfig(c); err != nil {
			w.state = "blocked"
			w.render()
			w.alert("Revocation could not be saved. Connection remains closed.", 0x10)
			return
		}
	} else {
		path, err := configPath()
		if err == nil {
			err = os.Remove(path)
		}
		if err != nil && !os.IsNotExist(err) {
			w.state = "blocked"
			w.render()
			w.alert("Could not remove pairing settings.", 0x10)
			return
		}
		if c.TPM != "" {
			key, err := openTPM(c.TPM)
			if err == nil {
				err = key.remove()
				key.close()
			}
			if err != nil {
				w.alert("Settings were removed. The old TPM key could not be deleted.", 0x30)
			}
		}
	}
	clear(w.config.Secret)
	w.clearEnrollmentDisplay()
	if w.unhook != nil {
		w.unhook()
		w.unhook = nil
	}
	w.config = c
	w.state = "pair"
	if !revoke {
		w.config = configuration{}
		w.state = "role"
	}
	if w.widget {
		w.showSurface(false, true)
	} else {
		w.render()
	}
}
func (w *window) draw() {
	var ps paint
	dc := invoke(user32, "BeginPaint", w.hwnd, uintptr(unsafe.Pointer(&ps)))
	defer invoke(user32, "EndPaint", w.hwnd, uintptr(unsafe.Pointer(&ps)))
	w.paintSurface(dc)
}

func (w *window) paintSurface(dc uintptr) {
	var client rect
	invoke(user32, "GetClientRect", w.hwnd, uintptr(unsafe.Pointer(&client)))
	invoke(user32, "FillRect", dc, uintptr(unsafe.Pointer(&client)), w.brush)
	p := w.palette
	dip := func(n int) int32 { return int32(w.scale(n)) }
	if w.hero != "" {
		w.showGlyph(dc, w.hero, dip(27), dip(27), int(w.scale(25)), p.accent, 0, false)
	}
	if w.step > 0 {
		rule := rect{dip(27), dip(68), dip(445), dip(69)}
		w.box(dc, &rule, p.border, p.border, 0)
		progress := rect{rule.left, rule.top, dip(27 + 418*w.step/6), dip(70)}
		w.box(dc, &progress, p.accent, p.accent, 0)
	}
	if w.widget {
		invoke(user32, "FrameRect", dc, uintptr(unsafe.Pointer(&client)), w.fieldBrush)
	} else if w.state == "ready" {
		view := displayState(w.shownText)
		tone := w.stateColor(view.kind)
		indicator := rect{dip(27), dip(98), dip(34), dip(105)}
		w.box(dc, &indicator, tone, tone, 7)
		divider := rect{dip(27), dip(262), dip(445), dip(263)}
		w.box(dc, &divider, p.border, p.border, 0)
	}
	if len(w.qr) == 0 {
		return
	}
	count := uintptr(len(w.qr))
	qrTop, qrHeight := w.scale(111), w.scale(229)
	zoom := max(1, min(qrHeight/count, w.scale(mainWidth-62)/count))
	x0 := int32((w.scale(mainWidth) - count*zoom) / 2)
	y0 := int32(qrTop + (qrHeight-count*zoom)/2)
	white := invoke(gdi, "GetStockObject", 0)
	black := invoke(gdi, "GetStockObject", 4)
	code := rect{x0, y0, x0 + int32(uintptr(len(w.qr))*zoom), y0 + int32(uintptr(len(w.qr))*zoom)}
	invoke(user32, "FillRect", dc, uintptr(unsafe.Pointer(&code)), white)
	for y, row := range w.qr {
		for x, dark := range row {
			if !dark {
				continue
			}
			left, top := x0+int32(uintptr(x)*zoom), y0+int32(uintptr(y)*zoom)
			cell := rect{left, top, left + int32(zoom), top + int32(zoom)}
			invoke(user32, "FillRect", dc, uintptr(unsafe.Pointer(&cell)), black)
		}
	}
}

func dispatch(h, msg, a, b uintptr) uintptr {
	w := ui
	if w == nil {
		return invoke(user32, "DefWindowProcW", h, msg, a, b)
	}
	if w.taskbarCreated != 0 && msg == w.taskbarCreated {
		w.trayReady = w.tray(0)
		if !w.trayReady {
			invoke(user32, "ShowWindow", h, 9)
		}
		w.updateDashboard()
		return 0
	}
	switch msg {
	case wmCommand:
		if a>>16 != 0 {
			return 0
		}
		if w.pairCommand(a & 0xffff) {
			return 0
		}
		switch a & 0xffff {
		case idProceed:
			if err := w.next(); err != nil {
				w.alert(err.Error(), 0x30)
			}
		case idDisconnect:
			w.emergency()
		case idRevoke:
			w.reset(true)
		case idReset:
			w.reset(false)
		case idBack:
			w.state = "role"
			w.render()
		case idExit:
			invoke(user32, "DestroyWindow", h)
		case idWidget:
			w.showSurface(!w.widget || invoke(user32, "IsWindowVisible", h) == 0, true)
		case idOpenMain:
			w.showSurface(false, true)
		case idHideTray:
			w.hideToTray()
		case idMenu:
			var anchor rect
			invoke(user32, "GetWindowRect", b, uintptr(unsafe.Pointer(&anchor)))
			w.popupMenu(anchor.left, anchor.bottom, false)
		case idAutostart:
			w.toggleAutostart()
		case idReconnect:
			w.toggleReconnect()
		case idConfigureInput:
			w.configureThirdInput()
		case idMonitorHelp:
			if err := w.openMonitorHelp(); err != nil {
				w.alert(err.Error(), 0x30)
			}
		}
		return 0
	case wmInputPicker:
		w.openInputPicker(a)
		return 0
	case wmInputToast:
		if interactive.Load() && desktopReady() && current.Load() != nil {
			w.showInputToast(a)
		}
		return 0
	case 0x113: // WM_TIMER
		if a == resumeTimer {
			w.resumeListening()
		}
		return 0
	case wmStatus:
		w.update()
		return 0
	case wmPairing:
		if a == 1 && w.state == "pair" {
			w.render()
		} else {
			w.updatePairing()
		}
		return 0
	case wmTray:
		w.trayEvent(a, b)
		return 0
	case 0x312:
		w.emergency()
		return 0
	case 0x2b1:
		switch a {
		case 1, 3, 8:
			interactive.Store(desktopReady())
			w.scheduleListening()
		default:
			w.pauseForWindows(false)
		}
		return 0
	case 0x218:
		switch a {
		case 4: // PBT_APMSUSPEND
			w.pauseForWindows(true)
		case 7, 18: // PBT_APMRESUMESUSPEND, PBT_APMRESUMEAUTOMATIC
			interactive.Store(desktopReady())
			w.scheduleListening()
		}
		return 1
	case 0x11:
		interactive.Store(false)
		w.emergency()
		return 1
	case 0x16:
		if a != 0 {
			invoke(user32, "DestroyWindow", h)
		}
		return 0
	case 0x10:
		if w.receiverActive() {
			w.showSurface(true, false)
		} else if w.state != "ready" || !w.trayReady {
			invoke(user32, "DestroyWindow", h)
		} else {
			w.hideToTray()
		}
		return 0
	case 0x112:
		if a&0xfff0 == 0xf020 && (w.trayReady && w.state == "ready" || w.receiverActive()) {
			w.hideToTray()
			return 0
		}
	case 0x02:
		w.emergency()
		invoke(user32, "PostQuitMessage", 0)
		return 0
	case 0x14:
		if w.brush != 0 {
			return 1
		}
	case 0xf:
		if w.brush != 0 {
			w.draw()
			return 0
		}
	case 0x318: // WM_PRINTCLIENT
		if w.brush != 0 {
			w.paintSurface(a)
			return 0
		}
	case 0x84: // WM_NCHITTEST
		hit := invoke(user32, "DefWindowProcW", h, msg, a, b)
		if w.widget && hit == 1 {
			cursor := point{X: int32(int16(b)), Y: int32(int16(b >> 16))}
			invoke(user32, "ScreenToClient", h, uintptr(unsafe.Pointer(&cursor)))
			packed := uintptr(uint32(cursor.X)) | uintptr(uint32(cursor.Y))<<32
			if invoke(user32, "ChildWindowFromPointEx", h, packed, 1) == h {
				return 2 // Drag only from the background, outside the controls.
			}
		}
		return hit
	case 0x1a, 0x31a, 0x15:
		w.theme()
		if w.trayReady {
			w.tray(1)
		}
		return 0
	case 0x2e0:
		if w.hwnd == 0 || w.width == 0 {
			break
		}
		w.dpi = int(a & 0xffff)
		oldFonts := [3]uintptr{w.font, w.titleFont, w.emphasisFont}
		w.fontForDPI()
		for i, control := range w.controls {
			box := w.layout[i]
			font := w.font
			if control == w.title {
				font = w.titleFont
			} else if w.emphasisLabels[control] {
				font = w.emphasisFont
			}
			invoke(user32, "SendMessageW", control, 0x30, font, 1)
			if control == w.role || control == w.local {
				invoke(user32, "SendMessageW", control, 0x153, ^uintptr(0), w.scale(27))
				invoke(user32, "SendMessageW", control, 0x153, 0, w.scale(27))
			}
			invoke(user32, "MoveWindow", control, w.scale(box[0]), w.scale(box[1]), w.scale(box[2]), w.scale(box[3]), 1)
		}
		for _, font := range oldFonts {
			if font != 0 {
				invoke(gdi, "DeleteObject", font)
			}
		}
		w.resize(w.width, w.height)
		// WM_DPICHANGED provides the suggested rectangle until this callback returns.
		if suggested := *(**rect)(unsafe.Pointer(&b)); suggested != nil {
			w.place(*suggested, false)
		}
		if w.trayReady {
			w.tray(1)
		}
		return 0
	case 0x2b:
		// WM_DRAWITEM is synchronous and owns the DRAWITEMSTRUCT for this call.
		if item := *(**drawItem)(unsafe.Pointer(&b)); item != nil {
			switch item.controlType {
			case 3:
				w.drawComboItem(item)
				return 1
			case 4:
				w.drawButton(item, w.font, w.scale)
				return 1
			case 5:
				if w.widget && item.hwnd == w.statusLead {
					w.drawWidgetState(item)
					return 1
				}
			}
		}
	case 0x2c:
		if item := *(**measureItem)(unsafe.Pointer(&b)); item != nil && item.controlType == 3 {
			item.height = uint32(w.scale(27))
			return 1
		}
	case 0x138, 0x133, 0x134:
		if msg == 0x138 && w.pairTiles[b] && w.pairBrush != 0 {
			invoke(gdi, "SetTextColor", a, w.palette.onAccent)
			invoke(gdi, "SetBkColor", a, w.palette.accent)
			return w.pairBrush
		}
		if w.panelBrush != 0 {
			ink := w.palette.ink
			if b != 0 && b == w.statusLead {
				ink = w.stateColor(displayState(w.shownText).kind)
			} else if b != 0 && b == w.guide && w.step == 6 {
				ink = w.palette.accent
			} else if w.mutedLabels[b] {
				ink = w.palette.muted
			}
			invoke(gdi, "SetTextColor", a, ink)
			if msg == 0x133 || msg == 0x134 {
				invoke(gdi, "SetBkColor", a, w.palette.button)
				return w.fieldBrush
			}
			invoke(gdi, "SetBkColor", a, w.palette.panel)
			return w.panelBrush
		}
	}
	return invoke(user32, "DefWindowProcW", h, msg, a, b)
}

func ordinaryUser() bool {
	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return false
	}
	defer token.Close()
	var elevation, n uint32
	return syscall.GetTokenInformation(token, 20, (*byte)(unsafe.Pointer(&elevation)), 4, &n) == nil && elevation == 0
}
func launch() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	invoke(user32, "SetProcessDpiAwarenessContext", ^uintptr(3))
	if !ordinaryUser() {
		return errors.New("Run MicroKVM as a standard Windows user")
	}
	mutex, _, err := kernel.NewProc("CreateMutexW").Call(0, 0, uintptr(unsafe.Pointer(wide("Local\\MicroKVM-Desktop-v2"))))
	if mutex == 0 {
		return err
	}
	defer syscall.CloseHandle(syscall.Handle(mutex))
	if err == syscall.Errno(183) {
		return errors.New("MicroKVM is already running in this session")
	}
	unlockProfile, err := lockProfile()
	if err != nil {
		return err
	}
	defer unlockProfile()
	w := &window{instance: invoke(kernel, "GetModuleHandleW", 0), dpi: 96, state: "role"}
	w.engine.notify = w.notify
	ui = w
	w.icon = invoke(user32, "LoadIconW", 0, 32512)
	class := wide("MicroKVMWindow")
	wc := winClass{procedure: wndProc, instance: w.instance, icon: w.icon, cursor: invoke(user32, "LoadCursorW", 0, 32512), class: class}
	if invoke(user32, "RegisterClassW", uintptr(unsafe.Pointer(&wc))) == 0 {
		return errors.New("Could not register the MicroKVM window")
	}
	title := wide("MicroKVM")
	w.hwnd = invoke(user32, "CreateWindowExW", 0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)), mainWindowStyle, 0x80000000, 0x80000000, 450, 350, 0, 0, w.instance, 0)
	if w.hwnd == 0 {
		return errors.New("Could not open MicroKVM")
	}
	w.dpi = int(invoke(user32, "GetDpiForWindow", w.hwnd))
	if w.dpi < 96 {
		w.dpi = 96
	}
	w.theme()
	w.fontForDPI()
	if custom := w.iconFor(iconStyle{"mouse", 32, rgb(0xFFFFFF), rgb(0x28568D), true}); custom != 0 {
		w.icon = custom
		invoke(user32, "SendMessageW", w.hwnd, 0x80, 1, custom)
		invoke(user32, "SendMessageW", w.hwnd, 0x80, 0, custom)
	}
	defer func() {
		for _, icon := range w.icons {
			invoke(user32, "DestroyIcon", icon)
		}
		for _, object := range []uintptr{w.font, w.titleFont, w.emphasisFont, w.brush, w.panelBrush, w.fieldBrush, w.pairBrush} {
			if object != 0 {
				invoke(gdi, "DeleteObject", object)
			}
		}
	}()
	if invoke(wts, "WTSRegisterSessionNotification", w.hwnd, 0) == 0 {
		return errors.New("Windows session notifications are unavailable")
	}
	defer invoke(wts, "WTSUnRegisterSessionNotification", w.hwnd)
	// Register before starting any network work. Controllers also intercept it in the physical keyboard hook.
	if invoke(user32, "RegisterHotKey", w.hwnd, 1, 0x4003, 0x7b) == 0 {
		return errors.New("Ctrl+Alt+F12 is unavailable. Close the application using that shortcut and try again")
	}
	defer invoke(user32, "UnregisterHotKey", w.hwnd, 1)
	interactive.Store(desktopReady())
	w.taskbarCreated = invoke(user32, "RegisterWindowMessageW", uintptr(unsafe.Pointer(wide("TaskbarCreated"))))
	w.trayReady = w.tray(0)
	defer w.tray(2)
	defer func() {
		w.engine.stop()
		w.engine.wait(4 * time.Second)
		if w.unhook != nil {
			w.unhook()
		}
	}()
	c, err := loadConfig()
	if err == nil {
		w.config = c
		if c.canAuthorize() {
			if err = w.ready(); err != nil {
				w.alert(err.Error(), 0x10)
			}
		} else if c.Receiver && c.PeerPin != (certPin{}) {
			if err := w.showEnrollment(); err != nil {
				w.state = "blocked"
				w.alert(err.Error(), 0x10)
			}
		} else {
			w.state = "pair"
		}
	} else if !os.IsNotExist(err) {
		w.state = "blocked"
	}
	w.render()
	if len(os.Args) == 2 && os.Args[1] == "--autostart" && w.config.Receiver && w.state == "ready" && w.trayReady {
		if !w.engine.running() {
			w.resumeListen = true
			w.scheduleListening()
		}
	} else {
		invoke(user32, "ShowWindow", w.hwnd, 5)
	}
	var message msg
	for {
		n := int32(invoke(user32, "GetMessageW", uintptr(unsafe.Pointer(&message)), 0, 0, 0))
		if n == -1 {
			return errors.New("Windows message loop failed")
		}
		if n == 0 {
			return nil
		}
		panelHandled := false
		for _, panel := range []uintptr{w.inputPopup, w.inputEditor} {
			if panel != 0 && (message.Hwnd == panel || invoke(user32, "IsChild", panel, message.Hwnd) != 0) {
				if message.Message == 0x100 && message.WParam == 27 {
					invoke(user32, "DestroyWindow", panel)
					panelHandled = true
					break
				}
				if invoke(user32, "IsDialogMessageW", panel, uintptr(unsafe.Pointer(&message))) != 0 {
					panelHandled = true
					break
				}
			}
		}
		if panelHandled {
			continue
		}
		if help := w.help; help != nil && (message.Hwnd == help.hwnd || invoke(user32, "IsChild", help.hwnd, message.Hwnd) != 0) {
			if message.Message == 0x100 && message.WParam == 27 {
				invoke(user32, "DestroyWindow", help.hwnd)
				continue
			}
			if invoke(user32, "IsDialogMessageW", help.hwnd, uintptr(unsafe.Pointer(&message))) != 0 {
				continue
			}
		}
		if message.Message == 0x100 && message.WParam == 13 && w.action != 0 && (message.Hwnd == w.code || message.Hwnd == w.action) {
			if err := w.next(); err != nil {
				w.alert(err.Error(), 0x30)
			}
			continue
		}
		if invoke(user32, "IsDialogMessageW", w.hwnd, uintptr(unsafe.Pointer(&message))) == 0 {
			invoke(user32, "TranslateMessage", uintptr(unsafe.Pointer(&message)))
			invoke(user32, "DispatchMessageW", uintptr(unsafe.Pointer(&message)))
		}
	}
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--check" {
		if err := monitorInput(0, false); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		return
	}
	if err := launch(); err != nil {
		message, title := wide(err.Error()), wide("MicroKVM")
		invoke(user32, "MessageBoxW", 0, uintptr(unsafe.Pointer(message)), uintptr(unsafe.Pointer(title)), 0x10)
		os.Exit(1)
	}
}
