package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type RNSInterface struct {
	Name           string  `json:"name"`
	Status         bool    `json:"status"`
	Type           string  `json:"type"`
	RxB            int64   `json:"rxb"`
	TxB            int64   `json:"txb"`
	Bitrate        int64   `json:"bitrate,omitempty"`
	AirtimeShort   float64 `json:"airtime_short,omitempty"`
	AirtimeLong    float64 `json:"airtime_long,omitempty"`
	ChannelLoad    float64 `json:"channel_load_short,omitempty"`
	Noise          float64 `json:"noise_floor,omitempty"`
	BatteryPercent int     `json:"battery_percent,omitempty"`
	BatteryState   string  `json:"battery_state,omitempty"`
	AnnounceRate   float64 `json:"incoming_announce_frequency,omitempty"`
}

type RNSStatus struct {
	TransportID string         `json:"transport_id"`
	Interfaces  []RNSInterface `json:"interfaces"`
	UpdatedAt   time.Time
	RawError    string
}

type AnnouncedPeer struct {
	DestHash string
	Label    string
	Hops     int
	TS       string
	LastSeen time.Time
}

func (d *Desktop) recordAnnouncePeer(ev BridgeEvent) {
	hash := extractHexHash(ev.Dest)
	if hash == "" {
		return
	}
	label := strings.TrimSpace(strings.ReplaceAll(ev.Data, "?", ""))
	if label == "" {
		if len(hash) > 12 {
			label = "node:" + hash[:12]
		} else {
			label = "node:" + hash
		}
	}
	for i, existing := range d.AnnouncedPeers {
		if strings.EqualFold(existing.DestHash, hash) {
			d.AnnouncedPeers[i].Label = label
			d.AnnouncedPeers[i].Hops = ev.Hops
			d.AnnouncedPeers[i].TS = ev.TS
			d.AnnouncedPeers[i].LastSeen = time.Now()
			return
		}
	}
	d.AnnouncedPeers = append(d.AnnouncedPeers, AnnouncedPeer{
		DestHash: hash,
		Label:    label,
		Hops:     ev.Hops,
		TS:       ev.TS,
		LastSeen: time.Now(),
	})
	if len(d.AnnouncedPeers) > 24 {
		d.AnnouncedPeers = d.AnnouncedPeers[len(d.AnnouncedPeers)-24:]
	}
}

func (d *Desktop) cycleAnnouncePeerForMicron() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.AnnouncedPeers) == 0 {
		d.MicronStatus = "NO ANNOUNCES YET"
		return
	}
	d.MicronPeerIdx = (d.MicronPeerIdx + 1) % len(d.AnnouncedPeers)
	peer := d.AnnouncedPeers[d.MicronPeerIdx]
	d.MicronDest = peer.DestHash
	p := strings.TrimSpace(d.MicronPath)
	if p == "" {
		p = "/page/index.mu"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	d.MicronURL = fmt.Sprintf("nomad://%s:%s", peer.DestHash, p)
	d.MicronStatus = fmt.Sprintf("PEER %d/%d (%s)", d.MicronPeerIdx+1, len(d.AnnouncedPeers), peer.Label)
	d.log.Logf("DEBUG", "selected announce peer #%d for Micron: %s", d.MicronPeerIdx+1, peer.DestHash)
}

func (d *Desktop) cycleAnnouncePeerForRRC() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.AnnouncedPeers) == 0 {
		d.RRCNote = "NO ANNOUNCES YET"
		return
	}
	d.RRCPeerIdx = (d.RRCPeerIdx + 1) % len(d.AnnouncedPeers)
	peer := d.AnnouncedPeers[d.RRCPeerIdx]
	d.RRCTarget = peer.DestHash
	d.RRCNote = fmt.Sprintf("PEER %d/%d -> %s", d.RRCPeerIdx+1, len(d.AnnouncedPeers), peer.Label)
	d.log.Logf("DEBUG", "selected announce peer #%d for RRC: %s", d.RRCPeerIdx+1, peer.DestHash)
}

