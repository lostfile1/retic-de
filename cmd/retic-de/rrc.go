package main

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Relay chat. A channel is either the classic single-peer channel (one
// packet to the peer in TO:) or a group channel: a named set of contacts,
// kept by the bridge, where every line goes to every member as an LXMF
// message tagged with the channel (so it gets delivery receipts, retries and
// propagation-node storage, and other LXMF apps still show it as a message).

const rrcHelp = "/group #name alias alias... | /add alias | /remove alias | /join #name | /groups"

func normalizeChannel(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "#")) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	s := b.String()
	if len(s) > 32 {
		s = s[:32]
	}
	if s == "" {
		return ""
	}
	return "#" + s
}

// resolveMemberToken turns a contact alias or a full address into an address.
// Must not be called with d.mu held.
func (d *Desktop) resolveMemberToken(tok string) (string, bool) {
	t := strings.ToLower(strings.Trim(strings.TrimSpace(tok), "<>,"))
	if len(t) == 32 && isHexString(t) {
		return t, true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, c := range d.Contacts {
		if strings.EqualFold(strings.TrimSpace(c.Alias), strings.TrimSpace(tok)) {
			h := strings.ToLower(strings.Trim(strings.TrimSpace(c.DestHash), "<>"))
			if len(h) == 32 && isHexString(h) {
				return h, true
			}
		}
	}
	return "", false
}

func isHexString(s string) bool {
	for _, r := range s {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return false
		}
	}
	return s != ""
}

// memberNames lists a group's members by contact alias where known.
func (d *Desktop) memberNames(members []string) string {
	names := make([]string, 0, len(members))
	for _, m := range members {
		if a := d.resolveContactAlias(m); a != "" {
			names = append(names, a)
		} else if len(m) > 8 {
			names = append(names, m[:8])
		} else {
			names = append(names, m)
		}
	}
	return strings.Join(names, ", ")
}

// rrcChannelList is #mesh followed by the group channels, sorted.
func (d *Desktop) rrcChannelList() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]string, 0, len(d.Groups)+1)
	for ch := range d.Groups {
		out = append(out, ch)
	}
	sort.Strings(out)
	return append([]string{"#mesh"}, out...)
}

func (d *Desktop) switchRRCChannel(ch string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.RRCChannel == ch {
		return
	}
	d.RRCChannel = ch
	d.nextRRC = 0
	d.RRCLines = nil
	note := "CHANNEL -> " + ch
	if m, ok := d.Groups[ch]; ok {
		note = fmt.Sprintf("GROUP %s (%d members)", ch, len(m))
	}
	d.RRCNote = note
}

func (d *Desktop) cycleRRCChannel() {
	list := d.rrcChannelList()
	d.mu.Lock()
	cur := d.RRCChannel
	d.mu.Unlock()
	next := list[0]
	for i, ch := range list {
		if ch == cur {
			next = list[(i+1)%len(list)]
		}
	}
	d.switchRRCChannel(next)
}

func (d *Desktop) setRRCNote(note string) {
	d.mu.Lock()
	d.RRCNote = note
	d.mu.Unlock()
}

// setGroupAsync replaces a group's member list (empty removes the group).
func (d *Desktop) setGroupAsync(ch string, members []string) {
	d.mu.Lock()
	sock := d.sockPath
	if len(members) > 0 {
		if d.Groups == nil {
			d.Groups = map[string][]string{}
		}
		d.Groups[ch] = members // shown at once; the next poll confirms it
	} else {
		delete(d.Groups, ch)
	}
	d.mu.Unlock()
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{"cmd": "set_group", "channel": ch, "members": members})
		switch {
		case err != nil:
			d.setRRCNote("ERR: bridge offline - group not saved")
		case !resp.OK:
			d.setRRCNote("ERR: " + resp.Err)
		default:
			d.setRRCNote("GROUP " + resp.Note)
		}
	}()
}

