package main

import (
	"fmt"
	"strings"
	"syscall"
	"unsafe"
)

const mainWidth = 472
const mainWindowStyle = 0x00CA0000
const widgetWindowStyle = 0x80000000 // WS_POPUP, with no title bar.
const widgetWidth = 156
const widgetHeight = 40

func (w *window) note(text string, y int) uintptr {
	h := w.control("STATIC", text, 0, 27, y, 418, 24, 0)
	w.mutedLabels[h] = true
	return h
}

func (w *window) header(step int, title, glyph string) {
	w.step, w.hero = step, glyph
	w.title = w.control("STATIC", numberedTitle(step, title), 0, 68, 23, 377, 35, 0)
	invoke(user32, "SendMessageW", w.title, 0x30, w.titleFont, 1)
}

func numberedTitle(step int, title string) string {
	if step == 0 {
		return title
	}
	return fmt.Sprintf("%d. %s", step, title)
}

func (w *window) emphasis(text string, x, y, width int) uintptr {
	h := w.control("STATIC", text, 0, x, y, width, 23, 0)
	w.emphasisLabels[h] = true
	invoke(user32, "SendMessageW", h, 0x30, w.emphasisFont, 1)
	return h
}

type dashboardState struct {
	label, kind string
}

func displayState(message string) dashboardState {
	switch {
	case strings.HasPrefix(message, "Remote control ACTIVE"):
		return dashboardState{"Remote control active", "remote"}
	case strings.HasPrefix(message, "Authenticated. Receiver active"):
		return dashboardState{"Connected · Receiver active", "connected"}
	case strings.HasPrefix(message, "Authenticated. Third input selected"):
		return dashboardState{"Connected · Input 3 selected", "connected"}
	case strings.HasPrefix(message, "Authenticated. Controller active"):
		return dashboardState{"Connected · Controller active", "connected"}
	case strings.HasPrefix(message, "Authenticated"):
		return dashboardState{"Connected", "connected"}
	case strings.HasPrefix(message, "Awaiting"):
		return dashboardState{"Waiting for connection", "waiting"}
	case strings.HasPrefix(message, "Blocked"):
		return dashboardState{"Blocked", "blocked"}
	case message == "Disconnected after sleep.":
		return dashboardState{"Disconnected after sleep", "blocked"}
	case strings.HasPrefix(message, "Disconnected"):
		return dashboardState{"Disconnected", "blocked"}
	default:
		return dashboardState{"Inactive", "idle"}
	}
}

func (w *window) stateColor(kind string) uintptr {
	switch kind {
	case "connected", "remote":
		return w.palette.success
	case "waiting":
		return w.palette.waiting
	case "blocked":
		return w.palette.failed
	default:
		return w.palette.muted
	}
}

func (w *window) receiverActive() bool {
	return w.state == "ready" && w.config.Receiver && strings.HasPrefix(w.shownText, "Remote control ACTIVE")
}

func (w *window) drawWidgetState(item *drawItem) {
	view := displayState(w.shownText)
	glyph := "mouse"
	switch view.kind {
	case "connected":
		glyph = "checkmark"
	case "remote":
		glyph = "signal3"
	case "waiting":
		glyph = "locked"
	case "blocked":
		glyph = "warning"
	}
	invoke(user32, "FillRect", item.dc, uintptr(unsafe.Pointer(&item.bounds)), w.panelBrush)
	size := int32(w.scale(19))
	x := (item.bounds.left + item.bounds.right - size) / 2
	y := (item.bounds.top + item.bounds.bottom - size) / 2
	w.showGlyph(item.dc, glyph, x, y, int(size), w.stateColor(view.kind), 0, false)
}

type tooltipInfo struct {
	size, flags uint32
	window, id  uintptr
	bounds      rect
	instance    uintptr
	text        *uint16
	data        uintptr
}