func pollOffGridHardware() string {
	batStr := "AC/PWR"
	if entries, err := os.ReadDir("/sys/class/power_supply"); err == nil {
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, "BAT") {
				capBytes, capErr := os.ReadFile(filepath.Join("/sys/class/power_supply", name, "capacity"))
				stBytes, _ := os.ReadFile(filepath.Join("/sys/class/power_supply", name, "status"))
				if capErr == nil {
					capVal := strings.TrimSpace(string(capBytes))
					stVal := strings.TrimSpace(string(stBytes))
					flag := ""
					if strings.EqualFold(stVal, "Charging") {
						flag = "+"
					} else if strings.EqualFold(stVal, "Discharging") {
						flag = "-"
					}
					batStr = fmt.Sprintf("BAT:%s%%%s", capVal, flag)
					break
				}
			}
		}
	}

	rnodeFound := false
	for _, pat := range []string{"/dev/ttyUSB*", "/dev/ttyACM*", "/dev/cu.usb*"} {
		if matches, err := filepath.Glob(pat); err == nil && len(matches) > 0 {
			rnodeFound = true
			break
		}
	}
	rnodeStr := "RNODE:NONE"
	if rnodeFound {
		rnodeStr = "RNODE:USB"
	}
	return batStr + " | " + rnodeStr
}

func (d *Desktop) refreshTopologyAsync() {
	d.mu.Lock()
	sock := d.sockPath
	d.TopoStatus = "REFRESHING RNS path_table..."
	d.mu.Unlock()

	go func() {
		resp, err := bridgeRequest(sock, map[string]any{"cmd": "get_topology"})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			// Fallback to AnnouncedPeers when bridge is offline
			var fallback []string
			for _, p := range d.AnnouncedPeers {
				fallback = append(fallback, fmt.Sprintf("%s|%d", p.DestHash, p.Hops))
			}
			d.TopoNodes = fallback
			d.TopoStatus = fmt.Sprintf("OFFLINE CACHE (%d peers)", len(fallback))
			return
		}
		d.TopoNodes = resp.Lines
		d.TopoStatus = fmt.Sprintf("LIVE MESH (%d routes)", len(resp.Lines))
	}()
}

func (d *Desktop) cyclePropagationNodeFromAnnounces() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.PropNodeList) == 0 {
		if len(d.AnnouncedPeers) == 0 {
			d.ComposeNote = "NO PROPAGATION ANNOUNCES YET"
			return
		}
		d.PropNodeIdx = (d.PropNodeIdx + 1) % len(d.AnnouncedPeers)
		peer := d.AnnouncedPeers[d.PropNodeIdx]
		d.PropagationNode = peer.DestHash
		d.ComposeNote = fmt.Sprintf("PROP PEER %d/%d: %s", d.PropNodeIdx+1, len(d.AnnouncedPeers), peer.Label)
		return
	}
	d.PropNodeIdx = (d.PropNodeIdx + 1) % len(d.PropNodeList)
	parts := strings.SplitN(d.PropNodeList[d.PropNodeIdx], "|", 3)
	d.PropagationNode = parts[0]
	lbl := parts[0]
	if len(parts) >= 2 && parts[1] != "" {
		lbl = parts[1]
	}
	d.ComposeNote = fmt.Sprintf("PROP NODE %d/%d: %s", d.PropNodeIdx+1, len(d.PropNodeList), lbl)
}

// loraRegions are the band presets SET LORA knows (bridge.py LORA_PRESETS),
// with OFF last.
var loraRegions = []string{"US915", "US915_LR", "EU868", "EU433", "AU915", "AS923", "CN470", "OFF"}

func (d *Desktop) cycleLoraRegion() {
	cur := strings.ToUpper(strings.TrimSpace(d.LoraRegion))
	next := loraRegions[0]
	for i, r := range loraRegions {
		if r == cur {
			next = loraRegions[(i+1)%len(loraRegions)]
			break
		}
	}
	d.LoraRegion = next
}

func loraRegionSummary(code string) string {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "OFF":
		return "OFF: no RNode interface managed by retic-de"
	case "US915_LR":
		return "US915_LR: 915.000 MHz | BW 125kHz | SF10 | CR 4:5 | 22dBm"
	case "EU868":
		return "EU868: 869.525 MHz | BW 125kHz | SF8 | CR 4:5 | 14dBm"
	case "EU433":
		return "EU433: 433.600 MHz | BW 125kHz | SF8 | CR 4:5 | 10dBm"
	case "AU915":
		return "AU915: 925.875 MHz | BW 250kHz | SF9 | CR 4:5 | 20dBm"
	case "AS923":
		return "AS923: 920.500 MHz | BW 125kHz | SF8 | CR 4:5 | 16dBm"
	case "CN470":
		return "CN470: 470.300 MHz | BW 125kHz | SF9 | CR 4:5 | 17dBm"
	default:
		return "US915: 914.875 MHz | BW 125kHz | SF8 | CR 4:5 | 22dBm"
	}
}

