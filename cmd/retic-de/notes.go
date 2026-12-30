package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func defaultNotesPath() string {
	if envPath := os.Getenv("RETIC_NOTES_FILE"); envPath != "" {
		return envPath
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		return filepath.Join(home, ".local", "share", "retic-de", "journal.txt")
	}
	return "journal.txt"
}

func loadJournalLines(path string) []string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return []string{"[SYS] Field scratch pad ready. Type a note and press ENTER to log."}
	}
	var out []string
	for _, ln := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(ln) != "" {
			out = append(out, ln)
		}
	}
	if len(out) == 0 {
		out = []string{"[SYS] Field scratch pad ready. Type a note and press ENTER to log."}
	}
	return out
}

func (d *Desktop) appendJournalEntryAsync() {
	d.mu.Lock()
	txt := strings.TrimSpace(d.NoteInput)
	if txt == "" {
		d.mu.Unlock()
		return
	}
	d.NoteInput = ""
	callsign := strings.TrimSpace(d.UserName)
	if callsign == "" {
		callsign = "OPERATOR"
	}
	line := fmt.Sprintf("[%s] <%s> %s", time.Now().Format("2006-01-02 15:04:05"), callsign, txt)
	d.NotesLines = append(d.NotesLines, line)
	if len(d.NotesLines) > 200 {
		d.NotesLines = d.NotesLines[len(d.NotesLines)-200:]
	}
	d.SelectedNote = len(d.NotesLines) - 1
	notesPath := d.NotesPath
	if notesPath == "" || strings.HasPrefix(notesPath, "/root/") {
		notesPath = defaultNotesPath()
		d.NotesPath = notesPath
	}
	d.mu.Unlock()

	go func() {
		if dir := filepath.Dir(notesPath); dir != "" && dir != "." {
			_ = os.MkdirAll(dir, 0o755)
		}
		f, err := os.OpenFile(notesPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.NoteStatus = "ERR saving journal: " + err.Error()
			return
		}
		defer f.Close()
		if _, werr := f.WriteString(line + "\n"); werr != nil {
			d.NoteStatus = "ERR writing journal: " + werr.Error()
			return
		}
		d.NoteStatus = "SAVED -> " + filepath.Base(notesPath)
	}()
}

func (d *Desktop) selectedNoteText() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.NotesLines) == 0 {
		return ""
	}
	idx := d.SelectedNote
	if idx < 0 || idx >= len(d.NotesLines) {
		idx = len(d.NotesLines) - 1
	}
	raw := d.NotesLines[idx]
	if gt := strings.Index(raw, "> "); gt != -1 && gt+2 < len(raw) {
		return strings.TrimSpace(raw[gt+2:])
	}
	return strings.TrimSpace(raw)
}

func (d *Desktop) appendFieldChecklistAsync() {
	callsign := strings.TrimSpace(d.UserName)
	if callsign == "" {
		callsign = "OPERATOR"
	}
	portLbl := d.LoraPort
	if portLbl == "" {
		portLbl = "AUTO"
	}
	items := []string{
		fmt.Sprintf("[%s] <%s> === PRE-DEPLOYMENT FIELD CHECKLIST ===", time.Now().Format("2006-01-02 15:04:05"), callsign),
		fmt.Sprintf("[%s] <%s> [1] POWER: %s (verify solar/LiFePO4 charge)", time.Now().Format("2006-01-02 15:04:05"), callsign, d.HardwareStatus),
		fmt.Sprintf("[%s] <%s> [2] RADIO: Band=%s Port=%s (verify antenna & coax)", time.Now().Format("2006-01-02 15:04:05"), callsign, d.LoraRegion, portLbl),
		fmt.Sprintf("[%s] <%s> [3] COORDS/GPS: %s", time.Now().Format("2006-01-02 15:04:05"), callsign, d.AlertCoords),
		fmt.Sprintf("[%s] <%s> [4] SERVICES: AutoAck=%v MicronHost=%v Beacon=%dm", time.Now().Format("2006-01-02 15:04:05"), callsign, d.AutoAckEnabled, d.MicronHostEnabled, d.BeaconIntervalMin),
	}
	d.mu.Lock()
	d.NotesLines = append(d.NotesLines, items...)
	if len(d.NotesLines) > 200 {
		d.NotesLines = d.NotesLines[len(d.NotesLines)-200:]
	}
	d.SelectedNote = len(d.NotesLines) - 1
	notesPath := d.NotesPath
	if notesPath == "" || strings.HasPrefix(notesPath, "/root/") {
		notesPath = defaultNotesPath()
		d.NotesPath = notesPath
	}
	d.mu.Unlock()

	go func() {
		if dir := filepath.Dir(notesPath); dir != "" && dir != "." {
			_ = os.MkdirAll(dir, 0o755)
		}
		f, err := os.OpenFile(notesPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.NoteStatus = "ERR writing checklist: " + err.Error()
			return
		}
		defer f.Close()
		_, _ = f.WriteString(strings.Join(items, "\n") + "\n")
		d.NoteStatus = "ADDED 5-point field checklist -> journal.txt"
	}()
}
