package main

import (
	"fmt"
	rl "github.com/gen2brain/raylib-go/raylib"
	"strings"
	"time"
)

func (d *Desktop) goBackMicronAsync() {
	d.mu.Lock()
	if len(d.MicronHistory) < 2 {
		d.MicronStatus = "NO PREVIOUS PAGE"
		d.mu.Unlock()
		return
	}
	cur := d.MicronHistory[len(d.MicronHistory)-1]
	d.MicronHistory = d.MicronHistory[:len(d.MicronHistory)-1]
	d.MicronForward = append(d.MicronForward, cur)
	if len(d.MicronForward) > 32 {
		d.MicronForward = d.MicronForward[len(d.MicronForward)-32:]
	}
	prev := d.MicronHistory[len(d.MicronHistory)-1]
	parts := strings.SplitN(prev, "|", 2)
	if len(parts) == 2 {
		if parts[0] != "" {
			d.MicronDest = parts[0]
		}
		if parts[1] != "" {
			d.MicronPath = parts[1]
		}
	}
	d.MicronNavHistory = true
	d.MicronURL = fmt.Sprintf("nomad://%s:%s", d.MicronDest, d.MicronPath)
	d.MicronStatus = "BACK -> " + d.MicronPath
	d.mu.Unlock()
	d.fetchMicronPageAsync()
}

func (d *Desktop) goForwardMicronAsync() {
	d.mu.Lock()
	if len(d.MicronForward) == 0 {
		d.MicronStatus = "NO FORWARD PAGE"
		d.mu.Unlock()
		return
	}
	nextEntry := d.MicronForward[len(d.MicronForward)-1]
	d.MicronForward = d.MicronForward[:len(d.MicronForward)-1]
	d.MicronHistory = append(d.MicronHistory, nextEntry)
	if len(d.MicronHistory) > 32 {
		d.MicronHistory = d.MicronHistory[len(d.MicronHistory)-32:]
	}
	parts := strings.SplitN(nextEntry, "|", 2)
	if len(parts) == 2 {
		if parts[0] != "" {
			d.MicronDest = parts[0]
		}
		if parts[1] != "" {
			d.MicronPath = parts[1]
		}
	}
	d.MicronNavHistory = true
	d.MicronURL = fmt.Sprintf("nomad://%s:%s", d.MicronDest, d.MicronPath)
	d.MicronStatus = "FWD -> " + d.MicronPath
	d.mu.Unlock()
	d.fetchMicronPageAsync()
}

func (d *Desktop) goHomeMicronAsync() {
	d.mu.Lock()
	d.MicronPath = "/page/index.mu"
	d.MicronURL = fmt.Sprintf("nomad://%s:%s", d.MicronDest, d.MicronPath)
	d.MicronStatus = "HOME -> /page/index.mu"
	d.mu.Unlock()
	d.fetchMicronPageAsync()
}

