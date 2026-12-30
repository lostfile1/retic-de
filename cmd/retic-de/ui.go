package main

import (
	rl "github.com/gen2brain/raylib-go/raylib"
	"strings"
)

type PanelID int

type Panel struct {
	ID           PanelID
	Title        string
	Code         string
	Rect         rl.Rectangle
	Open         bool
	Dragging     bool
	DragOff      rl.Vector2
	Resizing     bool
	ResizeOff    rl.Vector2
	ScrollOffset int
	UnreadBadge  bool
}

func (d *Desktop) resetDefaultLayout(screenW, screenH int) {
	if screenW < 640 {
		screenW = 1280
	}
	if screenH < 400 {
		screenH = 720
	}
	usableW := float32(screenW) - 96
	usableH := float32(screenH) - 36
	leftW := usableW * 0.41
	rightW := usableW - leftW - 12
	topH := usableH * 0.48
	botH := usableH - topH - 12

	for _, p := range d.Panels {
		p.ScrollOffset = 0
		switch p.ID {
		case PanelTelemetry:
			p.Open = true
			p.Rect = rl.NewRectangle(12, 30, leftW, topH)
		case PanelMicron:
			p.Open = true
			p.Rect = rl.NewRectangle(12, 30+topH+12, leftW, botH)
		case PanelLXMF:
			p.Open = true
			p.Rect = rl.NewRectangle(12+leftW+12, 30, rightW, topH)
		case PanelRRC:
			p.Open = true
			p.Rect = rl.NewRectangle(12+leftW+12, 30+topH+12, rightW, botH)
		case PanelShell:
			p.Open = false
			p.Rect = rl.NewRectangle(180, 120, 560, 320)
		case PanelContacts:
			p.Open = false
			p.Rect = rl.NewRectangle(160, 96, 620, 380)
		case PanelAlerts:
			p.Open = false
			p.Rect = rl.NewRectangle(200, 84, 620, 370)
		case PanelTransfer:
			p.Open = false
			p.Rect = rl.NewRectangle(240, 120, 580, 310)
		case PanelMap:
			p.Open = false
			p.Rect = rl.NewRectangle(260, 100, 620, 380)
		case PanelAI:
			p.Open = false
			p.Rect = rl.NewRectangle(280, 130, 600, 350)
		case PanelCapture:
			p.Open = false
			p.Rect = rl.NewRectangle(220, 120, 600, 320)
		case PanelNotes:
			p.Open = false
			p.Rect = rl.NewRectangle(200, 110, 620, 360)
		case PanelDM:
			p.Open = false
			p.Rect = rl.NewRectangle(240, 96, 600, 370)
		}
	}
	d.saveConfig()
	d.log.Logf("INFO", "reset workspace layout via F4 (%dx%d)", screenW, screenH)
}

func (d *Desktop) markPanelUnread(id PanelID) {
	for _, p := range d.Panels {
		if p.ID == id {
			if !p.Open || d.Focused != id {
				p.UnreadBadge = true
			}
			return
		}
	}
}

func wrapTextToWidth(text string, fontSize int32, maxWidth float32) []string {
	clean := strings.TrimSpace(text)
	if clean == "" {
		return nil
	}
	if maxWidth <= 24 {
		return []string{fitTextToWidth(clean, fontSize, maxWidth)}
	}
	var out []string
	for _, para := range strings.Split(clean, "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		cur := words[0]
		if float32(rl.MeasureText(cur, fontSize)) > maxWidth {
			cur = fitTextToWidth(cur, fontSize, maxWidth)
		}
		for _, w := range words[1:] {
			cand := cur + " " + w
			if float32(rl.MeasureText(cand, fontSize)) <= maxWidth {
				cur = cand
			} else {
				out = append(out, cur)
				if float32(rl.MeasureText(w, fontSize)) > maxWidth {
					cur = fitTextToWidth(w, fontSize, maxWidth)
				} else {
					cur = w
				}
			}
		}
		out = append(out, cur)
	}
	return out
}

