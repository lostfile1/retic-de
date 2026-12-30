package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func (d *Desktop) cycleTaskInterval() {
	steps := []int{0, 5, 15, 30, 60}
	next := steps[0]
	for i, v := range steps {
		if v == d.TaskIntervalMin {
			next = steps[(i+1)%len(steps)]
			break
		}
	}
	d.TaskIntervalMin = next
	d.LastTaskRunAt = time.Now()
	d.saveConfig()
	if next == 0 {
		d.TaskStatus = "CRON TASK: OFF"
	} else {
		d.TaskStatus = fmt.Sprintf("CRON TASK: every %dm -> %s", next, d.TaskCmd)
	}
}

func (d *Desktop) syncRNSHHostStateAsync() {
	d.mu.Lock()
	sock := d.sockPath
	enabled := d.RNSHHostEnabled
	allowed := shellTrustedHashes(d.Contacts)
	d.mu.Unlock()
	go func() {
		_, _ = bridgeRequest(sock, map[string]any{
			"cmd":            "set_rnsh_host",
			"enabled":        enabled,
			"allowed_hashes": allowed,
		})
	}()
}

func (d *Desktop) toggleRNSHHostAsync() {
	d.mu.Lock()
	next := !d.RNSHHostEnabled
	d.RNSHHostEnabled = next
	sock := d.sockPath
	var allowed []string
	for _, c := range d.Contacts {
		h := strings.ToLower(strings.Trim(strings.TrimSpace(c.DestHash), "<>"))
		if h != "" {
			allowed = append(allowed, h)
		}
	}
	d.RNSHNote = "UPDATING RNSH host..."
	d.mu.Unlock()

	d.saveConfig()
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":            "set_rnsh_host",
			"enabled":        next,
			"allowed_hashes": allowed,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.RNSHNote = "RNSH HOST ERR: bridge offline"
			return
		}
		if resp.OK {
			d.RNSHNote = resp.Note
		} else {
			d.RNSHNote = "RNSH HOST ERR: " + resp.Err
		}
	}()
}

func (d *Desktop) connectRNSHAsync(destHash, alias string) {
	d.mu.Lock()
	target := strings.Trim(strings.TrimSpace(destHash), "<>")
	if target == "" {
		target = strings.Trim(strings.TrimSpace(d.RNSHPeer), "<>")
	}
	if target == "" {
		d.RNSHNote = "ERR: enter peer hash or click [RNSH] in ADR"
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
	sock := d.sockPath
	d.RNSHMode = true
	d.RNSHPeer = target
	d.RNSHAlias = lbl
	d.RNSHField = 1
	d.RNSHState = "CONNECTING"
	d.RNSHNote = "DIALING RNSH -> " + lbl + "..."
	d.mu.Unlock()

	d.openPanelByID(PanelShell)
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":   "rnsh_connect",
			"dest":  target,
			"alias": lbl,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.RNSHState = "DISCONNECTED"
			d.RNSHNote = "RNSH ERR: bridge offline"
			return
		}
		if !resp.OK {
			d.RNSHState = "DISCONNECTED"
			d.RNSHNote = "RNSH ERR: " + resp.Err
		}
	}()
}

func (d *Desktop) sendRNSHLineAsync() {
	d.mu.Lock()
	line := strings.TrimSpace(d.RNSHInput)
	if line == "" {
		d.mu.Unlock()
		return
	}
	d.RNSHInput = ""
	sock := d.sockPath
	st := d.RNSHState
	peer := strings.TrimSpace(d.RNSHPeer)
	d.mu.Unlock()

	if st != "CONNECTED" {
		if peer == "" {
			d.RNSHNote = "ERR: not connected (enter target hash & click CONN)"
			return
		}
		d.RNSHNote = "EXEC via rnsh CLI -> " + peer[:minInt(12, len(peer))] + "..."
		go func() {
			resp, err := bridgeRequestWithTimeout(sock, map[string]any{
				"cmd":  "rnsh_cli_exec",
				"dest": peer,
				"line": line,
			}, 25000*time.Millisecond)
			d.mu.Lock()
			defer d.mu.Unlock()
			if err != nil {
				d.RNSHNote = "RNSH CLI ERR: " + err.Error()
				return
			}
			if resp.OK {
				d.RNSHLines = append(d.RNSHLines, "$ "+line)
				d.RNSHLines = append(d.RNSHLines, resp.Lines...)
				if len(d.RNSHLines) > 300 {
					d.RNSHLines = d.RNSHLines[len(d.RNSHLines)-300:]
				}
				d.RNSHNote = "RNSH CLI OK"
			} else {
				d.RNSHNote = "RNSH ERR: " + resp.Err
			}
		}()
		return
	}

	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":  "rnsh_send",
			"line": line,
		})
		if err != nil || !resp.OK {
			d.mu.Lock()
			if err != nil {
				d.RNSHNote = "RNSH SEND ERR: " + err.Error()
			} else {
				d.RNSHNote = "RNSH SEND ERR: " + resp.Err
			}
			d.mu.Unlock()
		}
	}()
}