func (d *Desktop) bookmarkCurrentMicronPage() {
	d.mu.Lock()
	dest := strings.Trim(strings.TrimSpace(d.MicronDest), "<>")
	path := strings.TrimSpace(d.MicronPath)
	if path == "" {
		path = "/page/index.mu"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	entry := dest + "|" + path
	for i, bm := range d.MicronBookmarks {
		if bm == entry {
			d.MicronBookmarkIx = i
			d.MicronStatus = fmt.Sprintf("BOOKMARKED #%d (%s)", i+1, path)
			d.mu.Unlock()
			return
		}
	}
	d.MicronBookmarks = append(d.MicronBookmarks, entry)
	d.MicronBookmarkIx = len(d.MicronBookmarks) - 1
	d.MicronStatus = fmt.Sprintf("SAVED BM #%d (%s)", len(d.MicronBookmarks), path)
	d.mu.Unlock()
	d.saveConfig()
}

func (d *Desktop) removeCurrentMicronBookmark() {
	d.mu.Lock()
	if len(d.MicronBookmarks) == 0 {
		d.MicronStatus = "NO BOOKMARKS TO REMOVE"
		d.mu.Unlock()
		return
	}
	idx := d.MicronBookmarkIx
	if idx < 0 || idx >= len(d.MicronBookmarks) {
		idx = 0
	}
	removed := d.MicronBookmarks[idx]
	d.MicronBookmarks = append(d.MicronBookmarks[:idx], d.MicronBookmarks[idx+1:]...)
	if len(d.MicronBookmarks) == 0 {
		d.MicronBookmarkIx = -1
	} else if d.MicronBookmarkIx >= len(d.MicronBookmarks) {
		d.MicronBookmarkIx = 0
	}
	d.MicronStatus = "REMOVED BM: " + removed
	d.mu.Unlock()
	d.saveConfig()
}

func (d *Desktop) cycleMicronBookmarkAsync() {
	d.mu.Lock()
	if len(d.MicronBookmarks) == 0 {
		d.MicronStatus = "NO BOOKMARKS (click +BM)"
		d.mu.Unlock()
		return
	}
	d.MicronBookmarkIx = (d.MicronBookmarkIx + 1) % len(d.MicronBookmarks)
	bm := d.MicronBookmarks[d.MicronBookmarkIx]
	parts := strings.SplitN(bm, "|", 2)
	if len(parts) == 2 {
		if parts[0] != "" {
			d.MicronDest = parts[0]
		}
		if parts[1] != "" {
			d.MicronPath = parts[1]
		}
	}
	d.MicronURL = fmt.Sprintf("nomad://%s:%s", d.MicronDest, d.MicronPath)
	d.MicronStatus = fmt.Sprintf("BM %d/%d (%s)", d.MicronBookmarkIx+1, len(d.MicronBookmarks), d.MicronPath)
	d.mu.Unlock()
	d.fetchMicronPageAsync()
}

func parseMicronFormFieldsFromLines(lines []string) ([]string, map[string]string) {
	var keys []string
	vals := make(map[string]string)
	seen := make(map[string]bool)
	for _, ln := range lines {
		rest := ln
		for {
			openIdx := strings.IndexByte(rest, '<')
			if openIdx == -1 {
				break
			}
			closeIdx := strings.IndexByte(rest[openIdx+1:], '>')
			if closeIdx == -1 {
				break
			}
			token := rest[openIdx+1 : openIdx+1+closeIdx]
			rest = rest[openIdx+1+closeIdx+1:]
			pipeIdx := strings.IndexByte(token, '|')
			if pipeIdx <= 0 {
				continue
			}
			rawName := strings.TrimSpace(token[:pipeIdx])
			defVal := strings.TrimSpace(token[pipeIdx+1:])
			// Strip optional width prefix e.g. `24|username` -> key `username`, default ""
			if colonOrPipe := strings.IndexByte(defVal, '|'); colonOrPipe != -1 {
				rawName = strings.TrimSpace(defVal[:colonOrPipe])
				defVal = strings.TrimSpace(defVal[colonOrPipe+1:])
			}
			if rawName == "" || strings.ContainsAny(rawName, " /:\t") {
				continue
			}
			if !seen[rawName] {
				seen[rawName] = true
				keys = append(keys, rawName)
				vals[rawName] = defVal
			}
		}
	}
	return keys, vals
}

func (d *Desktop) fetchMicronPageWithFormAsync(submitForm bool) {
	d.mu.Lock()
	if d.MicronFetching {
		d.mu.Unlock()
		return
	}
	dest := strings.Trim(strings.TrimSpace(d.MicronDest), "<>")
	d.MicronDest = dest
	path := strings.TrimSpace(d.MicronPath)
	if path == "" {
		path = "/page/index.mu"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	d.MicronPath = path
	d.MicronFetching = true
	d.MicronStatus = "FETCHING over RNS link..."
	d.MicronURL = fmt.Sprintf("nomad://%s:%s", dest, path)
	sock := d.sockPath
	var formCopy map[string]string
	if submitForm && len(d.MicronFormFields) > 0 {
		formCopy = make(map[string]string, len(d.MicronFormFields))
		for k, v := range d.MicronFormFields {
			formCopy[k] = v
		}
	}
	d.mu.Unlock()

	curEntry := dest + "|" + path
	d.mu.Lock()
	isNav := d.MicronNavHistory
	d.MicronNavHistory = false
	if !isNav {
		if len(d.MicronHistory) == 0 || d.MicronHistory[len(d.MicronHistory)-1] != curEntry {
			d.MicronHistory = append(d.MicronHistory, curEntry)
			if len(d.MicronHistory) > 32 {
				d.MicronHistory = d.MicronHistory[len(d.MicronHistory)-32:]
			}
			d.MicronForward = nil
		}
	}
	d.mu.Unlock()
	d.log.Logf("INFO", "fetching Micron page dest=%s path=%s form=%v", dest, path, len(formCopy) > 0)
	go func() {
		payload := map[string]any{
			"cmd":  "fetch_micron",
			"dest": dest,
			"path": path,
		}
		if len(formCopy) > 0 {
			payload["form_data"] = formCopy
		}
		resp, err := bridgeRequestWithTimeout(sock, payload, 30000*time.Millisecond)
		d.mu.Lock()
		defer d.mu.Unlock()
		d.MicronFetching = false
		if err != nil {
			d.MicronStatus = "ERR: bridge offline (" + err.Error() + ")"
			d.log.Logf("WARN", "fetch_micron bridge error: %v", err)
			return
		}
		if len(resp.Lines) > 0 {
			d.MicronLines = resp.Lines
			keys, vals := parseMicronFormFieldsFromLines(resp.Lines)
			d.MicronFormKeys = keys
			d.MicronFormFields = vals
			d.MicronFormIdx = 0
			d.MicronFormEditing = false
		}
		if resp.OK {
			if resp.Err != "" {
				d.MicronStatus = resp.Err
			} else {
				d.MicronStatus = fmt.Sprintf("LIVE .MU (%d lines)", len(resp.Lines))
			}
			d.log.Logf("INFO", "fetched Micron %s (%d lines)", path, len(resp.Lines))
		} else {
			d.MicronStatus = "ERR: " + resp.Err
			d.log.Logf("WARN", "fetch_micron status=%s", resp.Err)
		}
	}()
}

func (d *Desktop) fetchMicronPageAsync() {
	d.fetchMicronPageWithFormAsync(false)
}

func (d *Desktop) startVoiceCallAsync(destHash, alias string) {
	d.mu.Lock()
	target := strings.TrimSpace(destHash)
	if target == "" {
		target = strings.TrimSpace(d.DMTargetHash)
	}
	if target == "" {
		target = strings.TrimSpace(d.TransferDest)
	}
	if target == "" {
		d.VoiceNote = "ERR: select a contact first to call"
		d.mu.Unlock()
		return
	}
	lbl := strings.TrimSpace(alias)
	if lbl == "" {
		lbl = d.resolveContactAlias(target)
	}
	if lbl == "" {
		if len(target) > 12 {
			lbl = target[:12] + "..."
		} else {
			lbl = target
		}
	}
	callsign := strings.TrimSpace(d.UserName)
	if callsign == "" {
		callsign = "OPERATOR"
	}
	audioDev := d.AudioDevice
	sock := d.sockPath
	d.VoiceCallState = "CALLING"
	d.VoiceCallPeer = target
	d.VoiceCallAlias = lbl
	d.VoiceNote = "DIALING " + lbl + "..."
	d.DMNote = "CALLING " + lbl + "..."
	d.mu.Unlock()

	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":          "voice_call",
			"dest":         target,
			"callsign":     callsign,
			"audio_device": audioDev,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.VoiceCallState = "IDLE"
			d.VoiceNote = "CALL ERR: bridge offline"
			d.DMNote = d.VoiceNote
			return
		}
		if !resp.OK {
			d.VoiceCallState = "IDLE"
			d.VoiceNote = "CALL ERR: " + resp.Err
			d.DMNote = d.VoiceNote
		} else {
			d.VoiceNote = "DIALING " + lbl + "..."
			d.DMNote = d.VoiceNote
		}
	}()
}

