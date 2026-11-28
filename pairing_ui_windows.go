package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"strings"

	qrcode "github.com/skip2/go-qrcode"
)

const idCancelPair = 108
const idUndoBlock = 109
const idFirstBlock = 120

func (w *window) renderPairing() {
	height := 382
	if w.state == "pair-wait" || w.state == "pair-approved" || (w.state == "pair" && w.config.Receiver) {
		height = 284
	}
	w.resize(mainWidth, height)
	w.header(3, "Pair the devices", "menuGrid")
	switch w.state {
	case "pattern":
		w.label("2. On the Controller, click these six blocks in order.", 89)
		w.note("Read left to right, top to bottom.", 118)
		w.pairTiles = make(map[uintptr]bool)
		for i, block := range w.pairPattern {
			label := fmt.Sprintf("%d  %s", i+1, blockNames[block])
			tile := w.control("STATIC", label, 0x00800201, 27+(i%3)*142, 153+(i/3)*47, 133, 37, 0)
			w.pairTiles[tile] = true
		}
		w.note("The pattern expires after two minutes.", 254)
		w.pairStatus = w.control("STATIC", w.pairMessage, 0, 27, 283, 418, 44, 0)
		w.button("Cancel", 334, height-47, 111, idCancelPair)
	case "pair-approved":
		w.label("3. Select Approve device to confirm this Controller.", 89)
		w.note("Approve only if you clicked the blocks yourself.", 119)
		w.note("You have 90 seconds to approve.", 148)
		w.note("Controller address: "+w.config.Peer, 178)
		w.button("Cancel", 27, height-47, 111, idCancelPair)
		w.action = w.button("Approve device", 280, height-47, 165, idProceed)
	case "pair-wait":
		if w.config.Receiver {
			w.label("Confirming approval with the Controller.", 89)
		} else {
			w.label("3. On the Receiver, select Approve device when shown.", 89)
		}
		w.pairStatus = w.control("STATIC", w.pairMessage, 0, 27, 129, 418, 72, 0)
		w.button("Cancel", 334, height-47, 111, idCancelPair)
	case "pair":
		if w.config.Receiver {
			w.label("1. Select Show pattern on this Receiver.", 89)
			w.note("Next, copy the six blocks on the Controller.", 119)
			w.pairStatus = w.control("STATIC", w.pairMessage, 0, 27, 158, 418, 62, 0)
			w.action = w.button("Show pattern", 292, height-47, 153, idProceed)
		} else {
			w.label("1. On the Receiver, select Show pattern.", 86)
			w.label("2. Click the same six blocks, then select Pair device.", 112)
			for i, name := range blockNames {
				h := w.button(name, 27+(i%4)*106, 147+(i/4)*41, 100, idFirstBlock+uintptr(i))
				if i == 0 {
					w.firstBlock = h
				}
			}
			w.pairStatus = w.control("STATIC", w.pairMessage, 0, 27, 275, 418, 57, 0)
			w.button("Undo", 157, height-47, 80, idUndoBlock)
			w.action = w.button("Pair device", 306, height-47, 139, idProceed)
			w.updateBlocks()
		}
		w.button("Reset setup", 27, height-47, 119, idReset)
	}
}

func (w *window) updateBlocks() {
	text := w.pairMessage
	if w.pairCount != 0 || text == "" {
		names := make([]string, 0, w.pairCount)
		for _, i := range w.pairPattern[:w.pairCount] {
			names = append(names, blockNames[i])
		}
		text = fmt.Sprintf("Selected %d of %d\r\n%s", w.pairCount, patternLength, strings.Join(names, " · "))
	}
	setText(w.pairStatus, text)
	var enabled uintptr
	if w.pairCount == patternLength {
		enabled = 1
	}
	invoke(user32, "EnableWindow", w.action, enabled)
}

func (w *window) pairCommand(id uintptr) bool {
	switch {
	case id == idCancelPair:
		w.clearPairing()
		w.pairMessage = ""
		w.state = "pair"
		w.render()
		return true
	case id == idUndoBlock || (id >= idFirstBlock && id < idFirstBlock+uintptr(len(blockNames))):
		if w.config.Receiver || w.state != "pair" {
			return true
		}
		if id == idUndoBlock {
			if w.pairCount > 0 {
				w.pairCount--
				w.pairPattern[w.pairCount] = 0
			}
		} else if w.pairCount < patternLength {
			w.pairPattern[w.pairCount] = byte(id - idFirstBlock)
			w.pairCount++
		}
		w.pairMessage = ""
		w.updateBlocks()
		return true
	}
	return false
}

