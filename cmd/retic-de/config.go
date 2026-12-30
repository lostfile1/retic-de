package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type PanelConfig struct {
	Open bool
	X    float32
	Y    float32
	W    float32
	H    float32
}

type WorkbenchConfig struct {
	Scanlines         bool
	Theme             string
	Wallpaper         string
	UserName          string
	PropagationNode   string
	LoraRegion        string
	LoraPort          string
	BeaconIntervalMin int
	AutoAckEnabled    bool
	MicronHostEnabled bool
	PropHostEnabled   bool
	PropStoreMB       int
	MapGeoView        bool
	MapZoom           int
	RNSHHostEnabled   bool
	TaskCmd           string
	TaskIntervalMin   int
	LLMEndpoint       string
	LLMModel          string
	LLMAPIKey         string
	AlertsEnabled     bool
	AlertCooldownSec  int
	AlertCoords       string
	LowBatThreshold   int
	LockHash          string // [security] lock: PBKDF2 hash of the lock passphrase
	CritBatThreshold  int
	MicronBookmarks   []string
	Panels            map[PanelID]PanelConfig
}

func defaultConfigPath() string {
	if envCfg := os.Getenv("RETIC_CONFIG_FILE"); envCfg != "" {
		return envCfg
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		return filepath.Join(home, ".config", "retic-de", "config.toml")
	}
	return "config.toml"
}

func panelConfigKey(id PanelID) string {
	switch id {
	case PanelTelemetry:
		return "telemetry"
	case PanelLXMF:
		return "lxmf"
	case PanelMicron:
		return "micron"
	case PanelRRC:
		return "rrc"
	case PanelShell:
		return "shell"
	case PanelContacts:
		return "contacts"
	case PanelAlerts:
		return "alerts"
	case PanelTransfer:
		return "transfer"
	case PanelMap:
		return "map"
	case PanelAI:
		return "ai"
	case PanelCapture:
		return "capture"
	case PanelNotes:
		return "notes"
	case PanelDM:
		return "dm"
	default:
		return fmt.Sprintf("panel_%d", int(id))
	}
}

func parsePanelConfigKey(key string) (PanelID, bool) {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "telemetry", "rns":
		return PanelTelemetry, true
	case "lxmf", "msg":
		return PanelLXMF, true
	case "micron", "mcr":
		return PanelMicron, true
	case "rrc":
		return PanelRRC, true
	case "shell", "tty":
		return PanelShell, true
	case "contacts", "adr", "peers":
		return PanelContacts, true
	case "alerts", "sos", "eas":
		return PanelAlerts, true
	case "transfer", "xfr", "files":
		return PanelTransfer, true
	case "map", "topo", "meshmap":
		return PanelMap, true
	case "ai", "llm", "llama":
		return PanelAI, true
	case "capture", "cam", "snap":
		return PanelCapture, true
	case "notes", "not", "journal":
		return PanelNotes, true
	case "dm", "chat", "direct":
		return PanelDM, true
	default:
		return 0, false
	}
}