func (d *Desktop) answerVoiceCallAsync() {
	d.mu.Lock()
	sock := d.sockPath
	audioDev := d.AudioDevice
	d.mu.Unlock()
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":          "voice_answer",
			"audio_device": audioDev,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err == nil && resp.OK {
			d.VoiceCallState = "ACTIVE"
			d.VoiceNote = "CONNECTED (live audio)"
			d.DMNote = d.VoiceNote
		}
	}()
}

func (d *Desktop) hangupVoiceCallAsync() {
	d.mu.Lock()
	sock := d.sockPath
	d.VoiceCallState = "IDLE"
	d.VoiceNote = "CALL ENDED"
	d.DMNote = "CALL ENDED"
	d.mu.Unlock()
	go func() {
		_, _ = bridgeRequest(sock, map[string]any{"cmd": "voice_hangup"})
	}()
}

func (d *Desktop) toggleVoiceMuteAsync() {
	d.mu.Lock()
	sock := d.sockPath
	nextMute := !d.VoiceCallMuted
	d.VoiceCallMuted = nextMute
	d.mu.Unlock()
	go func() {
		_, _ = bridgeRequest(sock, map[string]any{
			"cmd":   "voice_mute",
			"muted": nextMute,
		})
	}()
}

func (d *Desktop) cycleVoiceSeconds() {
	steps := []int{5, 8, 15}
	cur := d.VoiceSeconds
	if cur <= 0 {
		cur = 8
	}
	next := steps[0]
	for i, v := range steps {
		if v == cur {
			next = steps[(i+1)%len(steps)]
			break
		}
	}
	d.VoiceSeconds = next
	d.VoiceNote = fmt.Sprintf("VOX duration set to %ds", next)
}

