package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func (d *Desktop) cycleAlertCategory() {
	cats := []string{"DISASTER", "WEATHER", "SOS", "EVAC", "PARANORMAL", "ADVISORY"}
	cur := strings.ToUpper(strings.TrimSpace(d.AlertCategory))
	next := cats[0]
	for i, c := range cats {
		if c == cur {
			next = cats[(i+1)%len(cats)]
			break
		}
	}
	d.AlertCategory = next
}

func (d *Desktop) triggerLocalTestAlert() {
	if !d.AlertsEnabled {
		d.AlertNote = "ENABLE ALERTS FIRST to test siren"
		return
	}
	callsign := strings.TrimSpace(d.UserName)
	if callsign == "" {
		callsign = "OPERATOR"
	}
	al := AlertWireMessage{
		ID:       fmt.Sprintf("test-%d", time.Now().Unix()),
		TS:       time.Now().Format("15:04:05"),
		From:     callsign + " (TEST)",
		DestHash: "local-test",
		Category: d.AlertCategory,
		Text:     ternaryStr(d.AlertCategory == "PARANORMAL", "PARANORMAL ANOMALY DETECTED - DO NOT INTERACT & VACATE AREA", "TEST EMERGENCY SIREN & BANNER VERIFICATION"),
		Verified: true,
	}
	d.mu.Lock()
	d.AlertHistory = append([]AlertWireMessage{al}, d.AlertHistory...)
	if len(d.AlertHistory) > 25 {
		d.AlertHistory = d.AlertHistory[:25]
	}
	alCopy := al
	d.ActiveAlert = &alCopy
	d.ActiveAlertUntil = time.Now().Add(10 * time.Second)
	d.mu.Unlock()
	d.AlertNote = "TRIGGERED local alert test"
	if strings.EqualFold(d.AlertCategory, "PARANORMAL") {
		d.playParanormalTone()
	} else {
		d.playSiren()
	}
}

func (d *Desktop) sendEmergencyAlertAsync() {
	d.mu.Lock()
	if !d.AlertsEnabled {
		d.AlertNote = "ERR: alerts are disabled (enable toggle first)"
		d.mu.Unlock()
		return
	}
	cd := time.Duration(d.AlertCooldownSec) * time.Second
	if cd < 5*time.Second {
		cd = 5 * time.Second
	}
	if !d.LastAlertSentAt.IsZero() && time.Since(d.LastAlertSentAt) < cd {
		rem := int((cd - time.Since(d.LastAlertSentAt)).Seconds()) + 1
		d.AlertNote = fmt.Sprintf("COOLDOWN ACTIVE: wait %ds before sending another alert", rem)
		d.mu.Unlock()
		return
	}
	text := strings.TrimSpace(d.AlertInput)
	if text == "" {
		d.AlertNote = "ERR: enter an alert message before broadcasting"
		d.mu.Unlock()
		return
	}
	cat := strings.TrimSpace(d.AlertCategory)
	if cat == "" {
		cat = "DISASTER"
	}
	target := strings.TrimSpace(d.AlertTarget)
	callsign := strings.TrimSpace(d.UserName)
	if callsign == "" {
		callsign = "OPERATOR"
	}
	fullText := fmt.Sprintf("[%s] %s", callsign, text)

	peerSet := make(map[string]bool)
	for _, c := range d.Contacts {
		if h := strings.TrimSpace(c.DestHash); h != "" {
			peerSet[h] = true
		}
	}
	for _, p := range d.AnnouncedPeers {
		if h := strings.TrimSpace(p.DestHash); h != "" {
			peerSet[h] = true
		}
	}
	var peers []string
	for h := range peerSet {
		peers = append(peers, h)
	}

	d.LastAlertSentAt = time.Now()
	d.AlertInput = ""
	d.AlertNote = "BROADCASTING [" + cat + "] emergency alert..."
	sock := d.sockPath
	d.mu.Unlock()

	d.log.Logf("WARN", "broadcasting emergency alert [%s] target=%q: %s", cat, target, fullText)
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":      "send_alert",
			"category": cat,
			"text":     fullText,
			"dest":     target,
			"peers":    peers,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		localRec := AlertWireMessage{
			ID:       fmt.Sprintf("out-%d", time.Now().Unix()),
			TS:       time.Now().Format("15:04:05"),
			From:     callsign + " (OUT)",
			DestHash: target,
			Category: cat,
			Text:     text,
			Verified: true,
		}
		d.AlertHistory = append([]AlertWireMessage{localRec}, d.AlertHistory...)
		if len(d.AlertHistory) > 25 {
			d.AlertHistory = d.AlertHistory[:25]
		}
		if err != nil {
			d.AlertNote = "LOGGED locally (bridge offline: " + err.Error() + ")"
			return
		}
		if resp.OK {
			d.AlertNote = fmt.Sprintf("BROADCAST SENT [%s] (cooldown %ds started)", cat, d.AlertCooldownSec)
		} else {
			d.AlertNote = "ERR: " + resp.Err
		}
	}()
}

