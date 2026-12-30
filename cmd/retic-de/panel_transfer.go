package main

import (
	"fmt"
	rl "github.com/gen2brain/raylib-go/raylib"
	"path/filepath"
	"strings"
)

// drawTransferPanel draws the Transfer panel's contents and handles its input.
func (d *Desktop) drawTransferPanel(p *Panel, x, y, maxY int32, mouse rl.Vector2, announces []string, messages []LXMFMessage, selectedMsg int) {
	innerW := p.Rect.Width - 20
	if innerW < 180 {
		innerW = 180
	}
	rModeXfr := rl.NewRectangle(float32(x), float32(y), 104, 18)
	rModeDrp := rl.NewRectangle(float32(x)+110, float32(y), 104, 18)
	drawBevelBox(rModeXfr, ColBg, ternaryCol(!d.DropMode, ColAmber, ColDim), ColBorderLo)
	drawBevelBox(rModeDrp, ColBg, ternaryCol(d.DropMode, ColAmber, ColDim), ColBorderLo)
	drawCenteredLabel(rModeXfr, "FILES & VOX", int32(rModeXfr.Y)+4, 10, ternaryCol(!d.DropMode, ColAmber, ColDim))
	drawCenteredLabel(rModeDrp, "DEAD-DROPS", int32(rModeDrp.Y)+4, 10, ternaryCol(d.DropMode, ColAmber, ColDim))
	if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
		if rl.CheckCollisionPointRec(mouse, rModeXfr) {
			d.DropMode = false
			d.playChirp()
		} else if rl.CheckCollisionPointRec(mouse, rModeDrp) {
			d.DropMode = true
			d.refreshDeadDropsAsync()
			d.playChirp()
		}
	}
	y += 24
	if d.DropMode {
		slotW := float32(118)
		storeW := float32(62)
		refDW := float32(62)
		payloadW := innerW - slotW - storeW - refDW - 12
		if payloadW < 80 {
			payloadW = 80
		}
		rSlot := rl.NewRectangle(float32(x), float32(y), slotW, 20)
		rDropTxt := rl.NewRectangle(float32(x)+slotW+4, float32(y), payloadW, 20)
		rStoreD := rl.NewRectangle(float32(x)+slotW+payloadW+8, float32(y), storeW, 20)
		rRefD := rl.NewRectangle(float32(x)+slotW+payloadW+storeW+12, float32(y), refDW, 20)
		drawBevelBox(rSlot, ColBg, ternaryCol(d.DropField == 1, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rDropTxt, ColBg, ternaryCol(d.DropField == 2, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rStoreD, ColTitleAct, ColPhosphor, ColBorderLo)
		drawBevelBox(rRefD, ColBg, ColAmber, ColBorderLo)
		rl.DrawText(fitTextToWidth("SLOT:"+d.DropSlot, 10, slotW-8), int32(rSlot.X)+5, int32(rSlot.Y)+5, 10, ColAmber)
		rl.DrawText(fitTextToWidth("TXT:"+d.DropText, 10, payloadW-8), int32(rDropTxt.X)+5, int32(rDropTxt.Y)+5, 10, ColPhosphor)
		drawCenteredLabel(rStoreD, "STORE", int32(rStoreD.Y)+5, 10, ColPhosphor)
		drawCenteredLabel(rRefD, "LIST", int32(rRefD.Y)+5, 10, ColAmber)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			switch {
			case rl.CheckCollisionPointRec(mouse, rSlot):
				d.DropField = 1
			case rl.CheckCollisionPointRec(mouse, rDropTxt):
				d.DropField = 2
			case rl.CheckCollisionPointRec(mouse, rStoreD):
				d.putDeadDropAsync()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rRefD):
				d.refreshDeadDropsAsync()
				d.playChirp()
			}
		}
		if d.Focused == PanelTransfer {
			if rl.IsKeyPressed(rl.KeyTab) {
				if d.DropField == 1 {
					d.DropField = 2
				} else {
					d.DropField = 1
				}
			}
			if d.DropField == 1 {
				readLineInput(&d.DropSlot, 32)
			} else {
				readLineInput(&d.DropText, 180)
			}
			if rl.IsKeyPressed(rl.KeyEnter) {
				d.putDeadDropAsync()
				d.playChirp()
			}
		}
		y += 25
		rl.DrawText(fitTextToWidth("Peers send LXMF '/drop <slot> <msg>' or '/pickup <slot>' to retrieve.", 10, innerW), x, y, 10, ColDim)
		y += 15
		if d.DropStatus != "" && y < maxY {
			rl.DrawText(fitTextToWidth(d.DropStatus, 11, innerW), x, y, 11, ColAmber)
			y += 16
		}
		d.mu.Lock()
		dropsSnap := append([]string(nil), d.DropItems...)
		d.mu.Unlock()
		for _, rawItem := range dropsSnap {
			if y >= maxY {
				break
			}
			parts := strings.SplitN(rawItem, "|", 4)
			if len(parts) < 4 {
				continue
			}
			delW := float32(36)
			rowLine := fmt.Sprintf("[%s] (%s %s): %s", parts[0], parts[2], parts[1], parts[3])
			rl.DrawText(fitTextToWidth(rowLine, 11, innerW-delW-6), x, y+2, 11, ColPhosphor)
			rDelD := rl.NewRectangle(float32(x)+innerW-delW, float32(y), delW, 16)
			drawBevelBox(rDelD, ColBg, ColAlert, ColBorderLo)
			drawCenteredLabel(rDelD, "DEL", int32(rDelD.Y)+3, 9, ColAlert)
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rDelD) {
				d.deleteDeadDropAsync(parts[0])
				d.playChirp()
			}
			y += 18
		}
		return
	}
	contactBtnW := float32(74)
	sendBtnW := float32(78)
	destBoxW := innerW - contactBtnW - sendBtnW - 10
	if destBoxW < 90 {
		destBoxW = 90
	}
	rFile := rl.NewRectangle(float32(x), float32(y), innerW, 20)
	rDest := rl.NewRectangle(float32(x), float32(y+26), destBoxW, 20)
	rPickC := rl.NewRectangle(float32(x)+destBoxW+5, float32(y+26), contactBtnW, 20)
	rSendF := rl.NewRectangle(float32(x)+destBoxW+contactBtnW+10, float32(y+26), sendBtnW, 20)
	drawBevelBox(rFile, ColBg, ternaryCol(d.TransferField == 1, ColAmber, ColDim), ColBorderLo)
	drawBevelBox(rDest, ColBg, ternaryCol(d.TransferField == 2, ColAmber, ColDim), ColBorderLo)
	drawBevelBox(rPickC, ColBg, ColAmber, ColBorderLo)
	drawBevelBox(rSendF, ColTitleAct, ColPhosphor, ColBorderLo)
	rl.DrawText(fitTextToWidth("FILE (<=64KB): "+d.TransferPath, 11, innerW-10), int32(rFile.X)+6, int32(rFile.Y)+4, 11, ColPhosphor)
	xfrDestDisp := d.TransferDest
	if alias := d.resolveContactAlias(d.TransferDest); alias != "" {
		xfrDestDisp = fmt.Sprintf("%s (%s)", alias, d.TransferDest)
	}
	rl.DrawText(fitTextToWidth("TO: "+xfrDestDisp, 11, destBoxW-10), int32(rDest.X)+6, int32(rDest.Y)+4, 11, ColAmber)
	drawCenteredLabel(rPickC, "CONTACT", int32(rPickC.Y)+4, 11, ColAmber)
	drawCenteredLabel(rSendF, "SEND FILE", int32(rSendF.Y)+4, 11, ColPhosphor)

	if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
		switch {
		case rl.CheckCollisionPointRec(mouse, rFile):
			d.TransferField = 1
		case rl.CheckCollisionPointRec(mouse, rDest):
			d.TransferField = 2
		case rl.CheckCollisionPointRec(mouse, rPickC):
			d.cycleContactForTransfer()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rSendF):
			d.sendFileAttachmentAsync()
			d.playChirp()
		}
	}
	if d.Focused == PanelTransfer {
		if rl.IsKeyPressed(rl.KeyTab) {
			if d.TransferField == 1 {
				d.TransferField = 2
			} else {
				d.TransferField = 1
			}
		}
		if d.TransferField == 1 {
			readLineInput(&d.TransferPath, 140)
		} else {
			readLineInput(&d.TransferDest, 64)
		}
		if rl.IsKeyPressed(rl.KeyEnter) {
			d.sendFileAttachmentAsync()
			d.playChirp()
		}
	}
	y += 54
	vGap := float32(4)
	vBtnW := (innerW - 4*vGap) / 5
	if vBtnW > 110 {
		vBtnW = 110
	}
	rPttVox := rl.NewRectangle(float32(x), float32(y), vBtnW, 22)
	rRecVox := rl.NewRectangle(float32(x)+(vBtnW+vGap), float32(y), vBtnW, 22)
	rLenVox := rl.NewRectangle(float32(x)+2*(vBtnW+vGap), float32(y), vBtnW, 22)
	rMicVox := rl.NewRectangle(float32(x)+3*(vBtnW+vGap), float32(y), vBtnW, 22)
	rPlayVox := rl.NewRectangle(float32(x)+4*(vBtnW+vGap), float32(y), vBtnW, 22)
	pttLbl := "PTT -> SEND"
	recLbl := fmt.Sprintf("REC %ds", d.VoiceSeconds)
	recCol := ColAmber
	if d.VoiceRecording {
		pttLbl = "REC..."
		recLbl = "REC..."
		recCol = ColAlert
	}
	micLbl := "MIC:AUTO"
	if d.AudioDevice != "" {
		micLbl = "MIC:" + d.AudioDevice
	}
	drawBevelBox(rPttVox, ColTitleAct, recCol, ColBorderLo)
	drawBevelBox(rRecVox, ColBg, recCol, ColBorderLo)
	drawBevelBox(rLenVox, ColBg, ColAmber, ColBorderLo)
	drawBevelBox(rMicVox, ColBg, ColPhosphor, ColBorderLo)
	drawBevelBox(rPlayVox, ColBg, ColPhosphor, ColBorderLo)
	drawCenteredLabel(rPttVox, pttLbl, int32(rPttVox.Y)+6, 10, recCol)
	drawCenteredLabel(rRecVox, recLbl, int32(rRecVox.Y)+6, 10, recCol)
	drawCenteredLabel(rLenVox, fmt.Sprintf("LEN:%ds", d.VoiceSeconds), int32(rLenVox.Y)+6, 10, ColAmber)
	drawCenteredLabel(rMicVox, micLbl, int32(rMicVox.Y)+6, 10, ColPhosphor)
	drawCenteredLabel(rPlayVox, "PLAY VOX", int32(rPlayVox.Y)+6, 10, ColPhosphor)
	if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
		switch {
		case rl.CheckCollisionPointRec(mouse, rPttVox):
			d.recordAndSendVoiceAsync("", "")
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rRecVox):
			d.recordVoiceMemoAsync()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rLenVox):
			d.cycleVoiceSeconds()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rMicVox):
			d.scanOrCycleAudioDevicesAsync()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rPlayVox):
			if d.LastVoicePath != "" {
				playAudioFileAsync(d.LastVoicePath)
				d.VoiceNote = "PLAYING: " + filepath.Base(d.LastVoicePath)
				d.playChirp()
			} else {
				d.VoiceNote = "ERR: no voice memo recorded yet"
			}
		}
	}
	y += 28
	if d.VoiceNote != "" && y < maxY {
		rl.DrawText(fitTextToWidth(d.VoiceNote, 11, innerW), x, y, 11, ColPhosphor)
		y += 16
	}
	if y < maxY {
		rl.DrawText(fitTextToWidth("Incoming files save to ~/.local/share/retic-de/downloads/", 11, innerW), x, y, 11, ColDim)
		y += 16
	}
	if d.TransferNote != "" && y < maxY {
		rl.DrawText(fitTextToWidth(d.TransferNote, 12, innerW), x, y, 12, ColAmber)
	}

}
