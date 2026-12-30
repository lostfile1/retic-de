package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type LXMFMessage struct {
	ID             string `json:"id"`
	From           string `json:"from"`
	DestHash       string `json:"dest_hash"`
	Timestamp      string `json:"timestamp"`
	Subject        string `json:"subject"`
	Body           string `json:"body"`
	Verified       bool   `json:"verified"`
	DeliveryState  string `json:"delivery_state"`
	AttachmentPath string `json:"attachment_path"`
}

type DMMessage struct {
	ID             string `json:"id"`
	TS             string `json:"ts"`
	Sender         string `json:"sender"`
	Body           string `json:"body"`
	Outgoing       bool   `json:"outgoing"`
	Status         string `json:"status"`
	AttachmentPath string `json:"attachment_path,omitempty"`
}

type LXMFReceipt struct {
	ID     string `json:"id"`
	TS     string `json:"ts"`
	Dest   string `json:"dest"`
	Status string `json:"status"`
}

func (d *Desktop) syncPropagationNodeAsync() {
	d.mu.Lock()
	node := strings.TrimSpace(d.PropagationNode)
	sock := d.sockPath
	d.mu.Unlock()

	if node == "" {
		d.ComposeNote = "ERR: set propagation_node hash first ([PROP])"
		return
	}
	d.ComposeNote = "SYNCING LXMF with propagation node..."
	go func() {
		_, _ = bridgeRequest(sock, map[string]any{"cmd": "set_propagation", "node": node})
		resp, err := bridgeRequest(sock, map[string]any{"cmd": "sync_propagation", "node": node})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.ComposeNote = "ERR: bridge offline (" + err.Error() + ")"
			return
		}
		if resp.OK {
			d.ComposeNote = "PROP SYNC: " + resp.Note
		} else {
			d.ComposeNote = "ERR: " + resp.Err
		}
	}()
}

func (d *Desktop) exportSelectedLXMFURI() {
	d.mu.Lock()
	if d.SelectedMsg < 0 || d.SelectedMsg >= len(d.Messages) {
		d.mu.Unlock()
		d.ComposeNote = "ERR: select a message first"
		return
	}
	m := d.Messages[d.SelectedMsg]
	d.mu.Unlock()

	cleanDest := strings.Trim(strings.TrimSpace(m.DestHash), "<>")
	uri := fmt.Sprintf("lxmf://%s?title=%s&body=%s",
		cleanDest,
		strings.ReplaceAll(m.Subject, " ", "%20"),
		strings.ReplaceAll(m.Body, " ", "%20"),
	)
	tool := copyToSystemClipboard(uri)
	d.openQRModal("LXMF DISPATCH URI QR", uri)
	if tool != "" {
		d.ComposeNote = fmt.Sprintf("COPIED URI (%s): %s", tool, uri)
	} else {
		d.ComposeNote = "URI: " + uri
	}
}