func (d *Desktop) cycleAutoBeaconInterval() {
	steps := []int{0, 15, 30, 60}
	next := steps[0]
	for i, v := range steps {
		if v == d.BeaconIntervalMin {
			next = steps[(i+1)%len(steps)]
			break
		}
	}
	d.BeaconIntervalMin = next
	d.LastBeaconAt = time.Now()
	d.saveConfig()
	if next == 0 {
		d.ComposeNote = "AUTO-BEACON: OFF"
	} else {
		d.ComposeNote = fmt.Sprintf("AUTO-BEACON: every %dm", next)
	}
}

func readBatteryLevel() (pct int, discharging bool, ok bool) {
	entries, err := os.ReadDir("/sys/class/power_supply")
	if err != nil {
		return 0, false, false
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "BAT") {
			continue
		}
		capBytes, capErr := os.ReadFile(filepath.Join("/sys/class/power_supply", name, "capacity"))
		if capErr != nil {
			continue
		}
		var val int
		if _, scanErr := fmt.Sscanf(strings.TrimSpace(string(capBytes)), "%d", &val); scanErr != nil {
			continue
		}
		stBytes, _ := os.ReadFile(filepath.Join("/sys/class/power_supply", name, "status"))
		stVal := strings.TrimSpace(string(stBytes))
		return val, strings.EqualFold(stVal, "Discharging"), true
	}
	return 0, false, false
}

func (d *Desktop) runBatterySafetyDryRun(simulateShutdown bool) {
	pct, discharging, ok := readBatteryLevel()
	batDesc := "AC/PWR (no /sys BAT*)"
	if ok {
		mode := "charging/idle"
		if discharging {
			mode = "discharging"
		}
		batDesc = fmt.Sprintf("%d%% (%s)", pct, mode)
	}
	if !simulateShutdown {
		d.AlertNote = fmt.Sprintf("DRY-RUN LOW-BAT [thresh=%d%%]: sys=%s (no alert/siren fired)", d.LowBatThreshold, batDesc)
	} else {
		d.AlertNote = fmt.Sprintf("DRY-RUN SHUTDOWN [thresh=%d%%]: sys=%s (config save ok; poweroff skipped)", d.CritBatThreshold, batDesc)
	}
	d.log.Logf("INFO", "battery safety dry-run (shutdown=%v): %s", simulateShutdown, d.AlertNote)
}

func (d *Desktop) cycleLowBatThreshold() {
	steps := []int{0, 15, 20, 25, 30}
	next := steps[0]
	for i, v := range steps {
		if v == d.LowBatThreshold {
			next = steps[(i+1)%len(steps)]
			break
		}
	}
	d.LowBatThreshold = next
	d.LowBatAlerted = false
	d.saveConfig()
	if next == 0 {
		d.AlertNote = "LOW-BAT AUTO-ALERT: OFF"
	} else {
		d.AlertNote = fmt.Sprintf("LOW-BAT AUTO-ALERT: <= %d%% (discharging)", next)
	}
}

