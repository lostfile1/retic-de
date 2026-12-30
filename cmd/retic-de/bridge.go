package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type BridgeEvent struct {
	Type string `json:"type"`
	TS   string `json:"ts"`
	Dest string `json:"dest"`
	Hops int    `json:"hops"`
	Data string `json:"data"`
}

type RRCWireMessage struct {
	TS   string `json:"ts"`
	Nick string `json:"nick"`
	Text string `json:"text"`
}

type AlertWireMessage struct {
	ID       string `json:"id"`
	TS       string `json:"ts"`
	From     string `json:"from"`
	DestHash string `json:"dest_hash"`
	Category string `json:"category"`
	Text     string `json:"text"`
	Verified bool   `json:"verified"`
}

type BridgePollResponse struct {
	OK              bool                  `json:"ok"`
	Session         string                `json:"session"`
	Pid             int                   `json:"pid"`
	Restart         string                `json:"restart"`
	PropHost        *PropHostStats        `json:"prop_host"`
	Groups          map[string][]string   `json:"groups"`
	Positions       []PeerPosition        `json:"positions"`
	Err             string                `json:"err"`
	Events          []BridgeEvent         `json:"events"`
	NextEvent       int                   `json:"next_event"`
	Messages        []LXMFMessage         `json:"messages"`
	NextMsg         int                   `json:"next_msg"`
	Alerts          []AlertWireMessage    `json:"alerts"`
	NextAlert       int                   `json:"next_alert"`
	Receipts        []LXMFReceipt         `json:"receipts"`
	NextReceipt     int                   `json:"next_receipt"`
	PropNodes       []string              `json:"prop_nodes"`
	RRCChannel      string                `json:"rrc_channel"`
	RRCMsgs         []RRCWireMessage      `json:"rrc_messages"`
	NextRRC         int                   `json:"next_rrc"`
	Lines           []string              `json:"lines"`
	Note            string                `json:"note"`
	LXMFDest        string                `json:"lxmf_dest"`
	IdentityHash    string                `json:"identity_hash"`
	PropagationNode string                `json:"propagation_node"`
	OutboxCount     int                   `json:"outbox_count"`
	PeerMetrics     map[string]PeerMetric `json:"peer_metrics"`
	VoiceState      string                `json:"voice_state"`
	VoicePeer       string                `json:"voice_peer"`
	VoiceAlias      string                `json:"voice_alias"`
	VoiceMuted      bool                  `json:"voice_muted"`
	VoiceRX         int                   `json:"voice_rx"`
	VoiceTX         int                   `json:"voice_tx"`
	VoiceNote       string                `json:"voice_note"`
	RNSHState       string                `json:"rnsh_state"`
	RNSHPeer        string                `json:"rnsh_peer"`
	RNSHAlias       string                `json:"rnsh_alias"`
	RNSHNote        string                `json:"rnsh_note"`
	RNSHHost        bool                  `json:"rnsh_host"`
	RNSHLines       []string              `json:"rnsh_lines"`
}

type PeerMetric struct {
	Hops int      `json:"hops"`
	RSSI *float64 `json:"rssi"`
	SNR  *float64 `json:"snr"`
	TS   string   `json:"ts"`
}

func defaultSocketPath() string {
	if envSock := os.Getenv("RETIC_BRIDGE_SOCK"); envSock != "" {
		return envSock
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		return filepath.Join(home, ".reticulum", "retic-de.sock")
	}
	return "/tmp/retic-de.sock"
}

func bridgeRequest(sockPath string, reqObj any) (BridgePollResponse, error) {
	return bridgeRequestWithTimeout(sockPath, reqObj, 15000*time.Millisecond)
}

func bridgeRequestWithTimeout(sockPath string, reqObj any, timeout time.Duration) (BridgePollResponse, error) {
	var resp BridgePollResponse
	conn, err := net.DialTimeout("unix", sockPath, 600*time.Millisecond)
	if err != nil {
		return resp, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	rawReq, err := json.Marshal(reqObj)
	if err != nil {
		return resp, err
	}
	rawReq = append(rawReq, '\n')
	if _, err := conn.Write(rawReq); err != nil {
		return resp, err
	}

	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil && err != io.EOF {
		return resp, err
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return resp, fmt.Errorf("empty bridge response")
	}
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		return resp, err
	}
	return resp, nil
}