func (d *Desktop) recordAndSendVoiceAsync(destHash, alias string) {
	d.mu.Lock()
	if d.VoiceRecording {
		d.mu.Unlock()
		return
	}
	target := strings.TrimSpace(destHash)
	if target == "" {
		target = strings.TrimSpace(d.TransferDest)
	}
	if target == "" {
		target = strings.TrimSpace(d.ComposeTo)
	}
	if target == "" {
		d.VoiceNote = "ERR: select a contact in ADR or click TO CONTACT in XFR first"
		d.mu.Unlock()
		return
	}
	label := strings.TrimSpace(alias)
	if label == "" {
		for _, c := range d.Contacts {
			ch := strings.ToLower(strings.TrimSpace(c.DestHash))
			cln := strings.ToLower(target)
			if ch != "" && (ch == cln || strings.HasPrefix(ch, cln) || strings.HasPrefix(cln, ch)) && c.Alias != "" {
				label = c.Alias
				break
			}
		}
		if label == "" {
			if len(target) > 12 {
				label = target[:12] + "..."
			} else {
				label = target
			}
		}
	}
	VoiceSeconds := d.VoiceSeconds
	if VoiceSeconds <= 0 {
		VoiceSeconds = 8
	}
	sock := d.sockPath
	d.TransferDest = target
	d.VoiceRecording = true
	d.VoiceNote = fmt.Sprintf("RECORDING %ds voice memo for %s...", VoiceSeconds, label)
	d.TransferNote = fmt.Sprintf("PTT VOX -> recording %ds for %s...", VoiceSeconds, label)
	d.mu.Unlock()

	go func() {
		d.log.Logf("INFO", "vox: starting %ds recording for %s (%s)", VoiceSeconds, label, target)
		d.mu.Lock()
		audioDev := d.AudioDevice
		d.mu.Unlock()
		recResp, recErr := bridgeRequestWithTimeout(sock, map[string]any{
			"cmd":          "record_voice",
			"seconds":      VoiceSeconds,
			"audio_device": audioDev,
		}, time.Duration(VoiceSeconds+8)*time.Second)
		if recErr != nil || !recResp.OK || len(recResp.Lines) == 0 || recResp.Lines[0] == "" {
			d.mu.Lock()
			d.VoiceRecording = false
			if recErr != nil {
				d.VoiceNote = "ERR: voice capture (" + recErr.Error() + ")"
			} else {
				d.VoiceNote = "ERR: " + recResp.Note
			}
			d.TransferNote = d.VoiceNote
			d.mu.Unlock()
			d.log.Logf("WARN", "vox: recording failed for %s: err=%v note=%q", label, recErr, recResp.Note)
			return
		}
		voxPath := recResp.Lines[0]
		d.mu.Lock()
		d.LastVoicePath = voxPath
		d.TransferPath = voxPath
		d.VoiceNote = "SENDING voice memo to " + label + "..."
		d.TransferNote = "TRANSMITTING voice memo -> " + label + "..."
		d.mu.Unlock()
		d.log.Logf("INFO", "vox: recorded %s, sending via send_file to %s", voxPath, target)

		sendResp, sendErr := bridgeRequestWithTimeout(sock, map[string]any{
			"cmd":  "send_file",
			"dest": target,
			"path": voxPath,
		}, 12000*time.Millisecond)
		d.mu.Lock()
		defer d.mu.Unlock()
		d.VoiceRecording = false
		if sendErr != nil {
			d.VoiceNote = "SAVED locally (send err: " + sendErr.Error() + ")"
			d.TransferNote = d.VoiceNote
			d.log.Logf("WARN", "vox: send_file failed for %s: %v", label, sendErr)
			return
		}
		if sendResp.OK {
			d.VoiceNote = "SENT VOX -> " + label + " (" + sendResp.Note + ")"
			d.TransferNote = d.VoiceNote
			d.PendingDeliveryChime = true
			d.log.Logf("INFO", "vox: sent to %s (%s)", label, sendResp.Note)
		} else {
			d.VoiceNote = "SAVED locally (send err: " + sendResp.Err + ")"
			d.TransferNote = d.VoiceNote
			d.log.Logf("WARN", "vox: send_file rejected for %s: %s", label, sendResp.Err)
		}
	}()
}