func (d *Desktop) checkScheduledTasksAndBattery() {
	// 1. Periodic background task check
	if d.TaskIntervalMin > 0 {
		if d.LastTaskRunAt.IsZero() || time.Since(d.LastTaskRunAt) >= time.Duration(d.TaskIntervalMin)*time.Minute {
			d.LastTaskRunAt = time.Now()
			d.runPeriodicTaskNowAsync(false)
		}
	}

	// 2. Battery level check (low-battery auto-alert & critical-battery auto-shutdown)
	if d.LowBatThreshold <= 0 && d.CritBatThreshold <= 0 {
		return
	}
	pct, discharging, ok := readBatteryLevel()
	if !ok {
		return
	}
	d.mu.Lock()
	if !discharging || (d.LowBatThreshold > 0 && pct > d.LowBatThreshold+3) {
		d.LowBatAlerted = false
	}
	if !discharging || (d.CritBatThreshold > 0 && pct > d.CritBatThreshold+2) {
		d.CritBatTriggered = false
	}
	if !discharging {
		d.mu.Unlock()
		return
	}

	callsign := strings.TrimSpace(d.UserName)
	if callsign == "" {
		callsign = "OPERATOR"
	}
	coords := strings.TrimSpace(d.AlertCoords)
	fireLowBat := d.LowBatThreshold > 0 && pct <= d.LowBatThreshold && !d.LowBatAlerted
	if fireLowBat {
		d.LowBatAlerted = true
	}
	d.mu.Unlock()

	if fireLowBat {
		msg := fmt.Sprintf("LOW BATTERY WARNING [%s]: %d%% remaining @ %s", callsign, pct, positionOrUnknown(coords))

		al := AlertWireMessage{
			ID:       fmt.Sprintf("bat-%d", time.Now().Unix()),
			TS:       time.Now().Format("15:04:05"),
			From:     callsign + " (PWR)",
			DestHash: "local-battery",
			Category: "ADVISORY",
			Text:     msg,
			Verified: true,
		}
		d.mu.Lock()
		d.AlertHistory = append([]AlertWireMessage{al}, d.AlertHistory...)
		if len(d.AlertHistory) > 25 {
			d.AlertHistory = d.AlertHistory[:25]
		}
		alCopy := al
		d.ActiveAlert = &alCopy
		d.ActiveAlertUntil = time.Now().Add(15 * time.Second)
		d.AlertNote = fmt.Sprintf("LOW-BAT ALERT FIRED (%d%% <= %d%%)", pct, d.LowBatThreshold)
		sock := d.sockPath
		alertsOn := d.AlertsEnabled
		d.mu.Unlock()

		d.playLowBatTone()
		if alertsOn {
			go func() {
				_, _ = bridgeRequest(sock, map[string]any{
					"cmd":      "send_alert",
					"category": "ADVISORY",
					"text":     msg,
				})
			}()
		}
		d.log.Logf("WARN", "low-battery auto-alert triggered: %s", msg)
	}

	d.mu.Lock()
	fireCritBat := d.CritBatThreshold > 0 && pct <= d.CritBatThreshold && !d.CritBatTriggered
	if fireCritBat {
		d.CritBatTriggered = true
	}
	d.mu.Unlock()

	if fireCritBat {
		critMsg := fmt.Sprintf("CRITICAL BATTERY SHUTDOWN [%s]: %d%% <= %d%% @ %s - powering off node", callsign, pct, d.CritBatThreshold, positionOrUnknown(coords))
		d.mu.Lock()
		d.AlertNote = fmt.Sprintf("CRITICAL BATTERY (%d%% <= %d%%) - SHUTTING DOWN IN 4s...", pct, d.CritBatThreshold)
		sock := d.sockPath
		alertsOn := d.AlertsEnabled
		d.mu.Unlock()

		d.log.Logf("WARN", "%s", critMsg)
		d.playSiren()
		d.saveConfig()
		d.saveContacts()
		go func() {
			if alertsOn {
				_, _ = bridgeRequest(sock, map[string]any{
					"cmd":      "send_alert",
					"category": "EVAC",
					"text":     critMsg,
				})
			}
			time.Sleep(4 * time.Second)
			_ = exec.Command("systemctl", "poweroff").Start()
		}()
	}
}

func (d *Desktop) maybeRunAutoBeacon() {
	if d.BeaconIntervalMin <= 0 {
		return
	}
	if time.Since(d.LastBeaconAt) < time.Duration(d.BeaconIntervalMin)*time.Minute {
		return
	}
	d.LastBeaconAt = time.Now()
	callsign := strings.TrimSpace(d.UserName)
	if callsign == "" {
		callsign = "OPERATOR"
	}
	coords := strings.TrimSpace(d.AlertCoords)
	text := fmt.Sprintf("BEACON [%s] %s @ %s (%s)", callsign, time.Now().Format("15:04"), positionOrUnknown(coords), d.HardwareStatus)
	go func() {
		_, _ = bridgeRequest(d.sockPath, map[string]any{
			"cmd":      "send_alert",
			"category": "ADVISORY",
			"text":     text,
		})
	}()
	d.log.Logf("INFO", "transmitted scheduled auto-beacon (%dm): %s", d.BeaconIntervalMin, text)
}

// legacySampleCoords is the made-up position older versions used as the
// default for alerts and the map.
const legacySampleCoords = "26.0523, -80.1439"

// positionOrUnknown is what alerts say about where you are.
func positionOrUnknown(coords string) string {
	if c := strings.TrimSpace(coords); c != "" {
		return c
	}
	return "position unknown"
}
