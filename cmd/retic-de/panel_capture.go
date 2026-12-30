package main

import (
	"fmt"
	rl "github.com/gen2brain/raylib-go/raylib"
	"path/filepath"
)

// drawCapturePanel draws the Capture panel's contents and handles its input.
func (d *Desktop) drawCapturePanel(p *Panel, x, y, maxY int32, mouse rl.Vector2, announces []string, messages []LXMFMessage, selectedMsg int) {
	innerW := p.Rect.Width - 20
	if innerW < 180 {
		innerW = 180
	}
	btnW := (innerW - 24) / 5
	if btnW < 54 {
		btnW = 54
	}
	gap := float32(6)
	rSnapScr := rl.NewRectangle(float32(x), float32(y), btnW, 22)
	rSnapCam := rl.NewRectangle(float32(x)+(btnW+gap), float32(y), btnW, 22)
	rLora := rl.NewRectangle(float32(x)+2*(btnW+gap), float32(y), btnW, 22)
	rShare := rl.NewRectangle(float32(x)+3*(btnW+gap), float32(y), btnW, 22)
	rWall := rl.NewRectangle(float32(x)+4*(btnW+gap), float32(y), btnW, 22)

	loraLbl := "LORA:OFF"
	loraCol := ColDim
	if d.LoraCompact {
		loraLbl = "LORA:ON"
		loraCol = ColAmber
	}
	drawBevelBox(rSnapScr, ColTitleAct, ColPhosphor, ColBorderLo)
	drawBevelBox(rSnapCam, ColTitleAct, ColAmber, ColBorderLo)
	drawBevelBox(rLora, ColBg, loraCol, ColBorderLo)
	drawBevelBox(rShare, ColBg, ColPhosphor, ColBorderLo)
	drawBevelBox(rWall, ColBg, ColAmber, ColBorderLo)

	drawCenteredLabel(rSnapScr, "SCREEN", int32(rSnapScr.Y)+6, 10, ColPhosphor)
	drawCenteredLabel(rSnapCam, "WEBCAM", int32(rSnapCam.Y)+6, 10, ColAmber)
	drawCenteredLabel(rLora, loraLbl, int32(rLora.Y)+6, 10, loraCol)
	drawCenteredLabel(rShare, "SHARE", int32(rShare.Y)+6, 10, ColPhosphor)
	drawCenteredLabel(rWall, "WALLPPR", int32(rWall.Y)+6, 10, ColAmber)

	if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
		switch {
		case rl.CheckCollisionPointRec(mouse, rSnapScr):
			d.captureScreenAsync()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rSnapCam):
			d.captureWebcamAsync()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rLora):
			d.LoraCompact = !d.LoraCompact
			if d.LoraCompact {
				d.CaptureNote = "LORA COMPACT ON (320x240 gray JPG for low-bitrate RF)"
			} else {
				d.CaptureNote = "LORA COMPACT OFF (full resolution capture)"
			}
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rShare):
			d.shareLastCaptureAsync()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rWall):
			if d.LastCapturePath != "" {
				d.setWallpaper(d.LastCapturePath)
				d.saveConfig()
				d.CaptureNote = "WALLPAPER SET -> " + filepath.Base(d.LastCapturePath)
			} else {
				d.cycleWallpaper()
				d.CaptureNote = "CYCLED wallpaper (F6)"
			}
			d.playChirp()
		}
	}
	y += 30

	scanW := float32(74)
	halfW := (innerW - scanW - 16) / 2
	if halfW < 80 {
		halfW = 80
	}
	rDev := rl.NewRectangle(float32(x), float32(y), halfW, 20)
	rScan := rl.NewRectangle(float32(x)+halfW+8, float32(y), scanW, 20)
	rTgt := rl.NewRectangle(float32(x)+halfW+scanW+16, float32(y), halfW, 20)
	drawBevelBox(rDev, ColBg, ternaryCol(d.CaptureField == 1, ColAmber, ColDim), ColBorderLo)
	drawBevelBox(rScan, ColTitleAct, ColPhosphor, ColBorderLo)
	drawBevelBox(rTgt, ColBg, ternaryCol(d.CaptureField == 2, ColAmber, ColDim), ColBorderLo)
	rl.DrawText(fitTextToWidth("DEV: "+d.CamDevice, 11, halfW-8), int32(rDev.X)+5, int32(rDev.Y)+4, 11, ColPhosphor)
	drawCenteredLabel(rScan, "SCAN CAM", int32(rScan.Y)+4, 11, ColPhosphor)
	rl.DrawText(fitTextToWidth("TO: "+d.TransferDest, 11, halfW-8), int32(rTgt.X)+5, int32(rTgt.Y)+4, 11, ColAmber)

	if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
		switch {
		case rl.CheckCollisionPointRec(mouse, rDev):
			d.CaptureField = 1
		case rl.CheckCollisionPointRec(mouse, rScan):
			d.scanOrCycleVideoDevicesAsync()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rTgt):
			d.CaptureField = 2
		}
	}
	if d.Focused == PanelCapture {
		if rl.IsKeyPressed(rl.KeyTab) {
			if d.CaptureField == 1 {
				d.CaptureField = 2
			} else {
				d.CaptureField = 1
			}
		}
		if d.CaptureField == 1 {
			readLineInput(&d.CamDevice, 64)
		} else {
			readLineInput(&d.TransferDest, 64)
		}
	}
	y += 26

	d.mu.Lock()
	if len(d.CaptureFiles) == 0 {
		d.refreshCaptureGalleryLocked("")
	}
	capCount := len(d.CaptureFiles)
	capPos := d.CaptureIdx
	d.mu.Unlock()

	if y+22 < maxY {
		prevW := float32(52)
		nextW := float32(52)
		delPW := float32(46)
		rPrevCap := rl.NewRectangle(float32(x), float32(y), prevW, 18)
		rNextCap := rl.NewRectangle(float32(x)+prevW+5, float32(y), nextW, 18)
		rDelCap := rl.NewRectangle(float32(x)+prevW+nextW+10, float32(y), delPW, 18)
		drawBevelBox(rPrevCap, ColBg, ternaryCol(capCount > 1, ColPhosphor, ColDim), ColBorderLo)
		drawBevelBox(rNextCap, ColBg, ternaryCol(capCount > 1, ColPhosphor, ColDim), ColBorderLo)
		drawBevelBox(rDelCap, ColBg, ternaryCol(capCount > 0, ColAlert, ColDim), ColBorderLo)
		drawCenteredLabel(rPrevCap, "< PREV", int32(rPrevCap.Y)+4, 10, ternaryCol(capCount > 1, ColPhosphor, ColDim))
		drawCenteredLabel(rNextCap, "NEXT >", int32(rNextCap.Y)+4, 10, ternaryCol(capCount > 1, ColPhosphor, ColDim))
		drawCenteredLabel(rDelCap, "DEL", int32(rDelCap.Y)+4, 10, ternaryCol(capCount > 0, ColAlert, ColDim))
		stpW := float32(54)
		zomW := float32(44)
		rStpCap := rl.NewRectangle(float32(x)+prevW+nextW+delPW+15, float32(y), stpW, 18)
		rZomCap := rl.NewRectangle(float32(x)+prevW+nextW+delPW+stpW+20, float32(y), zomW, 18)
		stpLbl := "STP:OFF"
		stpCol := ColDim
		if d.CaptureStamp {
			stpLbl = "STP:ON"
			stpCol = ColPhosphor
		}
		zomLbl := "FIT"
		if d.CaptureZoom == 1 {
			zomLbl = "1:1"
		} else if d.CaptureZoom == 2 {
			zomLbl = "2X"
		}
		drawBevelBox(rStpCap, ColBg, stpCol, ColBorderLo)
		drawBevelBox(rZomCap, ColBg, ternaryCol(d.CaptureZoom > 0, ColAmber, ColDim), ColBorderLo)
		drawCenteredLabel(rStpCap, stpLbl, int32(rStpCap.Y)+4, 10, stpCol)
		drawCenteredLabel(rZomCap, zomLbl, int32(rZomCap.Y)+4, 10, ternaryCol(d.CaptureZoom > 0, ColAmber, ColDim))
		galLbl := ""
		if capCount > 0 {
			galLbl = fmt.Sprintf("%d/%d", capPos+1, capCount)
		}
		rl.DrawText(fitTextToWidth(galLbl, 10, innerW-prevW-nextW-delPW-stpW-zomW-28), int32(rZomCap.X+zomW)+6, int32(rPrevCap.Y)+4, 10, ColDim)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			if rl.CheckCollisionPointRec(mouse, rStpCap) {
				d.CaptureStamp = !d.CaptureStamp
				d.CaptureNote = ternaryStr(d.CaptureStamp, "FIELD STAMP ON (callsign + Maidenhead grid + time)", "FIELD STAMP OFF")
				d.playChirp()
			} else if rl.CheckCollisionPointRec(mouse, rZomCap) {
				d.CaptureZoom = (d.CaptureZoom + 1) % 3
				d.playChirp()
			}
		}
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			if rl.CheckCollisionPointRec(mouse, rPrevCap) {
				d.stepCaptureGallery(-1)
				d.playChirp()
			} else if rl.CheckCollisionPointRec(mouse, rNextCap) {
				d.stepCaptureGallery(1)
				d.playChirp()
			} else if rl.CheckCollisionPointRec(mouse, rDelCap) {
				d.deleteCurrentCapturePhoto()
				d.playChirp()
			}
		}
		if d.Focused == PanelCapture {
			if rl.IsKeyPressed(rl.KeyLeft) {
				d.stepCaptureGallery(-1)
				d.playChirp()
			} else if rl.IsKeyPressed(rl.KeyRight) {
				d.stepCaptureGallery(1)
				d.playChirp()
			}
		}
		y += 22
	}

	if d.CaptureNote != "" && y < maxY {
		rl.DrawText(fitTextToWidth(d.CaptureNote, 11, innerW), x, y, 11, ColAmber)
		y += 16
	}
	if d.LastCapturePath != "" && y < maxY {
		rl.DrawText(fitTextToWidth("FILE: "+d.LastCapturePath, 11, innerW), x, y, 11, ColPhosphor)
		y += 16
		if d.LastCapturePath != d.PreviewPath {
			if d.PreviewTex.ID > 0 {
				rl.UnloadTexture(d.PreviewTex)
				d.PreviewTex = rl.Texture2D{}
			}
			tex := rl.LoadTexture(d.LastCapturePath)
			if tex.ID > 0 {
				d.PreviewTex = tex
			}
			d.PreviewPath = d.LastCapturePath
		}
	}

	availH := maxY - y - 4
	if d.PreviewTex.ID > 0 && availH > 32 && d.PreviewTex.Width > 0 && d.PreviewTex.Height > 0 {
		scaleW := innerW / float32(d.PreviewTex.Width)
		scaleH := float32(availH) / float32(d.PreviewTex.Height)
		scale := scaleW
		if scaleH < scale {
			scale = scaleH
		}
		if d.CaptureZoom == 1 {
			scale = 1.0
		} else if d.CaptureZoom == 2 {
			scale = 2.0
		}
		drawW := float32(d.PreviewTex.Width) * scale
		drawH := float32(d.PreviewTex.Height) * scale
		panX := float32(x)
		panY := float32(y)
		if drawW > innerW {
			panX -= float32(p.ScrollOffset) * 18
		}
		prevRect := rl.NewRectangle(panX, panY, drawW, drawH)
		rl.DrawTexturePro(
			d.PreviewTex,
			rl.NewRectangle(0, 0, float32(d.PreviewTex.Width), float32(d.PreviewTex.Height)),
			prevRect,
			rl.NewVector2(0, 0),
			0,
			rl.White,
		)
		rl.DrawRectangleLinesEx(prevRect, 1, ColBorderHi)
	} else if y < maxY {
		rl.DrawText(fitTextToWidth("Saved to ~/.local/share/retic-de/captures/ (LORA ON by default for RF)", 11, innerW), x, y, 11, ColDim)
	}

}