func (w *window) createWidgetTooltips(open uintptr) {
	invoke(commonControls, "InitCommonControls")
	w.widgetTooltips = invoke(user32, "CreateWindowExW", 8, uintptr(unsafe.Pointer(wide("tooltips_class32"))), 0, 0x80000003, 0, 0, 0, 0, w.hwnd, 0, w.instance, 0)
	for i, control := range []uintptr{w.statusLead, open, w.disconnect, w.hideButton} {
		w.setWidgetTooltip(0x432, i, control, readText(control)) // TTM_ADDTOOLW
	}
}

func (w *window) setWidgetTooltip(message uintptr, index int, control uintptr, text string) {
	if w.widgetTooltips == 0 {
		return
	}
	info := tooltipInfo{flags: 0x11, window: w.hwnd, id: control, text: wide(text)} // TTF_IDISHWND | TTF_SUBCLASS
	info.size = uint32(unsafe.Sizeof(info))                                         // TTTOOLINFOW_V2_SIZE for the system tooltip.
	invoke(user32, "SendMessageW", w.widgetTooltips, message, 0, uintptr(unsafe.Pointer(&info)))
	w.widgetTipText[index] = info.text
}

func (w *window) renderDashboard() {
	if w.widget {
		w.resize(widgetWidth, widgetHeight)
		w.statusLead = w.control("STATIC", "", 0x10d, 8, 4, 32, 32, 0) // SS_NOTIFY | SS_OWNERDRAW
		open := w.button("Open MicroKVM", 44, 4, 32, idOpenMain)
		w.disconnect = w.button("Disconnect", 80, 4, 32, idDisconnect)
		w.hideButton = w.button("Minimize to tray", 116, 4, 32, idHideTray)
		w.createWidgetTooltips(open)
	} else {
		w.resize(mainWidth, 321)
		w.header(5, "Connect", "locked")
		w.statusLead = w.emphasis("", 45, 92, 400)
		w.status = w.control("STATIC", "", 0, 45, 117, 400, 42, 0)
		w.mutedLabels[w.status] = true
		w.guide = w.note("", 164)
		if w.config.Receiver {
			w.action = w.button("Start listening", 27, 193, 145, idProceed)
		} else {
			w.code = w.edit("", 27, 196, 151, 6, idCode, true)
			w.action = w.button("Connect", 188, 193, 104, idProceed)
			invoke(user32, "SendMessageW", w.code, 0x1501, 1, uintptr(unsafe.Pointer(wide("6-digit code"))))
		}
		w.disconnect = w.button("Disconnect", 312, 193, 133, idDisconnect)
		w.note("Emergency disconnect: Ctrl+Alt+F12", 238)
		w.button("Widget", 27, 274, 103, idWidget)
		w.hideButton = w.button("Minimize to tray", 142, 274, 161, idHideTray)
		w.button("Menu", 343, 274, 102, idMenu)
	}
	w.update()
}

