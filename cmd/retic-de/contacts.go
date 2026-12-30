package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func (d *Desktop) probeContactAsync(destHash, alias string) {
	clean := strings.Trim(strings.TrimSpace(destHash), "<>")
	if clean == "" {
		d.ContactProbeOut = "ERR: select a contact first"
		return
	}
	label := alias
	if label == "" {
		label = clean
	}
	d.mu.Lock()
	d.ContactProbeOut = fmt.Sprintf("PROBING %s via rnpath...", label)
	d.mu.Unlock()

	go func() {
		start := time.Now()
		out, err := exec.Command("rnpath", clean).CombinedOutput()
		elapsed := time.Since(start).Round(time.Millisecond)
		txt := strings.TrimSpace(string(out))
		lines := strings.Split(txt, "\n")
		summary := ""
		for _, ln := range lines {
			ln = strings.TrimSpace(ln)
			if ln != "" {
				summary = ln
			}
		}
		if summary == "" {
			if err != nil {
				summary = "no path (" + err.Error() + ")"
			} else {
				summary = "path active"
			}
		}
		d.mu.Lock()
		d.ContactProbeOut = fmt.Sprintf("PING %s (%s): %s", label, elapsed, summary)
		d.mu.Unlock()
		d.log.Logf("INFO", "contact probe %s (%s): %s", label, clean, summary)
	}()
}

// shellTrustedHashes returns the addresses of the contacts that were explicitly
// granted remote-shell access. Being a saved contact is not enough.
func shellTrustedHashes(contacts []Contact) []string {
	allowed := []string{}
	for _, c := range contacts {
		if !c.Shell {
			continue
		}
		h := strings.ToLower(strings.Trim(strings.TrimSpace(c.DestHash), "<>"))
		if h != "" {
			allowed = append(allowed, h)
		}
	}
	return allowed
}

// toggleContactRight flips one per-contact setting ("shell", "priority" or
// "mute") on the selected contact and saves. Granting shell access takes two
// presses; taking it away is immediate.
func (d *Desktop) toggleContactRight(right string) {
	d.mu.Lock()
	idx := d.SelectedContact
	if idx < 0 || idx >= len(d.Contacts) {
		d.mu.Unlock()
		d.ContactNote = "SELECT a contact first"
		return
	}
	c := &d.Contacts[idx]
	alias := c.Alias
	note := ""
	save := true
	switch right {
	case "shell":
		key := "shell|" + strings.ToLower(c.DestHash)
		switch {
		case c.Shell:
			c.Shell = false
			note = "SHELL ACCESS REVOKED for " + alias
		case len(strings.Trim(strings.TrimSpace(c.DestHash), "<>")) != 32:
			save = false
			note = "ERR: shell access needs the contact's full 32-character address"
		case d.contactConfirmKey != key || time.Now().After(d.contactConfirmUntil):
			d.contactConfirmKey = key
			d.contactConfirmUntil = time.Now().Add(8 * time.Second)
			save = false
			note = "PRESS SHELL AGAIN to let " + alias + " run commands on this machine as you (while RNSH HOST is on)"
		default:
			c.Shell = true
			d.contactConfirmKey = ""
			note = "SHELL ACCESS GRANTED to " + alias
			if !d.RNSHHostEnabled {
				note += " (takes effect when HOST:ON in TTY)"
			}
		}
	case "priority":
		c.Priority = !c.Priority
		if c.Priority {
			c.Mute = false
			note = "PRIORITY ON for " + alias + " (their mail always alerts)"
		} else {
			note = "PRIORITY OFF for " + alias
		}
	case "mute":
		c.Mute = !c.Mute
		if c.Mute {
			c.Priority = false
			note = "MUTED " + alias + " (no sound for their mail)"
		} else {
			note = "UNMUTED " + alias
		}
	default:
		save = false
	}
	d.mu.Unlock()
	d.ContactNote = note
	if save {
		d.saveContacts()
	}
}

func (d *Desktop) cycleContactForTransfer() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.Contacts) == 0 {
		d.TransferNote = "NO SAVED CONTACTS (add peers in ADR)"
		return
	}
	d.TransferContactIdx = (d.TransferContactIdx + 1) % len(d.Contacts)
	c := d.Contacts[d.TransferContactIdx]
	d.TransferDest = c.DestHash
	d.TransferNote = fmt.Sprintf("TARGET %d/%d -> %s (%s)", d.TransferContactIdx+1, len(d.Contacts), c.Alias, c.DestHash[:12]+"...")
}

