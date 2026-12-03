package main

import (
	"fmt"
	"strconv"
	"syscall"
	"unsafe"
)

const (
	switchInput uint32 = iota + 1
	chooseInput
	inputController
	inputReceiver
	inputThird
	inputSwitchFailed
)

const inputWindowClass = "MicroKVMInputPanel"
const idPanelFirst = 301
const idPanelSave = 305

var inputWindowProc = syscall.NewCallback(dispatchInputPanel)

func thirdInput(c configuration) uint32 {
	return validThirdInput(c, readDeskSetting("ThirdMonitorInput"))
}

func validThirdInput(c configuration, value uint32) uint32 {
	if value > 255 || value == c.ControllerInput || value == c.ReceiverInput {
		return 0
	}
	return value
}

func postInputMessage(message uintptr, input uint32) {
	if w := ui; w != nil {
		invoke(user32, "PostMessageW", w.hwnd, message, uintptr(input), 0)
	}
}

func postInputToast(input uint32) { postInputMessage(wmInputToast, input) }

func (w *window) inputPanel(title string, width, height int, toast bool) uintptr {
	class := wide(inputWindowClass)
	wc := winClass{procedure: inputWindowProc, instance: w.instance, cursor: invoke(user32, "LoadCursorW", 0, 32512), class: class}
	ok, _, err := user32.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&wc)))
	if ok == 0 && err != syscall.Errno(1410) {
		return 0
	}
	style, exStyle := uintptr(0x80c80000), uintptr(0x88) // popup, title, close, topmost tool window
	if toast {
		style, exStyle = 0x80000000, 0x08000088 // no activation
	}
	var bounds rect
	invoke(user32, "GetWindowRect", w.hwnd, uintptr(unsafe.Pointer(&bounds)))
	if invoke(user32, "IsWindowVisible", w.hwnd) == 0 {
		if p, ok := cursor(); ok {
			bounds.left, bounds.top, bounds.bottom = p.X, p.Y, p.Y
		}
	}
	left := bounds.left
	top := bounds.bottom + int32(w.scale(8))
	if toast && invoke(user32, "IsWindowVisible", w.hwnd) == 0 {
		top = bounds.top + int32(w.scale(24))
	}
	hwnd := invoke(user32, "CreateWindowExW", exStyle, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(wide(title))), style, uintptr(left), uintptr(top), w.scale(width), w.scale(height), w.hwnd, 0, w.instance, 0)
	if hwnd != 0 {
		setWindowChrome(hwnd, w.palette, w.contrast)
		placeWindow(hwnd, rect{left: left, top: top, right: left + 1, bottom: top + 1}, false, 8)
	}
	return hwnd
}

func (w *window) panelItem(parent uintptr, class, label string, style, id uintptr, x, y, width, height int) uintptr {
	control := invoke(user32, "CreateWindowExW", 0, uintptr(unsafe.Pointer(wide(class))), uintptr(unsafe.Pointer(wide(label))), 0x50000000|style, w.scale(x), w.scale(y), w.scale(width), w.scale(height), parent, id, w.instance, 0)
	invoke(user32, "SendMessageW", control, 0x30, w.font, 1)
	return control
}

func (w *window) openInputPicker(previous uintptr) {
	s := current.Load()
	if w.config.Receiver || s == nil || !interactive.Load() || !desktopReady() {
		return
	}
	if w.inputPopup != 0 {
		invoke(user32, "SetForegroundWindow", w.inputPopup)
		return
	}
	h := w.inputPanel("MicroKVM · Monitor inputs", 438, 170, false)
	if h == 0 {
		return
	}
	w.inputPopup, w.pickerSession = h, s
	switch previous {
	case uintptr(inputReceiver):
		w.panelItem(h, "STATIC", "Returned from Receiver. Choose the next input.", 0, 0, 16, 11, 395, 24)
	case uintptr(inputThird):
		w.panelItem(h, "STATIC", "Returned from input 3. Choose the next input.", 0, 0, 16, 11, 395, 24)
	default:
		w.panelItem(h, "STATIC", "Choose the input for this monitor.", 0, 0, 16, 11, 395, 24)
	}
	third := thirdInput(w.config)
	w.panelItem(h, "BUTTON", fmt.Sprintf("Controller\r\nActive · %d", w.config.ControllerInput), 0x12001, idPanelFirst, 16, 42, 124, 66)
	w.panelItem(h, "BUTTON", fmt.Sprintf("Receiver\r\nInput %d", w.config.ReceiverInput), 0x12000, idPanelFirst+1, 150, 42, 124, 66)
	if third == 0 {
		w.panelItem(h, "BUTTON", "Input 3\r\nNot configured", 0x08002000, 0, 284, 42, 124, 66)
	} else {
		w.panelItem(h, "BUTTON", fmt.Sprintf("Input 3\r\nView only · %d", third), 0x12000, idPanelFirst+2, 284, 42, 124, 66)
	}
	invoke(user32, "ShowWindow", h, 5)
	invoke(user32, "SetForegroundWindow", h)
	invoke(user32, "SetFocus", invoke(user32, "GetDlgItem", h, idPanelFirst))
}