type paletteEntry struct {
	Label string
	Hint  string
	Run   func(d *Desktop, screenW, screenH int)
}

func (d *Desktop) filteredPaletteEntries() []paletteEntry {
	all := []paletteEntry{
		{"Open RNS Telemetry", "Panel: RNS", func(d *Desktop, _, _ int) { d.openPanelByID(PanelTelemetry) }},
		{"Open LXMF Mail & Compose", "Panel: MSG", func(d *Desktop, _, _ int) { d.openPanelByID(PanelLXMF) }},
		{"Open Live Direct Chat", "Panel: DM", func(d *Desktop, _, _ int) { d.openPanelByID(PanelDM) }},
		{"Open Micron Browser & Host", "Panel: MCR", func(d *Desktop, _, _ int) { d.openPanelByID(PanelMicron) }},
		{"Open Relay Comms Chat", "Panel: RRC", func(d *Desktop, _, _ int) { d.openPanelByID(PanelRRC) }},
		{"Open Contacts & Identity", "Panel: ADR", func(d *Desktop, _, _ int) { d.openPanelByID(PanelContacts) }},
		{"Open Emergency Alerts", "Panel: SOS", func(d *Desktop, _, _ int) { d.openPanelByID(PanelAlerts) }},
		{"Open File, Voice & Dead-Drops", "Panel: XFR", func(d *Desktop, _, _ int) { d.openPanelByID(PanelTransfer) }},
		{"Open Mesh Topology Radar", "Panel: MAP", func(d *Desktop, _, _ int) { d.openPanelByID(PanelMap) }},
		{"Open Local llama.cpp AI", "Panel: AI", func(d *Desktop, _, _ int) { d.openPanelByID(PanelAI) }},
		{"Open Screenshot & Webcam", "Panel: CAM", func(d *Desktop, _, _ int) { d.openPanelByID(PanelCapture) }},
		{"Open Field Journal", "Panel: NOT", func(d *Desktop, _, _ int) { d.openPanelByID(PanelNotes) }},
		{"Open Diagnostics Shell", "Panel: TTY", func(d *Desktop, _, _ int) { d.openPanelByID(PanelShell) }},
		{"Announce Node on Mesh", "Action: RNS/LXMF", func(d *Desktop, _, _ int) { d.announceOnNetworkAsync("PALETTE") }},
		{"Sync Propagation Node", "Action: LXMF Sync", func(d *Desktop, _, _ int) { d.syncPropagationNodeAsync() }},
		{"Host a Propagation Node (on/off)", "Store mail for offline peers", func(d *Desktop, _, _ int) { d.togglePropHostAsync() }},
		{"Tile Default 4-Pane Layout", "Action: F4", func(d *Desktop, sw, sh int) { d.resetDefaultLayout(sw, sh) }},
		{"Cycle Phosphor Theme", "Action: F3", func(d *Desktop, _, _ int) { d.cycleTheme() }},
		{"Toggle CRT Scanlines", "Action: F2", func(d *Desktop, _, _ int) { d.Scanlines = !d.Scanlines; d.saveConfig() }},
		{"Export USB Backup Bundle", "Action: Backup", func(d *Desktop, _, _ int) { d.exportBackupBundleAsync() }},
		{"Lock Screen", "Action: F12", func(d *Desktop, _, _ int) { d.lockScreenNow() }},
		{"Run Setup Wizard", "Callsign, passphrase, radio", func(d *Desktop, _, _ int) { d.openWizard() }},
		{"Set or Change Lock Passphrase", "Security", func(d *Desktop, _, _ int) { d.openPassDialog(passDialogSet, nil) }},
		{"Remove Lock Passphrase", "Security", func(d *Desktop, _, _ int) { d.openPassDialog(passDialogRemove, nil) }},
	}
	q := strings.ToLower(strings.TrimSpace(d.PaletteQuery))
	if q == "" {
		return all
	}
	var out []paletteEntry
	for _, it := range all {
		if strings.Contains(strings.ToLower(it.Label), q) || strings.Contains(strings.ToLower(it.Hint), q) {
			out = append(out, it)
		}
	}
	return out
}