func (d *Desktop) startBridgePoller() {
	d.stopCh = make(chan struct{})
	go func() {
		ticker := time.NewTicker(1200 * time.Millisecond)
		defer ticker.Stop()

		pollOnce := func() {
			d.mu.Lock()
			sock := d.sockPath
			evIdx := d.nextEvent
			msgIdx := d.nextMsg
			rrcCh := d.RRCChannel
			rrcIdx := d.nextRRC
			alertIdx := d.nextAlert
			d.mu.Unlock()

			d.mu.Lock()
			rcptIdx := d.nextReceipt
			d.mu.Unlock()
			resp, err := bridgeRequest(sock, map[string]any{
				"cmd":           "poll",
				"since_event":   evIdx,
				"since_msg":     msgIdx,
				"since_alert":   alertIdx,
				"since_receipt": rcptIdx,
				"rrc_channel":   rrcCh,
				"since_rrc":     rrcIdx,
			})
			if err != nil {
				d.mu.Lock()
				wasLive := d.bridgeLive
				d.bridgeLive = false
				// Bring the bridge back if it is missing or has died, but
				// at most twice a minute so a broken install cannot spin.
				shouldSpawn := time.Since(d.bridgeSpawnAt) > 30*time.Second
				if shouldSpawn {
					d.bridgeSpawnAt = time.Now()
				}
				d.mu.Unlock()
				if wasLive {
					d.log.Logf("WARN", "bridge socket %s disconnected: %v", sock, err)
				}
				if shouldSpawn {
					d.ensureBridgeStartedAsync()
				}
				return
			}

			d.mu.Lock()
			justConnected := !d.bridgeLive
			if justConnected {
				d.log.Logf("INFO", "connected to retic-bridge socket at %s", sock)
			}
			if !d.bridgeLive {
				d.BridgeConnects++
			}
			d.bridgeLive = true
			d.BridgeLastSeen = time.Now()
			propNode := d.PropagationNode
			d.mu.Unlock()
			if justConnected {
				if idResp, idErr := bridgeRequest(sock, map[string]any{"cmd": "get_identity"}); idErr == nil && idResp.OK {
					d.mu.Lock()
					d.LocalLXMFHash = idResp.LXMFDest
					d.mu.Unlock()
				}
				if propNode != "" {
					_, _ = bridgeRequest(sock, map[string]any{"cmd": "set_propagation", "node": propNode})
				}
				d.mu.Lock()
				aAck := d.AutoAckEnabled
				mHost := d.MicronHostEnabled
				d.mu.Unlock()
				_, _ = bridgeRequest(sock, map[string]any{"cmd": "set_auto_ack", "enabled": aAck})
				if mHost {
					_, _ = bridgeRequest(sock, map[string]any{"cmd": "set_micron_host", "enabled": true})
				}
				d.pushPropHost(sock)
				d.syncRNSHHostStateAsync()
			}
			d.mu.Lock()
			if resp.Session != "" && resp.Session != d.bridgeSession {
				// A different bridge process answered (it was restarted, or
				// this is our first contact). Its sequence numbers start
				// over, so ours must too; this reply was computed against
				// stale cursors and is dropped, the next poll replays cleanly.
				firstContact := d.bridgeSession == ""
				d.bridgeSession = resp.Session
				staleCursors := d.nextEvent != 0 || d.nextMsg != 0 || d.nextAlert != 0 || d.nextReceipt != 0 || d.nextRRC != 0
				if !firstContact || staleCursors {
					d.nextEvent, d.nextMsg, d.nextAlert, d.nextReceipt, d.nextRRC = 0, 0, 0, 0, 0
					d.RRCLines = nil
					d.log.Logf("INFO", "bridge session changed (%s); poll cursors reset", resp.Session)
					d.mu.Unlock()
					return
				}
			}
			// The bridge hands out monotonic sequence cursors: always adopt them.
			d.nextEvent = resp.NextEvent
			d.nextMsg = resp.NextMsg
			d.nextAlert = resp.NextAlert
			d.nextReceipt = resp.NextReceipt
			if resp.Positions != nil {
				d.PeerPositions = resp.Positions
			}
			if resp.Groups != nil {
				d.Groups = resp.Groups
			}
			if resp.PropHost != nil {
				d.PropHost = *resp.PropHost
			}
			if len(resp.PropNodes) > 0 {
				d.PropNodeList = resp.PropNodes
			}
			d.OutboxCount = resp.OutboxCount
			triggerDelivery := false
			if resp.VoiceState != "" {
				prevCallState := d.VoiceCallState
				d.VoiceCallState = resp.VoiceState
				d.VoiceCallPeer = resp.VoicePeer
				d.VoiceCallAlias = resp.VoiceAlias
				d.VoiceCallMuted = resp.VoiceMuted
				d.VoiceCallRX = resp.VoiceRX
				d.VoiceCallTX = resp.VoiceTX
				if resp.VoiceNote != "" {
					d.VoiceNote = resp.VoiceNote
				}
				if resp.VoiceState == "RINGING" && prevCallState != "RINGING" {
					triggerDelivery = true
				}
			}
			if resp.RNSHState != "" {
				d.RNSHState = resp.RNSHState
				d.RNSHPeer = resp.RNSHPeer
				d.RNSHAlias = resp.RNSHAlias
				if resp.RNSHNote != "" {
					d.RNSHNote = resp.RNSHNote
				}
				if len(resp.RNSHLines) > 0 {
					d.RNSHLines = resp.RNSHLines
				}
			}
			if len(resp.PeerMetrics) > 0 {
				if d.PeerMetrics == nil {
					d.PeerMetrics = make(map[string]PeerMetric)
				}
				for k, v := range resp.PeerMetrics {
					d.PeerMetrics[strings.ToLower(k)] = v
				}
			}
			for _, rc := range resp.Receipts {
				for i := range d.Messages {
					if d.Messages[i].ID != "" && d.Messages[i].ID == rc.ID {
						d.Messages[i].DeliveryState = rc.Status
					}
				}
				dmStatusChanged := false
				for k, thr := range d.DMThreads {
					for i := range thr {
						if thr[i].ID != "" && thr[i].ID == rc.ID && thr[i].Status != rc.Status {
							thr[i].Status = rc.Status
							dmStatusChanged = true
						}
					}
					d.DMThreads[k] = thr
				}
				if dmStatusChanged {
					d.saveDMThreadsAsync()
				}
				if strings.EqualFold(strings.TrimSpace(rc.Status), "DELIVERED") {
					triggerDelivery = true
				}
				d.ComposeNote = fmt.Sprintf("LXMF [%s] -> %s", rc.ID, rc.Status)
			}
			triggerSiren := false
			for _, al := range resp.Alerts {
				if !d.AlertsEnabled {
					d.log.Logf("DEBUG", "ignored incoming emergency alert while alerts disabled (from=%s)", al.From)
					continue
				}
				senderKey := strings.ToLower(strings.Trim(strings.TrimSpace(al.DestHash), "<>"))
				if senderKey == "" {
					senderKey = strings.ToLower(strings.TrimSpace(al.From))
				}
				cd := time.Duration(d.AlertCooldownSec) * time.Second
				if cd < 5*time.Second {
					cd = 5 * time.Second
				}
				if d.AlertSenderLast == nil {
					d.AlertSenderLast = make(map[string]time.Time)
				} else if len(d.AlertSenderLast) > 256 {
					nowT := time.Now()
					for k, ts := range d.AlertSenderLast {
						if nowT.Sub(ts) > 2*time.Hour {
							delete(d.AlertSenderLast, k)
						}
					}
				}
				if last, ok := d.AlertSenderLast[senderKey]; ok && time.Since(last) < cd {
					d.log.Logf("WARN", "rate-limited duplicate alert from %s (cooldown %s)", senderKey, cd)
					continue
				}
				d.AlertSenderLast[senderKey] = time.Now()
				if al.TS == "" {
					al.TS = time.Now().Format("15:04:05")
				}
				if al.Category == "" {
					al.Category = "DISASTER"
				}
				d.AlertHistory = append([]AlertWireMessage{al}, d.AlertHistory...)
				if len(d.AlertHistory) > 25 {
					d.AlertHistory = d.AlertHistory[:25]
				}
				if lat, lon, ok := parseLatLonFromText(al.Text); ok {
					d.recordWaypointLocked(al.From, lat, lon, al.Category, al.TS)
				}
				alCopy := al
				d.ActiveAlert = &alCopy
				d.ActiveAlertUntil = time.Now().Add(18 * time.Second)
				triggerSiren = true
				d.log.Logf("WARN", "EMERGENCY ALERT [%s] from %s: %s", al.Category, al.From, al.Text)
			}
			if resp.RRCChannel == "" || strings.EqualFold(resp.RRCChannel, d.RRCChannel) || strings.EqualFold(resp.RRCChannel, "#"+d.RRCChannel) {
				d.nextRRC = resp.NextRRC
			} else {
				// Channel was switched while this poll was in flight.
				resp.RRCMsgs = nil
			}
			triggerChirp := false
			if len(resp.RRCMsgs) > 0 {
				d.markPanelUnread(PanelRRC)
				triggerChirp = true
			}
			for _, rm := range resp.RRCMsgs {
				ts := rm.TS
				if ts == "" {
					ts = time.Now().Format("15:04")
				}
				nick := rm.Nick
				if nick == "" {
					nick = "peer"
				}
				d.RRCLines = append(d.RRCLines, fmt.Sprintf("[%s] <%s> %s", ts, nick, rm.Text))
				if len(d.RRCLines) > 40 {
					d.RRCLines = d.RRCLines[len(d.RRCLines)-40:]
				}
			}

			for _, ev := range resp.Events {
				shortDest := ev.Dest
				if len(shortDest) > 12 {
					shortDest = shortDest[:12] + "..."
				}
				var line string
				switch ev.Type {
				case "announce":
					hopsVal := ev.Hops
					if hopsVal < 0 {
						hopsVal = 0
					}
					hopInfo := fmt.Sprintf("%d hops", hopsVal)
					cleanData := strings.TrimSpace(strings.ReplaceAll(ev.Data, "?", ""))
					if cleanData != "" {
						line = fmt.Sprintf("%s [DEST %s] %s (%s)", ev.TS, shortDest, cleanData, hopInfo)
					} else {
						line = fmt.Sprintf("%s [DEST %s] Announce (%s)", ev.TS, shortDest, hopInfo)
					}
				default:
					line = fmt.Sprintf("%s [%s %s] %s", ev.TS, strings.ToUpper(ev.Type), shortDest, ev.Data)
				}
				if ev.Type == "announce" {
					d.recordAnnouncePeer(ev)
				}
				d.Announces = append(d.Announces, line)
				if len(d.Announces) > 25 {
					d.Announces = d.Announces[len(d.Announces)-25:]
				}
			}

			if len(resp.Messages) > 0 {
				hasMail := false
				for _, m := range resp.Messages {
					if !strings.HasPrefix(m.Subject, "DM from ") && !strings.HasPrefix(m.From, "DM -> ") {
						hasMail = true
						break
					}
				}
				if hasMail {
					d.markPanelUnread(PanelLXMF)
					for _, pnl := range d.Panels {
						if pnl.ID == PanelLXMF {
							pnl.ScrollOffset = 0
						}
					}
				}
				triggerChirp = true
			}
			for _, m := range resp.Messages {
				if m.Timestamp == "" {
					m.Timestamp = time.Now().Format("2006-01-02 15:04")
				}
				noTitleDM := strings.TrimSpace(m.Subject) == ""
				isDM := noTitleDM || strings.HasPrefix(m.Subject, "DM from ") || strings.HasPrefix(m.From, "DM -> ")
				peerKey := strings.ToLower(strings.Trim(strings.TrimSpace(m.DestHash), "<>"))
				if peerKey == "" && noTitleDM {
					peerKey = strings.ToLower(strings.TrimSpace(m.From))
				}
				if peerKey != "" && !strings.HasPrefix(m.From, "OUT ->") && !strings.HasPrefix(m.From, "DM ->") {
					if d.DMThreads == nil {
						d.DMThreads = make(map[string][]DMMessage)
					}
					senderLbl := m.From
					for _, c := range d.Contacts {
						ch := strings.ToLower(strings.TrimSpace(c.DestHash))
						if ch != "" && (ch == peerKey || strings.HasPrefix(ch, peerKey) || strings.HasPrefix(peerKey, ch)) && c.Alias != "" {
							senderLbl = c.Alias
							peerKey = ch
							break
						}
					}
					if senderLbl == "" {
						if len(peerKey) > 12 {
							senderLbl = peerKey[:12] + "..."
						} else {
							senderLbl = peerKey
						}
					}
					shortTS := m.Timestamp
					if len(shortTS) > 5 {
						shortTS = shortTS[len(shortTS)-5:]
					}
					dmBody := m.Body
					if m.Subject != "" && !strings.HasPrefix(m.Subject, "DM from ") && m.Subject != "LXMF Dispatch" {
						dmBody = "[" + m.Subject + "] " + dmBody
					}
					thread := d.DMThreads[peerKey]
					isNewDM := false
					if m.ID == "" || !dmThreadContainsID(thread, m.ID) {
						thread = append(thread, DMMessage{
							ID:             m.ID,
							TS:             shortTS,
							Sender:         senderLbl,
							Body:           dmBody,
							Outgoing:       false,
							Status:         "RX",
							AttachmentPath: m.AttachmentPath,
						})
						if d.DMUnreadPeers == nil {
							d.DMUnreadPeers = make(map[string]bool)
						}
						if !noTitleDM || d.DMTargetHash != peerKey {
							d.DMUnreadPeers[peerKey] = true
						}
						if len(thread) > 80 {
							thread = thread[len(thread)-80:]
						}
						d.DMThreads[peerKey] = thread
						d.saveDMThreadsAsync()
						isNewDM = true
					}
					// A history replay of a message already in the thread gets
					// no pop-up and no unread badge.
					if isNewDM && noTitleDM {
						d.DMTargetHash = peerKey
						d.DMTargetAlias = senderLbl
						d.DMField = 1
						d.DMNote = "DM from " + senderLbl
						for i, pnl := range d.Panels {
							if pnl.ID == PanelDM {
								pnl.Open = true
								pnl.ScrollOffset = 0
								pnl.UnreadBadge = false
								d.Focused = PanelDM
								d.Panels = append(append([]*Panel{}, d.Panels[:i]...), append(d.Panels[i+1:], pnl)...)
								break
							}
						}
					} else if isNewDM {
						d.markPanelUnread(PanelDM)
					}
				}
				if lat, lon, ok := parseLatLonFromText(m.Subject + " " + m.Body); ok {
					d.recordWaypointLocked(m.From, lat, lon, "MSG", "")
				}
				if !isDM && m.ID != "" {
					for _, old := range d.Messages {
						if old.ID == m.ID {
							isDM = true // already listed (history replay): skip
							break
						}
					}
				}
				if !isDM {
					d.Messages = append([]LXMFMessage{m}, d.Messages...)
					if len(d.Messages) > 40 {
						d.Messages = d.Messages[:40]
					}
					d.SelectedMsg = 0
				}
				d.log.Logf("INFO", "received LXMF message from %s: %s (dm=%v, noTitle=%v)", m.From, m.Subject, isDM, noTitleDM)
			}
			d.mu.Unlock()
			if triggerSiren {
				d.mu.Lock()
				isPara := d.ActiveAlert != nil && strings.EqualFold(d.ActiveAlert.Category, "PARANORMAL")
				d.mu.Unlock()
				if isPara {
					d.playParanormalTone()
				} else {
					d.playSiren()
				}
			} else if triggerChirp {
				d.mu.Lock()
				muteSender := false
				prioSender := false
				for _, m := range resp.Messages {
					h := strings.ToLower(strings.Trim(strings.TrimSpace(m.DestHash), "<>"))
					for _, c := range d.Contacts {
						ch := strings.ToLower(strings.TrimSpace(c.DestHash))
						if ch != "" && (ch == h || strings.HasPrefix(ch, h) || strings.HasPrefix(h, ch)) {
							if c.Priority {
								prioSender = true
							}
							if c.Mute {
								muteSender = true
							}
						}
					}
				}
				d.mu.Unlock()
				if prioSender {
					d.playDeliveryChime()
				} else if !muteSender {
					d.playChirp()
				}
			} else if triggerDelivery {
				d.playDeliveryChime()
			}
			d.maybeAutoSyncAndPrune()
		}

		pollOnce()
		for {
			select {
			case <-d.stopCh:
				return
			case <-ticker.C:
				pollOnce()
			}
		}
	}()
}