func (w *window) configureThirdInput() {
	if w.config.Receiver || w.state != "ready" {
		return
	}
	if w.engine.running() {
		w.alert("Disconnect first, then configure the third input.", 0x40)
		return
	}
	if w.inputEditor != 0 {
		invoke(user32, "SetForegroundWindow", w.inputEditor)
		return
	}
	h := w.inputPanel("MicroKVM · Third monitor input", 421, 177, false)
	if h == 0 {
		return
	}
	w.inputEditor = h
	w.panelItem(h, "STATIC", "Enter the decimal DDC/CI code (1–255), or 0 to disable.", 0, 0, 16, 13, 385, 25)
	w.panelItem(h, "STATIC", "Input 3 is view only. Keep the monitor menu accessible.", 0, 0, 16, 39, 385, 25)
	field := w.panelItem(h, "EDIT", strconv.FormatUint(uint64(thirdInput(w.config)), 10), 0x00812080, idPanelSave+1, 16, 77, 100, 28)
	invoke(user32, "SendMessageW", field, 0xc5, 3, 0)
	w.panelItem(h, "BUTTON", "Save", 0x10001, idPanelSave, 129, 77, 109, 31)
	invoke(user32, "ShowWindow", h, 5)
	invoke(user32, "SetForegroundWindow", h)
	invoke(user32, "SetFocus", field)
}

func (w *window) showInputToast(input uintptr) {
	if w.inputToast != 0 {
		invoke(user32, "DestroyWindow", w.inputToast)
	}
	text := "Monitor · Controller"
	switch input {
	case uintptr(inputReceiver):
		text = "Monitor · Receiver"
	case uintptr(inputThird):
		text = "Switching to input 3 · F12 to return"
	case uintptr(inputSwitchFailed):
		text = "Could not switch to input 3"
	}
	h := w.inputPanel("MicroKVM", 311, 43, true)
	if h == 0 {
		return
	}
	w.inputToast = h
	w.panelItem(h, "STATIC", text, 0, 0, 13, 10, 290, 27)
	invoke(user32, "ShowWindow", h, 4)
	invoke(user32, "SetTimer", h, 1, 2200, 0)
}

func (w *window) closeInputWindows() {
	for _, h := range []uintptr{w.inputPopup, w.inputEditor, w.inputToast} {
		if h != 0 {
			invoke(user32, "DestroyWindow", h)
		}
	}
}

func dispatchInputPanel(h, msg, a, b uintptr) uintptr {
	w := ui
	if w != nil {
		switch msg {
		case 0x111:
			id := a & 0xffff
			switch {
			case h == w.inputPopup && id >= idPanelFirst && id <= idPanelFirst+2:
				s := w.pickerSession
				invoke(user32, "DestroyWindow", h)
				if s != nil && s == current.Load() && interactive.Load() {
					select {
					case s.inputChoice <- inputController + uint32(id-idPanelFirst):
					default:
					}
				}
				return 0
			case h == w.inputEditor && id == idPanelSave:
				raw := readText(invoke(user32, "GetDlgItem", h, idPanelSave+1))
				value, err := strconv.ParseUint(raw, 10, 8)
				if err != nil || (value != 0 && validThirdInput(w.config, uint32(value)) == 0) {
					w.alert("Use 0 or a distinct input code from 1 to 255.", 0x30)
					return 0
				}
				if err = saveDeskSetting("ThirdMonitorInput", uint32(value)); err != nil {
					w.alert("Could not save the third input.", 0x10)
					return 0
				}
				invoke(user32, "DestroyWindow", h)
				return 0
			}
		case 0x138: // WM_CTLCOLORSTATIC
			invoke(gdi, "SetTextColor", a, w.palette.ink)
			invoke(gdi, "SetBkMode", a, 1)
			return w.brush
		case 0x14: // WM_ERASEBKGND
			var bounds rect
			invoke(user32, "GetClientRect", h, uintptr(unsafe.Pointer(&bounds)))
			invoke(user32, "FillRect", a, uintptr(unsafe.Pointer(&bounds)), w.brush)
			return 1
		case 0x113, 0x10:
			invoke(user32, "DestroyWindow", h)
			return 0
		case 0x82:
			if h == w.inputPopup {
				w.inputPopup, w.pickerSession = 0, nil
			}
			if h == w.inputEditor {
				w.inputEditor = 0
			}
			if h == w.inputToast {
				w.inputToast = 0
			}
		}
	}
	return invoke(user32, "DefWindowProcW", h, msg, a, b)
}