func (d *Desktop) shareOwnIDWithContactAsync(targetHash, alias string) {
	d.mu.Lock()
	lxmfHex := strings.TrimSpace(d.LocalLXMFHash)
	sock := d.sockPath
	callsign := strings.TrimSpace(d.UserName)
	d.mu.Unlock()
	if callsign == "" {
		callsign = "OPERATOR"
	}
	if lxmfHex == "" {
		if resp, err := bridgeRequest(sock, map[string]any{"cmd": "get_identity"}); err == nil && resp.OK && resp.LXMFDest != "" {
			lxmfHex = resp.LXMFDest
			d.mu.Lock()
			d.LocalLXMFHash = lxmfHex
			d.mu.Unlock()
		}
	}
	if lxmfHex == "" {
		d.ContactNote = "ERR: local LXMF identity not ready yet"
		return
	}
	card := fmt.Sprintf("retic-de://%s@%s", callsign, lxmfHex)
	d.ContactNote = "SHARING contact card with " + alias + "..."
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":     "send_lxmf",
			"msg_id":  fmt.Sprintf("id-%d", time.Now().UnixMilli()%1000000),
			"dest":    targetHash,
			"subject": "Contact Card: " + callsign,
			"body":    card,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.ContactNote = "ERR: bridge offline"
			return
		}
		if resp.OK {
			d.ContactNote = "SENT ID CARD -> " + alias
		} else if resp.Err == "path_requested" {
			d.ContactNote = "QUEUED ID CARD -> " + alias + " (waiting path)"
		} else {
			d.ContactNote = "ERR: " + resp.Err
		}
	}()
}

func (d *Desktop) openDirectMessageWithContact(destHash, alias string) {
	cleanDest := strings.ToLower(strings.Trim(strings.TrimSpace(destHash), "<>"))
	if cleanDest == "" {
		return
	}
	lbl := strings.TrimSpace(alias)
	if lbl == "" {
		lbl = d.resolveContactAlias(cleanDest)
	}
	if lbl == "" {
		if len(cleanDest) > 12 {
			lbl = cleanDest[:12] + "..."
		} else {
			lbl = cleanDest
		}
	}
	d.mu.Lock()
	key := d.canonicalDMKeyLocked(cleanDest)
	d.DMTargetHash = key
	d.DMTargetAlias = lbl
	d.DMField = 1
	d.DMNote = "CHAT ROOM -> " + lbl
	for i, c := range d.Contacts {
		if strings.EqualFold(c.DestHash, key) {
			d.DMContactIdx = i
			break
		}
	}
	if d.DMThreads == nil {
		d.DMThreads = make(map[string][]DMMessage)
	}
	d.seedDMThreadFromMessagesLocked(key, lbl)
	d.mu.Unlock()
	for _, pnl := range d.Panels {
		if pnl.ID == PanelDM {
			pnl.ScrollOffset = 0
		}
	}
	d.openPanelByID(PanelDM)
}

func (d *Desktop) cycleDMContact() {
	d.mu.Lock()
	if len(d.Contacts) == 0 {
		d.DMNote = "NO SAVED CONTACTS (add peers in ADR)"
		d.mu.Unlock()
		return
	}
	d.DMContactIdx = (d.DMContactIdx + 1) % len(d.Contacts)
	c := d.Contacts[d.DMContactIdx]
	key := d.canonicalDMKeyLocked(c.DestHash)
	d.DMTargetHash = key
	d.DMTargetAlias = c.Alias
	d.DMField = 1
	d.DMNote = fmt.Sprintf("CONTACT %d/%d -> %s", d.DMContactIdx+1, len(d.Contacts), c.Alias)
	if d.DMThreads == nil {
		d.DMThreads = make(map[string][]DMMessage)
	}
	d.seedDMThreadFromMessagesLocked(key, c.Alias)
	d.mu.Unlock()
}

// Contact is a saved peer. Saving someone is not the same as trusting them:
// the rights a contact gets are set per contact, and all default to off.
type Contact struct {
	Alias    string
	DestHash string
	Note     string
	Mute     bool // no sound for their mail
	Priority bool // their mail always alerts
	Shell    bool // may open a remote shell on this machine while RNSH HOST is on
}

