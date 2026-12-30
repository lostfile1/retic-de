package main

import (
	"fmt"
	"strings"

	rl "github.com/gen2brain/raylib-go/raylib"
)

// Hosting an LXMF propagation node: the bridge stores mail for peers that are
// offline and hands it over when they sync. The setting lives in config.toml
// ([network] prop_host, prop_store_mb) and is pushed to every new bridge.

// PropHostStats is the bridge's summary, sent with every poll.
type PropHostStats struct {
	On       bool   `json:"on"`
	Wanted   bool   `json:"wanted"`
	LimitMB  int    `json:"limit_mb"`
	Count    int    `json:"count"`
	Bytes    int64  `json:"bytes"`
	Peers    int    `json:"peers"`
	Served   int    `json:"served"`
	Received int    `json:"received"`
	Dest     string `json:"dest"`
}

const defaultPropStoreMB = 500 // same default as LXMF's own lxmd

func (d *Desktop) propStoreMB() int {
	if d.PropStoreMB > 0 {
		return d.PropStoreMB
	}
	return defaultPropStoreMB
}

// pushPropHost tells the bridge whether to host (called on every reconnect).
func (d *Desktop) pushPropHost(sock string) {
	d.mu.Lock()
	on := d.PropHostEnabled
	mb := d.propStoreMB()
	name := strings.TrimSpace(d.UserName)
	d.mu.Unlock()
	if !on {
		return
	}
	_, _ = bridgeRequest(sock, map[string]any{"cmd": "set_prop_host", "enabled": true, "store_mb": mb, "name": name})
}

func (d *Desktop) togglePropHostAsync() {
	d.mu.Lock()
	next := !d.PropHostEnabled
	d.PropHostEnabled = next
	mb := d.propStoreMB()
	name := strings.TrimSpace(d.UserName)
	sock := d.sockPath
	d.LoraNote = "PROP HOST: switching " + ternaryStr(next, "on", "off") + "..."
	d.mu.Unlock()
	d.saveConfig()
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{"cmd": "set_prop_host", "enabled": next, "store_mb": mb, "name": name})
		d.mu.Lock()
		defer d.mu.Unlock()
		switch {
		case err != nil:
			d.LoraNote = "PROP HOST: saved; applies when the bridge is running"
		case !resp.OK:
			d.PropHostEnabled = false
			d.LoraNote = "ERR: " + resp.Err
		case next:
			d.LoraNote = "PROP HOST:ON - storing mail for offline peers (up to " + fmt.Sprint(mb) + " MB)"
		default:
			d.LoraNote = "PROP HOST:OFF"
		}
	}()
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// propHostSummary is the one-line status shown in the RNS panel.
func propHostSummary(enabled bool, st PropHostStats, limitMB int) string {
	switch {
	case !enabled:
		return "PROP NODE: off (stores mail for offline peers)"
	case !st.On:
		return "PROP NODE: on (starts when the bridge is online)"
	}
	return fmt.Sprintf("PROP NODE: %d msg, %s / %d MB | %d peers | served %d",
		st.Count, humanBytes(st.Bytes), limitMB, st.Peers, st.Served)
}

// drawPropHostRow draws the status line and its toggle; returns the new y.
func (d *Desktop) drawPropHostRow(x, y int32, innerW float32, mouse rl.Vector2) int32 {
	d.mu.Lock()
	enabled := d.PropHostEnabled
	st := d.PropHost
	limit := d.propStoreMB()
	d.mu.Unlock()
	btnW := float32(92)
	btn := rl.NewRectangle(float32(x)+innerW-btnW, float32(y)-2, btnW, 16)
	col := ColDim
	if enabled {
		col = ColPhosphor
	}
	drawBevelBox(btn, ColBg, col, ColBorderLo)
	drawCenteredLabel(btn, ternaryStr(enabled, "PROP HOST:ON", "PROP HOST:OFF"), int32(btn.Y)+3, 9, col)
	rl.DrawText(fitTextToWidth(propHostSummary(enabled, st, limit), 11, innerW-btnW-8), x, y, 11, col)
	if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, btn) {
		d.togglePropHostAsync()
		d.playChirp()
	}
	return y + 16
}