func (d *Desktop) stopBridgePoller() {
	if d.stopCh != nil {
		close(d.stopCh)
		d.stopCh = nil
	}
}

const bridgeServiceUnit = "retic-de-bridge.service"

// bridgeScriptCandidates lists where bridge.py may live, most specific first.
func bridgeScriptCandidates() []string {
	var out []string
	if env := strings.TrimSpace(os.Getenv("RETIC_BRIDGE_SCRIPT")); env != "" {
		out = append(out, env)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		out = append(out, filepath.Join(home, ".local", "share", "retic-de", "bridge.py"))
	}
	if exe, err := os.Executable(); err == nil {
		out = append(out, filepath.Join(filepath.Dir(exe), "bridge.py"))
	}
	return append(out, "/usr/local/bin/retic-bridge.py", "cmd/retic-bridge/bridge.py", "bridge.py")
}

// spawnBridge starts bridge.py detached from the UI and returns the script
// used ("" if none was found). The child is reaped so it never lingers as a
// zombie, and its output goes to the bridge log instead of being discarded.
func (d *Desktop) spawnBridge() string {
	for _, p := range bridgeScriptCandidates() {
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			continue
		}
		cmd := exec.Command("python3", p)
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			logDir := filepath.Join(home, ".local", "share", "retic-de")
			_ = os.MkdirAll(logDir, 0o755)
			if lf, lerr := os.OpenFile(filepath.Join(logDir, "bridge.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); lerr == nil {
				cmd.Stdout, cmd.Stderr = lf, lf
				defer lf.Close()
			}
		}
		if err := cmd.Start(); err != nil {
			d.log.Logf("WARN", "could not start retic-bridge from %s: %v", p, err)
			return ""
		}
		go func() { _ = cmd.Wait() }()
		d.log.Logf("INFO", "auto-started retic-bridge from %s (pid %d)", p, cmd.Process.Pid)
		return p
	}
	d.log.Logf("WARN", "retic-bridge not running and bridge.py not found (run ./install.sh)")
	return ""
}