// handleRRCCommand runs a /command typed into relay chat. It reports whether
// the text was a command. Must not be called with d.mu held.
func (d *Desktop) handleRRCCommand(text string) bool {
	fields := strings.Fields(text)
	if len(fields) == 0 || !strings.HasPrefix(fields[0], "/") {
		return false
	}
	cmd := strings.ToLower(fields[0])
	args := fields[1:]
	d.mu.Lock()
	cur := d.RRCChannel
	curMembers := append([]string(nil), d.Groups[cur]...)
	d.mu.Unlock()

	resolve := func(tokens []string) ([]string, []string) {
		var ok, bad []string
		for _, t := range tokens {
			if h, found := d.resolveMemberToken(t); found {
				ok = append(ok, h)
			} else {
				bad = append(bad, t)
			}
		}
		return ok, bad
	}
	unknown := func(bad []string) string {
		return "unknown: " + strings.Join(bad, ", ") + " (use a saved contact's alias or a full address)"
	}

	switch cmd {
	case "/join":
		if len(args) == 0 || normalizeChannel(args[0]) == "" {
			d.setRRCNote("usage: /join #name")
			return true
		}
		d.switchRRCChannel(normalizeChannel(args[0]))
	case "/group":
		if len(args) < 2 || normalizeChannel(args[0]) == "" {
			d.setRRCNote("usage: /group #name alias alias...")
			return true
		}
		ch := normalizeChannel(args[0])
		members, bad := resolve(args[1:])
		if len(bad) > 0 {
			d.setRRCNote(unknown(bad))
			return true
		}
		d.setGroupAsync(ch, dedupeStrings(members))
		d.switchRRCChannel(ch)
	case "/add", "/remove":
		if cur == "#mesh" || len(curMembers) == 0 && cmd == "/remove" {
			d.setRRCNote("switch to a group first (/join #name), or make one with /group")
			return true
		}
		members, bad := resolve(args)
		if len(bad) > 0 || len(members) == 0 {
			if len(bad) > 0 {
				d.setRRCNote(unknown(bad))
			} else {
				d.setRRCNote("usage: " + cmd + " alias")
			}
			return true
		}
		next := curMembers
		if cmd == "/add" {
			next = dedupeStrings(append(next, members...))
		} else {
			drop := map[string]bool{}
			for _, m := range members {
				drop[m] = true
			}
			next = nil
			for _, m := range curMembers {
				if !drop[m] {
					next = append(next, m)
				}
			}
		}
		d.setGroupAsync(cur, next)
	case "/groups":
		list := d.rrcChannelList()
		d.setRRCNote("channels: " + strings.Join(list, " "))
	case "/help", "/?":
		d.setRRCNote(rrcHelp)
	default:
		d.setRRCNote("unknown command; " + rrcHelp)
	}
	return true
}

func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	out := in[:0:0]
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func (d *Desktop) sendRRCMessageAsync() {
	d.mu.Lock()
	msgText := strings.TrimSpace(d.RRCInput)
	d.RRCInput = ""
	d.mu.Unlock()
	if msgText == "" || d.handleRRCCommand(msgText) {
		return
	}

	d.mu.Lock()
	ch := normalizeChannel(d.RRCChannel)
	if ch == "" {
		ch = "#mesh"
	}
	d.RRCChannel = ch
	nick := strings.TrimSpace(d.UserName)
	if nick == "" {
		nick = strings.TrimSpace(d.RRCNick)
	}
	if nick == "" {
		nick = "local"
	}
	target := strings.TrimSpace(d.RRCTarget)
	_, isGroup := d.Groups[ch]
	sock := d.sockPath
	d.mu.Unlock()

	req := map[string]any{"cmd": "send_rrc", "channel": ch, "nick": nick, "text": msgText, "dest": target}
	if isGroup {
		req = map[string]any{"cmd": "send_group", "channel": ch, "nick": nick, "text": msgText}
	}
	d.log.Logf("DEBUG", "sending RRC on %s as <%s> (group=%v)", ch, nick, isGroup)
	go func() {
		resp, err := bridgeRequest(sock, req)
		d.mu.Lock()
		defer d.mu.Unlock()
		switch {
		case err != nil:
			ts := time.Now().Format("15:04")
			d.RRCLines = append(d.RRCLines, fmt.Sprintf("[%s] <%s> %s", ts, nick, msgText))
			if len(d.RRCLines) > 14 {
				d.RRCLines = d.RRCLines[len(d.RRCLines)-14:]
			}
			d.RRCNote = "LOCAL ONLY (bridge offline)"
		case !resp.OK:
			d.RRCNote = "ERR: " + resp.Err
		case resp.Note != "":
			d.RRCNote = "RRC -> " + resp.Note
		default:
			d.RRCNote = "RRC SENT (" + ch + ")"
		}
	}()
}