func (d *Desktop) disconnectRNSHAsync() {
	d.mu.Lock()
	sock := d.sockPath
	d.RNSHState = "DISCONNECTED"
	d.RNSHNote = "DISCONNECTED"
	d.mu.Unlock()
	go func() {
		_, _ = bridgeRequest(sock, map[string]any{"cmd": "rnsh_disconnect"})
	}()
}

func (d *Desktop) runPeriodicTaskNowAsync(manual bool) {
	d.mu.Lock()
	cmdStr := strings.TrimSpace(d.TaskCmd)
	if cmdStr == "" {
		cmdStr = "rnstatus"
		d.TaskCmd = cmdStr
	}
	notesPath := d.NotesPath
	if notesPath == "" || strings.HasPrefix(notesPath, "/root/") {
		notesPath = defaultNotesPath()
		d.NotesPath = notesPath
	}
	callsign := strings.TrimSpace(d.UserName)
	if callsign == "" {
		callsign = "OPERATOR"
	}
	d.TaskStatus = "RUNNING task: " + cmdStr
	d.mu.Unlock()

	go func() {
		lines := runShellCommand(d.log, cmdStr)
		summary := "(no output)"
		for _, ln := range lines {
			t := strings.TrimSpace(ln)
			if t != "" {
				summary = t
				break
			}
		}
		if len(summary) > 120 {
			summary = summary[:120] + "..."
		}
		ts := time.Now().Format("15:04:05")
		entry := fmt.Sprintf("[%s] <%s> [TASK:%s] %s", time.Now().Format("2006-01-02 15:04:05"), callsign, cmdStr, summary)

		if dir := filepath.Dir(notesPath); dir != "" && dir != "." {
			_ = os.MkdirAll(dir, 0o755)
		}
		if f, err := os.OpenFile(notesPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			_, _ = f.WriteString(entry + "\n")
			_ = f.Close()
		}

		d.mu.Lock()
		d.NotesLines = append(d.NotesLines, entry)
		if len(d.NotesLines) > 200 {
			d.NotesLines = d.NotesLines[len(d.NotesLines)-200:]
		}
		if manual && len(lines) > 0 {
			d.ShellOut = lines
		}
		d.TaskStatus = fmt.Sprintf("TASK @ %s: %s", ts, summary)
		d.mu.Unlock()
	}()
}

func runShellCommand(log *Logger, cmdStr string) []string {
	parts := strings.Fields(cmdStr)
	if len(parts) == 0 {
		return nil
	}
	cmdName := strings.ToLower(parts[0])
	if cmdName == "help" || cmdName == "?" || cmdName == "commands" {
		return []string{
			"RETIC-DE // WORKBENCH TTY COMMANDS:",
			"  help | ?         - Show this command reference",
			"  clear | cls      - Clear terminal output buffer",
			"  rnstatus [-j]    - Show RNS transport & interface status",
			"  rnpath <dest>    - Query or request RNS path to destination",
			"  rnprobe <dest>   - Probe reachability/RTT to destination",
			"  rnid [args]      - Inspect or generate Reticulum identities",
			"  rnodeconf [args] - Inspect or configure RNode LoRa hardware",
			"  uptime           - Show system uptime & load average",
			"  ip <args>        - Show network interfaces & routes (e.g. ip a)",
			"  uname [-a]       - Show kernel & host architecture",
		}
	}
	if cmdName == "clear" || cmdName == "cls" {
		return []string{"Type 'help' for available workbench commands."}
	}
	allowed := map[string]bool{
		"rnstatus": true, "rnpath": true, "rnprobe": true,
		"rnid": true, "rnodeconf": true, "uptime": true,
		"ip": true, "ifconfig": true, "uname": true,
	}
	if !allowed[cmdName] {
		log.Logf("WARN", "blocked restricted shell command: %s", parts[0])
		return []string{
			"ERR: command restricted in workbench shell (" + parts[0] + ")",
			"Type 'help' to list allowed diagnostic commands.",
		}
	}
	log.Logf("INFO", "exec shell command: %s", cmdStr)
	out, err := exec.Command(parts[0], parts[1:]...).CombinedOutput()
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	if err != nil {
		log.Logf("ERROR", "shell command failed (%s): %v", cmdStr, err)
		lines = append(lines, "EXIT: "+err.Error())
	} else {
		log.Logf("DEBUG", "shell command succeeded (%s), %d output lines", cmdStr, len(lines))
	}
	return lines
}
