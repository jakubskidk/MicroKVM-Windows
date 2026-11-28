package main

import (
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"syscall"
	"unsafe"
)

const monitorHelpClass = "MicroKVMMonitorHelp"
const wmMonitorRead = 0x8004
const idReadInput = 201
const idCloseHelp = 202

var monitorHelpProc = syscall.NewCallback(dispatchMonitorHelp)
var monitorReadBusy atomic.Bool

const monitorGuide = "The number is a DDC/CI input code for your display. The socket name in the monitor menu, such as HDMI 2, tells you which physical input to select.\r\n\r\n" +
	"Common decimal values\r\nDisplayPort 1 = 15     DisplayPort 2 = 16\r\nHDMI 1 = 17              HDMI 2 = 18\r\n\r\n" +
	"1. Enable DDC/CI in your monitor’s own settings.\r\n" +
	"2. Use the monitor’s buttons to select the Controller’s input. On the Controller, select Read current input and record the decimal code.\r\n" +
	"3. Select the Receiver’s input using the monitor’s buttons. Open this help on the Receiver, then read and record that input code.\r\n" +
	"4. Back on the Controller, enter the two decimal values (1–255) in the matching setup fields.\r\n\r\n" +
	"Zero or duplicate codes, a missing reading, or an unexpected value? Check your model’s DDC/CI or MCCS documentation for Input Source (VCP 0x60). In Windows Calculator’s Programmer mode, enter a hexadecimal value with HEX selected and read DEC. Example: 0x11 = 17.\r\n\r\n" +
	"Adapters and some models can block DDC/CI or report vendor-specific values. If multiple monitors are listed, match the display name. Keep the monitor buttons accessible as a fallback."

type monitorHelp struct {
	owner                                            *window
	hwnd, heading, instructions, result, read, close uintptr
	font, titleFont                                  uintptr
	dpi                                              int
	resultReady                                      chan string
}

func (w *window) openMonitorHelp() error {
	if w.help == nil {
		if _, err := w.createMonitorHelp(); err != nil {
			return err
		}
	}
	invoke(user32, "ShowWindow", w.help.hwnd, 9)
	invoke(user32, "SetForegroundWindow", w.help.hwnd)
	invoke(user32, "SetFocus", w.help.read)
	return nil
}

func (w *window) createMonitorHelp() (*monitorHelp, error) {
	class := wide(monitorHelpClass)
	wc := winClass{procedure: monitorHelpProc, instance: w.instance, cursor: invoke(user32, "LoadCursorW", 0, 32512), class: class}
	ok, _, err := user32.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&wc)))
	if ok == 0 && err != syscall.Errno(1410) {
		return nil, errors.New("Could not register the help window")
	}
	h := &monitorHelp{owner: w, dpi: w.dpi, resultReady: make(chan string, 1)}
	w.help = h
	var parent rect
	invoke(user32, "GetWindowRect", w.hwnd, uintptr(unsafe.Pointer(&parent)))
	const style = 0x00c80000
	h.hwnd = invoke(user32, "CreateWindowExW", 0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(wide("MicroKVM · Monitor input help"))), style, uintptr(parent.left+24), uintptr(parent.top+24), 560, 450, w.hwnd, 0, w.instance, 0)
	if h.hwnd == 0 {
		w.help = nil
		return nil, errors.New("Could not open monitor input help")
	}
	if dpi := invoke(user32, "GetDpiForWindow", h.hwnd); dpi != 0 {
		h.dpi = int(dpi)
	}
	h.heading = h.control("STATIC", "Find your monitor input codes", 0, 0)
	h.instructions = h.control("EDIT", monitorGuide, 0x00210844, 0)
	h.result = h.control("EDIT", "Read current input shows the value reported by the active display.", 0x00210844, 0)
	h.read = h.control("BUTTON", "Read current input", 0x1000b, idReadInput)
	h.close = h.control("BUTTON", "Close", 0x1000b, idCloseHelp)
	if h.heading == 0 || h.instructions == 0 || h.result == 0 || h.read == 0 || h.close == 0 {
		invoke(user32, "DestroyWindow", h.hwnd)
		return nil, errors.New("Could not create the monitor input help controls")
	}
	h.layout()
	parent.left += 24
	parent.top += 24
	placeWindow(h.hwnd, parent, false, 0)
	h.theme()
	return h, nil
}

func (h *monitorHelp) control(class, text string, style, id uintptr) uintptr {
	return invoke(user32, "CreateWindowExW", 0, uintptr(unsafe.Pointer(wide(class))), uintptr(unsafe.Pointer(wide(text))), style|0x50000000, 0, 0, 1, 1, h.hwnd, id, h.owner.instance, 0)
}

func (h *monitorHelp) scale(v int) uintptr { return uintptr(v * h.dpi / 96) }

