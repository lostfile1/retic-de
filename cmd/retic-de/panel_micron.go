package main

import (
	"fmt"
	rl "github.com/gen2brain/raylib-go/raylib"
	"strings"
)

// drawMicronPanel draws the Micron panel's contents and handles its input.
func (d *Desktop) drawMicronPanel(p *Panel, x, y, maxY int32, mouse rl.Vector2, announces []string, messages []LXMFMessage, selectedMsg int) {
	innerW := p.Rect.Width - 20
	if innerW < 150 {
		innerW = 150
	}
	hostW := float32(60)
	fetchW := float32(50)
	peerW := float32(44)
	pathW := float32(94)
	destW := innerW - pathW - peerW - fetchW - hostW - 16
	if destW < 64 {
		destW = 64
		pathW = innerW - destW - peerW - fetchW - hostW - 16
		if pathW < 52 {
			pathW = 52
		}
	}

	rDest := rl.NewRectangle(float32(x), float32(y), destW, 20)
	rPath := rl.NewRectangle(float32(x)+destW+4, float32(y), pathW, 20)
	rPeer := rl.NewRectangle(float32(x)+destW+pathW+8, float32(y), peerW, 20)
	rFetch := rl.NewRectangle(float32(x)+destW+pathW+peerW+12, float32(y), fetchW, 20)
	rHost := rl.NewRectangle(float32(x)+destW+pathW+peerW+fetchW+16, float32(y), hostW, 20)

	hostCol := ColDim
	hostLbl := "HOST:OFF"
	if d.MicronHostEnabled {
		hostCol = ColPhosphor
		hostLbl = "HOST:ON"
	}
	drawBevelBox(rDest, ColBg, ternaryCol(d.MicronField == 1, ColAmber, ColDim), ColBorderLo)
	drawBevelBox(rPath, ColBg, ternaryCol(d.MicronField == 2, ColAmber, ColDim), ColBorderLo)
	drawBevelBox(rPeer, ColBg, ColAmber, ColBorderLo)
	drawBevelBox(rFetch, ColTitleAct, ColPhosphor, ColBorderLo)
	drawBevelBox(rHost, ColBg, hostCol, ColBorderLo)

	dispDest := d.MicronDest
	if alias := d.resolveContactAlias(d.MicronDest); alias != "" {
		dispDest = alias
	}
	rl.DrawText(fitTextToWidth("N:"+dispDest, 11, destW-8), int32(rDest.X)+4, int32(rDest.Y)+3, 11, ColPhosphor)
	rl.DrawText(fitTextToWidth(d.MicronPath, 11, pathW-8), int32(rPath.X)+4, int32(rPath.Y)+3, 11, ColAmber)
	rl.DrawText(fitTextToWidth("PEER", 11, peerW-4), int32(rPeer.X)+8, int32(rPeer.Y)+4, 11, ColAmber)
	drawCenteredLabel(rFetch, "FETCH", int32(rFetch.Y)+4, 11, ColPhosphor)
	drawCenteredLabel(rHost, hostLbl, int32(rHost.Y)+5, 10, hostCol)

	// Second navigation bar: [BACK] [FWD] [HOME] [+BM] [-BM] [BM(N)] + bookmark path readout
	navY := float32(y) + 23
	backW := float32(38)
	fwdW := float32(32)
	homeW := float32(38)
	addBmW := float32(32)
	delBmW := float32(32)
	cycleBmW := float32(48)
	srcBtnW := float32(36)
	rBack := rl.NewRectangle(float32(x), navY, backW, 18)
	rFwd := rl.NewRectangle(float32(x)+backW+3, navY, fwdW, 18)
	rHome := rl.NewRectangle(float32(x)+backW+fwdW+6, navY, homeW, 18)
	rAddBm := rl.NewRectangle(float32(x)+backW+fwdW+homeW+9, navY, addBmW, 18)
	rDelBm := rl.NewRectangle(float32(x)+backW+fwdW+homeW+addBmW+12, navY, delBmW, 18)
	rCycleBm := rl.NewRectangle(float32(x)+backW+fwdW+homeW+addBmW+delBmW+15, navY, cycleBmW, 18)
	rRawSrc := rl.NewRectangle(float32(x)+backW+fwdW+homeW+addBmW+delBmW+cycleBmW+18, navY, srcBtnW, 18)
	canBack := len(d.MicronHistory) >= 2
	canFwd := len(d.MicronForward) > 0
	drawBevelBox(rBack, ColBg, ternaryCol(canBack, ColPhosphor, ColDim), ColBorderLo)
	drawBevelBox(rFwd, ColBg, ternaryCol(canFwd, ColPhosphor, ColDim), ColBorderLo)
	drawBevelBox(rHome, ColBg, ColPhosphor, ColBorderLo)
	drawBevelBox(rAddBm, ColBg, ColAmber, ColBorderLo)
	drawBevelBox(rDelBm, ColBg, ColAlert, ColBorderLo)
	drawBevelBox(rCycleBm, ColTitleAct, ColPhosphor, ColBorderLo)
	drawCenteredLabel(rBack, "BACK", int32(rBack.Y)+4, 10, ternaryCol(canBack, ColPhosphor, ColDim))
	drawCenteredLabel(rFwd, "FWD", int32(rFwd.Y)+4, 10, ternaryCol(canFwd, ColPhosphor, ColDim))
	drawCenteredLabel(rHome, "HOME", int32(rHome.Y)+4, 10, ColPhosphor)
	drawCenteredLabel(rAddBm, "+BM", int32(rAddBm.Y)+4, 10, ColAmber)
	drawCenteredLabel(rDelBm, "-BM", int32(rDelBm.Y)+4, 10, ColAlert)
	drawCenteredLabel(rCycleBm, fmt.Sprintf("BM(%d)", len(d.MicronBookmarks)), int32(rCycleBm.Y)+4, 10, ColPhosphor)
	drawBevelBox(rRawSrc, ColBg, ternaryCol(d.MicronRawMode, ColAmber, ColDim), ColBorderLo)
	drawCenteredLabel(rRawSrc, "SRC", int32(rRawSrc.Y)+4, 10, ternaryCol(d.MicronRawMode, ColAmber, ColDim))

	bmSummary := "Click +BM to save page"
	if len(d.MicronBookmarks) > 0 {
		curIdx := d.MicronBookmarkIx
		if curIdx < 0 || curIdx >= len(d.MicronBookmarks) {
			curIdx = 0
		}
		bmParts := strings.SplitN(d.MicronBookmarks[curIdx], "|", 2)
		if len(bmParts) == 2 {
			bmSummary = bmParts[1]
		}
	}
	bmInfoX := float32(x) + backW + fwdW + homeW + addBmW + delBmW + cycleBmW + srcBtnW + 22
	if float32(x)+innerW-bmInfoX > 24 {
		rl.DrawText(fitTextToWidth(bmSummary, 10, float32(x)+innerW-bmInfoX), int32(bmInfoX), int32(navY)+4, 10, ColDim)
	}

	if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
		switch {
		case rl.CheckCollisionPointRec(mouse, rDest):
			d.MicronField = 1
		case rl.CheckCollisionPointRec(mouse, rPath):
			d.MicronField = 2
		case rl.CheckCollisionPointRec(mouse, rPeer):
			d.cycleAnnouncePeerForMicron()
			p.ScrollOffset = 0
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rFetch):
			d.log.Logf("DEBUG", "Micron FETCH clicked dest=%q path=%q", d.MicronDest, d.MicronPath)
			p.ScrollOffset = 0
			d.fetchMicronPageAsync()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rHost):
			d.toggleMicronHostAsync()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rBack):
			p.ScrollOffset = 0
			d.goBackMicronAsync()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rFwd):
			p.ScrollOffset = 0
			d.goForwardMicronAsync()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rHome):
			p.ScrollOffset = 0
			d.goHomeMicronAsync()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rAddBm):
			d.bookmarkCurrentMicronPage()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rDelBm):
			d.removeCurrentMicronBookmark()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rCycleBm):
			p.ScrollOffset = 0
			d.cycleMicronBookmarkAsync()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rRawSrc):
			d.MicronRawMode = !d.MicronRawMode
			d.playChirp()
		default:
			if rl.CheckCollisionPointRec(mouse, p.Rect) {
				d.MicronField = 0
				d.MicronFormEditing = false
			}
		}
	}
	if d.Focused == PanelMicron {
		if rl.IsKeyPressed(rl.KeyEscape) {
			d.MicronField = 0
			d.MicronFormEditing = false
		}
		if rl.IsKeyPressed(rl.KeyTab) {
			d.MicronField = (d.MicronField % 2) + 1
		}
		if d.MicronField == 1 {
			readLineInput(&d.MicronDest, 64)
		} else if d.MicronField == 2 {
			readLineInput(&d.MicronPath, 96)
		} else if !d.MicronFormEditing && rl.IsKeyPressed(rl.KeyBackspace) {
			p.ScrollOffset = 0
			d.goBackMicronAsync()
			d.playChirp()
		}
		if rl.IsKeyPressed(rl.KeyEnter) {
			p.ScrollOffset = 0
			d.fetchMicronPageAsync()
			d.playChirp()
		}
	}
	y += 22

	d.mu.Lock()
	micronLines := append([]string(nil), d.MicronLines...)
	micronStatus := d.MicronStatus
	micronURL := d.MicronURL
	d.mu.Unlock()

	y += 24
	if y < maxY {
		urlLine := fmt.Sprintf("%s [%s]", micronURL, micronStatus)
		rl.DrawText(fitTextToWidth(urlLine, 11, innerW), x, y, 11, ColDim)
		y += 16
	}
	d.mu.Lock()
	fKeys := append([]string(nil), d.MicronFormKeys...)
	fIdx := d.MicronFormIdx
	fVal := ""
	fKey := ""
	if len(fKeys) > 0 {
		if fIdx < 0 || fIdx >= len(fKeys) {
			fIdx = 0
			d.MicronFormIdx = 0
		}
		fKey = fKeys[fIdx]
		fVal = d.MicronFormFields[fKey]
	}
	d.mu.Unlock()
	if len(fKeys) > 0 && y+22 < maxY {
		fCycleW := float32(46)
		fSubW := float32(54)
		fBoxW := innerW - fCycleW - fSubW - 8
		if fBoxW < 70 {
			fBoxW = 70
		}
		rFormBox := rl.NewRectangle(float32(x), float32(y), fBoxW, 19)
		rFormNext := rl.NewRectangle(float32(x)+fBoxW+4, float32(y), fCycleW, 19)
		rFormSub := rl.NewRectangle(float32(x)+fBoxW+fCycleW+8, float32(y), fSubW, 19)
		drawBevelBox(rFormBox, ColBg, ternaryCol(d.MicronFormEditing, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rFormNext, ColBg, ColAmber, ColBorderLo)
		drawBevelBox(rFormSub, ColTitleAct, ColPhosphor, ColBorderLo)
		curF := ""
		if d.MicronFormEditing && d.Focused == PanelMicron {
			curF = "_"
		}
		rl.DrawText(fitTextToWidth(fmt.Sprintf("FIELD %s: %s%s", fKey, fVal, curF), 10, fBoxW-8), int32(rFormBox.X)+5, int32(rFormBox.Y)+4, 10, ColAmber)
		drawCenteredLabel(rFormNext, fmt.Sprintf("FLD %d/%d", fIdx+1, len(fKeys)), int32(rFormNext.Y)+4, 10, ColAmber)
		drawCenteredLabel(rFormSub, "SUBMIT", int32(rFormSub.Y)+4, 10, ColPhosphor)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			switch {
			case rl.CheckCollisionPointRec(mouse, rFormBox):
				d.MicronFormEditing = true
				d.MicronField = 0
			case rl.CheckCollisionPointRec(mouse, rFormNext):
				d.mu.Lock()
				d.MicronFormIdx = (d.MicronFormIdx + 1) % len(fKeys)
				d.mu.Unlock()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rFormSub):
				p.ScrollOffset = 0
				d.fetchMicronPageWithFormAsync(true)
				d.playChirp()
			}
		}
		if d.Focused == PanelMicron && d.MicronFormEditing {
			curVal := fVal
			readLineInput(&curVal, 96)
			d.mu.Lock()
			d.MicronFormFields[fKey] = curVal
			d.mu.Unlock()
			if rl.IsKeyPressed(rl.KeyEnter) {
				p.ScrollOffset = 0
				d.fetchMicronPageWithFormAsync(true)
				d.playChirp()
			}
		}
		y += 22
	}
	startLine := p.ScrollOffset
	if startLine >= len(micronLines) {
		startLine = 0
		p.ScrollOffset = 0
	}
	for i := startLine; i < len(micronLines); i++ {
		line := micronLines[i]
		if y >= maxY {
			break
		}
		col := ColPhosphor
		linkIdx := strings.Index(line, ":/page/")
		if linkIdx == -1 {
			linkIdx = strings.Index(line, ":/")
		}
		if strings.HasPrefix(line, "  ->") || linkIdx != -1 {
			col = ColAmber
		}
		if d.MicronRawMode {
			rl.DrawText(fitTextToWidth(sanitizeArtForRaylib(line), 11, innerW), x, y, 11, ColDim)
		} else {
			drawMicronFormattedLine(line, x, y, innerW, col)
		}
		if linkIdx != -1 && rl.IsMouseButtonPressed(rl.MouseLeftButton) &&
			rl.CheckCollisionPointRec(mouse, rl.NewRectangle(float32(x), float32(y), innerW, 15)) {
			sub := strings.Fields(line[linkIdx+1:])[0]
			isFormLink := strings.Contains(sub, "*")
			sub = strings.TrimRight(sub, `]`+`"'`+`.,)*`+"`")
			if strings.HasPrefix(sub, "/") {
				d.MicronPath = sub
				p.ScrollOffset = 0
				d.fetchMicronPageWithFormAsync(isFormLink || len(d.MicronFormFields) > 0)
				d.playChirp()
			}
		}
		y += 16
	}

}