func (d *Desktop) scanOrCycleSerialPortsAsync() {
	d.mu.Lock()
	sock := d.sockPath
	ports := append([]string(nil), d.SerialPorts...)
	idx := d.SerialPortIdx
	d.mu.Unlock()

	if len(ports) == 0 {
		d.LoraNote = "SCANNING serial ports (/dev/ttyACM*, /dev/ttyUSB*)..."
		go func() {
			resp, err := bridgeRequest(sock, map[string]any{"cmd": "list_serial_ports"})
			d.mu.Lock()
			defer d.mu.Unlock()
			if err != nil || len(resp.Lines) == 0 {
				var found []string
				for _, pat := range []string{"/dev/ttyACM*", "/dev/ttyUSB*", "/dev/cu.usb*"} {
					if m, _ := filepath.Glob(pat); len(m) > 0 {
						found = append(found, m...)
					}
				}
				d.SerialPorts = found
			} else {
				d.SerialPorts = resp.Lines
			}
			if len(d.SerialPorts) == 0 {
				d.LoraNote = "NO USB/UART serial ports detected"
				return
			}
			d.SerialPortIdx = 0
			d.LoraPort = d.SerialPorts[0]
			d.LoraNote = fmt.Sprintf("SERIAL 1/%d: %s", len(d.SerialPorts), d.LoraPort)
		}()
		return
	}

	d.mu.Lock()
	nextIdx := (idx + 1) % len(ports)
	d.SerialPortIdx = nextIdx
	d.LoraPort = ports[nextIdx]
	d.LoraNote = fmt.Sprintf("SERIAL %d/%d: %s", nextIdx+1, len(ports), d.LoraPort)
	d.mu.Unlock()
}

// applyLoraRegionAsync writes an RNode interface for the selected band and
// serial port into the Reticulum config (through the bridge) and restarts the
// bridge so the radio comes up on it. It changes what the radio transmits on,
// so it takes two presses: the first only says what will happen.
func (d *Desktop) applyLoraRegionAsync() {
	d.mu.Lock()
	reg := strings.ToUpper(strings.TrimSpace(d.LoraRegion))
	if reg == "" {
		reg = "US915"
		d.LoraRegion = reg
	}
	port := strings.TrimSpace(d.LoraPort)
	sock := d.sockPath
	key := reg + "|" + port
	if d.loraConfirmKey != key || time.Now().After(d.loraConfirmUntil) {
		d.loraConfirmKey = key
		d.loraConfirmUntil = time.Now().Add(8 * time.Second)
		portLbl := port
		if portLbl == "" {
			portLbl = "auto-detected port"
		}
		if reg == "OFF" {
			d.LoraNote = "PRESS SET LORA AGAIN to remove the RNode interface from the Reticulum config"
		} else {
			d.LoraNote = "PRESS SET LORA AGAIN to set the radio on " + portLbl + " to " + loraRegionSummary(reg)
		}
		d.mu.Unlock()
		return
	}
	d.loraConfirmKey = ""
	d.LoraNote = "WRITING Reticulum config (" + reg + ")..."
	d.mu.Unlock()

	d.saveConfig()
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":    "set_lora_region",
			"region": reg,
			"port":   port,
		})
		d.mu.Lock()
		restartBridge := false
		switch {
		case err != nil:
			d.LoraNote = "ERR: bridge offline (" + err.Error() + ")"
		case !resp.OK:
			d.LoraNote = "ERR: " + resp.Err
		case resp.Restart == "bridge":
			d.LoraNote = "SAVED: " + resp.Note + " - restarting bridge to apply"
			restartBridge = true
		case resp.Restart == "rnsd":
			d.LoraNote = "SAVED: " + resp.Note + " - restart rnsd to apply (it owns the radio)"
		default:
			d.LoraNote = "OK: " + resp.Note
		}
		d.mu.Unlock()
		if restartBridge {
			d.restartBridgeProcessAsync()
		}
	}()
}

