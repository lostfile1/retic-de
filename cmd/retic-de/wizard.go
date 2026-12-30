package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	rl "github.com/gen2brain/raylib-go/raylib"
)

// First-run setup: callsign, lock passphrase, radio, announce. It opens by
// itself when there is no config file yet, and from the command palette
// ("Run Setup Wizard") at any time. Like the lock, it is a full-screen mode.

const (
	wizCallsign = iota
	wizLock
	wizRadio
	wizAnnounce
	wizSteps
)

type wizardState struct {
	Open      bool
	Step      int
	Callsign  string
	Ports     []string
	PortIdx   int
	RegionIdx int
	Scanning  bool
	Busy      bool
	Note      string
	RadioDone bool
	Guessed   string // band suggested from the time zone, if any
}

// localTimeZoneName returns an IANA zone name such as "America/New_York",
// or "" if it cannot be found.
func localTimeZoneName() string {
	if tz := strings.TrimPrefix(strings.TrimSpace(os.Getenv("TZ")), ":"); tz != "" {
		return tz
	}
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if i := strings.Index(target, "zoneinfo/"); i >= 0 {
			return target[i+len("zoneinfo/"):]
		}
	}
	if b, err := os.ReadFile("/etc/timezone"); err == nil {
		return strings.TrimSpace(string(b))
	}
	return ""
}

// guessLoraRegion suggests a band preset from a time zone name. It is only a
// starting point; the operator confirms it and is reminded to check local rules.
func guessLoraRegion(tz string) string {
	switch {
	case tz == "":
		return ""
	case strings.HasPrefix(tz, "Australia/"), strings.HasPrefix(tz, "Pacific/Auckland"):
		return "AU915"
	case tz == "Asia/Shanghai", tz == "Asia/Chongqing", tz == "Asia/Harbin", tz == "Asia/Urumqi", tz == "PRC":
		return "CN470"
	case strings.HasPrefix(tz, "Asia/"):
		return "AS923"
	case strings.HasPrefix(tz, "Europe/"), strings.HasPrefix(tz, "Africa/"):
		return "EU868"
	case strings.HasPrefix(tz, "America/"), strings.HasPrefix(tz, "US/"), strings.HasPrefix(tz, "Canada/"), strings.HasPrefix(tz, "Pacific/Honolulu"):
		return "US915"
	}
	return ""
}

func (d *Desktop) openWizard() {
	w := wizardState{Open: true}
	d.mu.Lock()
	if cs := strings.TrimSpace(d.UserName); cs != "" && cs != "OPERATOR" {
		w.Callsign = cs
	}
	cur := strings.ToUpper(strings.TrimSpace(d.LoraRegion))
	d.mu.Unlock()
	w.Guessed = guessLoraRegion(localTimeZoneName())
	pick := cur
	if w.Guessed != "" {
		pick = w.Guessed
	}
	for i, r := range loraRegions {
		if r == pick {
			w.RegionIdx = i
		}
	}
	d.Wizard = w
}

func (d *Desktop) wizardScanPorts() {
	d.mu.Lock()
	if d.Wizard.Scanning {
		d.mu.Unlock()
		return
	}
	d.Wizard.Scanning = true
	sock := d.sockPath
	d.mu.Unlock()
	go func() {
		var ports []string
		if resp, err := bridgeRequest(sock, map[string]any{"cmd": "list_serial_ports"}); err == nil && resp.OK {
			ports = resp.Lines
		} else {
			for _, pat := range []string{"/dev/ttyACM*", "/dev/ttyUSB*", "/dev/cuaU*", "/dev/cu.usb*"} {
				m, _ := filepath.Glob(pat)
				ports = append(ports, m...)
			}
		}
		d.mu.Lock()
		d.Wizard.Scanning = false
		d.Wizard.Ports = ports
		if d.Wizard.PortIdx >= len(ports) {
			d.Wizard.PortIdx = 0
		}
		d.mu.Unlock()
	}()
}

func (d *Desktop) wizardSetupRadio(region, port string) {
	d.mu.Lock()
	d.Wizard.Busy = true
	d.Wizard.Note = "Writing the radio settings..."
	sock := d.sockPath
	d.mu.Unlock()
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{"cmd": "set_lora_region", "region": region, "port": port})
		d.mu.Lock()
		d.Wizard.Busy = false
		switch {
		case err != nil:
			d.Wizard.Note = "The bridge is not answering yet. Try again in a moment, or skip."
			d.mu.Unlock()
			return
		case !resp.OK:
			d.Wizard.Note = "ERR: " + resp.Err
			d.mu.Unlock()
			return
		}
		d.LoraRegion = region
		d.LoraPort = port
		d.Wizard.RadioDone = true
		d.Wizard.Note = "Radio set: " + resp.Note
		d.Wizard.Step = wizAnnounce
		restart := resp.Restart
		d.LoraNote = "SAVED: " + resp.Note
		d.mu.Unlock()
		d.saveConfig()
		if restart == "bridge" {
			d.restartBridgeProcessAsync()
		}
	}()
}