func (w *window) updateDashboard() {
	if w.state != "ready" {
		return
	}
	view := displayState(w.shownText)
	connected := view.kind == "connected" || view.kind == "remote"
	if w.statusLead != 0 {
		label := view.label
		if w.widget {
			role := "Controller"
			if w.config.Receiver {
				role = "Receiver"
			}
			if !strings.Contains(label, role) {
				label = role + " · " + label
			}
			tip := label
			if view.kind == "blocked" {
				tip += " · Open MicroKVM to reconnect"
			}
			w.setWidgetTooltip(0x439, 0, w.statusLead, tip) // TTM_UPDATETIPTEXTW
			invoke(user32, "InvalidateRect", w.statusLead, 0, 0)
		}
		setText(w.statusLead, label)
	}
	if w.status != 0 {
		detail := strings.TrimPrefix(w.shownText, view.label+". ")
		switch view.label {
		case "Disconnected after sleep":
			if w.config.Receiver {
				detail = "Unlock Windows. MicroKVM will resume listening."
			} else {
				detail = "Wake and unlock the Receiver, then click Connect."
			}
		case "Connected · Controller active":
			detail = "Keyboard and mouse are on this computer."
		case "Connected · Input 3 selected":
			detail = "Keyboard and mouse stay on the Controller."
		case "Connected · Receiver active":
			detail = "Keyboard and mouse are on the Receiver."
		case "Connected":
			detail = ""
		case "Remote control active":
			detail = "The Controller is using this computer’s keyboard and mouse."
		}
		if detail == "Enter an Authenticator code to connect." {
			detail = ""
		}
		setText(w.status, detail)
	}
	if w.guide != 0 {
		step, title, tip := 5, "Connect", "Click Connect. Enter a fresh code if requested."
		if w.config.Receiver {
			tip = "On the Controller, select Connect."
		} else if w.setupConnect {
			tip = "Use the code from step 4 on the Receiver."
		}
		w.hero = "locked"
		if w.reconnectAfterSleep {
			title = "Reconnect"
			tip = "2. Click Connect. Enter a code if requested."
			if w.config.Receiver {
				tip = "Listening resumes when you unlock Windows."
			}
		} else if view.label == "Disconnected" && w.config.Receiver {
			tip = "Select Start listening, then Connect on the Controller."
		}
		if connected {
			w.setupConnect = false
			step, title, tip = 6, "Switch computers", "F12 switches. Hold F12 to choose an input."
			if w.config.Receiver {
				tip = "On the Controller, press F12 to switch."
			}
			if view.kind == "remote" || view.label == "Connected · Receiver active" {
				tip = "Press F12 on the Controller to return."
			}
			w.hero = "checkmark"
		}
		w.step = step
		setText(w.title, numberedTitle(step, title))
		setText(w.guide, tip)
	}
	if w.code != 0 {
		show := uintptr(8)
		if connected {
			show = 0
		}
		invoke(user32, "ShowWindow", w.code, show)
		invoke(user32, "ShowWindow", w.action, show)
	}
	if w.config.Receiver && w.action != 0 {
		show := uintptr(8)
		if connected || view.kind == "waiting" {
			show = 0
		}
		invoke(user32, "ShowWindow", w.action, show)
	}
	var canHide uintptr
	if w.trayReady && !(w.widget && w.receiverActive()) {
		canHide = 1
	}
	if w.hideButton != 0 {
		invoke(user32, "EnableWindow", w.hideButton, canHide)
	}
	if w.receiverActive() && invoke(user32, "IsWindowVisible", w.hwnd) == 0 {
		w.showSurface(true, false)
	} else {
		w.applyTopmost()
	}
	if w.trayReady {
		w.tray(1)
	}
}

func (w *window) extendedStyle() uintptr {
	if w.widget {
		return 0x80
	}
	return 0
}

func (w *window) windowStyle() uintptr {
	if w.widget {
		return widgetWindowStyle
	}
	return mainWindowStyle
}

func (w *window) applyWindowMode() {
	style := invoke(user32, "GetWindowLongPtrW", w.hwnd, ^uintptr(15))
	invoke(user32, "SetWindowLongPtrW", w.hwnd, ^uintptr(15), style&^(mainWindowStyle|widgetWindowStyle)|w.windowStyle())
	exStyle := invoke(user32, "GetWindowLongPtrW", w.hwnd, ^uintptr(19))
	invoke(user32, "SetWindowLongPtrW", w.hwnd, ^uintptr(19), exStyle&^0x80|w.extendedStyle())
	invoke(user32, "SetWindowPos", w.hwnd, 0, 0, 0, 0, 0, 0x37)
}

func (w *window) applyTopmost() {
	after := ^uintptr(1)
	if w.widget || w.receiverActive() {
		after = ^uintptr(0)
	}
	invoke(user32, "SetWindowPos", w.hwnd, after, 0, 0, 0, 0, 0x13)
}

