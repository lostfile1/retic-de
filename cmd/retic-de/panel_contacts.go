package main

import (
	"fmt"
	rl "github.com/gen2brain/raylib-go/raylib"
	"strings"
)

// drawContactsPanel draws the Contacts panel's contents and handles its input.
func (d *Desktop) drawContactsPanel(p *Panel, x, y, maxY int32, mouse rl.Vector2, announces []string, messages []LXMFMessage, selectedMsg int) {
	innerW := p.Rect.Width - 20
	if innerW < 160 {
		innerW = 160
	}

	// Row 1: Local Operator Callsign + [SET ID] + [ANNOUNCE] + [COPY MY ID]
	copyIdW := float32(76)
	annIdW := float32(74)
	saveIdW := float32(56)
	idBoxW := innerW - saveIdW - annIdW - copyIdW - 18
	if idBoxW < 72 {
		idBoxW = 72
	}
	rCallsign := rl.NewRectangle(float32(x), float32(y), idBoxW, 22)
	rSaveId := rl.NewRectangle(float32(x)+idBoxW+6, float32(y), saveIdW, 22)
	rAnnId := rl.NewRectangle(float32(x)+idBoxW+saveIdW+12, float32(y), annIdW, 22)
	rCopyId := rl.NewRectangle(float32(x)+idBoxW+saveIdW+annIdW+18, float32(y), copyIdW, 22)
	drawBevelBox(rCallsign, ColBg, ternaryCol(d.ContactField == 1, ColAmber, ColDim), ColBorderLo)
	drawBevelBox(rSaveId, ColTitleAct, ColPhosphor, ColBorderLo)
	drawBevelBox(rAnnId, ColTitleAct, ColAmber, ColBorderLo)
	drawBevelBox(rCopyId, ColBg, ColAmber, ColBorderLo)
	rl.DrawText(fitTextToWidth("NAME: "+d.UserName, 12, idBoxW-10), int32(rCallsign.X)+6, int32(rCallsign.Y)+4, 12, ColPhosphor)
	drawCenteredLabel(rSaveId, "SET ID", int32(rSaveId.Y)+6, 10, ColPhosphor)
	drawCenteredLabel(rAnnId, "ANNOUNCE", int32(rAnnId.Y)+6, 10, ColAmber)
	drawCenteredLabel(rCopyId, "COPY ID", int32(rCopyId.Y)+6, 10, ColAmber)

	if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
		switch {
		case rl.CheckCollisionPointRec(mouse, rCallsign):
			d.ContactField = 1
		case rl.CheckCollisionPointRec(mouse, rSaveId):
			d.saveConfig()
			d.ContactNote = "SAVED callsign: " + d.UserName
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rAnnId):
			d.saveConfig()
			d.announceOnNetworkAsync("ADR")
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rCopyId):
			d.exportOwnIdentityToClipboard()
			d.playChirp()
		}
	}
	y += 28

	// Row 2-3: Add / Update Contact Form (Alias, Dest Hash, Note + [SAVE] [+ANN])
	aliasW := float32(150)
	if aliasW > innerW*0.34 {
		aliasW = innerW * 0.34
	}
	destW := innerW - aliasW - 6
	rAlias := rl.NewRectangle(float32(x), float32(y), aliasW, 20)
	rDest := rl.NewRectangle(float32(x)+aliasW+6, float32(y), destW, 20)
	drawBevelBox(rAlias, ColBg, ternaryCol(d.ContactField == 2, ColAmber, ColDim), ColBorderLo)
	drawBevelBox(rDest, ColBg, ternaryCol(d.ContactField == 3, ColAmber, ColDim), ColBorderLo)
	rl.DrawText(fitTextToWidth("ALIAS: "+d.NewContactAlias, 11, aliasW-8), int32(rAlias.X)+5, int32(rAlias.Y)+4, 11, ColPhosphor)
	rl.DrawText(fitTextToWidth("HASH: "+d.NewContactDest, 11, destW-8), int32(rDest.X)+5, int32(rDest.Y)+4, 11, ColAmber)
	y += 24

	btnSaveW := float32(58)
	btnAnnW := float32(68)
	noteW := innerW - btnSaveW - btnAnnW - 12
	if noteW < 70 {
		noteW = 70
	}
	rNote := rl.NewRectangle(float32(x), float32(y), noteW, 20)
	rAddBtn := rl.NewRectangle(float32(x)+noteW+6, float32(y), btnSaveW, 20)
	rAnnBtn := rl.NewRectangle(float32(x)+noteW+btnSaveW+12, float32(y), btnAnnW, 20)
	drawBevelBox(rNote, ColBg, ternaryCol(d.ContactField == 4, ColAmber, ColDim), ColBorderLo)
	drawBevelBox(rAddBtn, ColTitleAct, ColPhosphor, ColBorderLo)
	drawBevelBox(rAnnBtn, ColBg, ColAmber, ColBorderLo)
	rl.DrawText(fitTextToWidth("NOTE: "+d.NewContactNote, 11, noteW-8), int32(rNote.X)+5, int32(rNote.Y)+4, 11, ColDim)
	drawCenteredLabel(rAddBtn, "SAVE", int32(rAddBtn.Y)+4, 11, ColPhosphor)
	drawCenteredLabel(rAnnBtn, "SCAN", int32(rAnnBtn.Y)+4, 11, ColAmber)

	if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
		switch {
		case rl.CheckCollisionPointRec(mouse, rAlias):
			d.ContactField = 2
		case rl.CheckCollisionPointRec(mouse, rDest):
			d.ContactField = 3
		case rl.CheckCollisionPointRec(mouse, rNote):
			d.ContactField = 4
		case rl.CheckCollisionPointRec(mouse, rAddBtn):
			d.upsertContact(d.NewContactAlias, d.NewContactDest, d.NewContactNote)
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rAnnBtn):
			d.scanNetworkPeersAsync()
			d.playChirp()
		}
	}

	if d.Focused == PanelContacts {
		if rl.IsKeyPressed(rl.KeyTab) {
			d.ContactField = (d.ContactField % 4) + 1
		}
		switch d.ContactField {
		case 1:
			readLineInput(&d.UserName, 32)
			if rl.IsKeyPressed(rl.KeyEnter) {
				d.saveConfig()
				d.ContactNote = "SAVED callsign: " + d.UserName
				d.playChirp()
			}
		case 2:
			readLineInput(&d.NewContactAlias, 32)
			if rl.IsKeyPressed(rl.KeyEnter) {
				d.ContactField = 3
			}
		case 3:
			readLineInput(&d.NewContactDest, 64)
			if rl.IsKeyPressed(rl.KeyEnter) {
				d.upsertContact(d.NewContactAlias, d.NewContactDest, d.NewContactNote)
				d.playChirp()
			}
		case 4:
			readLineInput(&d.NewContactNote, 80)
			if rl.IsKeyPressed(rl.KeyEnter) {
				d.upsertContact(d.NewContactAlias, d.NewContactDest, d.NewContactNote)
				d.playChirp()
			}
		}
	}
	y += 26

	// Two-row action bar so every button label fits cleanly without horizontal clipping:
	// Row 1: [->MSG] [VOX] [->MCR] [->RRC] [PING]
	// Row 2: [DEL] [PURGE] [BACKUP] [RESTORE]
	gap := float32(4)
	row1W := (innerW - 5*gap) / 6
	if row1W > 74 {
		row1W = 74
	}
	rActMsg := rl.NewRectangle(float32(x), float32(y), row1W, 20)
	rActVox := rl.NewRectangle(float32(x)+(row1W+gap), float32(y), row1W, 20)
	rActMcr := rl.NewRectangle(float32(x)+2*(row1W+gap), float32(y), row1W, 20)
	rActRrc := rl.NewRectangle(float32(x)+3*(row1W+gap), float32(y), row1W, 20)
	rActRnsh := rl.NewRectangle(float32(x)+4*(row1W+gap), float32(y), row1W, 20)
	rActPng := rl.NewRectangle(float32(x)+5*(row1W+gap), float32(y), row1W, 20)
	voxBtnCol := ColAmber
	voxBtnLbl := "VOX"
	if d.VoiceRecording {
		voxBtnCol = ColAlert
		voxBtnLbl = "REC"
	}
	drawBevelBox(rActMsg, ColBg, ColPhosphor, ColBorderLo)
	drawBevelBox(rActVox, ColTitleAct, voxBtnCol, ColBorderLo)
	drawBevelBox(rActMcr, ColBg, ColPhosphor, ColBorderLo)
	drawBevelBox(rActRrc, ColBg, ColPhosphor, ColBorderLo)
	drawBevelBox(rActRnsh, ColTitleAct, ColPhosphor, ColBorderLo)
	drawBevelBox(rActPng, ColTitleAct, ColAmber, ColBorderLo)
	drawCenteredLabel(rActMsg, "->MSG", int32(rActMsg.Y)+5, 10, ColPhosphor)
	drawCenteredLabel(rActVox, voxBtnLbl, int32(rActVox.Y)+5, 10, voxBtnCol)
	drawCenteredLabel(rActMcr, "->MCR", int32(rActMcr.Y)+5, 10, ColPhosphor)
	drawCenteredLabel(rActRrc, "->RRC", int32(rActRrc.Y)+5, 10, ColPhosphor)
	drawCenteredLabel(rActRnsh, "RNSH", int32(rActRnsh.Y)+5, 10, ColPhosphor)
	drawCenteredLabel(rActPng, "PING", int32(rActPng.Y)+5, 10, ColAmber)

	y += 24
	row2W := (innerW - 5*gap) / 6
	if row2W > 74 {
		row2W = 74
	}
	rActCall := rl.NewRectangle(float32(x), float32(y), row2W, 20)
	rActSendId := rl.NewRectangle(float32(x)+(row2W+gap), float32(y), row2W, 20)
	rActDel := rl.NewRectangle(float32(x)+2*(row2W+gap), float32(y), row2W, 20)
	rActPrg := rl.NewRectangle(float32(x)+3*(row2W+gap), float32(y), row2W, 20)
	rActBak := rl.NewRectangle(float32(x)+4*(row2W+gap), float32(y), row2W, 20)
	rActRes := rl.NewRectangle(float32(x)+5*(row2W+gap), float32(y), row2W, 20)
	drawBevelBox(rActCall, ColTitleAct, ColPhosphor, ColBorderLo)
	drawBevelBox(rActSendId, ColBg, ColPhosphor, ColBorderLo)
	drawBevelBox(rActDel, ColBg, ColAlert, ColBorderLo)
	drawBevelBox(rActPrg, ColBg, ColAlert, ColBorderLo)
	drawBevelBox(rActBak, ColTitleAct, ColAmber, ColBorderLo)
	drawBevelBox(rActRes, ColBg, ColPhosphor, ColBorderLo)
	drawCenteredLabel(rActCall, "CALL", int32(rActCall.Y)+5, 10, ColPhosphor)
	drawCenteredLabel(rActSendId, "SEND ID", int32(rActSendId.Y)+5, 10, ColPhosphor)
	drawCenteredLabel(rActDel, "DEL", int32(rActDel.Y)+5, 10, ColAlert)
	drawCenteredLabel(rActPrg, "PURGE", int32(rActPrg.Y)+5, 10, ColAlert)
	drawCenteredLabel(rActBak, "BACKUP", int32(rActBak.Y)+5, 10, ColAmber)
	drawCenteredLabel(rActRes, "RESTORE", int32(rActRes.Y)+5, 10, ColPhosphor)

	d.mu.Lock()
	contactsSnap := append([]Contact(nil), d.Contacts...)
	selIdx := d.SelectedContact
	probeOut := d.ContactProbeOut
	d.mu.Unlock()

	if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rActPrg) {
		d.mu.Lock()
		var kept []Contact
		for _, c := range d.Contacts {
			if !strings.HasPrefix(c.Note, "discovered ") {
				kept = append(kept, c)
			}
		}
		removedCnt := len(d.Contacts) - len(kept)
		d.Contacts = kept
		d.SelectedContact = 0
		d.mu.Unlock()
		d.saveContacts()
		d.ContactNote = fmt.Sprintf("PURGED %d auto-discovered contacts", removedCnt)
		d.playChirp()
	}
	if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rActBak) {
		d.exportBackupBundleAsync()
		d.playChirp()
	}
	if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rActRes) {
		d.restoreBackupBundleAsync()
		d.playChirp()
	}
	if rl.IsMouseButtonPressed(rl.MouseLeftButton) && selIdx >= 0 && selIdx < len(contactsSnap) {
		c := contactsSnap[selIdx]
		switch {
		case rl.CheckCollisionPointRec(mouse, rActMsg):
			d.openDirectMessageWithContact(c.DestHash, c.Alias)
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rActVox):
			d.ContactNote = "VOX PTT -> recording 8s memo for " + c.Alias + "..."
			d.openPanelByID(PanelTransfer)
			d.recordAndSendVoiceAsync(c.DestHash, c.Alias)
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rActMcr):
			d.MicronDest = c.DestHash
			d.MicronURL = fmt.Sprintf("nomad://%s:%s", c.DestHash, d.MicronPath)
			d.MicronStatus = "CONTACT: " + c.Alias
			d.openPanelByID(PanelMicron)
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rActRrc):
			d.RRCTarget = c.DestHash
			d.RRCNote = "TARGET -> " + c.Alias
			d.openPanelByID(PanelRRC)
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rActRnsh):
			d.connectRNSHAsync(c.DestHash, c.Alias)
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rActPng):
			d.probeContactAsync(c.DestHash, c.Alias)
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rActCall):
			d.startVoiceCallAsync(c.DestHash, c.Alias)
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rActSendId):
			d.shareOwnIDWithContactAsync(c.DestHash, c.Alias)
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rActDel):
			d.deleteSelectedContact()
			d.playChirp()
		}
	}
	y += 24

	// Row 3: what the selected contact is allowed to do / how their mail
	// is treated. Everything is off for a newly saved contact.
	var selC Contact
	haveSel := selIdx >= 0 && selIdx < len(contactsSnap)
	if haveSel {
		selC = contactsSnap[selIdx]
	}
	rightW := (innerW - 2*gap) / 3
	if rightW > 152 {
		rightW = 152
	}
	rRightShell := rl.NewRectangle(float32(x), float32(y), rightW, 20)
	rRightPrio := rl.NewRectangle(float32(x)+(rightW+gap), float32(y), rightW, 20)
	rRightMute := rl.NewRectangle(float32(x)+2*(rightW+gap), float32(y), rightW, 20)
	drawRight := func(r rl.Rectangle, label string, on bool, onCol rl.Color) {
		col := ColDim
		bg := ColBg
		if on {
			col = onCol
			bg = ColTitleAct
		}
		drawBevelBox(r, bg, col, ColBorderLo)
		state := "NO"
		if on {
			state = "YES"
		}
		drawCenteredLabel(r, label+":"+state, int32(r.Y)+5, 10, col)
	}
	drawRight(rRightShell, "SHELL", selC.Shell, ColAlert)
	drawRight(rRightPrio, "PRIO", selC.Priority, ColAmber)
	drawRight(rRightMute, "MUTE", selC.Mute, ColPhosphor)
	if rl.IsMouseButtonPressed(rl.MouseLeftButton) && haveSel {
		switch {
		case rl.CheckCollisionPointRec(mouse, rRightShell):
			d.toggleContactRight("shell")
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rRightPrio):
			d.toggleContactRight("priority")
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rRightMute):
			d.toggleContactRight("mute")
			d.playChirp()
		}
	}
	y += 25

	if probeOut != "" && y < maxY {
		rl.DrawText(fitTextToWidth(probeOut, 11, innerW), x, y, 11, ColPhosphor)
		y += 15
	}
	if d.ContactNote != "" && y < maxY {
		rl.DrawText(fitTextToWidth(d.ContactNote, 11, innerW), x, y, 11, ColAmber)
		y += 16
	}
	// Discovered Mesh Peers (live announces & path_table) with one-click [+ ADD]
	d.mu.Lock()
	var unsavedPeers []AnnouncedPeer
	for i := len(d.AnnouncedPeers) - 1; i >= 0; i-- {
		ap := d.AnnouncedPeers[i]
		if !d.isContactSaved(ap.DestHash) {
			unsavedPeers = append(unsavedPeers, ap)
		}
	}
	d.mu.Unlock()

	rl.DrawLine(x, y, x+int32(innerW)-2, y, ColDim)
	y += 5
	if y+18 < maxY {
		maxDisc := 4
		availDiscRows := int((maxY - y - 40) / 18)
		if availDiscRows < maxDisc {
			maxDisc = availDiscRows
		}
		if maxDisc < 1 {
			maxDisc = 1
		}
		maxPeerScroll := len(unsavedPeers) - maxDisc
		if maxPeerScroll < 0 {
			maxPeerScroll = 0
		}
		if d.PeerScrollOffset < 0 {
			d.PeerScrollOffset = 0
		} else if d.PeerScrollOffset > maxPeerScroll {
			d.PeerScrollOffset = maxPeerScroll
		}

		discArea := rl.NewRectangle(float32(x), float32(y), innerW, float32(maxDisc*18+20))
		if rl.CheckCollisionPointRec(mouse, discArea) {
			w := rl.GetMouseWheelMove()
			if w > 0 && d.PeerScrollOffset > 0 {
				d.PeerScrollOffset--
			} else if w < 0 && d.PeerScrollOffset < maxPeerScroll {
				d.PeerScrollOffset++
			}
		}
		if d.Focused == PanelContacts {
			if rl.IsKeyPressed(rl.KeyRight) && d.PeerScrollOffset < maxPeerScroll {
				d.PeerScrollOffset++
			}
			if rl.IsKeyPressed(rl.KeyLeft) && d.PeerScrollOffset > 0 {
				d.PeerScrollOffset--
			}
		}

		discHdr := fmt.Sprintf("DISCOVERED PEERS (%d new):", len(unsavedPeers))
		if maxPeerScroll > 0 {
			discHdr = fmt.Sprintf("DISCOVERED PEERS (%d) [%d-%d]:", len(unsavedPeers), d.PeerScrollOffset+1, minInt(len(unsavedPeers), d.PeerScrollOffset+maxDisc))
		}
		addAllW := float32(58)
		stepBtnW := float32(22)
		rAddAll := rl.NewRectangle(float32(x)+innerW-addAllW, float32(y)-1, addAllW, 16)
		rPeerDn := rl.NewRectangle(float32(x)+innerW-addAllW-stepBtnW-4, float32(y)-1, stepBtnW, 16)
		rPeerUp := rl.NewRectangle(float32(x)+innerW-addAllW-2*stepBtnW-8, float32(y)-1, stepBtnW, 16)
		hdrMaxW := innerW - addAllW - 12
		if len(unsavedPeers) > maxDisc {
			hdrMaxW = innerW - addAllW - 2*stepBtnW - 18
		}
		rl.DrawText(fitTextToWidth(discHdr, 11, hdrMaxW), x, y, 11, ColAmber)
		if len(unsavedPeers) > maxDisc {
			drawBevelBox(rPeerUp, ColBg, ternaryCol(d.PeerScrollOffset > 0, ColAmber, ColDim), ColBorderLo)
			drawBevelBox(rPeerDn, ColBg, ternaryCol(d.PeerScrollOffset < maxPeerScroll, ColAmber, ColDim), ColBorderLo)
			drawCenteredLabel(rPeerUp, "^", int32(rPeerUp.Y)+2, 11, ColAmber)
			drawCenteredLabel(rPeerDn, "v", int32(rPeerDn.Y)+2, 11, ColAmber)
		}
		if len(unsavedPeers) > 0 {
			drawBevelBox(rAddAll, ColTitleAct, ColPhosphor, ColBorderLo)
			drawCenteredLabel(rAddAll, "+ADD ALL", int32(rAddAll.Y)+3, 10, ColPhosphor)
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
				if rl.CheckCollisionPointRec(mouse, rPeerUp) && d.PeerScrollOffset > 0 {
					d.PeerScrollOffset--
					d.playChirp()
				} else if rl.CheckCollisionPointRec(mouse, rPeerDn) && d.PeerScrollOffset < maxPeerScroll {
					d.PeerScrollOffset++
					d.playChirp()
				} else if rl.CheckCollisionPointRec(mouse, rAddAll) {
					for _, up := range unsavedPeers {
						d.addDiscoveredPeerQuick(up)
					}
					d.ContactNote = fmt.Sprintf("ADDED %d discovered peers to contacts", len(unsavedPeers))
					d.playChirp()
				}
			}
		}
		y += 16
		if len(unsavedPeers) == 0 {
			rl.DrawText(fitTextToWidth("  All announced peers are saved (click SCAN to probe mesh).", 11, innerW), x, y, 11, ColDim)
			y += 16
		} else {
			shown := 0
			for idx := d.PeerScrollOffset; idx < len(unsavedPeers); idx++ {
				if shown >= maxDisc || y+18 >= maxY {
					break
				}
				up := unsavedPeers[idx]
				addBtnW := float32(48)
				infoW := innerW - addBtnW - 6
				hopStr := fmt.Sprintf("%dh", up.Hops)
				if up.Hops < 0 {
					hopStr = "0h"
				}
				shortH := up.DestHash
				if len(shortH) > 12 {
					shortH = shortH[:12] + "..."
				}
				cleanLbl := strings.TrimSpace(strings.ReplaceAll(up.Label, "?", ""))
				if cleanLbl == "" {
					if len(shortH) > 12 {
						cleanLbl = "node:" + up.DestHash[:12]
					} else {
						cleanLbl = "node:" + up.DestHash
					}
				}
				teleStr := hopStr
				d.mu.Lock()
				if pm, ok := d.PeerMetrics[strings.ToLower(up.DestHash)]; ok {
					if pm.SNR != nil {
						teleStr += fmt.Sprintf(" SNR:%.1f", *pm.SNR)
					}
					if pm.RSSI != nil {
						teleStr += fmt.Sprintf(" RSSI:%.0f", *pm.RSSI)
					}
				}
				d.mu.Unlock()
				pLine := fmt.Sprintf("* %s [%s] %s", cleanLbl, shortH, teleStr)
				rl.DrawText(fitTextToWidth(pLine, 11, infoW), x, y+2, 11, ColPhosphor)
				rQuickAdd := rl.NewRectangle(float32(x)+innerW-addBtnW, float32(y), addBtnW, 16)
				drawBevelBox(rQuickAdd, ColTitleAct, ColAmber, ColBorderLo)
				drawCenteredLabel(rQuickAdd, "+ ADD", int32(rQuickAdd.Y)+3, 10, ColAmber)
				if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rQuickAdd) {
					d.addDiscoveredPeerQuick(up)
					d.playChirp()
				}
				y += 18
				shown++
			}
		}
	}

	rl.DrawLine(x, y+2, x+int32(innerW)-2, y+2, ColDim)
	y += 7
	if y < maxY {
		visRows := int((maxY - y - 16) / 17)
		if visRows < 1 {
			visRows = 1
		}
		maxScroll := len(contactsSnap) - visRows
		if maxScroll < 0 {
			maxScroll = 0
		}
		if p.ScrollOffset < 0 {
			p.ScrollOffset = 0
		} else if p.ScrollOffset > maxScroll {
			p.ScrollOffset = maxScroll
		}
		if d.Focused == PanelContacts {
			if rl.IsKeyPressed(rl.KeyDown) && p.ScrollOffset < maxScroll {
				p.ScrollOffset++
			}
			if rl.IsKeyPressed(rl.KeyUp) && p.ScrollOffset > 0 {
				p.ScrollOffset--
			}
		}
		hdrTxt := fmt.Sprintf("SAVED CONTACTS (%d) [WHEEL/UP/DN]:", len(contactsSnap))
		if maxScroll > 0 {
			hdrTxt = fmt.Sprintf("SAVED CONTACTS (%d) [%d-%d]:", len(contactsSnap), p.ScrollOffset+1, minInt(len(contactsSnap), p.ScrollOffset+visRows))
		}
		rl.DrawText(fitTextToWidth(hdrTxt, 11, innerW), x, y, 11, ColAmber)
		y += 15
	}

	for i := p.ScrollOffset; i < len(contactsSnap); i++ {
		c := contactsSnap[i]
		if y >= maxY {
			break
		}
		prefix := "  "
		col := ColDim
		if i == selIdx {
			prefix = "> "
			col = ColPhosphor
			rl.DrawRectangle(x-4, y-2, int32(innerW)+4, 16, ColTitleAct)
		}
		cleanAlias := sanitizeArtForRaylib(c.Alias)
		cleanNote := sanitizeArtForRaylib(c.Note)
		row := fmt.Sprintf("%s%-14s | %s", prefix, cleanAlias, c.DestHash)
		var marks []string
		if c.Shell {
			marks = append(marks, "SHELL")
		}
		if c.Priority {
			marks = append(marks, "PRIO")
		}
		if c.Mute {
			marks = append(marks, "MUTE")
		}
		if len(marks) > 0 {
			row += " [" + strings.Join(marks, ",") + "]"
		}
		if cleanNote != "" {
			row += " (" + cleanNote + ")"
		}
		rl.DrawText(fitTextToWidth(row, 12, innerW), x, y, 12, col)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) &&
			rl.CheckCollisionPointRec(mouse, rl.NewRectangle(float32(x), float32(y), innerW, 16)) {
			d.mu.Lock()
			d.SelectedContact = i
			d.mu.Unlock()
			d.NewContactAlias = cleanAlias
			d.NewContactDest = c.DestHash
			d.NewContactNote = cleanNote
			d.playChirp()
		}
		y += 17
	}

}
