package main

import (
	"fmt"
	rl "github.com/gen2brain/raylib-go/raylib"
	"strings"
)

// drawShellPanel draws the Shell panel's contents and handles its input.
func (d *Desktop) drawShellPanel(p *Panel, x, y, maxY int32, mouse rl.Vector2, announces []string, messages []LXMFMessage, selectedMsg int) {
	innerW := p.Rect.Width - 20
	if innerW < 120 {
		innerW = 120
	}
	rLocalTab := rl.NewRectangle(float32(x), float32(y), 92, 18)
	rRnshTab := rl.NewRectangle(float32(x)+96, float32(y), 104, 18)
	rRnshHost := rl.NewRectangle(float32(x)+innerW-76, float32(y), 76, 18)
	hostCol := ColDim
	hostLbl := "HOST:OFF"
	if d.RNSHHostEnabled {
		hostCol = ColPhosphor
		hostLbl = "HOST:ON"
	}
	drawBevelBox(rLocalTab, ColBg, ternaryCol(!d.RNSHMode, ColAmber, ColDim), ColBorderLo)
	drawBevelBox(rRnshTab, ColBg, ternaryCol(d.RNSHMode, ColAmber, ColDim), ColBorderLo)
	drawBevelBox(rRnshHost, ColBg, hostCol, ColBorderLo)
	drawCenteredLabel(rLocalTab, "LOCAL TTY", int32(rLocalTab.Y)+4, 10, ternaryCol(!d.RNSHMode, ColAmber, ColDim))
	drawCenteredLabel(rRnshTab, "REMOTE RNSH", int32(rRnshTab.Y)+4, 10, ternaryCol(d.RNSHMode, ColAmber, ColDim))
	drawCenteredLabel(rRnshHost, hostLbl, int32(rRnshHost.Y)+4, 10, hostCol)
	if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
		switch {
		case rl.CheckCollisionPointRec(mouse, rLocalTab):
			d.RNSHMode = false
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rRnshTab):
			d.RNSHMode = true
			if d.RNSHField == 0 {
				d.RNSHField = 1
			}
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rRnshHost):
			d.toggleRNSHHostAsync()
			d.playChirp()
		}
	}
	y += 23

	if d.RNSHMode {
		connW := float32(54)
		discW := float32(54)
		peerBoxW := innerW - connW - discW - 8
		if peerBoxW < 90 {
			peerBoxW = 90
		}
		rRnshPeer := rl.NewRectangle(float32(x), float32(y), peerBoxW, 20)
		rRnshConn := rl.NewRectangle(float32(x)+peerBoxW+4, float32(y), connW, 20)
		rRnshDisc := rl.NewRectangle(float32(x)+peerBoxW+connW+8, float32(y), discW, 20)
		drawBevelBox(rRnshPeer, ColBg, ternaryCol(d.RNSHField == 2, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rRnshConn, ColTitleAct, ColPhosphor, ColBorderLo)
		drawBevelBox(rRnshDisc, ColBg, ColAlert, ColBorderLo)
		peerDisp := d.RNSHPeer
		if a := d.resolveContactAlias(d.RNSHPeer); a != "" && d.RNSHPeer != "" {
			peerDisp = fmt.Sprintf("%s (%s)", a, d.RNSHPeer)
		}
		rl.DrawText(fitTextToWidth("HOST HASH: "+peerDisp, 10, peerBoxW-8), int32(rRnshPeer.X)+5, int32(rRnshPeer.Y)+5, 10, ColPhosphor)
		drawCenteredLabel(rRnshConn, "CONN", int32(rRnshConn.Y)+5, 10, ColPhosphor)
		drawCenteredLabel(rRnshDisc, "DISC", int32(rRnshDisc.Y)+5, 10, ColAlert)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			switch {
			case rl.CheckCollisionPointRec(mouse, rRnshPeer):
				d.RNSHField = 2
			case rl.CheckCollisionPointRec(mouse, rRnshConn):
				d.connectRNSHAsync(d.RNSHPeer, "")
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rRnshDisc):
				d.disconnectRNSHAsync()
				d.playChirp()
			}
		}
		y += 24
		rRnshIn := rl.NewRectangle(float32(x), float32(y), innerW, 22)
		drawBevelBox(rRnshIn, ColBg, ternaryCol(d.RNSHField == 1, ColAmber, ColDim), ColBorderLo)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rRnshIn) {
			d.RNSHField = 1
		}
		promptPrefix := "rnsh$ "
		if d.RNSHState == "CONNECTED" && d.RNSHAlias != "" {
			promptPrefix = d.RNSHAlias + "$ "
		}
		curR := ""
		if d.Focused == PanelShell && d.RNSHField == 1 {
			curR = "_"
		}
		rl.DrawText(fitTextToWidth(promptPrefix+d.RNSHInput+curR, 12, innerW-10), int32(rRnshIn.X)+6, int32(rRnshIn.Y)+4, 12, ColAmber)
		if d.Focused == PanelShell {
			if rl.IsKeyPressed(rl.KeyTab) {
				if d.RNSHField == 1 {
					d.RNSHField = 2
				} else {
					d.RNSHField = 1
				}
			}
			if d.RNSHField == 1 {
				readLineInput(&d.RNSHInput, 180)
				if rl.IsKeyPressed(rl.KeyEnter) {
					p.ScrollOffset = 0
					d.sendRNSHLineAsync()
					d.playChirp()
				}
			} else {
				readLineInput(&d.RNSHPeer, 64)
				if rl.IsKeyPressed(rl.KeyEnter) {
					d.connectRNSHAsync(d.RNSHPeer, "")
					d.playChirp()
				}
			}
		}
		y += 26
		if d.RNSHNote != "" && y < maxY {
			rl.DrawText(fitTextToWidth("STATUS: "+d.RNSHNote+" (HOST:ON allows saved ADR contacts)", 11, innerW), x, y, 11, ColDim)
			y += 15
		}
		d.mu.Lock()
		rLines := append([]string(nil), d.RNSHLines...)
		d.mu.Unlock()
		if len(rLines) == 0 && y < maxY {
			rl.DrawText(fitTextToWidth("Click [RNSH] on a contact in ADR (or paste hash above & click CONN).", 11, innerW), x, y, 11, ColDim)
		} else {
			visR := int((maxY - y) / 15)
			if visR < 1 {
				visR = 1
			}
			startR := len(rLines) - visR - p.ScrollOffset
			if startR < 0 {
				startR = 0
				if len(rLines) <= visR {
					p.ScrollOffset = 0
				}
			}
			for i := startR; i < len(rLines); i++ {
				if y >= maxY {
					break
				}
				lnCol := ColPhosphor
				if strings.HasPrefix(rLines[i], "$ ") {
					lnCol = ColAmber
				} else if strings.HasPrefix(rLines[i], "ERR:") {
					lnCol = ColAlert
				}
				rl.DrawText(fitTextToWidth(sanitizeArtForRaylib(rLines[i]), 12, innerW), x, y, 12, lnCol)
				y += 15
			}
		}
		return
	}
	drawBevelBox(rl.NewRectangle(float32(x), float32(y), innerW, 22), ColBg, ColAmber, ColBorderLo)
	rl.DrawText(fitTextToWidth("$ "+d.ShellCmd+"_", 13, innerW-12), x+6, y+4, 13, ColAmber)
	if d.Focused == PanelShell {
		readLineInput(&d.ShellCmd, 160)
		if rl.IsKeyPressed(rl.KeyEnter) {
			p.ScrollOffset = 0
			d.ShellOut = runShellCommand(d.log, d.ShellCmd)
			d.playChirp()
		}
	}
	y += 26

	cronLbl := "CRON:OFF"
	cronCol := ColDim
	if d.TaskIntervalMin > 0 {
		cronLbl = fmt.Sprintf("CRON:%dm", d.TaskIntervalMin)
		cronCol = ColPhosphor
	}
	rCron := rl.NewRectangle(float32(x), float32(y), 78, 20)
	rSetT := rl.NewRectangle(float32(x)+84, float32(y), 76, 20)
	rRunT := rl.NewRectangle(float32(x)+166, float32(y), 74, 20)
	drawBevelBox(rCron, ColBg, cronCol, ColBorderLo)
	drawBevelBox(rSetT, ColTitleAct, ColPhosphor, ColBorderLo)
	drawBevelBox(rRunT, ColBg, ColAmber, ColBorderLo)
	drawCenteredLabel(rCron, cronLbl, int32(rCron.Y)+4, 11, cronCol)
	drawCenteredLabel(rSetT, "SET TASK", int32(rSetT.Y)+4, 11, ColPhosphor)
	drawCenteredLabel(rRunT, "RUN LOG", int32(rRunT.Y)+4, 11, ColAmber)
	if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
		switch {
		case rl.CheckCollisionPointRec(mouse, rCron):
			d.cycleTaskInterval()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rSetT):
			if strings.TrimSpace(d.ShellCmd) != "" {
				d.TaskCmd = strings.TrimSpace(d.ShellCmd)
				d.saveConfig()
				d.TaskStatus = "SET TASK -> " + d.TaskCmd
			}
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rRunT):
			d.runPeriodicTaskNowAsync(true)
			d.playChirp()
		}
	}
	y += 24
	if d.TaskStatus != "" && y < maxY {
		rl.DrawText(fitTextToWidth(d.TaskStatus, 11, innerW), x, y, 11, ColDim)
		y += 16
	}
	startOut := p.ScrollOffset
	if startOut >= len(d.ShellOut) {
		startOut = 0
		p.ScrollOffset = 0
	}
	for i := startOut; i < len(d.ShellOut); i++ {
		if y >= maxY {
			break
		}
		rl.DrawText(fitTextToWidth(d.ShellOut[i], 12, innerW), x, y, 12, ColPhosphor)
		y += 15
	}

}