type PhosphorTheme struct {
	Name      string
	Bg        rl.Color
	Panel     rl.Color
	TitleAct  rl.Color
	TitleInac rl.Color
	BorderHi  rl.Color
	BorderLo  rl.Color
	Phosphor  rl.Color
	Amber     rl.Color
	Alert     rl.Color
	Dim       rl.Color
}

func normalizeThemeName(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "amber", "p3", "amber-p3":
		return "amber"
	case "monochrome", "mono", "next", "nextstep", "gray", "grey":
		return "monochrome"
	case "green", "p1", "phosphor", "":
		return "green"
	default:
		return "green"
	}
}

func phosphorThemePreset(name string) PhosphorTheme {
	switch normalizeThemeName(name) {
	case "amber":
		return PhosphorTheme{
			Name:      "amber",
			Bg:        rl.NewColor(14, 11, 7, 255),
			Panel:     rl.NewColor(24, 19, 12, 255),
			TitleAct:  rl.NewColor(88, 56, 18, 255),
			TitleInac: rl.NewColor(32, 26, 18, 255),
			BorderHi:  rl.NewColor(214, 148, 54, 255),
			BorderLo:  rl.NewColor(10, 8, 5, 255),
			Phosphor:  rl.NewColor(255, 196, 82, 255),
			Amber:     rl.NewColor(255, 224, 130, 255),
			Alert:     rl.NewColor(255, 92, 68, 255),
			Dim:       rl.NewColor(156, 118, 62, 255),
		}
	case "monochrome":
		return PhosphorTheme{
			Name:      "monochrome",
			Bg:        rl.NewColor(10, 10, 10, 255),
			Panel:     rl.NewColor(20, 20, 20, 255),
			TitleAct:  rl.NewColor(66, 66, 66, 255),
			TitleInac: rl.NewColor(28, 28, 28, 255),
			BorderHi:  rl.NewColor(175, 175, 175, 255),
			BorderLo:  rl.NewColor(6, 6, 6, 255),
			Phosphor:  rl.NewColor(232, 232, 232, 255),
			Amber:     rl.NewColor(198, 198, 198, 255),
			Alert:     rl.NewColor(255, 255, 255, 255),
			Dim:       rl.NewColor(125, 125, 125, 255),
		}
	default: // "green"
		return PhosphorTheme{
			Name:      "green",
			Bg:        rl.NewColor(10, 14, 13, 255),
			Panel:     rl.NewColor(18, 24, 22, 255),
			TitleAct:  rl.NewColor(28, 72, 58, 255),
			TitleInac: rl.NewColor(26, 32, 30, 255),
			BorderHi:  rl.NewColor(88, 165, 135, 255),
			BorderLo:  rl.NewColor(8, 12, 10, 255),
			Phosphor:  rl.NewColor(110, 255, 185, 255),
			Amber:     rl.NewColor(255, 188, 66, 255),
			Alert:     rl.NewColor(255, 82, 82, 255),
			Dim:       rl.NewColor(95, 135, 118, 255),
		}
	}
}

func (d *Desktop) applyTheme(name string) {
	th := phosphorThemePreset(name)
	d.ThemeName = th.Name
	ColBg = th.Bg
	ColPanel = th.Panel
	ColTitleAct = th.TitleAct
	ColTitleInac = th.TitleInac
	ColBorderHi = th.BorderHi
	ColBorderLo = th.BorderLo
	ColPhosphor = th.Phosphor
	ColAmber = th.Amber
	ColAlert = th.Alert
	ColDim = th.Dim
}

