package main

import (
	rl "github.com/gen2brain/raylib-go/raylib"
	"strings"
)

// drawNotesPanel draws the Notes panel's contents and handles its input.
func (d *Desktop) drawNotesPanel(p *Panel, x, y, maxY int32, mouse rl.Vector2, announces []string, messages []LXMFMessage, selectedMsg int) {
	innerW := p.Rect.Width - 20
	if innerW < 180 {
		innerW = 180
	}
	btnW := float32(74)
	gap := float32(5)
	rLogBtn := rl.NewRectangle(float32(x), float32(y), btnW, 20)
	rChkBtn := rl.NewRectangle(float32(x)+(btnW+gap), float32(y), btnW, 20)
	rToMsg := rl.NewRectangle(float32(x)+2*(btnW+gap), float32(y), btnW, 20)
	rToRrc := rl.NewRectangle(float32(x)+3*(btnW+gap), float32(y), btnW, 20)
	rToSos := rl.NewRectangle(float32(x)+4*(btnW+gap), float32(y), btnW, 20)
	if innerW < 5*btnW+4*gap {
		rToRrc = rl.NewRectangle(float32(x), float32(y)+24, btnW, 20)
		rToSos = rl.NewRectangle(float32(x)+(btnW+gap), float32(y)+24, btnW, 20)
		y += 24
	}
	drawBevelBox(rLogBtn, ColTitleAct, ColPhosphor, ColBorderLo)
	drawBevelBox(rChkBtn, ColBg, ColAmber, ColBorderLo)
	drawBevelBox(rToMsg, ColBg, ColPhosphor, ColBorderLo)
	drawBevelBox(rToRrc, ColBg, ColPhosphor, ColBorderLo)
	drawBevelBox(rToSos, ColBg, ColAlert, ColBorderLo)
	drawCenteredLabel(rLogBtn, "LOG", int32(rLogBtn.Y)+4, 11, ColPhosphor)
	drawCenteredLabel(rChkBtn, "CHKLIST", int32(rChkBtn.Y)+4, 11, ColAmber)
	drawCenteredLabel(rToMsg, "->MSG", int32(rToMsg.Y)+4, 11, ColPhosphor)
	drawCenteredLabel(rToRrc, "->RRC", int32(rToRrc.Y)+4, 11, ColPhosphor)
	drawCenteredLabel(rToSos, "->SOS", int32(rToSos.Y)+4, 11, ColAlert)

	if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
		switch {
		case rl.CheckCollisionPointRec(mouse, rLogBtn):
			d.appendJournalEntryAsync()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rChkBtn):
			d.appendFieldChecklistAsync()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rToMsg):
			if sn := d.selectedNoteText(); sn != "" {
				d.ComposeBody = sn
				d.ComposeMode = true
				d.openPanelByID(PanelLXMF)
				d.playChirp()
			}
		case rl.CheckCollisionPointRec(mouse, rToRrc):
			if sn := d.selectedNoteText(); sn != "" {
				d.RRCInput = sn
				d.RRCField = 1
				d.openPanelByID(PanelRRC)
				d.playChirp()
			}
		case rl.CheckCollisionPointRec(mouse, rToSos):
			if sn := d.selectedNoteText(); sn != "" {
				d.AlertInput = sn
				d.AlertField = 1
				d.openPanelByID(PanelAlerts)
				d.playChirp()
			}
		}
	}
	y += 26

	rNoteIn := rl.NewRectangle(float32(x), float32(y), innerW, 22)
	drawBevelBox(rNoteIn, ColBg, ColAmber, ColBorderLo)
	rl.DrawText(fitTextToWidth("SCRATCH: "+d.NoteInput+"_", 12, innerW-10), int32(rNoteIn.X)+6, int32(rNoteIn.Y)+4, 12, ColPhosphor)
	if d.Focused == PanelNotes {
		readLineInput(&d.NoteInput, 220)
		if rl.IsKeyPressed(rl.KeyEnter) {
			d.appendJournalEntryAsync()
			d.playChirp()
		}
	}
	y += 28

	if d.NoteStatus != "" && y < maxY {
		rl.DrawText(fitTextToWidth(d.NoteStatus, 11, innerW), x, y, 11, ColAmber)
		y += 16
	}

	nClrW := float32(44)
	nEndW := float32(44)
	nCpyW := float32(48)
	nFltW := innerW - nClrW - nEndW - nCpyW - 18
	if nFltW < 70 {
		nFltW = 70
	}
	rNFlt := rl.NewRectangle(float32(x), float32(y), nFltW, 19)
	rNClr := rl.NewRectangle(float32(x)+nFltW+6, float32(y), nClrW, 19)
	rNEnd := rl.NewRectangle(float32(x)+nFltW+nClrW+12, float32(y), nEndW, 19)
	rNCpy := rl.NewRectangle(float32(x)+nFltW+nClrW+nEndW+18, float32(y), nCpyW, 19)
	drawBevelBox(rNFlt, ColBg, ternaryCol(d.NoteFilterActive, ColAmber, ColDim), ColBorderLo)
	drawBevelBox(rNClr, ColBg, ColDim, ColBorderLo)
	drawBevelBox(rNEnd, ColBg, ColPhosphor, ColBorderLo)
	drawBevelBox(rNCpy, ColBg, ColAmber, ColBorderLo)
	cursorN := ""
	if d.NoteFilterActive && d.Focused == PanelNotes {
		cursorN = "_"
	}
	rl.DrawText(fitTextToWidth("FILTER: "+d.NoteFilter+cursorN, 11, nFltW-8), int32(rNFlt.X)+5, int32(rNFlt.Y)+3, 11, ColAmber)
	drawCenteredLabel(rNClr, "CLR", int32(rNClr.Y)+3, 11, ColDim)
	drawCenteredLabel(rNEnd, "END", int32(rNEnd.Y)+3, 11, ColPhosphor)
	drawCenteredLabel(rNCpy, "COPY", int32(rNCpy.Y)+3, 11, ColAmber)
	if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
		switch {
		case rl.CheckCollisionPointRec(mouse, rNFlt):
			d.NoteFilterActive = true
			d.Focused = PanelNotes
		case rl.CheckCollisionPointRec(mouse, rNClr):
			d.NoteFilter = ""
			d.NoteFilterActive = false
			p.ScrollOffset = 0
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rNEnd):
			if len(d.NotesLines) > 0 {
				p.ScrollOffset = maxInt(0, len(d.NotesLines)-4)
				d.SelectedNote = len(d.NotesLines) - 1
			}
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rNCpy):
			if sn := d.selectedNoteText(); sn != "" {
				copyToSystemClipboard(sn)
				d.NoteStatus = "COPIED selected note to clipboard"
			}
			d.playChirp()
		default:
			d.NoteFilterActive = false
		}
	}
	if d.Focused == PanelNotes && d.NoteFilterActive {
		readLineInput(&d.NoteFilter, 48)
	}
	y += 24

	d.mu.Lock()
	notesSnap := append([]string(nil), d.NotesLines...)
	selNote := d.SelectedNote
	d.mu.Unlock()

	var filteredNotes []int
	qNote := strings.ToLower(strings.TrimSpace(d.NoteFilter))
	for i, ln := range notesSnap {
		if qNote == "" || strings.Contains(strings.ToLower(ln), qNote) {
			filteredNotes = append(filteredNotes, i)
		}
	}

	startN := p.ScrollOffset
	if startN >= len(filteredNotes) {
		startN = 0
		p.ScrollOffset = 0
	}
	for fn := startN; fn < len(filteredNotes); fn++ {
		i := filteredNotes[fn]
		if y >= maxY {
			break
		}
		prefix := "  "
		col := ColPhosphor
		if i == selNote {
			prefix = "> "
			col = ColAmber
		}
		rl.DrawText(fitTextToWidth(prefix+notesSnap[i], 12, innerW), x, y, 12, col)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) &&
			rl.CheckCollisionPointRec(mouse, rl.NewRectangle(float32(x), float32(y), innerW, 15)) {
			d.mu.Lock()
			d.SelectedNote = i
			d.mu.Unlock()
			d.playChirp()
		}
		y += 16
	}

}