func defaultContactsPath() string {
	if envPath := os.Getenv("RETIC_CONTACTS_FILE"); envPath != "" {
		return envPath
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		return filepath.Join(home, ".config", "retic-de", "contacts.toml")
	}
	return "contacts.toml"
}

// legacySampleHashes are the invented addresses older versions shipped as
// demo contacts, peers and bookmarks.
var legacySampleHashes = map[string]bool{
	"4f91e02c8810ab44c9102e8831fa0911": true,
	"9b12a88140e27c118f09d23a551c04be": true,
	"c031ff09112233445566778899aabbcc": true,
}

func dropLegacySampleContacts(in []Contact) (kept []Contact, removed int) {
	for _, c := range in {
		if legacySampleHashes[strings.ToLower(strings.Trim(strings.TrimSpace(c.DestHash), "<>"))] {
			removed++
			continue
		}
		kept = append(kept, c)
	}
	return kept, removed
}

func dropLegacySampleBookmarks(in []string) (kept []string, removed int) {
	for _, bm := range in {
		dest := strings.ToLower(strings.TrimSpace(strings.SplitN(bm, "|", 2)[0]))
		if legacySampleHashes[dest] {
			removed++
			continue
		}
		kept = append(kept, bm)
	}
	return kept, removed
}

func loadContacts(path string, log *Logger) []Contact {
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Logf("WARN", "could not read contacts %s: %v", path, err)
		}
		return nil
	}
	var list []Contact
	var cur *Contact
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if trimmed == "[[contact]]" {
			if cur != nil && cur.DestHash != "" {
				list = append(list, *cur)
			}
			cur = &Contact{}
			continue
		}
		if cur == nil {
			continue
		}
		eq := strings.Index(trimmed, "=")
		if eq <= 0 {
			continue
		}
		k := strings.TrimSpace(trimmed[:eq])
		v := strings.Trim(strings.TrimSpace(trimmed[eq+1:]), "\"'")
		switch k {
		case "alias", "name":
			cur.Alias = strings.ReplaceAll(v, "?", "")
		case "dest", "dest_hash", "hash":
			cur.DestHash = strings.ToLower(strings.TrimSpace(v))
		case "note":
			cur.Note = strings.ReplaceAll(v, "?", "")
		case "mute":
			cur.Mute = (strings.ToLower(v) == "true" || v == "1")
		case "priority":
			cur.Priority = (strings.ToLower(v) == "true" || v == "1")
		case "trust":
			// trust = "shell" is the only elevated level so far; anything
			// else (or nothing) is an ordinary contact.
			cur.Shell = strings.EqualFold(v, "shell")
		}
	}
	if cur != nil && cur.DestHash != "" {
		list = append(list, *cur)
	}
	log.Logf("INFO", "loaded %d contacts from %s", len(list), path)
	return list
}

func (d *Desktop) saveContacts() {
	if d == nil || d.contactsPath == "" {
		return
	}
	if dir := filepath.Dir(d.contactsPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			d.log.Logf("WARN", "could not create contacts dir %s: %v", dir, err)
			return
		}
	}
	d.mu.Lock()
	snapshot := append([]Contact(nil), d.Contacts...)
	d.mu.Unlock()

	var b strings.Builder
	b.WriteString("# RETIC-DE Trusted Mesh Contacts\n\n")
	for _, c := range snapshot {
		alias := strings.ReplaceAll(c.Alias, "\"", "'")
		dest := strings.ReplaceAll(c.DestHash, "\"", "")
		note := strings.ReplaceAll(c.Note, "\"", "'")
		b.WriteString("[[contact]]\n")
		b.WriteString(fmt.Sprintf("alias = \"%s\"\n", alias))
		b.WriteString(fmt.Sprintf("dest = \"%s\"\n", dest))
		if note != "" {
			b.WriteString(fmt.Sprintf("note = \"%s\"\n", note))
		}
		if c.Mute {
			b.WriteString("mute = true\n")
		}
		if c.Priority {
			b.WriteString("priority = true\n")
		}
		if c.Shell {
			b.WriteString("trust = \"shell\"\n")
		}
		b.WriteString("\n")
	}
	if err := writeFileAtomic(d.contactsPath, []byte(b.String()), 0o600); err != nil {
		d.log.Logf("WARN", "failed to write contacts %s: %v", d.contactsPath, err)
		return
	}
	d.log.Logf("DEBUG", "saved %d contacts to %s", len(snapshot), d.contactsPath)
	// Contacts marked trust = "shell" are the remote-shell allowlist: push
	// every change to the bridge right away so a removed or downgraded
	// contact loses access immediately.
	d.syncRNSHHostStateAsync()
}