func (d *Desktop) recordVoiceMemoAsync() {
	d.mu.Lock()
	if d.VoiceRecording {
		d.mu.Unlock()
		return
	}
	secs := d.VoiceSeconds
	if secs <= 0 {
		secs = 8
	}
	sock := d.sockPath
	d.VoiceRecording = true
	d.VoiceNote = fmt.Sprintf("RECORDING %ds mono Opus voice memo...", secs)
	d.mu.Unlock()

	go func() {
		d.mu.Lock()
		audioDev := d.AudioDevice
		d.mu.Unlock()
		resp, err := bridgeRequestWithTimeout(sock, map[string]any{
			"cmd":          "record_voice",
			"seconds":      secs,
			"audio_device": audioDev,
		}, time.Duration(secs+8)*time.Second)
		d.mu.Lock()
		defer d.mu.Unlock()
		d.VoiceRecording = false
		if err != nil {
			d.VoiceNote = "ERR: bridge offline (" + err.Error() + ")"
			return
		}
		if len(resp.Lines) > 0 && resp.Lines[0] != "" {
			d.LastVoicePath = resp.Lines[0]
			d.TransferPath = resp.Lines[0]
		}
		if resp.OK {
			d.VoiceNote = "VOICE: " + resp.Note
		} else {
			d.VoiceNote = "ERR: " + resp.Note
		}
	}()
}

func (d *Desktop) toggleMicronHostAsync() {
	d.mu.Lock()
	next := !d.MicronHostEnabled
	d.MicronHostEnabled = next
	sock := d.sockPath
	d.MicronStatus = "UPDATING Micron host..."
	d.mu.Unlock()

	d.saveConfig()
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":     "set_micron_host",
			"enabled": next,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.MicronStatus = "HOST ERR: bridge offline"
			return
		}
		if resp.OK {
			d.MicronStatus = resp.Note
		} else {
			d.MicronStatus = "HOST ERR: " + resp.Err
		}
	}()
}

func parseMicronHexColor(code string, fallback rl.Color) rl.Color {
	if len(code) != 3 {
		return fallback
	}
	hexNib := func(b byte) (uint8, bool) {
		switch {
		case b >= '0' && b <= '9':
			return (b - '0') * 17, true
		case b >= 'a' && b <= 'f':
			return (b - 'a' + 10) * 17, true
		case b >= 'A' && b <= 'F':
			return (b - 'A' + 10) * 17, true
		default:
			return 0, false
		}
	}
	r, ok1 := hexNib(code[0])
	g, ok2 := hexNib(code[1])
	b, ok3 := hexNib(code[2])
	if !ok1 || !ok2 || !ok3 {
		return fallback
	}
	return rl.NewColor(r, g, b, 255)
}