// Compact Zero-Dependency QR Code Matrix Generator (Byte mode, ECC Level L, Versions 1..6)
func generateQRMatrix(data string) [][]bool {
	raw := []byte(data)
	if len(raw) == 0 {
		return nil
	}
	if len(raw) > 134 {
		raw = raw[:134]
	}
	// Version capacities (Byte mode, ECC L): V1=17, V2=32, V3=53, V4=78, V5=106, V6=134
	type verSpec struct {
		ver      int
		size     int
		dataCW   int
		eccCW    int
		alignPos int
	}
	specs := []verSpec{
		{1, 21, 19, 7, 0},
		{2, 25, 34, 10, 18},
		{3, 29, 55, 15, 22},
		{4, 33, 80, 20, 26},
		{5, 37, 108, 26, 30},
		{6, 41, 136, 18, 34}, // 2 blocks of (68 data, 18 ecc) -> handled via single block fallback up to V5, cap V5=106B for clean single-block RS
	}
	if len(raw) > 106 {
		raw = raw[:106]
	}
	sp := specs[0]
	for _, s := range specs[:5] {
		if len(raw)+2 <= s.dataCW {
			sp = s
			break
		}
	}

	// Build bit stream: Mode 0100 (Byte), 8-bit length, payload, terminator, pad bytes 0xEC/0x11
	var bits []int
	pushBits := func(val, n int) {
		for i := n - 1; i >= 0; i-- {
			bits = append(bits, (val>>i)&1)
		}
	}
	pushBits(0x4, 4)
	pushBits(len(raw), 8)
	for _, b := range raw {
		pushBits(int(b), 8)
	}
	totalBits := sp.dataCW * 8
	for i := 0; i < 4 && len(bits) < totalBits; i++ {
		bits = append(bits, 0)
	}
	for len(bits)%8 != 0 {
		bits = append(bits, 0)
	}
	padBytes := []int{0xEC, 0x11}
	pIdx := 0
	for len(bits) < totalBits {
		pushBits(padBytes[pIdx%2], 8)
		pIdx++
	}
	dataBytes := make([]byte, sp.dataCW)
	for i := 0; i < sp.dataCW; i++ {
		var v byte
		for b := 0; b < 8; b++ {
			v = (v << 1) | byte(bits[i*8+b])
		}
		dataBytes[i] = v
	}

	// GF(256) Reed-Solomon ECC generator
	var expTbl [512]int
	var logTbl [256]int
	x := 1
	for i := 0; i < 255; i++ {
		expTbl[i] = x
		logTbl[x] = i
		x <<= 1
		if x >= 256 {
			x ^= 0x11D
		}
	}
	for i := 255; i < 512; i++ {
		expTbl[i] = expTbl[i-255]
	}
	gfMul := func(a, b int) int {
		if a == 0 || b == 0 {
			return 0
		}
		return expTbl[logTbl[a]+logTbl[b]]
	}
	gen := []int{1}
	for i := 0; i < sp.eccCW; i++ {
		next := make([]int, len(gen)+1)
		for j := range gen {
			next[j] ^= gen[j]
			next[j+1] ^= gfMul(gen[j], expTbl[i])
		}
		gen = next
	}
	rem := make([]int, sp.eccCW)
	for _, db := range dataBytes {
		factor := int(db) ^ rem[0]
		copy(rem, rem[1:])
		rem[sp.eccCW-1] = 0
		for j := 0; j < sp.eccCW; j++ {
			rem[j] ^= gfMul(gen[j+1], factor)
		}
	}
	codewords := append([]byte{}, dataBytes...)
	for _, r := range rem {
		codewords = append(codewords, byte(r))
	}

	n := sp.size
	mat := make([][]bool, n)
	funcMask := make([][]bool, n)
	for r := 0; r < n; r++ {
		mat[r] = make([]bool, n)
		funcMask[r] = make([]bool, n)
	}
	setFunc := func(r, c int, dark bool) {
		if r >= 0 && r < n && c >= 0 && c < n {
			mat[r][c] = dark
			funcMask[r][c] = true
		}
	}
	drawFinder := func(r0, c0 int) {
		for dr := -1; dr <= 7; dr++ {
			for dc := -1; dc <= 7; dc++ {
				dark := false
				if dr >= 0 && dr <= 6 && dc >= 0 && dc <= 6 {
					if dr == 0 || dr == 6 || dc == 0 || dc == 6 || (dr >= 2 && dr <= 4 && dc >= 2 && dc <= 4) {
						dark = true
					}
				}
				setFunc(r0+dr, c0+dc, dark)
			}
		}
	}
	drawFinder(0, 0)
	drawFinder(0, n-7)
	drawFinder(n-7, 0)

	if sp.alignPos > 0 {
		ap := sp.alignPos
		for dr := -2; dr <= 2; dr++ {
			for dc := -2; dc <= 2; dc++ {
				dark := dr == -2 || dr == 2 || dc == -2 || dc == 2 || (dr == 0 && dc == 0)
				setFunc(ap+dr, ap+dc, dark)
			}
		}
	}
	for i := 8; i < n-8; i++ {
		setFunc(6, i, i%2 == 0)
		setFunc(i, 6, i%2 == 0)
	}
	// Reserve format info cells & dark module
	for i := 0; i <= 8; i++ {
		if !funcMask[8][i] {
			setFunc(8, i, false)
		}
		if !funcMask[i][8] {
			setFunc(i, 8, false)
		}
	}
	for i := 0; i < 8; i++ {
		setFunc(8, n-1-i, false)
		setFunc(n-1-i, 8, false)
	}
	setFunc(n-8, 8, true)

	// Zig-zag data placement with Mask 0 ((r+c)%2 == 0)
	var allBits []int
	for _, cw := range codewords {
		for b := 7; b >= 0; b-- {
			allBits = append(allBits, int((cw>>b)&1))
		}
	}
	bitIdx := 0
	up := true
	for right := n - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for step := 0; step < n; step++ {
			r := n - 1 - step
			if !up {
				r = step
			}
			for dx := 0; dx < 2; dx++ {
				c := right - dx
				if funcMask[r][c] {
					continue
				}
				bit := false
				if bitIdx < len(allBits) {
					bit = allBits[bitIdx] == 1
					bitIdx++
				}
				if (r+c)%2 == 0 {
					bit = !bit
				}
				mat[r][c] = bit
			}
		}
		up = !up
	}

	// Format bits for ECC Level L (01) + Mask 0 (000) -> 0x77C4
	fmtBits := 0x77C4
	for i := 0; i <= 5; i++ {
		mat[8][i] = ((fmtBits >> i) & 1) == 1
	}
	mat[8][7] = ((fmtBits >> 6) & 1) == 1
	mat[8][8] = ((fmtBits >> 7) & 1) == 1
	mat[7][8] = ((fmtBits >> 8) & 1) == 1
	for i := 9; i < 15; i++ {
		mat[14-i][8] = ((fmtBits >> i) & 1) == 1
	}
	for i := 0; i < 8; i++ {
		mat[8][n-1-i] = ((fmtBits >> i) & 1) == 1
	}
	for i := 8; i < 15; i++ {
		mat[n-15+i][8] = ((fmtBits >> i) & 1) == 1
	}
	return mat
}