func (h *monitorHelp) layout() {
	px := h.scale
	face := wide("Segoe UI")
	old, oldTitle := h.font, h.titleFont
	h.font = invoke(gdi, "CreateFontW", uintptr(-int(px(16))), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
	h.titleFont = invoke(gdi, "CreateFontW", uintptr(-int(px(25))), 0, 0, 0, 600, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
	for _, control := range []struct {
		hwnd, font          uintptr
		x, y, width, height int
	}{
		{h.heading, h.titleFont, 26, 21, 508, 34},
		{h.instructions, h.font, 26, 66, 508, 242},
		{h.result, h.font, 26, 323, 508, 62},
		{h.read, h.font, 26, 405, 176, 32},
		{h.close, h.font, 438, 405, 96, 32},
	} {
		invoke(user32, "SendMessageW", control.hwnd, 0x30, control.font, 1)
		invoke(user32, "MoveWindow", control.hwnd, px(control.x), px(control.y), px(control.width), px(control.height), 1)
	}
	if old != 0 {
		invoke(gdi, "DeleteObject", old)
	}
	if oldTitle != 0 {
		invoke(gdi, "DeleteObject", oldTitle)
	}
	bounds := rect{right: int32(px(560)), bottom: int32(px(456))}
	frameDPI := invoke(user32, "GetDpiForWindow", h.hwnd)
	if frameDPI == 0 {
		frameDPI = uintptr(h.dpi)
	}
	invoke(user32, "AdjustWindowRectExForDpi", uintptr(unsafe.Pointer(&bounds)), 0x00c80000, 0, 0, frameDPI)
	invoke(user32, "SetWindowPos", h.hwnd, 0, 0, 0, uintptr(bounds.right-bounds.left), uintptr(bounds.bottom-bounds.top), 0x16)
}

func (h *monitorHelp) theme() {
	setWindowChrome(h.hwnd, h.owner.palette, h.owner.contrast)
	invoke(user32, "InvalidateRect", h.hwnd, 0, 1)
}

func formatMonitorReadings(readings []monitorInputReading) string {
	var lines []string
	for _, reading := range readings {
		name := strings.Join(strings.Fields(reading.name), " ")
		if name == "" {
			name = "Monitor"
		}
		lines = append(lines, fmt.Sprintf("%s: %d (hex 0x%02X)", name, reading.code, reading.code))
		if reading.code == 0 || reading.code > 255 {
			lines[len(lines)-1] += " — outside the supported range"
		}
	}
	if len(lines) == 0 {
		return "No display reported an input code. Check DDC/CI in the monitor menu or look up your model."
	}
	return strings.Join(lines, "\r\n")
}

func (h *monitorHelp) readCurrentInput() {
	if current.Load() != nil {
		setText(h.result, "Disconnect MicroKVM first, then read the current input.")
		return
	}
	if !monitorReadBusy.CompareAndSwap(false, true) {
		setText(h.result, "An input read is already in progress.")
		return
	}
	invoke(user32, "EnableWindow", h.read, 0)
	setText(h.result, "Reading the active screen input…")
	hwnd := h.hwnd
	ready := h.resultReady
	go func() {
		defer monitorReadBusy.Store(false)
		var report string
		if err := withMonitorInputs(func(readings []monitorInputReading) error {
			report = formatMonitorReadings(readings)
			return nil
		}); err != nil {
			report = "Windows could not read the display. Use your monitor’s DDC/CI documentation."
		}
		ready <- report
		invoke(user32, "PostMessageW", hwnd, wmMonitorRead, 0, 0)
	}()
}

func dispatchMonitorHelp(hwnd, msg, a, b uintptr) uintptr {
	if ui == nil || ui.help == nil || ui.help.hwnd != hwnd {
		return invoke(user32, "DefWindowProcW", hwnd, msg, a, b)
	}
	h := ui.help
	switch msg {
	case wmCommand:
		if a>>16 != 0 {
			break
		}
		switch a & 0xffff {
		case idReadInput:
			h.readCurrentInput()
			return 0
		case idCloseHelp:
			invoke(user32, "DestroyWindow", hwnd)
			return 0
		}
	case wmMonitorRead:
		select {
		case report := <-h.resultReady:
			setText(h.result, report)
			invoke(user32, "EnableWindow", h.read, 1)
		default:
		}
		return 0
	case 0x10:
		invoke(user32, "DestroyWindow", hwnd)
		return 0
	case 0x02:
		h.owner.help = nil
		if h.font != 0 {
			invoke(gdi, "DeleteObject", h.font)
		}
		if h.titleFont != 0 {
			invoke(gdi, "DeleteObject", h.titleFont)
		}
		return 0
	case 0x14:
		var area rect
		invoke(user32, "GetClientRect", hwnd, uintptr(unsafe.Pointer(&area)))
		invoke(user32, "FillRect", a, uintptr(unsafe.Pointer(&area)), h.owner.brush)
		return 1
	case 0x2b:
		if item := *(**drawItem)(unsafe.Pointer(&b)); item != nil && item.controlType == 4 {
			h.owner.drawButton(item, h.font, h.scale)
			return 1
		}
	case 0x138, 0x133:
		invoke(gdi, "SetTextColor", a, h.owner.palette.ink)
		invoke(gdi, "SetBkColor", a, h.owner.palette.backdrop)
		return h.owner.brush
	case 0x2e0:
		h.dpi = int(a & 0xffff)
		h.layout()
		if suggested := *(**rect)(unsafe.Pointer(&b)); suggested != nil {
			placeWindow(h.hwnd, *suggested, false, 0)
		}
		return 0
	}
	return invoke(user32, "DefWindowProcW", hwnd, msg, a, b)
}
