package main

import (
	"fmt"
	rl "github.com/gen2brain/raylib-go/raylib"
	"strings"
)

// drawLXMFPanel draws the LXMF panel's contents and handles its input.
func (d *Desktop) drawLXMFPanel(p *Panel, x, y, maxY int32, mouse rl.Vector2, announces []string, messages []LXMFMessage, selectedMsg int) {
	innerW := p.Rect.Width - 20
	if innerW < 120 {
		innerW = 120
	}
	bGap := float32(4)
	bUnit := (innerW - 6*bGap) / 7
	if bUnit > 66 {
		bUnit = 66
	}
	inboxBtn := rl.NewRectangle(float32(x), float32(y), bUnit, 20)
	compBtn := rl.NewRectangle(float32(x)+(bUnit+bGap), float32(y), bUnit, 20)
	propBtn := rl.NewRectangle(float32(x)+2*(bUnit+bGap), float32(y), bUnit, 20)
	syncBtn := rl.NewRectangle(float32(x)+3*(bUnit+bGap), float32(y), bUnit, 20)
	uriBtn := rl.NewRectangle(float32(x)+4*(bUnit+bGap), float32(y), bUnit, 20)
	retBtn := rl.NewRectangle(float32(x)+5*(bUnit+bGap), float32(y), bUnit, 20)
	delMsgBtn := rl.NewRectangle(float32(x)+6*(bUnit+bGap), float32(y), bUnit, 20)
	drawBevelBox(inboxBtn, ColBg, ternaryCol(!d.ComposeMode && !d.PropEditMode, ColAmber, ColDim), ColBorderLo)
	drawBevelBox(compBtn, ColBg, ternaryCol(d.ComposeMode && !d.PropEditMode, ColAmber, ColDim), ColBorderLo)
	drawBevelBox(propBtn, ColBg, ternaryCol(d.PropEditMode, ColAmber, ColDim), ColBorderLo)
	drawBevelBox(syncBtn, ColTitleAct, ColPhosphor, ColBorderLo)
	drawBevelBox(uriBtn, ColBg, ColAmber, ColBorderLo)
	drawBevelBox(retBtn, ColBg, ternaryCol(d.OutboxCount > 0, ColAmber, ColDim), ColBorderLo)
	drawBevelBox(delMsgBtn, ColBg, ColAlert, ColBorderLo)
	retLbl := "RETRY"
	if d.OutboxCount > 0 {
		retLbl = fmt.Sprintf("Q(%d)", d.OutboxCount)
	}
	drawCenteredLabel(inboxBtn, "INBOX", int32(inboxBtn.Y)+5, 10, ColPhosphor)
	drawCenteredLabel(compBtn, "COMPOSE", int32(compBtn.Y)+5, 10, ColAmber)
	drawCenteredLabel(propBtn, "PROP", int32(propBtn.Y)+5, 10, ColAmber)
	drawCenteredLabel(syncBtn, "SYNC", int32(syncBtn.Y)+5, 10, ColPhosphor)
	drawCenteredLabel(uriBtn, "URI", int32(uriBtn.Y)+5, 10, ColAmber)
	drawCenteredLabel(retBtn, retLbl, int32(retBtn.Y)+5, 10, ternaryCol(d.OutboxCount > 0, ColAmber, ColDim))
	drawCenteredLabel(delMsgBtn, "DEL", int32(delMsgBtn.Y)+5, 10, ColAlert)
	if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
		switch {
		case rl.CheckCollisionPointRec(mouse, inboxBtn):
			d.ComposeMode = false
			d.PropEditMode = false
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, compBtn):
			d.ComposeMode = true
			d.PropEditMode = false
			d.Focused = PanelLXMF
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, propBtn):
			d.PropEditMode = !d.PropEditMode
			d.Focused = PanelLXMF
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, syncBtn):
			d.syncPropagationNodeAsync()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, uriBtn):
			d.exportSelectedLXMFURI()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, retBtn):
			d.retryOutboxAsync()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, delMsgBtn):
			d.deleteSelectedLXMFMessage()
			d.playChirp()
		}
	}
	y += 26

	if d.PropEditMode {
		peerW := float32(60)
		propBoxW := innerW - peerW - 6
		if propBoxW < 90 {
			propBoxW = 90
		}
		rProp := rl.NewRectangle(float32(x), float32(y), propBoxW, 22)
		rPropPeer := rl.NewRectangle(float32(x)+propBoxW+6, float32(y), peerW, 22)
		drawBevelBox(rProp, ColBg, ColAmber, ColBorderLo)
		drawBevelBox(rPropPeer, ColTitleAct, ColPhosphor, ColBorderLo)
		rl.DrawText(fitTextToWidth("PROP NODE: "+d.PropagationNode+"_", 12, propBoxW-10), int32(rProp.X)+6, int32(rProp.Y)+4, 12, ColPhosphor)
		drawCenteredLabel(rPropPeer, "PEER", int32(rPropPeer.Y)+5, 11, ColPhosphor)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rPropPeer) {
			d.cyclePropagationNodeFromAnnounces()
			d.playChirp()
		}
		if d.Focused == PanelLXMF {
			readLineInput(&d.PropagationNode, 64)
			if rl.IsKeyPressed(rl.KeyEnter) {
				d.saveConfig()
				d.syncPropagationNodeAsync()
				d.PropEditMode = false
				d.playChirp()
			}
		}
		y += 28
		rl.DrawText(fitTextToWidth("Click PEER to cycle discovered propagation nodes, or paste hash + ENTER.", 11, innerW), x, y, 11, ColDim)
		y += 18
		if d.ComposeNote != "" && y < maxY {
			rl.DrawText(fitTextToWidth(d.ComposeNote, 12, innerW), x, y, 12, ColAmber)
		}
	} else if !d.ComposeMode {
		clrW := float32(46)
		fltW := innerW - clrW - 6
		if fltW < 80 {
			fltW = 80
		}
		rFlt := rl.NewRectangle(float32(x), float32(y), fltW, 19)
		rClr := rl.NewRectangle(float32(x)+fltW+6, float32(y), clrW, 19)
		drawBevelBox(rFlt, ColBg, ternaryCol(d.MsgFilterActive, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rClr, ColBg, ColDim, ColBorderLo)
		cursorM := ""
		if d.MsgFilterActive && d.Focused == PanelLXMF {
			cursorM = "_"
		}
		rl.DrawText(fitTextToWidth("FILTER: "+d.MsgFilter+cursorM, 11, fltW-8), int32(rFlt.X)+5, int32(rFlt.Y)+3, 11, ColAmber)
		drawCenteredLabel(rClr, "CLR", int32(rClr.Y)+3, 11, ColDim)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			if rl.CheckCollisionPointRec(mouse, rFlt) {
				d.MsgFilterActive = true
				d.Focused = PanelLXMF
			} else if rl.CheckCollisionPointRec(mouse, rClr) {
				d.MsgFilter = ""
				d.MsgFilterActive = false
				p.ScrollOffset = 0
				d.playChirp()
			} else {
				d.MsgFilterActive = false
			}
		}
		if d.Focused == PanelLXMF && d.MsgFilterActive {
			readLineInput(&d.MsgFilter, 48)
		} else if d.Focused == PanelLXMF && rl.IsKeyPressed(rl.KeyDelete) {
			d.deleteSelectedLXMFMessage()
			d.playChirp()
		}
		y += 24

		var filteredIdx []int
		qMsg := strings.ToLower(strings.TrimSpace(d.MsgFilter))
		for i, m := range messages {
			if qMsg == "" {
				filteredIdx = append(filteredIdx, i)
				continue
			}
			alias := strings.ToLower(d.resolveContactAlias(m.DestHash))
			if strings.Contains(strings.ToLower(m.From), qMsg) ||
				strings.Contains(strings.ToLower(m.DestHash), qMsg) ||
				strings.Contains(alias, qMsg) ||
				strings.Contains(strings.ToLower(m.Subject), qMsg) ||
				strings.Contains(strings.ToLower(m.Body), qMsg) {
				filteredIdx = append(filteredIdx, i)
			}
		}

		startIdx := p.ScrollOffset
		if startIdx >= len(filteredIdx) {
			startIdx = 0
			p.ScrollOffset = 0
		}
		if selectedMsg < 0 && len(messages) > 0 {
			selectedMsg = 0
		}
		if len(messages) == 0 && y < maxY-20 {
			rl.DrawText(fitTextToWidth("Inbox empty. Messages received over the mesh will appear here.", 12, innerW), x, y, 12, ColDim)
		}
		for fi := startIdx; fi < len(filteredIdx); fi++ {
			i := filteredIdx[fi]
			m := messages[i]
			if y >= maxY-64 {
				break
			}
			prefix := "  "
			col := ColDim
			if i == selectedMsg {
				prefix = "> "
				col = ColPhosphor
			}
			senderLabel := m.From
			if alias := d.resolveContactAlias(m.DestHash); alias != "" && !strings.HasPrefix(m.From, "OUT ->") {
				senderLabel = alias
			} else if alias := d.resolveContactAlias(m.From); alias != "" {
				senderLabel = alias
			}
			stateBadge := ""
			if m.DeliveryState != "" {
				stateBadge = " [" + m.DeliveryState + "]"
			}
			hdr := fmt.Sprintf("%s[%s] %s :: %s%s", prefix, m.Timestamp, senderLabel, m.Subject, stateBadge)
			rl.DrawText(fitTextToWidth(hdr, 12, innerW), x, y, 12, col)
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) &&
				rl.CheckCollisionPointRec(mouse, rl.NewRectangle(float32(x), float32(y), innerW, 16)) {
				d.mu.Lock()
				d.SelectedMsg = i
				d.mu.Unlock()
				d.log.Logf("DEBUG", "selected LXMF message #%d (%s)", i, m.Subject)
				d.playChirp()
			}
			y += 18
		}
		if y+36 < maxY && selectedMsg >= 0 && selectedMsg < len(messages) {
			rl.DrawLine(x, y+4, x+int32(innerW)-2, y+4, ColDim)
			y += 12
			msg := messages[selectedMsg]
			msgSender := msg.From
			if alias := d.resolveContactAlias(msg.DestHash); alias != "" && !strings.HasPrefix(msg.From, "OUT ->") {
				msgSender = alias
			} else if alias := d.resolveContactAlias(msg.From); alias != "" {
				msgSender = alias
			}
			verTag := "UNVERIFIED"
			if msg.Verified {
				verTag = "ED25519 VERIFIED"
			}
			if msg.DeliveryState != "" {
				verTag += " | " + msg.DeliveryState
			}
			destLine := "DEST HASH: " + msg.DestHash + " [" + verTag + "]"
			rReplyVox := rl.NewRectangle(float32(x)+innerW-68, float32(y)-2, 68, 16)
			rQuickDm := rl.NewRectangle(float32(x)+innerW-114, float32(y)-2, 42, 16)
			drawBevelBox(rQuickDm, ColTitleAct, ColPhosphor, ColBorderLo)
			drawBevelBox(rReplyVox, ColTitleAct, ColAmber, ColBorderLo)
			drawCenteredLabel(rQuickDm, "DM", int32(rQuickDm.Y)+3, 10, ColPhosphor)
			drawCenteredLabel(rReplyVox, "REPLY VOX", int32(rReplyVox.Y)+3, 10, ColAmber)
			rl.DrawText(fitTextToWidth(destLine, 11, innerW-120), x, y, 11, ColAmber)
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
				if rl.CheckCollisionPointRec(mouse, rQuickDm) {
					d.openDirectMessageWithContact(msg.DestHash, msgSender)
					d.playChirp()
				} else if rl.CheckCollisionPointRec(mouse, rReplyVox) {
					d.openPanelByID(PanelTransfer)
					d.recordAndSendVoiceAsync(msg.DestHash, msgSender)
					d.playChirp()
				}
			}
			y += 16
			if y < maxY {
				bodyDisp := strings.TrimSpace(msg.Body)
				if bodyDisp == "" {
					bodyDisp = "(empty dispatch)"
				}
				for _, wln := range wrapTextToWidth(bodyDisp, 13, innerW) {
					if y >= maxY-22 {
						break
					}
					rl.DrawText(wln, x, y, 13, ColPhosphor)
					y += 16
				}
				y += 2
			}
			if cardIdx := strings.Index(msg.Body, "retic-de://"); cardIdx != -1 && y+22 < maxY {
				cardRaw := strings.Fields(msg.Body[cardIdx+len("retic-de://"):])[0]
				if atIdx := strings.IndexByte(cardRaw, '@'); atIdx > 0 && atIdx+1 < len(cardRaw) {
					cAlias := cardRaw[:atIdx]
					cHash := extractHexHash(cardRaw[atIdx+1:])
					if cHash != "" {
						rAddCard := rl.NewRectangle(float32(x), float32(y), 164, 20)
						drawBevelBox(rAddCard, ColTitleAct, ColAmber, ColBorderLo)
						rl.DrawText(fitTextToWidth("+ADD CARD: "+cAlias, 10, 154), int32(rAddCard.X)+8, int32(rAddCard.Y)+5, 10, ColAmber)
						if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rAddCard) {
							d.upsertContact(cAlias, cHash, "shared via LXMF card")
							d.ComposeNote = "ADDED CONTACT: " + cAlias
							d.playChirp()
						}
						y += 24
					}
				}
			}
			att := strings.TrimSpace(msg.AttachmentPath)
			lowerAtt := strings.ToLower(att)
			if att != "" && (strings.HasSuffix(lowerAtt, ".ogg") || strings.HasSuffix(lowerAtt, ".opus") || strings.HasSuffix(lowerAtt, ".wav")) && y+24 < maxY {
				rPlayV := rl.NewRectangle(float32(x), float32(y), 146, 22)
				drawBevelBox(rPlayV, ColTitleAct, ColAmber, ColBorderLo)
				drawCenteredLabel(rPlayV, "PLAY VOICE MEMO", int32(rPlayV.Y)+5, 11, ColAmber)
				if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rPlayV) {
					playAudioFileAsync(att)
					d.playChirp()
				}
				y += 26
			}
			if att != "" && (strings.HasSuffix(lowerAtt, ".png") || strings.HasSuffix(lowerAtt, ".jpg") || strings.HasSuffix(lowerAtt, ".jpeg")) {
				if att != d.MsgPreviewPath {
					if d.MsgPreviewTex.ID > 0 {
						rl.UnloadTexture(d.MsgPreviewTex)
						d.MsgPreviewTex = rl.Texture2D{}
					}
					tex := rl.LoadTexture(att)
					if tex.ID > 0 {
						d.MsgPreviewTex = tex
					}
					d.MsgPreviewPath = att
				}
				availH := maxY - y - 4
				if d.MsgPreviewTex.ID > 0 && availH > 28 && d.MsgPreviewTex.Width > 0 && d.MsgPreviewTex.Height > 0 {
					scaleW := innerW / float32(d.MsgPreviewTex.Width)
					scaleH := float32(availH) / float32(d.MsgPreviewTex.Height)
					scale := scaleW
					if scaleH < scale {
						scale = scaleH
					}
					drawW := float32(d.MsgPreviewTex.Width) * scale
					drawH := float32(d.MsgPreviewTex.Height) * scale
					prevRect := rl.NewRectangle(float32(x), float32(y), drawW, drawH)
					rl.DrawTexturePro(
						d.MsgPreviewTex,
						rl.NewRectangle(0, 0, float32(d.MsgPreviewTex.Width), float32(d.MsgPreviewTex.Height)),
						prevRect,
						rl.NewVector2(0, 0),
						0,
						rl.White,
					)
					rl.DrawRectangleLinesEx(prevRect, 1, ColBorderHi)
				}
			}
		}
	} else {
		fieldW := innerW
		rTo := rl.NewRectangle(float32(x), float32(y), fieldW, 20)
		rSubj := rl.NewRectangle(float32(x), float32(y+26), fieldW, 20)
		rBody := rl.NewRectangle(float32(x), float32(y+52), fieldW, 22)
		rSend := rl.NewRectangle(float32(x), float32(y+82), 120, 22)

		drawBevelBox(rTo, ColBg, ternaryCol(d.ComposeField == 1, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rSubj, ColBg, ternaryCol(d.ComposeField == 2, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rBody, ColBg, ternaryCol(d.ComposeField == 3, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rSend, ColTitleAct, ColPhosphor, ColBorderLo)

		rl.DrawText(fitTextToWidth("TO: "+d.ComposeTo, 12, fieldW-12), int32(rTo.X)+6, int32(rTo.Y)+3, 12, ColPhosphor)
		rl.DrawText(fitTextToWidth("SUBJ: "+d.ComposeSubj, 12, fieldW-12), int32(rSubj.X)+6, int32(rSubj.Y)+3, 12, ColPhosphor)
		rl.DrawText(fitTextToWidth("MSG: "+d.ComposeBody, 12, fieldW-12), int32(rBody.X)+6, int32(rBody.Y)+4, 12, ColAmber)
		rl.DrawText(fitTextToWidth("[SEND LXMF]", 12, rSend.Width-12), int32(rSend.X)+14, int32(rSend.Y)+4, 12, ColPhosphor)

		rTmpl := rl.NewRectangle(float32(x)+126, float32(y+82), 54, 22)
		bcnLbl := "BCN:OFF"
		if d.BeaconIntervalMin > 0 {
			bcnLbl = fmt.Sprintf("BCN:%dm", d.BeaconIntervalMin)
		}
		rBcn := rl.NewRectangle(float32(x)+185, float32(y+82), 64, 22)
		drawBevelBox(rTmpl, ColBg, ColAmber, ColBorderLo)
		drawBevelBox(rBcn, ColBg, ternaryCol(d.BeaconIntervalMin > 0, ColPhosphor, ColDim), ColBorderLo)
		drawCenteredLabel(rTmpl, "TMPL", int32(rTmpl.Y)+5, 11, ColAmber)
		drawCenteredLabel(rBcn, bcnLbl, int32(rBcn.Y)+5, 11, ColPhosphor)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			if rl.CheckCollisionPointRec(mouse, rTmpl) {
				d.insertNextCannedTemplate()
				d.playChirp()
			} else if rl.CheckCollisionPointRec(mouse, rBcn) {
				d.cycleAutoBeaconInterval()
				d.playChirp()
			}
		}

		rViaProp := rl.NewRectangle(float32(x)+254, float32(y+82), 68, 22)
		viaCol := ColDim
		if d.ViaProp {
			viaCol = ColAmber
		}
		drawBevelBox(rViaProp, ColBg, viaCol, ColBorderLo)
		drawCenteredLabel(rViaProp, "VIA PROP", int32(rViaProp.Y)+6, 10, viaCol)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rViaProp) {
			d.ViaProp = !d.ViaProp
			d.playChirp()
		}

		payloadBytes := len(d.ComposeSubj) + len(d.ComposeBody)
		pktTag := fmt.Sprintf("%dB [1-PKT]", payloadBytes)
		pktCol := ColPhosphor
		if payloadBytes > 270 {
			pktTag = fmt.Sprintf("%dB [LINK]", payloadBytes)
			pktCol = ColAmber
		}
		rl.DrawText(fitTextToWidth(pktTag, 11, fieldW-330), int32(rViaProp.X)+74, int32(rSend.Y)+5, 11, pktCol)

		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			switch {
			case rl.CheckCollisionPointRec(mouse, rTo):
				d.ComposeField = 1
			case rl.CheckCollisionPointRec(mouse, rSubj):
				d.ComposeField = 2
			case rl.CheckCollisionPointRec(mouse, rBody):
				d.ComposeField = 3
			case rl.CheckCollisionPointRec(mouse, rSend):
				d.sendLXMFDispatch()
				d.playChirp()
			}
		}

		if d.Focused == PanelLXMF {
			if rl.IsKeyPressed(rl.KeyTab) {
				d.ComposeField = (d.ComposeField % 3) + 1
			}
			switch d.ComposeField {
			case 1:
				readLineInput(&d.ComposeTo, 64)
			case 2:
				readLineInput(&d.ComposeSubj, 80)
			case 3:
				readLineInput(&d.ComposeBody, 240)
			}
			if rl.IsKeyPressed(rl.KeyEnter) {
				d.sendLXMFDispatch()
				d.playChirp()
			}
		}

		if d.ComposeNote != "" && y+114 < maxY {
			rl.DrawText(fitTextToWidth(d.ComposeNote, 12, innerW), x, y+112, 12, ColAmber)
		}
	}

}