func bridgeServiceActive() bool {
	return exec.Command("systemctl", "--user", "is-active", "--quiet", bridgeServiceUnit).Run() == nil
}

func (d *Desktop) ensureBridgeStartedAsync() {
	go func() {
		// Prefer the systemd user unit when it is installed, so there is
		// exactly one supervisor for the bridge.
		if exec.Command("systemctl", "--user", "start", bridgeServiceUnit).Run() == nil {
			d.log.Logf("INFO", "started %s", bridgeServiceUnit)
			return
		}
		d.spawnBridge()
	}()
}

func (d *Desktop) restartBridgeProcessAsync() {
	d.PowerNote = "RESTARTING retic-bridge..."
	d.mu.Lock()
	sock := d.sockPath
	d.mu.Unlock()
	go func() {
		setNote := func(n string) {
			d.mu.Lock()
			d.PowerNote = n
			d.mu.Unlock()
		}
		if bridgeServiceActive() {
			if err := exec.Command("systemctl", "--user", "restart", bridgeServiceUnit).Run(); err == nil {
				setNote("RESTARTED " + bridgeServiceUnit)
				return
			}
		}
		// Ask our own bridge to stop over its control socket. (This used to
		// be `pkill -f bridge.py`, which also killed any unrelated program
		// whose command line happened to contain "bridge.py".)
		stopResp, _ := bridgeRequestWithTimeout(sock, map[string]any{"cmd": "shutdown"}, 2*time.Second)
		// Wait until the old process is really gone (it still holds the
		// radio / serial interface while Reticulum shuts down) before
		// starting its replacement.
		for i := 0; i < 80; i++ {
			gone := true
			if stopResp.Pid > 0 {
				if _, err := os.Stat(fmt.Sprintf("/proc/%d", stopResp.Pid)); err == nil {
					gone = false
				}
			} else if c, err := net.DialTimeout("unix", sock, 200*time.Millisecond); err == nil {
				_ = c.Close()
				gone = false
			}
			if gone {
				break
			}
			time.Sleep(150 * time.Millisecond)
		}
		if p := d.spawnBridge(); p != "" {
			setNote("STARTED " + p)
			return
		}
		setNote("STOPPED old bridge (bridge.py not found - start it manually)")
	}()
}
