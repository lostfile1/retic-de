package main

import (
	"fmt"
	rl "github.com/gen2brain/raylib-go/raylib"
	"strings"
)

// drawRRCPanel draws the RRC panel's contents and handles its input.
func (d *Desktop) drawRRCPanel(p *Panel, x, y, maxY int32, mouse rl.Vector2, announces []string, messages []LXMFMessage, selectedMsg int) {
	innerW := p.Rect.Width - 20
	if innerW < 150 {
		innerW = 150
	}
	chW := float32(82)
	peerW := float32(52)
	cycW := float32(40)
	destW := innerW - chW - peerW - cycW - 15
	if destW < 76 {
		destW = 76
		chW = innerW - destW - peerW - 10
		if chW < 54 {
			chW = 54
		}
	}
	rChan := rl.NewRectangle(float32(x), float32(y), chW, 20)
	rDest := rl.NewRectangle(float32(x)+chW+5, float32(y), destW, 20)
	rCyc := rl.NewRectangle(float32(x)+chW+destW+10, float32(y), cycW, 20)
	rPeer := rl.NewRectangle(float32(x)+chW+destW+cycW+15, float32(y), peerW, 20)
	d.mu.Lock()
	groupMembers, isGroup := d.Groups[d.RRCChannel]
	groupMembers = append([]string(nil), groupMembers...)
	nChannels := len(d.Groups) + 1
	d.mu.Unlock()
	drawBevelBox(rChan, ColBg, ternaryCol(d.RRCField == 2, ColAmber, ColDim), ColBorderLo)
	destCol := ColDim
	if isGroup {
		destCol = ColPhosphor
	} else if d.RRCField == 3 {
		destCol = ColAmber
	}
	drawBevelBox(rDest, ColBg, destCol, ColBorderLo)
	drawBevelBox(rCyc, ColBg, ternaryCol(nChannels > 1, ColPhosphor, ColDim), ColBorderLo)
	peerCol := ternaryCol(isGroup, ColDim, ColPhosphor)
	drawBevelBox(rPeer, ColTitleAct, peerCol, ColBorderLo)

	rl.DrawText(fitTextToWidth(d.RRCChannel, 11, chW-8), int32(rChan.X)+5, int32(rChan.Y)+3, 11, ColPhosphor)
	if isGroup {
		label := fmt.Sprintf("GROUP(%d): %s", len(groupMembers), d.memberNames(groupMembers))
		rl.DrawText(fitTextToWidth(label, 11, destW-10), int32(rDest.X)+5, int32(rDest.Y)+3, 11, ColPhosphor)
	} else {
		dispTgt := d.RRCTarget
		if alias := d.resolveContactAlias(d.RRCTarget); alias != "" {
			dispTgt = alias
		}
		rl.DrawText(fitTextToWidth("TO:"+dispTgt, 11, destW-10), int32(rDest.X)+5, int32(rDest.Y)+3, 11, ColDim)
	}
	drawCenteredLabel(rCyc, fmt.Sprintf("CH%d", nChannels), int32(rCyc.Y)+4, 10, ColPhosphor)
	drawCenteredLabel(rPeer, "PEER", int32(rPeer.Y)+4, 11, peerCol)

	if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
		switch {
		case rl.CheckCollisionPointRec(mouse, rChan):
			d.RRCField = 2
		case rl.CheckCollisionPointRec(mouse, rDest):
			if isGroup {
				d.setRRCNote("members: /add alias, /remove alias")
			} else {
				d.RRCField = 3
			}
		case rl.CheckCollisionPointRec(mouse, rCyc):
			d.cycleRRCChannel()
			p.ScrollOffset = 0
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rPeer) && !isGroup:
			d.cycleAnnouncePeerForRRC()
			d.playChirp()
		}
	}

	d.mu.Lock()
	rrcLines := append([]string(nil), d.RRCLines...)
	rrcNote := d.RRCNote
	d.mu.Unlock()

	hintOnly := rrcNote == "" && len(rrcLines) == 0
	if hintOnly {
		rrcNote = "Group chat: /group #name alias alias  (then /add, /remove, /join)"
	}
	if rrcNote != "" && y+24 < maxY {
		rl.DrawText(fitTextToWidth(rrcNote, 11, innerW), x, y+22, 11, ternaryCol(hintOnly, ColDim, ColAmber))
		y += 38
	} else {
		y += 24
	}

	inputY := int32(p.Rect.Y+p.Rect.Height) - 30
	maxVisible := int((inputY - 18 - y) / 18)
	if maxVisible < 1 {
		maxVisible = 1
	}
	startRRC := len(rrcLines) - maxVisible - p.ScrollOffset
	if startRRC < 0 {
		startRRC = 0
		if len(rrcLines) <= maxVisible {
			p.ScrollOffset = 0
		}
	}
	for i := startRRC; i < len(rrcLines); i++ {
		if y >= inputY-18 {
			break
		}
		rl.DrawText(fitTextToWidth(rrcLines[i], 13, innerW), x, y, 13, ColPhosphor)
		y += 18
	}
	if inputY > int32(p.Rect.Y)+48 {
		inputBox := rl.NewRectangle(float32(x), float32(inputY), innerW, 22)
		drawBevelBox(inputBox, ColBg, ternaryCol(d.RRCField == 1, ColAmber, ColDim), ColBorderLo)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, inputBox) {
			d.RRCField = 1
		}
		rrcByteTag := fmt.Sprintf("[%dB]", len(d.RRCInput))
		rrcTagW := float32(rl.MeasureText(rrcByteTag, 11) + 10)
		rl.DrawText(fitTextToWidth("> "+d.RRCInput+"_", 13, innerW-rrcTagW-14), x+6, inputY+4, 13, ColAmber)
		rl.DrawText(rrcByteTag, int32(float32(x)+innerW-rrcTagW+2), inputY+5, 11, ternaryCol(len(d.RRCInput) <= 220, ColDim, ColAmber))
		if d.Focused == PanelRRC {
			if rl.IsKeyPressed(rl.KeyTab) {
				d.RRCField = (d.RRCField % 3) + 1
			}
			switch d.RRCField {
			case 1:
				readLineInput(&d.RRCInput, 160)
				if rl.IsKeyPressed(rl.KeyEnter) && strings.TrimSpace(d.RRCInput) != "" {
					p.ScrollOffset = 0
					d.sendRRCMessageAsync()
					d.playChirp()
				}
			case 2:
				readLineInput(&d.RRCChannel, 32)
				if rl.IsKeyPressed(rl.KeyEnter) {
					d.mu.Lock()
					if ch := normalizeChannel(d.RRCChannel); ch != "" {
						d.RRCChannel = ch
					} else {
						d.RRCChannel = "#mesh"
					}
					d.nextRRC = 0
					d.RRCLines = nil
					d.mu.Unlock()
					p.ScrollOffset = 0
					d.RRCField = 1
					d.playChirp()
				}
			case 3:
				readLineInput(&d.RRCTarget, 64)
				if rl.IsKeyPressed(rl.KeyEnter) {
					d.RRCField = 1
				}
			}
		}
	}

}