func loadWorkbenchConfig(cfgPath string, log *Logger) (WorkbenchConfig, bool) {
	cfg := WorkbenchConfig{
		Scanlines:        true,
		Theme:            "green",
		UserName:         "OPERATOR",
		LoraRegion:       "US915",
		LLMEndpoint:      "http://127.0.0.1:8080/v1/chat/completions",
		LLMModel:         "local-model",
		TaskCmd:          "rnstatus",
		LowBatThreshold:  0, // opt-in: it broadcasts to the mesh
		CritBatThreshold: 0,
		AlertsEnabled:    true,
		AlertCooldownSec: 60,
		AlertCoords:      "",
		Panels:           make(map[PanelID]PanelConfig),
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Logf("WARN", "could not read config %s: %v", cfgPath, err)
		}
		return cfg, false
	}

	section := ""
	var curPanelID PanelID
	hasPanelSection := false

	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if idx := strings.Index(trimmed, " #"); idx != -1 {
			trimmed = strings.TrimSpace(trimmed[:idx])
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			sec := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
			section = sec
			hasPanelSection = false
			if strings.HasPrefix(sec, "panels.") {
				sub := strings.TrimPrefix(sec, "panels.")
				if pid, ok := parsePanelConfigKey(sub); ok {
					curPanelID = pid
					hasPanelSection = true
					if _, exists := cfg.Panels[pid]; !exists {
						cfg.Panels[pid] = PanelConfig{Open: true}
					}
				}
			}
			continue
		}

		eq := strings.Index(trimmed, "=")
		if eq <= 0 {
			continue
		}
		k := strings.TrimSpace(trimmed[:eq])
		v := strings.TrimSpace(trimmed[eq+1:])
		v = strings.Trim(v, "\"'")

		switch section {
		case "identity":
			if k == "name" || k == "callsign" {
				if strings.TrimSpace(v) != "" {
					cfg.UserName = strings.TrimSpace(v)
				}
			}
		case "network":
			if k == "propagation_node" || k == "prop_node" {
				cfg.PropagationNode = strings.TrimSpace(v)
			}
			if k == "lora_region" || k == "region" {
				if strings.TrimSpace(v) != "" {
					cfg.LoraRegion = strings.ToUpper(strings.TrimSpace(v))
				}
			}
			if k == "lora_port" || k == "serial_port" {
				cfg.LoraPort = strings.TrimSpace(v)
			}
			if k == "beacon_min" {
				var iv int
				if _, scanErr := fmt.Sscanf(v, "%d", &iv); scanErr == nil && iv >= 0 && iv <= 240 {
					cfg.BeaconIntervalMin = iv
				}
			}
			if k == "auto_ack" {
				cfg.AutoAckEnabled = (strings.ToLower(v) == "true" || v == "1")
			}
			if k == "prop_host" {
				cfg.PropHostEnabled = (strings.ToLower(v) == "true" || v == "1")
			}
			if k == "prop_store_mb" {
				if iv, err := strconv.Atoi(v); err == nil && iv > 0 {
					cfg.PropStoreMB = iv
				}
			}
			if k == "micron_host" {
				cfg.MicronHostEnabled = (strings.ToLower(v) == "true" || v == "1")
			}
			if k == "rnsh_host" {
				cfg.RNSHHostEnabled = (strings.ToLower(v) == "true" || v == "1")
			}
			if k == "task_cmd" {
				cfg.TaskCmd = strings.TrimSpace(v)
			}
			if k == "task_min" {
				var iv int
				if _, scanErr := fmt.Sscanf(v, "%d", &iv); scanErr == nil && iv >= 0 && iv <= 1440 {
					cfg.TaskIntervalMin = iv
				}
			}
		case "llm":
			if k == "endpoint" || k == "url" {
				if strings.TrimSpace(v) != "" {
					cfg.LLMEndpoint = strings.TrimSpace(v)
				}
			}
			if k == "model" {
				if strings.TrimSpace(v) != "" {
					cfg.LLMModel = strings.TrimSpace(v)
				}
			}
			if k == "api_key" || k == "key" {
				cfg.LLMAPIKey = strings.TrimSpace(v)
			}
		case "security":
			if k == "lock" && strings.HasPrefix(v, "pbkdf2-sha256$") {
				cfg.LockHash = v
			}
		case "alerts":
			if k == "enabled" {
				cfg.AlertsEnabled = (strings.ToLower(v) == "true" || v == "1")
			}
			if k == "cooldown_sec" || k == "cooldown" {
				var iv int
				if _, scanErr := fmt.Sscanf(v, "%d", &iv); scanErr == nil && iv >= 5 && iv <= 3600 {
					cfg.AlertCooldownSec = iv
				}
			}
			if k == "coords" || k == "location" {
				cfg.AlertCoords = strings.TrimSpace(v)
			}
			if k == "low_bat_pct" {
				var iv int
				if _, scanErr := fmt.Sscanf(v, "%d", &iv); scanErr == nil && iv >= 0 && iv <= 95 {
					cfg.LowBatThreshold = iv
				}
			}
			if k == "crit_bat_pct" {
				var iv int
				if _, scanErr := fmt.Sscanf(v, "%d", &iv); scanErr == nil && iv >= 0 && iv <= 50 {
					cfg.CritBatThreshold = iv
				}
			}
		case "micron":
			if k == "bookmark" || k == "bm" {
				bm := strings.TrimSpace(v)
				if bm != "" && strings.Contains(bm, "|") {
					cfg.MicronBookmarks = append(cfg.MicronBookmarks, bm)
				}
			}
		case "display":
			if k == "theme" {
				cfg.Theme = normalizeThemeName(v)
			}
			if k == "scanlines" {
				cfg.Scanlines = (strings.ToLower(v) == "true" || v == "1")
			}
			if k == "wallpaper" {
				cfg.Wallpaper = strings.TrimSpace(v)
			}
			if k == "map_view" {
				cfg.MapGeoView = strings.EqualFold(v, "geo")
			}
			if k == "map_zoom" {
				if iv, err := strconv.Atoi(v); err == nil {
					cfg.MapZoom = iv
				}
			}
		default:
			if hasPanelSection {
				pc := cfg.Panels[curPanelID]
				switch k {
				case "open":
					pc.Open = (strings.ToLower(v) == "true" || v == "1")
				case "x":
					var fv float32
					if _, scanErr := fmt.Sscanf(v, "%f", &fv); scanErr == nil {
						pc.X = fv
					}
				case "y":
					var fv float32
					if _, scanErr := fmt.Sscanf(v, "%f", &fv); scanErr == nil {
						pc.Y = fv
					}
				case "w":
					var fv float32
					if _, scanErr := fmt.Sscanf(v, "%f", &fv); scanErr == nil && fv > 0 {
						pc.W = fv
					}
				case "h":
					var fv float32
					if _, scanErr := fmt.Sscanf(v, "%f", &fv); scanErr == nil && fv > 0 {
						pc.H = fv
					}
				}
				cfg.Panels[curPanelID] = pc
			}
		}
	}

	log.Logf("INFO", "loaded config from %s (scanlines=%v, panels=%d)", cfgPath, cfg.Scanlines, len(cfg.Panels))
	return cfg, true
}