func (d *Desktop) finishWizard(announce bool) {
	d.mu.Lock()
	d.Wizard.Open = false
	d.mu.Unlock()
	d.saveConfig()
	if announce {
		d.announceOnNetworkAsync("SETUP")
	}
	d.log.Logf("INFO", "setup wizard finished (announce=%v)", announce)
}

func (d *Desktop) drawWizard(screenW, screenH int) {
	d.mu.Lock()
	w := d.Wizard // snapshot; goroutines update it under the lock
	hasLock := d.LockHash != ""
	live := d.bridgeLive
	d.mu.Unlock()

	rl.DrawRectangle(0, 0, int32(screenW), int32(screenH), rl.NewColor(8, 12, 11, 210))
	box := rl.NewRectangle(float32(screenW)/2-290, float32(screenH)/2-180, 580, 360)
	drawBevelBox(box, ColPanel, ColAmber, ColBorderLo)
	bx, by := int32(box.X)+22, int32(box.Y)
	innerW := box.Width - 44
	rl.DrawText("RETIC-DE // SETUP", bx, by+16, 15, ColAmber)
	stepTxt := fmt.Sprintf("STEP %d OF %d", w.Step+1, wizSteps)
	rl.DrawText(stepTxt, int32(box.X+box.Width)-22-rl.MeasureText(stepTxt, 11), by+19, 11, ColDim)
	// progress bar
	for i := 0; i < wizSteps; i++ {
		seg := rl.NewRectangle(float32(bx)+float32(i)*(innerW/float32(wizSteps)), float32(by+42), innerW/float32(wizSteps)-6, 4)
		col := ColBorderLo
		if i <= w.Step {
			col = ColAmber
		}
		rl.DrawRectangleRec(seg, col)
	}

	para := func(y int32, text string, col rl.Color) int32 {
		for _, ln := range wrapTextToWidth(text, 12, innerW) {
			rl.DrawText(ln, bx, y, 12, col)
			y += 17
		}
		return y
	}
	mouse := rl.GetMousePosition()
	clicked := func(r rl.Rectangle) bool {
		return rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, r)
	}
	// Bottom buttons: primary on the right, secondary to its left.
	primR := rl.NewRectangle(box.X+box.Width-22-150, box.Y+box.Height-44, 150, 26)
	secR := rl.NewRectangle(primR.X-10-130, primR.Y, 130, 26)
	quitR := rl.NewRectangle(float32(bx), primR.Y, 110, 26)
	button := func(r rl.Rectangle, label string, primary bool) {
		fill, col := ColBg, ColPhosphor
		if primary {
			fill, col = ColTitleAct, ColAmber
		}
		drawBevelBox(r, fill, col, ColBorderLo)
		drawCenteredLabel(r, label, int32(r.Y)+7, 12, col)
	}
	button(quitR, "SKIP SETUP", false)
	if w.Note != "" {
		noteCol := ColDim
		if strings.HasPrefix(w.Note, "ERR") || strings.Contains(w.Note, "not answering") {
			noteCol = ColAlert
		}
		rl.DrawText(fitTextToWidth(w.Note, 11, innerW), bx, int32(primR.Y)-22, 11, noteCol)
	}
	if !w.Busy && (rl.IsKeyPressed(rl.KeyEscape) || clicked(quitR)) {
		d.finishWizard(false)
		d.mu.Lock()
		d.PowerNote = "Setup skipped. Run it again from Ctrl+K: Run Setup Wizard"
		d.mu.Unlock()
		return
	}

	y := by + 66
	switch w.Step {
	case wizCallsign:
		y = para(y, "Welcome. retic-de talks to other people over Reticulum, by radio or by any network link. Pick the name others will see when you announce yourself.", ColPhosphor)
		y += 14
		field := rl.NewRectangle(float32(bx)+96, float32(y), innerW-96, 26)
		rl.DrawText("CALLSIGN", bx, y+7, 12, ColAmber)
		drawBevelBox(field, ColBg, ColAmber, ColBorderLo)
		rl.DrawText(fitTextToWidth(w.Callsign+"_", 13, field.Width-12), int32(field.X)+8, y+6, 13, ColPhosphor)
		para(y+40, "A ham callsign, a handle or a station name. You can change it later in ADR.", ColDim)
		d.mu.Lock()
		readLineInput(&d.Wizard.Callsign, 24)
		cs := strings.TrimSpace(d.Wizard.Callsign)
		d.mu.Unlock()
		button(primR, "NEXT", true)
		if (rl.IsKeyPressed(rl.KeyEnter) || clicked(primR)) && cs != "" {
			d.mu.Lock()
			d.UserName = cs
			d.Wizard.Step = wizLock
			d.Wizard.Note = ""
			d.mu.Unlock()
			d.saveConfig()
		} else if (rl.IsKeyPressed(rl.KeyEnter) || clicked(primR)) && cs == "" {
			d.mu.Lock()
			d.Wizard.Note = "Type a callsign first."
			d.mu.Unlock()
		}

	case wizLock:
		if hasLock {
			y = para(y, "A lock passphrase is set. retic-de will ask for it when it starts and after F12, and uses it to encrypt your backups.", ColPhosphor)
			button(primR, "NEXT", true)
			if rl.IsKeyPressed(rl.KeyEnter) || clicked(primR) {
				d.mu.Lock()
				d.Wizard.Step = wizRadio
				d.mu.Unlock()
				d.wizardScanPorts()
			}
			break
		}
		y = para(y, "Protect this station with a passphrase? With one, retic-de asks for it when it starts and when you press F12, and your USB backups (which include your identity key) are encrypted.", ColPhosphor)
		y += 8
		para(y, "Recommended for a machine you carry into the field. There is no recovery if you forget it.", ColDim)
		button(primR, "SET PASSPHRASE", true)
		button(secR, "NOT NOW", false)
		toRadio := func(dd *Desktop) {
			dd.mu.Lock()
			dd.Wizard.Step = wizRadio
			dd.mu.Unlock()
			dd.wizardScanPorts()
		}
		if rl.IsKeyPressed(rl.KeyEnter) || clicked(primR) {
			d.openPassDialog(passDialogSet, toRadio)
		} else if clicked(secR) {
			toRadio(d)
		}

	case wizRadio:
		y = para(y, "If you have a LoRa radio (an RNode), plug it in now. retic-de will write its settings into Reticulum and bring it up.", ColPhosphor)
		y += 10
		portTxt := "none found"
		switch {
		case w.Scanning:
			portTxt = "scanning..."
		case len(w.Ports) > 0:
			portTxt = fmt.Sprintf("%s  (%d/%d)", w.Ports[w.PortIdx], w.PortIdx+1, len(w.Ports))
		}
		portR := rl.NewRectangle(float32(bx)+96, float32(y), innerW-96-86, 26)
		rescanR := rl.NewRectangle(portR.X+portR.Width+8, float32(y), 78, 26)
		rl.DrawText("PORT", bx, y+7, 12, ColAmber)
		drawBevelBox(portR, ColBg, ColPhosphor, ColBorderLo)
		rl.DrawText(fitTextToWidth(portTxt, 12, portR.Width-12), int32(portR.X)+8, y+7, 12, ColPhosphor)
		button(rescanR, "RESCAN", false)
		y += 34
		region := loraRegions[w.RegionIdx]
		bandR := rl.NewRectangle(float32(bx)+96, float32(y), innerW-96, 26)
		rl.DrawText("BAND", bx, y+7, 12, ColAmber)
		drawBevelBox(bandR, ColBg, ColPhosphor, ColBorderLo)
		rl.DrawText(fitTextToWidth(loraRegionSummary(region), 12, bandR.Width-12), int32(bandR.X)+8, y+7, 12, ColPhosphor)
		y += 34
		hint := "Click PORT or BAND to change them."
		if w.Guessed != "" && region == w.Guessed {
			hint = "Band guessed from your time zone. Click PORT or BAND to change them."
		}
		y = para(y, hint, ColDim)
		para(y+2, "Check the frequency and power rules where you operate before transmitting.", ColDim)
		if !live {
			rl.DrawText("Waiting for the bridge to start...", int32(secR.X)-210, int32(primR.Y)+7, 11, ColDim)
		}
		button(primR, "SET UP RADIO", true)
		button(secR, "NO RADIO", false)
		if w.Busy {
			break
		}
		switch {
		case clicked(portR) && len(w.Ports) > 1:
			d.mu.Lock()
			d.Wizard.PortIdx = (d.Wizard.PortIdx + 1) % len(d.Wizard.Ports)
			d.mu.Unlock()
		case clicked(rescanR):
			d.wizardScanPorts()
		case clicked(bandR):
			d.mu.Lock()
			d.Wizard.RegionIdx = (d.Wizard.RegionIdx + 1) % (len(loraRegions) - 1) // skip OFF here
			d.mu.Unlock()
		case clicked(secR):
			d.mu.Lock()
			d.Wizard.Step = wizAnnounce
			d.Wizard.Note = ""
			d.mu.Unlock()
		case rl.IsKeyPressed(rl.KeyEnter) || clicked(primR):
			if len(w.Ports) == 0 {
				d.mu.Lock()
				d.Wizard.Note = "No serial port found. Plug the radio in and press RESCAN, or choose NO RADIO."
				d.mu.Unlock()
			} else {
				d.wizardSetupRadio(region, w.Ports[w.PortIdx])
			}
		}

	case wizAnnounce:
		if w.RadioDone {
			y = para(y, "The radio is set up and the bridge is restarting on it. When the RNS panel shows it as UP, you are on the air.", ColPhosphor)
		} else {
			y = para(y, "You can set up a radio later from the RNS panel (SER, region, SET LORA). Other links, such as TCP, go in ~/.reticulum/config.", ColPhosphor)
		}
		y += 10
		para(y, "Announcing tells nearby nodes your address and callsign, so they can message you and you appear on their maps.", ColDim)
		button(primR, "ANNOUNCE & FINISH", true)
		button(secR, "FINISH", false)
		if rl.IsKeyPressed(rl.KeyEnter) || clicked(primR) {
			d.finishWizard(true)
		} else if clicked(secR) {
			d.finishWizard(false)
		}
	}
}
