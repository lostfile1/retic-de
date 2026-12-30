package main

import (
	"fmt"
	rl "github.com/gen2brain/raylib-go/raylib"
	"sort"
	"strings"
)

// drawDMPanel draws the DM panel's contents and handles its input.
func (d *Desktop) drawDMPanel(p *Panel, x, y, maxY int32, mouse rl.Vector2, announces []string, messages []LXMFMessage, selectedMsg int) {
	innerW := p.Rect.Width - 20
	if innerW < 160 {
		innerW = 160
	}
	d.mu.Lock()
	dmHash := d.DMTargetHash
	dmAlias := d.DMTargetAlias
	dmNote := d.DMNote
	delete(d.DMUnreadPeers, strings.ToLower(dmHash))
	thread := append([]DMMessage(nil), d.DMThreads[strings.ToLower(dmHash)]...)
	var peerKeys []string
	for k := range d.DMThreads {
		if len(d.DMThreads[k]) > 0 {
			peerKeys = append(peerKeys, k)
		}
	}
	sort.Strings(peerKeys)
	unreadMap := make(map[string]bool, len(d.DMUnreadPeers))
	for k, v := range d.DMUnreadPeers {
		unreadMap[k] = v
	}
	d.mu.Unlock()

	if len(peerKeys) > 1 {
		tabX := float32(x)
		for _, pk := range peerKeys {
			if tabX+58 > float32(x)+innerW {
				break
			}
			lbl := d.resolveContactAlias(pk)
			if lbl == "" {
				if len(pk) > 8 {
					lbl = pk[:8]
				} else {
					lbl = pk
				}
			}
			badge := ""
			bCol := ColDim
			if unreadMap[pk] {
				badge = "*"
				bCol = ColAlert
			} else if strings.EqualFold(pk, dmHash) {
				bCol = ColAmber
			}
			rTab := rl.NewRectangle(tabX, float32(y), 56, 16)
			drawBevelBox(rTab, ColBg, bCol, ColBorderLo)
			drawCenteredLabel(rTab, lbl+badge, int32(rTab.Y)+3, 9, bCol)
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rTab) {
				d.openDirectMessageWithContact(pk, lbl)
				d.playChirp()
			}
			tabX += 60
		}
		y += 20
	}

	// Top chat header bar: [CONTACT: Alias / Hash] [PEER] [CALL] [VOX] [CLR]
	peerBtnW := float32(46)
	callBtnW := float32(46)
	voxBtnW := float32(42)
	clrBtnW := float32(38)
	hdrBoxW := innerW - peerBtnW - callBtnW - voxBtnW - clrBtnW - 16
	if hdrBoxW < 68 {
		hdrBoxW = 68
	}
	rDmPeerBox := rl.NewRectangle(float32(x), float32(y), hdrBoxW, 20)
	rDmPeerBtn := rl.NewRectangle(float32(x)+hdrBoxW+4, float32(y), peerBtnW, 20)
	rDmCallBtn := rl.NewRectangle(float32(x)+hdrBoxW+peerBtnW+8, float32(y), callBtnW, 20)
	rDmVoxBtn := rl.NewRectangle(float32(x)+hdrBoxW+peerBtnW+callBtnW+12, float32(y), voxBtnW, 20)
	rDmClrBtn := rl.NewRectangle(float32(x)+hdrBoxW+peerBtnW+callBtnW+voxBtnW+16, float32(y), clrBtnW, 20)

	callActive := d.VoiceCallState != "" && d.VoiceCallState != "IDLE"
	drawBevelBox(rDmPeerBox, ColBg, ternaryCol(d.DMField == 2, ColAmber, ColPhosphor), ColBorderLo)
	drawBevelBox(rDmPeerBtn, ColTitleAct, ColPhosphor, ColBorderLo)
	drawBevelBox(rDmCallBtn, ternaryCol(callActive, rl.NewColor(115, 18, 18, 255), ColTitleAct), ternaryCol(callActive, ColAlert, ColPhosphor), ColBorderLo)
	drawBevelBox(rDmVoxBtn, ColTitleAct, ColAmber, ColBorderLo)
	drawBevelBox(rDmClrBtn, ColBg, ColAlert, ColBorderLo)

	dispPeer := dmHash
	if dmAlias != "" && dmHash != "" {
		shortH := dmHash
		if len(shortH) > 10 {
			shortH = shortH[:10] + "..."
		}
		dispPeer = fmt.Sprintf("%s (%s)", dmAlias, shortH)
	} else if dispPeer == "" {
		dispPeer = "click PEER or paste LXMF hash"
	}
	rl.DrawText(fitTextToWidth("TO: "+dispPeer, 11, hdrBoxW-8), int32(rDmPeerBox.X)+5, int32(rDmPeerBox.Y)+4, 11, ColPhosphor)
	drawCenteredLabel(rDmPeerBtn, "PEER", int32(rDmPeerBtn.Y)+4, 11, ColPhosphor)
	drawCenteredLabel(rDmCallBtn, ternaryStr(callActive, "END", "CALL"), int32(rDmCallBtn.Y)+4, 11, ternaryCol(callActive, ColAmber, ColPhosphor))
	drawCenteredLabel(rDmVoxBtn, "VOX", int32(rDmVoxBtn.Y)+4, 11, ColAmber)
	drawCenteredLabel(rDmClrBtn, "CLR", int32(rDmClrBtn.Y)+4, 11, ColAlert)

	if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
		switch {
		case rl.CheckCollisionPointRec(mouse, rDmPeerBox):
			d.DMField = 2
		case rl.CheckCollisionPointRec(mouse, rDmPeerBtn):
			d.cycleDMContact()
			p.ScrollOffset = 0
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rDmCallBtn):
			if callActive {
				d.hangupVoiceCallAsync()
			} else {
				d.startVoiceCallAsync(dmHash, dmAlias)
			}
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rDmVoxBtn):
			if dmHash != "" {
				d.openPanelByID(PanelTransfer)
				d.recordAndSendVoiceAsync(dmHash, dmAlias)
				d.playChirp()
			} else {
				d.DMNote = "ERR: select a contact first"
			}
		case rl.CheckCollisionPointRec(mouse, rDmClrBtn):
			if dmHash != "" {
				d.mu.Lock()
				delete(d.DMThreads, strings.ToLower(dmHash))
				d.DMNote = "CLEARED chat history"
				d.mu.Unlock()
				d.saveDMThreadsAsync()
				p.ScrollOffset = 0
				d.playChirp()
			}
		}
	}

	if dmNote != "" && y+22 < maxY {
		rl.DrawText(fitTextToWidth(dmNote, 11, innerW), x, y+22, 11, ColAmber)
		y += 38
	} else {
		y += 24
	}

	// Live chat transcript area (auto-scrolled to bottom, mouse wheel scrolls up)
	inputY := int32(p.Rect.Y+p.Rect.Height) - 30
	lineH := int32(18)
	maxVisible := int((inputY - 12 - y) / lineH)
	if maxVisible < 1 {
		maxVisible = 1
	}
	if len(thread) == 0 {
		if y < inputY-18 {
			rl.DrawText(fitTextToWidth("No messages yet. Type below and press ENTER to chat over LXMF.", 12, innerW), x, y, 12, ColDim)
		}
	} else {
		startIdx := len(thread) - maxVisible - p.ScrollOffset
		if startIdx < 0 {
			startIdx = 0
			if len(thread) <= maxVisible {
				p.ScrollOffset = 0
			}
		}
		for i := startIdx; i < len(thread); i++ {
			if y >= inputY-16 {
				break
			}
			m := thread[i]
			rowCol := ColPhosphor
			badge := ""
			if m.Outgoing {
				rowCol = ColAmber
				if m.Status != "" {
					badge = " [" + m.Status + "]"
				}
			}
			bodyTxt := strings.TrimSpace(m.Body)
			if bodyTxt == "" {
				bodyTxt = "(empty message)"
			}
			chatLine := fmt.Sprintf("[%s] <%s> %s%s", m.TS, m.Sender, bodyTxt, badge)
			rowW := innerW
			hasAtt := strings.TrimSpace(m.AttachmentPath) != ""
			if hasAtt {
				rowW -= 52
			}
			wrappedDM := wrapTextToWidth(chatLine, 13, rowW)
			if len(wrappedDM) == 0 {
				wrappedDM = []string{chatLine}
			}
			for wi, wln := range wrappedDM {
				if y >= inputY-16 {
					break
				}
				rl.DrawText(wln, x, y, 13, rowCol)
				if wi == 0 && hasAtt {
					rAttPlay := rl.NewRectangle(float32(x)+innerW-48, float32(y), 48, 15)
					drawBevelBox(rAttPlay, ColTitleAct, ColAmber, ColBorderLo)
					drawCenteredLabel(rAttPlay, "PLAY", int32(rAttPlay.Y)+3, 9, ColAmber)
					if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rAttPlay) {
						playAudioFileAsync(m.AttachmentPath)
						d.playChirp()
					}
				}
				y += lineH
			}
		}
	}

	// Bottom chat input bar + [SEND] button
	if inputY > int32(p.Rect.Y)+48 {
		sendBtnW := float32(54)
		inW := innerW - sendBtnW - 6
		if inW < 80 {
			inW = 80
		}
		inputBox := rl.NewRectangle(float32(x), float32(inputY), inW, 22)
		sendBox := rl.NewRectangle(float32(x)+inW+6, float32(inputY), sendBtnW, 22)
		drawBevelBox(inputBox, ColBg, ternaryCol(d.DMField == 1, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(sendBox, ColTitleAct, ColPhosphor, ColBorderLo)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			if rl.CheckCollisionPointRec(mouse, inputBox) {
				d.DMField = 1
			} else if rl.CheckCollisionPointRec(mouse, sendBox) && strings.TrimSpace(d.DMInput) != "" {
				p.ScrollOffset = 0
				d.sendDirectChatMessage()
				d.playChirp()
			}
		}
		curIn := ""
		if d.Focused == PanelDM && d.DMField == 1 {
			curIn = "_"
		}
		rl.DrawText(fitTextToWidth("> "+d.DMInput+curIn, 13, inW-10), x+6, inputY+4, 13, ColAmber)
		drawCenteredLabel(sendBox, "SEND", int32(sendBox.Y)+5, 11, ColPhosphor)
		if d.Focused == PanelDM {
			if rl.IsKeyPressed(rl.KeyTab) {
				if d.DMField == 1 {
					d.DMField = 2
				} else {
					d.DMField = 1
				}
			}
			if d.DMField == 1 {
				readLineInput(&d.DMInput, 240)
				if rl.IsKeyPressed(rl.KeyEnter) && strings.TrimSpace(d.DMInput) != "" {
					p.ScrollOffset = 0
					d.sendDirectChatMessage()
					d.playChirp()
				}
			} else {
				readLineInput(&d.DMTargetHash, 64)
				if rl.IsKeyPressed(rl.KeyEnter) {
					d.mu.Lock()
					key := d.canonicalDMKeyLocked(d.DMTargetHash)
					d.DMTargetHash = key
					d.DMTargetAlias = ""
					for _, c := range d.Contacts {
						if strings.EqualFold(c.DestHash, key) && c.Alias != "" {
							d.DMTargetAlias = c.Alias
							break
						}
					}
					d.DMField = 1
					d.mu.Unlock()
					d.playChirp()
				}
			}
		}
	}
}