func (d *Desktop) applyConfig(cfg WorkbenchConfig) {
	d.LockHash = cfg.LockHash
	d.Scanlines = cfg.Scanlines
	d.applyTheme(cfg.Theme)
	if strings.TrimSpace(cfg.Wallpaper) != "" {
		d.setWallpaper(cfg.Wallpaper)
	}
	if strings.TrimSpace(cfg.UserName) != "" {
		d.UserName = strings.TrimSpace(cfg.UserName)
	}
	d.PropagationNode = strings.TrimSpace(cfg.PropagationNode)
	if strings.TrimSpace(cfg.LoraRegion) != "" {
		d.LoraRegion = strings.ToUpper(strings.TrimSpace(cfg.LoraRegion))
	}
	if strings.TrimSpace(cfg.LoraPort) != "" {
		d.LoraPort = strings.TrimSpace(cfg.LoraPort)
	}
	d.BeaconIntervalMin = cfg.BeaconIntervalMin
	d.AutoAckEnabled = cfg.AutoAckEnabled
	d.MicronHostEnabled = cfg.MicronHostEnabled
	d.PropHostEnabled = cfg.PropHostEnabled
	d.MapGeoView = cfg.MapGeoView
	if cfg.MapZoom >= mapMinZoom && cfg.MapZoom <= mapMaxZoom {
		d.MapZoom = cfg.MapZoom
	}
	if cfg.PropStoreMB > 0 {
		d.PropStoreMB = cfg.PropStoreMB
	}
	d.RNSHHostEnabled = cfg.RNSHHostEnabled
	if strings.TrimSpace(cfg.TaskCmd) != "" {
		d.TaskCmd = strings.TrimSpace(cfg.TaskCmd)
	}
	d.TaskIntervalMin = cfg.TaskIntervalMin
	d.LowBatThreshold = cfg.LowBatThreshold
	d.CritBatThreshold = cfg.CritBatThreshold
	if strings.TrimSpace(cfg.LLMEndpoint) != "" {
		d.LLMEndpoint = strings.TrimSpace(cfg.LLMEndpoint)
	}
	if strings.TrimSpace(cfg.LLMModel) != "" {
		d.LLMModel = strings.TrimSpace(cfg.LLMModel)
	}
	d.LLMAPIKey = strings.TrimSpace(cfg.LLMAPIKey)
	d.AlertsEnabled = cfg.AlertsEnabled
	if cfg.AlertCooldownSec >= 5 {
		d.AlertCooldownSec = cfg.AlertCooldownSec
	}
	if strings.TrimSpace(cfg.AlertCoords) != "" {
		d.AlertCoords = strings.TrimSpace(cfg.AlertCoords)
	}
	if len(cfg.MicronBookmarks) > 0 {
		d.MicronBookmarks = append([]string(nil), cfg.MicronBookmarks...)
		d.MicronBookmarkIx = 0
	}
	for _, p := range d.Panels {
		pc, ok := cfg.Panels[p.ID]
		if !ok {
			continue
		}
		if pc.Open || p.ID == PanelTelemetry || p.ID == PanelLXMF || p.ID == PanelMicron || p.ID == PanelRRC {
			p.Open = true
		} else {
			p.Open = false
		}
		if pc.W > 0 {
			p.Rect.Width = pc.W
		}
		if pc.H > 0 {
			p.Rect.Height = pc.H
		}
		if pc.X != 0 || pc.Y != 0 {
			p.Rect.X = pc.X
			p.Rect.Y = pc.Y
		}
	}
}

