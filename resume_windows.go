package main

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

const resumeTimer = 0x4d01
const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`
const runValue = "MicroKVM Receiver"

func (w *window) pauseForWindows(sleep bool) {
	interactive.Store(false)
	resume := w.resumeListen || w.listenRequested
	w.emergency()
	w.resumeListen = resume
	if w.state == "ready" && sleep {
		w.reconnectAfterSleep = true
		w.notify("Disconnected after sleep.")
	}
}

func (w *window) scheduleListening() {
	if w.resumeListen && interactive.Load() {
		w.resumeAttempts = 20
		invoke(user32, "SetTimer", w.hwnd, resumeTimer, 500, 0)
	}
}

func (w *window) resumeListening() {
	if !w.resumeListen || !interactive.Load() || w.state != "ready" ||
		!w.config.Receiver || !w.config.canAuthorize() {
		invoke(user32, "KillTimer", w.hwnd, resumeTimer)
		return
	}
	if !desktopReady() {
		return
	}
	w.resumeAttempts--
	if !w.engine.running() {
		if err := w.engine.start(w.config, ""); err == nil {
			w.resumeListen = false
			w.listenRequested = true
			w.reconnectAfterSleep = false
			invoke(user32, "KillTimer", w.hwnd, resumeTimer)
			return
		}
	}
	if w.resumeAttempts <= 0 {
		w.resumeListen = false
		invoke(user32, "KillTimer", w.hwnd, resumeTimer)
		w.reconnectAfterSleep = false
		w.notify("Blocked. Check the selected LAN and select Start listening.")
	}
}

const deskSettingsKey = "Software\\MicroKVM"

func readDeskSetting(name string) uint32 {
	key, err := registry.OpenKey(registry.CURRENT_USER, deskSettingsKey, registry.QUERY_VALUE)
	if err != nil {
		return 0
	}
	defer key.Close()
	value, _, err := key.GetIntegerValue(name)
	if err != nil || value > 255 {
		return 0
	}
	return uint32(value)
}

func saveDeskSetting(name string, value uint32) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, deskSettingsKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetDWordValue(name, value)
}

func reconnectEnabled() bool { return readDeskSetting("QuickReconnect") == 1 }

func (w *window) reconnectMenuFlags() uintptr {
	if reconnectEnabled() {
		return 8
	}
	return 0
}

func (w *window) toggleReconnect() {
	if !w.config.Receiver || w.state != "ready" {
		return
	}
	enable := !reconnectEnabled()
	var value uint32
	if enable {
		if w.alert("Allow the paired Controller to reconnect without a code for up to 12 hours from the last successful Authenticator code? Use only for a Controller you trust. Windows must be unlocked.", 0x134) != 6 {
			return
		}
		value = 1
	}
	if err := saveDeskSetting("QuickReconnect", value); err != nil {
		w.alert("Could not save the quick reconnect setting.", 0x10)
		return
	}
	wasListening := w.listenRequested
	w.emergency()
	if wasListening {
		w.resumeListen = true
		w.scheduleListening()
	}
}

func (w *window) autostartMenuFlags() uintptr {
	key, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return 0
	}
	defer key.Close()
	if _, _, err = key.GetStringValue(runValue); err == nil {
		return 8
	}
	return 0
}

func (w *window) toggleAutostart() {
	if !w.config.Receiver || !w.config.canAuthorize() {
		return
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		w.alert("Could not open the Windows startup setting. "+err.Error(), 0x30)
		return
	}
	defer key.Close()
	if _, _, err = key.GetStringValue(runValue); err == nil {
		if err = key.DeleteValue(runValue); err == nil {
			w.alert("Receiver autostart is off.", 0x40)
		}
	} else if errors.Is(err, registry.ErrNotExist) {
		if w.alert("Start MicroKVM Receiver in the tray after you sign in to Windows? It listens for the paired Controller after you sign in. Remote control is unavailable while Windows is locked or signed out.", 0x124) != 6 {
			return
		}
		var exe string
		exe, err = os.Executable()
		if err == nil {
			err = key.SetStringValue(runValue, "\""+filepath.Clean(exe)+"\" --autostart")
		}
		if err == nil {
			w.alert("Receiver autostart is on for your Windows account.", 0x40)
		}
	}
	if err != nil {
		w.alert("Could not change the Windows startup setting. "+err.Error(), 0x30)
	}
}