func drawMicronFormattedLine(raw string, x, y int32, maxWidth float32, defaultCol rl.Color) {
	cleanRaw := sanitizeArtForRaylib(raw)
	trimmed := strings.TrimSpace(cleanRaw)
	if trimmed == "---" || trimmed == "===" || strings.HasPrefix(trimmed, "====") || strings.HasPrefix(trimmed, "----") || strings.HasPrefix(trimmed, "____") {
		rl.DrawLine(x, y+6, x+int32(maxWidth)-4, y+6, ColDim)
		return
	}

	indent := int32(0)
	fontSize := int32(12)
	baseCol := defaultCol
	text := cleanRaw
	centered := false

	if strings.HasPrefix(trimmed, "`=") {
		centered = true
		text = strings.TrimPrefix(strings.TrimSpace(text), "`=")
	}

	switch {
	case strings.HasPrefix(strings.TrimSpace(text), ">>> "):
		text = strings.TrimPrefix(strings.TrimSpace(text), ">>> ")
		fontSize = 13
		baseCol = ColAmber
	case strings.HasPrefix(strings.TrimSpace(text), ">> "):
		text = strings.TrimPrefix(strings.TrimSpace(text), ">> ")
		indent = 8
		baseCol = ColAmber
	case strings.HasPrefix(strings.TrimSpace(text), "> "):
		text = strings.TrimPrefix(strings.TrimSpace(text), "> ")
		indent = 14
		baseCol = ColPhosphor
	}

	// Strip Micron link label brackets `[Label]:/path` -> `Label :/path` for cleaner reading
	if idx := strings.Index(text, "]:/"); idx > 0 {
		openB := strings.LastIndex(text[:idx], "[")
		if openB >= 0 {
			lbl := text[openB+1 : idx]
			rest := text[idx+1:]
			text = text[:openB] + lbl + " " + rest
		}
	}

	type styledSeg struct {
		txt string
		col rl.Color
		bg  *rl.Color
		bld bool
	}

	var segs []styledSeg
	curCol := baseCol
	var curBg *rl.Color
	bold := false
	var seg strings.Builder

	flush := func() {
		if seg.Len() == 0 {
			return
		}
		var bgCopy *rl.Color
		if curBg != nil {
			c := *curBg
			bgCopy = &c
		}
		segs = append(segs, styledSeg{
			txt: seg.String(),
			col: curCol,
			bg:  bgCopy,
			bld: bold,
		})
		seg.Reset()
	}

	for i := 0; i < len(text); i++ {
		if text[i] == '`' {
			// Foreground `Fxxx`
			if i+5 < len(text) && (text[i+1] == 'F' || text[i+1] == 'f') && text[i+5] == '`' {
				flush()
				curCol = parseMicronHexColor(text[i+2:i+5], ColAmber)
				i += 5
				continue
			}
			// Background `Bxxx`
			if i+5 < len(text) && (text[i+1] == 'B' || text[i+1] == 'b') && text[i+5] == '`' {
				flush()
				bgc := parseMicronHexColor(text[i+2:i+5], ColTitleAct)
				curBg = &bgc
				i += 5
				continue
			}
			// Reset foreground/color `f` or `c`
			if i+2 < len(text) && (text[i+1] == 'f' || text[i+1] == 'F' || text[i+1] == 'c' || text[i+1] == 'C') && text[i+2] == '`' {
				flush()
				curCol = baseCol
				curBg = nil
				bold = false
				i += 2
				continue
			}
			// Bold/accent toggle `!`
			if i+1 < len(text) && text[i+1] == '!' {
				flush()
				bold = !bold
				if bold {
					curCol = ColAmber
				} else {
					curCol = baseCol
				}
				i++
				continue
			}
		}
		seg.WriteByte(text[i])
	}
	flush()

	totalW := int32(0)
	for _, s := range segs {
		totalW += rl.MeasureText(s.txt, fontSize)
	}

	curX := float32(x + indent)
	if centered && float32(totalW) < maxWidth {
		curX = float32(x) + (maxWidth-float32(totalW))*0.5
	}
	limitX := float32(x) + maxWidth

	for _, s := range segs {
		avail := limitX - curX
		if avail <= 8 {
			break
		}
		piece := fitTextToWidth(s.txt, fontSize, avail)
		if piece != "" {
			pw := rl.MeasureText(piece, fontSize)
			if s.bg != nil {
				rl.DrawRectangle(int32(curX)-1, y-1, pw+2, fontSize+2, *s.bg)
			}
			rl.DrawText(piece, int32(curX), y, fontSize, s.col)
			if s.bld {
				rl.DrawText(piece, int32(curX)+1, y, fontSize, s.col)
			}
			curX += float32(pw)
		}
	}
}