func (d *Desktop) resolveContactAlias(destHash string) string {
	clean := strings.ToLower(strings.Trim(strings.TrimSpace(destHash), "<>"))
	if clean == "" {
		return ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, c := range d.Contacts {
		ch := strings.ToLower(strings.TrimSpace(c.DestHash))
		if ch == "" {
			continue
		}
		if ch == clean || strings.HasPrefix(ch, clean) || strings.HasPrefix(clean, ch) {
			if c.Alias != "" {
				return c.Alias
			}
		}
	}
	return ""
}

func sanitizeContactAlias(raw, fallbackHash string) string {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "?", "")
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(strings.ToLower(s), "node:") {
		h := strings.ToUpper(strings.TrimSpace(fallbackHash))
		if len(h) > 10 {
			return "NODE-" + h[:10]
		}
		if h != "" {
			return "NODE-" + h
		}
		return "NODE-PEER"
	}
	return s
}

func (d *Desktop) upsertContact(alias, destHash, note string) {
	cleanDest := strings.ToLower(strings.Trim(strings.TrimSpace(destHash), "<>"))
	cleanAlias := sanitizeContactAlias(alias, cleanDest)
	cleanNote := strings.TrimSpace(strings.ReplaceAll(note, "?", ""))
	if cleanDest == "" {
		d.ContactNote = "ERR: destination hash required"
		return
	}
	d.mu.Lock()
	updated := false
	for i := range d.Contacts {
		if strings.EqualFold(d.Contacts[i].DestHash, cleanDest) {
			d.Contacts[i].Alias = cleanAlias
			if cleanNote != "" {
				d.Contacts[i].Note = cleanNote
			}
			d.SelectedContact = i
			updated = true
			break
		}
	}
	if !updated {
		d.Contacts = append(d.Contacts, Contact{
			Alias:    cleanAlias,
			DestHash: cleanDest,
			Note:     cleanNote,
		})
		d.SelectedContact = len(d.Contacts) - 1
	}
	d.mu.Unlock()
	d.saveContacts()
	if updated {
		d.ContactNote = "UPDATED contact: " + cleanAlias
	} else {
		d.ContactNote = "SAVED contact: " + cleanAlias
	}
	d.log.Logf("INFO", "saved contact %s (%s)", cleanAlias, cleanDest)
}

func (d *Desktop) deleteSelectedContact() {
	d.mu.Lock()
	if d.SelectedContact < 0 || d.SelectedContact >= len(d.Contacts) {
		d.mu.Unlock()
		return
	}
	removed := d.Contacts[d.SelectedContact]
	d.Contacts = append(d.Contacts[:d.SelectedContact], d.Contacts[d.SelectedContact+1:]...)
	if d.SelectedContact >= len(d.Contacts) && d.SelectedContact > 0 {
		d.SelectedContact--
	}
	d.mu.Unlock()
	d.saveContacts()
	d.ContactNote = "REMOVED contact: " + removed.Alias
	d.log.Logf("INFO", "deleted contact %s (%s)", removed.Alias, removed.DestHash)
}

func (d *Desktop) isContactSaved(destHash string) bool {
	clean := strings.ToLower(strings.Trim(strings.TrimSpace(destHash), "<>"))
	if clean == "" {
		return false
	}
	for _, c := range d.Contacts {
		ch := strings.ToLower(strings.TrimSpace(c.DestHash))
		if ch != "" && (ch == clean || strings.HasPrefix(ch, clean) || strings.HasPrefix(clean, ch)) {
			return true
		}
	}
	return false
}

func (d *Desktop) importLatestAnnounceToContact() {
	d.mu.Lock()
	if len(d.AnnouncedPeers) == 0 {
		d.mu.Unlock()
		d.ContactNote = "NO ANNOUNCES AVAILABLE"
		return
	}
	peer := d.AnnouncedPeers[len(d.AnnouncedPeers)-1]
	d.mu.Unlock()
	d.NewContactAlias = peer.Label
	d.NewContactDest = peer.DestHash
	d.NewContactNote = fmt.Sprintf("imported %s", peer.TS)
	d.ContactNote = "LOADED latest announce into form -> press [SAVE]"
}