func (d *Desktop) saveConfig() {
	if d == nil || d.configPath == "" {
		return
	}
	if dir := filepath.Dir(d.configPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			d.log.Logf("WARN", "could not create config dir %s: %v", dir, err)
			return
		}
	}

	var b strings.Builder
	b.WriteString("# RETIC-DE Workbench Configuration\n\n")
	b.WriteString("[identity]\n")
	userVal := strings.ReplaceAll(strings.TrimSpace(d.UserName), "\"", "'")
	if userVal == "" {
		userVal = "OPERATOR"
	}
	b.WriteString(fmt.Sprintf("name = \"%s\"\n\n", userVal))

	b.WriteString("[network]\n")
	propVal := strings.ReplaceAll(strings.TrimSpace(d.PropagationNode), "\"", "")
	regVal := strings.ToUpper(strings.TrimSpace(d.LoraRegion))
	if regVal == "" {
		regVal = "US915"
	}
	b.WriteString(fmt.Sprintf("propagation_node = \"%s\"\n", propVal))
	b.WriteString(fmt.Sprintf("lora_region = \"%s\"\n", regVal))
	portVal := strings.ReplaceAll(strings.TrimSpace(d.LoraPort), "\"", "")
	b.WriteString(fmt.Sprintf("lora_port = \"%s\"\n", portVal))
	b.WriteString(fmt.Sprintf("beacon_min = %d\n", d.BeaconIntervalMin))
	b.WriteString(fmt.Sprintf("auto_ack = %v\n", d.AutoAckEnabled))
	b.WriteString(fmt.Sprintf("micron_host = %v\n", d.MicronHostEnabled))
	b.WriteString(fmt.Sprintf("prop_host = %v\n", d.PropHostEnabled))
	b.WriteString(fmt.Sprintf("prop_store_mb = %d\n", d.propStoreMB()))
	b.WriteString(fmt.Sprintf("rnsh_host = %v\n", d.RNSHHostEnabled))
	taskVal := strings.ReplaceAll(strings.TrimSpace(d.TaskCmd), "\"", "")
	b.WriteString(fmt.Sprintf("task_cmd = \"%s\"\n", taskVal))
	b.WriteString(fmt.Sprintf("task_min = %d\n\n", d.TaskIntervalMin))

	b.WriteString("[llm]\n")
	llmEp := strings.ReplaceAll(strings.TrimSpace(d.LLMEndpoint), "\"", "")
	llmMd := strings.ReplaceAll(strings.TrimSpace(d.LLMModel), "\"", "")
	llmKey := strings.ReplaceAll(strings.TrimSpace(d.LLMAPIKey), "\"", "")
	b.WriteString(fmt.Sprintf("endpoint = \"%s\"\n", llmEp))
	b.WriteString(fmt.Sprintf("model = \"%s\"\n", llmMd))
	if llmKey != "" {
		b.WriteString(fmt.Sprintf("api_key = \"%s\"\n", llmKey))
	}
	b.WriteString("\n")

	b.WriteString("[alerts]\n")
	b.WriteString(fmt.Sprintf("enabled = %v\n", d.AlertsEnabled))
	b.WriteString(fmt.Sprintf("cooldown_sec = %d\n", d.AlertCooldownSec))
	coordsVal := strings.ReplaceAll(strings.TrimSpace(d.AlertCoords), "\"", "'")
	b.WriteString(fmt.Sprintf("coords = \"%s\"\n", coordsVal))
	b.WriteString(fmt.Sprintf("low_bat_pct = %d\n", d.LowBatThreshold))
	b.WriteString(fmt.Sprintf("crit_bat_pct = %d\n\n", d.CritBatThreshold))

	d.mu.Lock()
	lockHash := d.LockHash
	d.mu.Unlock()
	if lockHash != "" {
		b.WriteString("[security]\n")
		b.WriteString("# Hash of the lock passphrase (the passphrase itself is never stored).\n")
		b.WriteString(fmt.Sprintf("lock = \"%s\"\n\n", lockHash))
	}

	b.WriteString("[micron]\n")
	d.mu.Lock()
	bmSnap := append([]string(nil), d.MicronBookmarks...)
	d.mu.Unlock()
	for _, bm := range bmSnap {
		cleanBm := strings.ReplaceAll(strings.TrimSpace(bm), "\"", "")
		if cleanBm != "" {
			b.WriteString(fmt.Sprintf("bookmark = \"%s\"\n", cleanBm))
		}
	}
	b.WriteString("\n")

	b.WriteString("[display]\n")
	themeVal := normalizeThemeName(d.ThemeName)
	wpVal := strings.ReplaceAll(strings.TrimSpace(d.WallpaperPath), "\"", "")
	b.WriteString(fmt.Sprintf("theme = \"%s\"\n", themeVal))
	b.WriteString(fmt.Sprintf("scanlines = %v\n", d.Scanlines))
	b.WriteString(fmt.Sprintf("wallpaper = \"%s\"\n", wpVal))
	b.WriteString(fmt.Sprintf("map_view = \"%s\"\n", ternaryStr(d.MapGeoView, "geo", "hops")))
	b.WriteString(fmt.Sprintf("map_zoom = %d\n\n", d.MapZoom))

	// Write panels in canonical PanelID order
	order := []PanelID{PanelTelemetry, PanelLXMF, PanelMicron, PanelRRC, PanelShell, PanelContacts, PanelAlerts, PanelTransfer, PanelMap, PanelAI, PanelCapture, PanelNotes, PanelDM}
	for _, pid := range order {
		var found *Panel
		for _, p := range d.Panels {
			if p.ID == pid {
				found = p
				break
			}
		}
		if found == nil {
			continue
		}
		b.WriteString(fmt.Sprintf("[panels.%s]\n", panelConfigKey(found.ID)))
		b.WriteString(fmt.Sprintf("open = %v\n", found.Open))
		b.WriteString(fmt.Sprintf("x = %.1f\n", found.Rect.X))
		b.WriteString(fmt.Sprintf("y = %.1f\n", found.Rect.Y))
		b.WriteString(fmt.Sprintf("w = %.1f\n", found.Rect.Width))
		b.WriteString(fmt.Sprintf("h = %.1f\n\n", found.Rect.Height))
	}

	if err := writeFileAtomic(d.configPath, []byte(b.String()), 0o600); err != nil {
		d.log.Logf("WARN", "failed to write config %s: %v", d.configPath, err)
		return
	}
	d.log.Logf("DEBUG", "saved config to %s", d.configPath)
}