func (w *window) showSurface(widget, focus bool) {
	widget = widget && w.state == "ready"
	if widget != w.widget {
		var old rect
		invoke(user32, "GetWindowRect", w.hwnd, uintptr(unsafe.Pointer(&old)))
		if w.widget {
			w.widgetPosition = old
		} else {
			w.mainPosition = old
		}
		w.widget = widget
		w.applyWindowMode()
		w.render()
		wanted := w.mainPosition
		if widget {
			wanted = w.widgetPosition
		}
		if wanted.right > wanted.left {
			w.place(wanted, false)
		} else if widget {
			w.place(old, true)
		}
	}
	w.applyTopmost()
	if focus {
		invoke(user32, "ShowWindow", w.hwnd, 9)
		invoke(user32, "SetForegroundWindow", w.hwnd)
	} else if invoke(user32, "IsWindowVisible", w.hwnd) == 0 {
		invoke(user32, "ShowWindow", w.hwnd, 4)
	}
}

func (w *window) place(wanted rect, upperRight bool) {
	placeWindow(w.hwnd, wanted, upperRight, int32(w.scale(20)))
}

func placeWindow(hwnd uintptr, wanted rect, upperRight bool, gap int32) {
	monitor := invoke(user32, "MonitorFromRect", uintptr(unsafe.Pointer(&wanted)), 2)
	var info struct {
		size          uint32
		monitor, work rect
		flags         uint32
	}
	info.size = uint32(unsafe.Sizeof(info))
	if invoke(user32, "GetMonitorInfoW", monitor, uintptr(unsafe.Pointer(&info))) == 0 {
		return
	}
	var windowBounds rect
	if invoke(user32, "GetWindowRect", hwnd, uintptr(unsafe.Pointer(&windowBounds))) == 0 {
		return
	}
	work := info.work
	width, height := windowBounds.right-windowBounds.left, windowBounds.bottom-windowBounds.top
	x, y := wanted.left, wanted.top
	if upperRight {
		x, y = work.right-width-gap, work.top+gap
	}
	x = max(work.left, min(x, work.right-width))
	y = max(work.top, min(y, work.bottom-height))
	invoke(user32, "SetWindowPos", hwnd, 0, uintptr(x), uintptr(y), 0, 0, 0x15)
}

func (w *window) hideToTray() {
	if !w.trayReady {
		return
	}
	if w.receiverActive() {
		if !w.widget {
			w.showSurface(true, false)
		}
		return
	}
	invoke(user32, "ShowWindow", w.hwnd, 0)
}

func (w *window) tray(operation uintptr) bool {
	data := trayData{window: w.hwnd, id: 1, flags: 0x87, message: wmTray, icon: w.icon}
	data.size = uint32(unsafe.Sizeof(data))
	if operation == 0 || operation == 1 {
		view := displayState(w.shownText)
		bg := rgb(0x344767)
		if w.contrast {
			bg = w.palette.accent
		} else {
			switch view.kind {
			case "remote", "connected":
				bg = rgb(0x16644A)
			case "waiting":
				bg = rgb(0x8B5205)
			case "blocked":
				bg = rgb(0x952E35)
			}
		}
		fg := rgb(0xFFFFFF)
		if w.contrast {
			fg = w.palette.onAccent
		}
		if h := w.iconFor(iconStyle{"mouse", max(16, int(w.scale(16))), fg, bg, true}); h != 0 {
			data.icon = h
		}
		tip := "MicroKVM · " + view.label
		if w.state != "ready" {
			tip = "MicroKVM · Setup"
		} else if w.reconnectAfterSleep {
			tip += " · Open MicroKVM to reconnect"
		}
		copy(data.tip[:], syscall.StringToUTF16(tip))
	}
	ok := invoke(shell, "Shell_NotifyIconW", operation, uintptr(unsafe.Pointer(&data))) != 0
	if ok && operation == 0 {
		data.version = 4
		w.trayVersion = invoke(shell, "Shell_NotifyIconW", 4, uintptr(unsafe.Pointer(&data))) != 0
	}
	return ok
}