func (d *Desktop) openQRModal(title, data string) {
	d.mu.Lock()
	d.QRModalTitle = title
	d.QRModalData = data
	d.mu.Unlock()
	d.log.Logf("INFO", "opened QR modal: title=%q len=%d", title, len(data))
}

func (d *Desktop) retryOutboxAsync() {
	d.mu.Lock()
	sock := d.sockPath
	d.ComposeNote = "RETRYING queued outbox dispatches..."
	d.mu.Unlock()
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{"cmd": "retry_outbox"})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.ComposeNote = "ERR: bridge offline (" + err.Error() + ")"
			return
		}
		if resp.OK {
			d.ComposeNote = "OUTBOX: " + resp.Note
		} else {
			d.ComposeNote = "ERR: " + resp.Err
		}
	}()
}

func defaultDMThreadsPath() string {
	if envPath := os.Getenv("RETIC_DM_THREADS_FILE"); envPath != "" {
		return envPath
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		return filepath.Join(home, ".local", "share", "retic-de", "history", "dm_threads.json")
	}
	return "dm_threads.json"
}

func loadDMThreadsFromDisk(path string, log *Logger) map[string][]DMMessage {
	out := make(map[string][]DMMessage)
	if path == "" {
		return out
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Logf("WARN", "could not read dm threads %s: %v", path, err)
		}
		return out
	}
	var parsed map[string][]DMMessage
	if jerr := json.Unmarshal(raw, &parsed); jerr != nil {
		log.Logf("WARN", "could not parse dm threads %s: %v", path, jerr)
		return out
	}
	for k, thr := range parsed {
		key := strings.ToLower(strings.Trim(strings.TrimSpace(k), "<>"))
		if key == "" || len(thr) == 0 {
			continue
		}
		if len(thr) > 80 {
			thr = thr[len(thr)-80:]
		}
		out[key] = thr
	}
	log.Logf("INFO", "loaded %d DM threads from %s", len(out), path)
	return out
}

// dmSaveMu serialises DM history writes so overlapping saves cannot interleave
// or let an older snapshot overwrite a newer one.
var dmSaveMu sync.Mutex

// saveDMThreadsAsync persists DM history in the background. It never touches
// d.mu on the calling goroutine, so it is safe to call with d.mu held.
func (d *Desktop) saveDMThreadsAsync() {
	if d == nil {
		return
	}
	go d.saveDMThreads()
}

