package main

import (
	"fmt"
	"strings"
	"time"
)

func (d *Desktop) sendRRCMessageAsync() {
	d.mu.Lock()
	msgText := strings.TrimSpace(d.RRCInput)
	if msgText == "" {
		d.mu.Unlock()
		return
	}
	d.RRCInput = ""

	// Support `/join #channel` inline command in RRC input
	if strings.HasPrefix(strings.ToLower(msgText), "/join ") {
		newCh := strings.TrimSpace(msgText[6:])
		if newCh != "" {
			if !strings.HasPrefix(newCh, "#") {
				newCh = "#" + newCh
			}
			d.RRCChannel = newCh
			d.nextRRC = 0
			d.RRCLines = []string{fmt.Sprintf("[%s] <sys> Switched to %s", time.Now().Format("15:04"), newCh)}
			d.RRCNote = "CHANNEL -> " + newCh
		}
		d.mu.Unlock()
		return
	}

	ch := strings.TrimSpace(d.RRCChannel)
	if ch == "" {
		ch = "#mesh"
	}
	if !strings.HasPrefix(ch, "#") {
		ch = "#" + ch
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
	sock := d.sockPath
	d.mu.Unlock()

	d.log.Logf("DEBUG", "sending RRC on %s as <%s>: %s", ch, nick, msgText)
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":     "send_rrc",
			"channel": ch,
			"nick":    nick,
			"text":    msgText,
			"dest":    target,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			ts := time.Now().Format("15:04")
			d.RRCLines = append(d.RRCLines, fmt.Sprintf("[%s] <%s> %s", ts, nick, msgText))
			if len(d.RRCLines) > 14 {
				d.RRCLines = d.RRCLines[len(d.RRCLines)-14:]
			}
			d.RRCNote = "LOCAL ONLY (bridge offline)"
			return
		}
		if resp.OK {
			if resp.Note != "" {
				d.RRCNote = "RRC -> " + resp.Note
			} else {
				d.RRCNote = "RRC SENT (" + ch + ")"
			}
		} else {
			d.RRCNote = "ERR: " + resp.Err
		}
	}()
}