func (w *window) pairProceed() error {
	if w.state == "pair-approved" && w.pairJob != nil {
		if !interactive.Load() || !desktopReady() {
			return pairingRejected
		}
		w.pairJob.approve <- struct{}{}
		w.state = "pair-wait"
		w.pairMessage = "Finishing approval…"
		w.render()
		return nil
	}
	if !interactive.Load() || !desktopReady() {
		return errors.New("Pairing requires an unlocked Windows desktop")
	}
	if err := w.config.checkRoute(); err != nil {
		return err
	}
	pattern := w.pairPattern
	if w.config.Receiver {
		var err error
		pattern, err = newPattern()
		if err != nil {
			return err
		}
		w.pairPattern = pattern
		w.state = "pattern"
	} else {
		if w.pairCount != patternLength {
			return errors.New("Select all six blocks in order")
		}
		w.state = "pair-wait"
		clear(w.pairPattern[:])
		w.pairCount = 0
	}
	hwnd := w.hwnd
	w.pairJob = startPairing(w.config, pattern, func() { invoke(user32, "PostMessageW", hwnd, wmPairing, 0, 0) })
	clear(pattern[:])
	w.pairMessage = "Preparing the secure connection…"
	w.render()
	return nil
}

func (w *window) clearPairing() {
	if w.pairJob != nil {
		w.pairJob.cancel()
		w.pairJob = nil
	}
	clear(w.pairPattern[:])
	w.pairCount = 0
}

func (w *window) updatePairing() {
	if w.pairJob == nil {
		return
	}
	select {
	case event := <-w.pairJob.events:
		if event.status != "" {
			w.pairMessage = event.status
			if w.pairStatus != 0 {
				setText(w.pairStatus, event.status)
			}
			return
		}
		if event.approval {
			if w.state == "pattern" && interactive.Load() && desktopReady() {
				clear(w.pairPattern[:])
				w.state = "pair-approved"
				w.render()
			} else {
				w.pairJob.cancel()
			}
			return
		}
		w.clearPairing()
		w.state = "pair"
		if event.err != nil {
			w.pairMessage = event.err.Error()
			w.render()
			return
		}
		if !interactive.Load() || !desktopReady() {
			w.pairMessage = "The Windows desktop locked before pairing could be saved."
			w.render()
			return
		}
		c := w.config
		c.PeerPin = event.pin
		c.Paired = !c.Receiver
		if err := saveConfig(c); err != nil {
			w.pairMessage = "Could not save pairing. Reset pairing on both computers, then try again."
			w.render()
			return
		}
		w.config = c
		if c.Receiver {
			if err := w.showEnrollment(); err != nil {
				w.state = "blocked"
				w.alert(err.Error(), 0x10)
			}
			w.render()
		} else {
			w.setupConnect = true
			if err := w.ready(); err != nil {
				w.alert(err.Error(), 0x10)
			}
		}
	default:
	}
}

func (w *window) showEnrollment() error {
	secret := make([]byte, totpSecretSize)
	if _, err := rand.Read(secret); err != nil {
		return err
	}
	var tag [3]byte
	if _, err := rand.Read(tag[:]); err != nil {
		clear(secret)
		return err
	}
	label := fmt.Sprintf("Receiver %X", tag)
	qr, err := qrcode.New(enrollmentURI(secret, label), qrcode.Medium)
	if err != nil {
		clear(secret)
		return errors.New("Could not create enrollment QR code")
	}
	w.enrollSecret = secret
	w.enrollLabel = label
	w.qr = qr.Bitmap()
	w.state = "enroll"
	return nil
}

func (w *window) confirmEnrollment() error {
	c := w.config
	c.Secret = append([]byte(nil), w.enrollSecret...)
	if !c.canAuthorize() {
		clear(c.Secret)
		return errors.New("The Receiver could not prepare Authenticator enrollment")
	}
	if err := saveConfig(c); err != nil {
		clear(c.Secret)
		return errors.New("Windows could not save the Authenticator setup")
	}
	w.config = c
	w.clearEnrollmentDisplay()
	return w.ready()
}

func (w *window) clearEnrollmentDisplay() {
	clear(w.enrollSecret)
	w.enrollSecret = nil
	w.enrollLabel = ""
	for _, row := range w.qr {
		clear(row)
	}
	w.qr = nil
}