// saveDMThreads persists DM history and returns once it is on disk.
// Must not be called with d.mu held.
func (d *Desktop) saveDMThreads() {
	if d == nil {
		return
	}
	dmSaveMu.Lock()
	defer dmSaveMu.Unlock()
	d.mu.Lock()
	fp := d.dmThreadsPath
	if fp == "" {
		fp = defaultDMThreadsPath()
		d.dmThreadsPath = fp
	}
	snap := make(map[string][]DMMessage, len(d.DMThreads))
	for k, thr := range d.DMThreads {
		if len(thr) > 80 {
			thr = thr[len(thr)-80:]
		}
		cp := make([]DMMessage, len(thr))
		copy(cp, thr)
		snap[strings.ToLower(k)] = cp
	}
	d.mu.Unlock()

	if dir := filepath.Dir(fp); dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o700)
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		d.log.Logf("WARN", "marshal dm threads error: %v", err)
		return
	}
	if werr := writeFileAtomic(fp, raw, 0o600); werr != nil {
		d.log.Logf("WARN", "write dm threads error (%s): %v", fp, werr)
	}
}

func dmThreadContainsID(thread []DMMessage, id string) bool {
	for _, m := range thread {
		if m.ID == id {
			return true
		}
	}
	return false
}

func (d *Desktop) canonicalDMKeyLocked(destHash string) string {
	clean := strings.ToLower(strings.Trim(strings.TrimSpace(destHash), "<>"))
	if clean == "" {
		return ""
	}
	for _, c := range d.Contacts {
		ch := strings.ToLower(strings.TrimSpace(c.DestHash))
		if ch != "" && (ch == clean || strings.HasPrefix(ch, clean) || strings.HasPrefix(clean, ch)) {
			return ch
		}
	}
	return clean
}

func (d *Desktop) seedDMThreadFromMessagesLocked(peerKey string, alias string) {
	if peerKey == "" {
		return
	}
	if len(d.DMThreads[peerKey]) > 0 {
		return
	}
	var seeded []DMMessage
	for i := len(d.Messages) - 1; i >= 0; i-- {
		m := d.Messages[i]
		if !strings.HasPrefix(m.Subject, "DM from ") {
			continue
		}
		mh := strings.ToLower(strings.Trim(strings.TrimSpace(m.DestHash), "<>"))
		if mh == "" {
			continue
		}
		if mh == peerKey || strings.HasPrefix(mh, peerKey) || strings.HasPrefix(peerKey, mh) {
			out := strings.HasPrefix(m.From, "OUT ->") || strings.HasPrefix(m.From, "DM ->")
			snd := alias
			if out {
				snd = strings.TrimSpace(d.UserName)
				if snd == "" {
					snd = "me"
				}
			}
			ts := m.Timestamp
			if len(ts) > 5 {
				ts = ts[len(ts)-5:]
			}
			seeded = append(seeded, DMMessage{
				ID:       m.ID,
				TS:       ts,
				Sender:   snd,
				Body:     m.Body,
				Outgoing: out,
				Status:   m.DeliveryState,
			})
		}
	}
	if len(seeded) > 0 {
		d.DMThreads[peerKey] = seeded
	}
}

func (d *Desktop) sendDirectChatMessage() {
	d.mu.Lock()
	dest := strings.ToLower(strings.Trim(strings.TrimSpace(d.DMTargetHash), "<>"))
	body := strings.TrimSpace(d.DMInput)
	alias := strings.TrimSpace(d.DMTargetAlias)
	callsign := strings.TrimSpace(d.UserName)
	sock := d.sockPath
	if callsign == "" {
		callsign = "OPERATOR"
	}
	if dest == "" || body == "" {
		d.DMNote = "ERR: pick a contact ([PEER]) & type a message"
		d.mu.Unlock()
		return
	}
	if alias == "" {
		for _, c := range d.Contacts {
			if strings.EqualFold(c.DestHash, dest) {
				alias = c.Alias
				break
			}
		}
		if alias == "" {
			if len(dest) > 12 {
				alias = dest[:12] + "..."
			} else {
				alias = dest
			}
		}
	}
	d.DMInput = ""
	key := d.canonicalDMKeyLocked(dest)
	msgID := fmt.Sprintf("dm-%d", time.Now().UnixMilli()%1000000)
	if d.DMThreads == nil {
		d.DMThreads = make(map[string][]DMMessage)
	}
	d.DMThreads[key] = append(d.DMThreads[key], DMMessage{
		ID:       msgID,
		TS:       time.Now().Format("15:04"),
		Sender:   callsign,
		Body:     body,
		Outgoing: true,
		Status:   "SENDING",
	})
	if len(d.DMThreads[key]) > 80 {
		d.DMThreads[key] = d.DMThreads[key][len(d.DMThreads[key])-80:]
	}
	d.DMNote = "SENDING -> " + alias + "..."
	d.saveDMThreadsAsync()
	d.mu.Unlock()

	subj := fmt.Sprintf("DM from %s", callsign)
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":      "send_lxmf",
			"msg_id":   msgID,
			"dest":     dest,
			"subject":  subj,
			"body":     body,
			"via_prop": d.ViaProp,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		st := "QUEUED"
		if err != nil {
			st = "OFFLINE"
			d.DMNote = "ERR: bridge offline (" + err.Error() + ")"
		} else if !resp.OK {
			if resp.Err == "path_requested" {
				st = "WAIT_PATH"
				d.DMNote = "PATH REQUESTED; auto-retrying for " + alias
			} else {
				st = "ERR"
				d.DMNote = "ERR: " + resp.Err
			}
		} else {
			d.DMNote = "SENT -> " + alias
		}
		thr := d.DMThreads[key]
		for i := range thr {
			if thr[i].ID == msgID {
				thr[i].Status = st
			}
		}
		d.DMThreads[key] = thr
		d.saveDMThreadsAsync()
	}()
}