func (d *Desktop) cycleTheme() {
	order := []string{"green", "amber", "monochrome"}
	cur := normalizeThemeName(d.ThemeName)
	next := order[0]
	for i, name := range order {
		if name == cur {
			next = order[(i+1)%len(order)]
			break
		}
	}
	d.applyTheme(next)
	d.saveConfig()
	d.log.Logf("INFO", "switched phosphor theme -> %s", next)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func clampFloat(v, minV, maxV float32) float32 {
	if maxV < minV {
		return minV
	}
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func clampPanel(p *Panel, screenW, screenH int) {
	maxW := float32(screenW) - 96
	if maxW < 360 {
		maxW = float32(screenW) - 16
	}
	if maxW < 180 {
		maxW = 180
	}
	if p.Rect.Width > maxW {
		p.Rect.Width = maxW
	}
	maxH := float32(screenH) - 36
	if maxH < 140 {
		maxH = 140
	}
	if p.Rect.Height > maxH {
		p.Rect.Height = maxH
	}
	p.Rect.X = clampFloat(p.Rect.X, 8, float32(screenW)-p.Rect.Width-8)
	p.Rect.Y = clampFloat(p.Rect.Y, 28, float32(screenH)-p.Rect.Height-8)
}

// drawCenteredLabel draws a button label centred horizontally in r, shortened
// with "..." if it does not fit. y keeps each button's own vertical offset.
func drawCenteredLabel(r rl.Rectangle, text string, y int32, size int32, col rl.Color) {
	t := fitTextToWidth(text, size, r.Width-6)
	if t == "" {
		return
	}
	x := int32(r.X + (r.Width-float32(rl.MeasureText(t, size)))/2)
	rl.DrawText(t, x, y, size, col)
}

func drawBevelBox(r rl.Rectangle, fill, hi, lo rl.Color) {
	rl.DrawRectangleRec(r, fill)
	rl.DrawLineEx(rl.NewVector2(r.X, r.Y), rl.NewVector2(r.X+r.Width, r.Y), 1.5, hi)
	rl.DrawLineEx(rl.NewVector2(r.X, r.Y), rl.NewVector2(r.X, r.Y+r.Height), 1.5, hi)
	rl.DrawLineEx(rl.NewVector2(r.X, r.Y+r.Height), rl.NewVector2(r.X+r.Width, r.Y+r.Height), 1.5, lo)
	rl.DrawLineEx(rl.NewVector2(r.X+r.Width, r.Y), rl.NewVector2(r.X+r.Width, r.Y+r.Height), 1.5, lo)
}

func readLineInput(buf *string, maxLen int) {
	for key := rl.GetCharPressed(); key > 0; key = rl.GetCharPressed() {
		if key >= 32 && key <= 125 && len(*buf) < maxLen {
			*buf += string(rune(key))
		}
	}
	if rl.IsKeyPressed(rl.KeyBackspace) && len(*buf) > 0 {
		*buf = (*buf)[:len(*buf)-1]
	}
}

func fitTextToWidth(text string, fontSize int32, maxWidth float32) string {
	if maxWidth <= 12 || text == "" {
		return ""
	}
	if float32(rl.MeasureText(text, fontSize)) <= maxWidth {
		return text
	}
	const ellipsis = "..."
	if float32(rl.MeasureText(ellipsis, fontSize)) > maxWidth {
		return ""
	}
	runes := []rune(text)
	lo, hi := 0, len(runes)
	best := ellipsis
	for lo <= hi {
		mid := (lo + hi) / 2
		cand := string(runes[:mid]) + ellipsis
		if float32(rl.MeasureText(cand, fontSize)) <= maxWidth {
			best = cand
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return best
}

func sanitizeArtForRaylib(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case '─', '━', '═', '┄', '┅', '┈', '┉', '╴', '╶', '╸', '╺', '―':
			b.WriteByte('-')
		case '│', '┃', '║', '┆', '┇', '┊', '┋', '▏', '▎', '▍', '▌', '▋', '▊', '▉', '▐':
			b.WriteByte('|')
		case '┌', '┍', '┎', '┏', '┐', '┑', '┒', '┓', '└', '┕', '┖', '┗', '┘', '┙', '┚', '┛',
			'├', '┝', '┞', '┟', '┠', '┡', '┢', '┣', '┤', '┥', '┦', '┧', '┨', '┩', '┪', '┫',
			'┬', '┭', '┮', '┯', '┰', '┱', '┲', '┳', '┴', '┵', '┶', '┷', '┸', '┹', '┺', '┻',
			'┼', '┽', '┾', '┿', '╀', '╁', '╂', '╃', '╄', '╅', '╆', '╇', '╈', '╉', '╊', '╋',
			'╔', '╗', '╚', '╝', '╠', '╣', '╦', '╩', '╬', '╒', '╓', '╕', '╖', '╘', '╙', '╛', '╜', '╞', '╟', '╡', '╢', '╤', '╥', '╧', '╨', '╪', '╫':
			b.WriteByte('+')
		case '█', '▀', '▄', '░', '▒', '▓', '■', '□', '▪', '▫', '◆', '◇', '●', '○':
			b.WriteByte('#')
		case '•', '·', '∙':
			b.WriteByte('*')
		case '←', '⇐':
			b.WriteString("<-")
		case '→', '⇒':
			b.WriteString("->")
		case '↑', '⇑':
			b.WriteByte('^')
		case '↓', '⇓':
			b.WriteByte('v')
		case '“', '”':
			b.WriteByte('"')
		case '‘', '’':
			b.WriteByte('\'')
		case '–', '—':
			b.WriteByte('-')
		default:
			if r >= 32 && r <= 126 {
				b.WriteRune(r)
			} else if r == '\t' {
				b.WriteString("    ")
			} else if r > 126 {
				b.WriteByte(' ')
			}
		}
	}
	return b.String()
}

func (d *Desktop) drawPanelContent(p *Panel) {
	x := int32(p.Rect.X) + 10
	y := int32(p.Rect.Y) + 30
	maxY := int32(p.Rect.Y+p.Rect.Height) - 18
	mouse := rl.GetMousePosition()

	d.mu.Lock()
	announces := append([]string(nil), d.Announces...)
	messages := append([]LXMFMessage(nil), d.Messages...)
	selectedMsg := d.SelectedMsg
	d.mu.Unlock()

	switch p.ID {
	case PanelTelemetry:
		d.drawTelemetryPanel(p, x, y, maxY, mouse, announces, messages, selectedMsg)
	case PanelLXMF:
		d.drawLXMFPanel(p, x, y, maxY, mouse, announces, messages, selectedMsg)
	case PanelMicron:
		d.drawMicronPanel(p, x, y, maxY, mouse, announces, messages, selectedMsg)
	case PanelRRC:
		d.drawRRCPanel(p, x, y, maxY, mouse, announces, messages, selectedMsg)
	case PanelShell:
		d.drawShellPanel(p, x, y, maxY, mouse, announces, messages, selectedMsg)
	case PanelContacts:
		d.drawContactsPanel(p, x, y, maxY, mouse, announces, messages, selectedMsg)
	case PanelAlerts:
		d.drawAlertsPanel(p, x, y, maxY, mouse, announces, messages, selectedMsg)
	case PanelTransfer:
		d.drawTransferPanel(p, x, y, maxY, mouse, announces, messages, selectedMsg)
	case PanelMap:
		d.drawMapPanel(p, x, y, maxY, mouse, announces, messages, selectedMsg)
	case PanelAI:
		d.drawAIPanel(p, x, y, maxY, mouse, announces, messages, selectedMsg)
	case PanelCapture:
		d.drawCapturePanel(p, x, y, maxY, mouse, announces, messages, selectedMsg)
	case PanelNotes:
		d.drawNotesPanel(p, x, y, maxY, mouse, announces, messages, selectedMsg)
	case PanelDM:
		d.drawDMPanel(p, x, y, maxY, mouse, announces, messages, selectedMsg)
	}
}

func ternaryCol(cond bool, a, b rl.Color) rl.Color {
	if cond {
		return a
	}
	return b
}

func ternaryStr(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}