func (d *Desktop) pruneStalePeersAsync() {
	d.mu.Lock()
	sock := d.sockPath
	cutoff := time.Now().Add(-60 * time.Minute)
	var kept []AnnouncedPeer
	for _, p := range d.AnnouncedPeers {
		if p.LastSeen.IsZero() || p.LastSeen.After(cutoff) {
			kept = append(kept, p)
		}
	}
	prunedLocal := len(d.AnnouncedPeers) - len(kept)
	d.AnnouncedPeers = kept
	d.mu.Unlock()

	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":       "prune_peers",
			"max_age_s": 3600,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err == nil && resp.OK {
			sum := fmt.Sprintf("PRUNED (%s, local -%d)", resp.Note, prunedLocal)
			d.TopoStatus = sum
			d.LastPruneSummary = sum + " @ " + time.Now().Format("15:04:05")
		}
	}()
}

func pollRNStatus(log *Logger) RNSStatus {
	start := time.Now()
	// rnstatus runs on the UI thread (startup and F5). Bound it so a hung
	// Reticulum instance can freeze the window for a few seconds at most,
	// instead of for as long as rnstatus cares to wait.
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "rnstatus", "-j")
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	if ctx.Err() != nil {
		err = fmt.Errorf("timed out after 4s")
	}
	if err != nil {
		log.Logf("WARN", "rnstatus -j failed (%v) in %s; no interface telemetry", err, time.Since(start).Round(time.Millisecond))
		// Report the failure as it is: no interfaces, no invented counters.
		reason := "rnstatus failed: " + err.Error()
		if errors.Is(err, exec.ErrNotFound) {
			reason = "rnstatus not installed (pip install rns)"
		}
		return RNSStatus{
			UpdatedAt: time.Now(),
			RawError:  reason,
		}
	}
	var st RNSStatus
	if jsonErr := json.Unmarshal(out.Bytes(), &st); jsonErr != nil {
		log.Logf("ERROR", "rnstatus JSON parse failed: %v", jsonErr)
		return RNSStatus{
			UpdatedAt: time.Now(),
			RawError:  "rnstatus parse error: " + jsonErr.Error(),
		}
	}
	st.UpdatedAt = time.Now()
	log.Logf("INFO", "rnstatus polled in %s (transport=%s, interfaces=%d)",
		time.Since(start).Round(time.Millisecond), st.TransportID, len(st.Interfaces))
	return st
}

func (d *Desktop) announceOnNetworkAsync(sourceTag string) {
	d.mu.Lock()
	sock := d.sockPath
	callsign := strings.TrimSpace(d.UserName)
	if callsign == "" {
		callsign = "OPERATOR"
	}
	d.ContactNote = "ANNOUNCING " + callsign + " on Reticulum mesh..."
	d.LoraNote = "ANNOUNCING " + callsign + " on Reticulum mesh..."
	d.mu.Unlock()

	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":      "announce",
			"callsign": callsign,
			"name":     callsign,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		ts := time.Now().Format("15:04:05")
		if err != nil {
			d.Announces = append(d.Announces, fmt.Sprintf("%s [LOCAL ANNOUNCE] %s (bridge offline)", ts, callsign))
			if len(d.Announces) > 25 {
				d.Announces = d.Announces[len(d.Announces)-25:]
			}
			d.ContactNote = "LOCAL ANNOUNCE queued for " + callsign + " (bridge offline)"
			d.LoraNote = "LOCAL ANNOUNCE queued for " + callsign + " (bridge offline)"
			return
		}
		if resp.OK {
			note := "ANNOUNCED " + callsign + " on mesh"
			if resp.Note != "" {
				note = "ANNOUNCED: " + resp.Note
			}
			d.Announces = append(d.Announces, fmt.Sprintf("%s [SELF ANNOUNCE] %s", ts, callsign))
			if len(d.Announces) > 25 {
				d.Announces = d.Announces[len(d.Announces)-25:]
			}
			d.ContactNote = note
			d.LoraNote = note
		} else {
			errMsg := "ANNOUNCE ERR: " + resp.Err
			d.ContactNote = errMsg
			d.LoraNote = errMsg
		}
		_ = sourceTag
	}()
}