func (d *Desktop) sendLXMFDispatch() {
	dest := strings.TrimSpace(d.ComposeTo)
	subj := strings.TrimSpace(d.ComposeSubj)
	body := strings.TrimSpace(d.ComposeBody)
	if dest == "" || body == "" {
		d.ComposeNote = "ERR: destination hash and message body are required"
		return
	}
	msgID := fmt.Sprintf("tx-%d", time.Now().UnixMilli()%1000000)
	resp, err := bridgeRequest(d.sockPath, map[string]any{
		"cmd":      "send_lxmf",
		"msg_id":   msgID,
		"dest":     dest,
		"subject":  subj,
		"body":     body,
		"via_prop": d.ViaProp,
	})
	if err != nil {
		d.ComposeNote = "ERR: bridge offline (" + err.Error() + ")"
		d.log.Logf("WARN", "send_lxmf bridge error: %v", err)
		return
	}
	if !resp.OK {
		if resp.Err == "path_requested" {
			d.ComposeNote = "PATH REQUESTED over RNS; retry send once announce returns"
		} else {
			d.ComposeNote = "ERR: " + resp.Err
		}
		d.log.Logf("WARN", "send_lxmf rejected: %s", resp.Err)
		return
	}
	d.mu.Lock()
	d.Messages = append([]LXMFMessage{{
		ID:            msgID,
		From:          "OUT -> " + dest,
		DestHash:      dest,
		Timestamp:     time.Now().Format("2006-01-02 15:04"),
		Subject:       subj,
		Body:          body,
		Verified:      true,
		DeliveryState: "QUEUED",
	}}, d.Messages...)
	if len(d.Messages) > 40 {
		d.Messages = d.Messages[:40]
	}
	d.SelectedMsg = 0
	d.mu.Unlock()
	d.log.Logf("INFO", "queued outbound LXMF [%s] to %s (subject=%q)", msgID, dest, subj)
	d.ComposeNote = fmt.Sprintf("QUEUED [%s] -> %s", msgID, dest)
	d.ComposeBody = ""
}

func (d *Desktop) deleteSelectedLXMFMessage() {
	d.mu.Lock()
	idx := d.SelectedMsg
	if idx < 0 || idx >= len(d.Messages) {
		d.mu.Unlock()
		d.ComposeNote = "ERR: select a message first"
		return
	}
	removed := d.Messages[idx]
	d.Messages = append(d.Messages[:idx], d.Messages[idx+1:]...)
	if len(d.Messages) == 0 {
		d.SelectedMsg = -1
	} else if d.SelectedMsg >= len(d.Messages) {
		d.SelectedMsg = len(d.Messages) - 1
	}
	sock := d.sockPath
	d.mu.Unlock()

	subj := removed.Subject
	if subj == "" {
		subj = "(no subject)"
	}
	d.ComposeNote = "DELETED message: " + subj
	d.log.Logf("INFO", "deleted LXMF message id=%s subject=%q", removed.ID, removed.Subject)

	if removed.ID != "" {
		go func(msgID string) {
			_, _ = bridgeRequest(sock, map[string]any{
				"cmd":    "delete_msg",
				"msg_id": msgID,
			})
		}(removed.ID)
	}
}