type menuItemInfo struct {
	size, mask, kind, state, id           uint32
	submenu, checked, unchecked, itemData uintptr
	data                                  *uint16
	length                                uint32
	bitmap                                uintptr
}

func (w *window) popupMenu(x, y int32, fromTray bool) {
	menu := invoke(user32, "CreatePopupMenu")
	if menu == 0 {
		return
	}
	defer invoke(user32, "DestroyMenu", menu)
	var bitmaps []uintptr
	defer func() {
		for _, bitmap := range bitmaps {
			invoke(gdi, "DeleteObject", bitmap)
		}
	}()
	add := func(label string, id, flags uintptr, icon string) {
		invoke(user32, "AppendMenuW", menu, flags, id, uintptr(unsafe.Pointer(wide(label))))
		if icon == "" {
			return
		}
		bitmap := glyphBitmap(icon, int(w.scale(15)), invoke(user32, "GetSysColor", 7), 0, false)
		if bitmap == 0 {
			return
		}
		bitmaps = append(bitmaps, bitmap)
		info := menuItemInfo{mask: 0x80, bitmap: bitmap}
		info.size = uint32(unsafe.Sizeof(info))
		invoke(user32, "SetMenuItemInfoW", menu, id, 0, uintptr(unsafe.Pointer(&info)))
	}
	if fromTray {
		add("Open MicroKVM", idOpenMain, 0, "home")
		invoke(user32, "SetMenuDefaultItem", menu, idOpenMain, 0)
	}
	if w.state == "ready" {
		label := "Show always-on-top widget"
		if w.widget && invoke(user32, "IsWindowVisible", w.hwnd) != 0 {
			label = "Expand to main window"
		}
		add(label, idWidget, 0, "larger")
		if w.trayReady && invoke(user32, "IsWindowVisible", w.hwnd) != 0 {
			var flags uintptr
			if w.widget && w.receiverActive() {
				flags = 1
			}
			add("Minimize to tray", idHideTray, flags, "minus")
		}
		add("Disconnect", idDisconnect, 0, "stop")
		if w.config.Receiver {
			add("Start Receiver at Windows sign-in", idAutostart, w.autostartMenuFlags(), "")
			add("Allow Connect without a new code for 12 hours", idReconnect, w.reconnectMenuFlags(), "")
		} else {
			add("Configure third monitor input…", idConfigureInput, 0, "")
		}
		add("", 0, 0x800, "")
		add("Revoke device…", idRevoke, 0, "locked")
		add("Reset pairing…", idReset, 0, "")
	}
	add("Monitor input help", idMonitorHelp, 0, "information")
	add("Exit", idExit, 0, "exitRight")
	invoke(user32, "SetForegroundWindow", w.hwnd)
	command := invoke(user32, "TrackPopupMenuEx", menu, 0x102, uintptr(x), uintptr(y), w.hwnd, 0)
	invoke(user32, "PostMessageW", w.hwnd, 0, 0, 0)
	if command != 0 {
		invoke(user32, "PostMessageW", w.hwnd, wmCommand, command, 0)
	}
	if fromTray && command == 0 {
		w.tray(3)
	}
}

func (w *window) trayEvent(a, b uintptr) {
	event := b
	anchor := point{}
	if w.trayVersion {
		if (b>>16)&0xffff != 1 {
			return
		}
		event = b & 0xffff
		anchor.X, anchor.Y = int32(int16(a)), int32(int16(a>>16))
	} else {
		invoke(user32, "GetCursorPos", uintptr(unsafe.Pointer(&anchor)))
	}
	switch event {
	case 0x400, 0x401, 0x202, 0x203:
		w.showSurface(false, true)
	case 0x7b, 0x205:
		if w.trayVersion && event == 0x205 {
			return
		}
		if anchor.X == -1 && anchor.Y == -1 {
			invoke(user32, "GetCursorPos", uintptr(unsafe.Pointer(&anchor)))
		}
		w.popupMenu(anchor.X, anchor.Y, true)
	}
}
