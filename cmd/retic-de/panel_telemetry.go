package main

import (
	"fmt"
	rl "github.com/gen2brain/raylib-go/raylib"
	"path/filepath"
)

// drawTelemetryPanel draws the Telemetry panel's contents and handles its input.
func (d *Desktop) drawTelemetryPanel(p *Panel, x, y, maxY int32, mouse rl.Vector2, announces []string, messages []LXMFMessage, selectedMsg int) {
	innerW := p.Rect.Width - 20
	if innerW < 150 {
		innerW = 150
	}
	// Regional LoRa Radio Standards Bar: [BAND: US915] [SERIAL] [SET LORA]
	bGapR := float32(4)
	rUnit := (innerW - 4*bGapR) / 5
	if rUnit < 52 {
		rUnit = 52
	}
	rRegBtn := rl.NewRectangle(float32(x), float32(y), rUnit, 20)
	rSerBtn := rl.NewRectangle(float32(x)+(rUnit+bGapR), float32(y), rUnit, 20)
	rAppBtn := rl.NewRectangle(float32(x)+2*(rUnit+bGapR), float32(y), rUnit, 20)
	rAckBtn := rl.NewRectangle(float32(x)+3*(rUnit+bGapR), float32(y), rUnit, 20)
	rAnnNow := rl.NewRectangle(float32(x)+4*(rUnit+bGapR), float32(y), rUnit, 20)
	drawBevelBox(rRegBtn, ColBg, ColAmber, ColBorderLo)
	drawBevelBox(rSerBtn, ColBg, ColPhosphor, ColBorderLo)
	drawBevelBox(rAppBtn, ColTitleAct, ColPhosphor, ColBorderLo)
	ackCol := ColDim
	ackLbl := "ACK:OFF"
	if d.AutoAckEnabled {
		ackCol = ColPhosphor
		ackLbl = "ACK:ON"
	}
	drawBevelBox(rAckBtn, ColBg, ackCol, ColBorderLo)
	drawBevelBox(rAnnNow, ColTitleAct, ColAmber, ColBorderLo)
	serLbl := "SER:AUTO"
	if d.LoraPort != "" {
		serLbl = filepath.Base(d.LoraPort)
	}
	drawCenteredLabel(rRegBtn, d.LoraRegion, int32(rRegBtn.Y)+5, 10, ColAmber)
	drawCenteredLabel(rSerBtn, serLbl, int32(rSerBtn.Y)+5, 10, ColPhosphor)
	drawCenteredLabel(rAppBtn, "SET LORA", int32(rAppBtn.Y)+5, 10, ColPhosphor)
	drawCenteredLabel(rAckBtn, ackLbl, int32(rAckBtn.Y)+5, 10, ackCol)
	drawCenteredLabel(rAnnNow, "ANNOUNCE", int32(rAnnNow.Y)+5, 10, ColAmber)
	if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
		switch {
		case rl.CheckCollisionPointRec(mouse, rRegBtn):
			d.cycleLoraRegion()
			d.LoraNote = loraRegionSummary(d.LoraRegion)
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rSerBtn):
			d.scanOrCycleSerialPortsAsync()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rAppBtn):
			d.applyLoraRegionAsync()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rAckBtn):
			d.toggleAutoAckAsync()
			d.LoraNote = "AUTO-ACK responder toggled (/ping & /status)"
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rAnnNow):
			d.announceOnNetworkAsync("RNS")
			d.playChirp()
		}
	}
	y += 24
	if y < maxY {
		rl.DrawText(fitTextToWidth(loraRegionSummary(d.LoraRegion), 11, innerW), x, y, 11, ColDim)
		y += 15
	}
	if y < maxY {
		bState := "OFFLINE"
		if d.bridgeLive && !d.BridgeLastSeen.IsZero() {
			bState = fmt.Sprintf("LIVE (#%d, seen %s)", d.BridgeConnects, d.BridgeLastSeen.Format("15:04:05"))
		}
		if d.LastPruneSummary != "" {
			bState += " | " + d.LastPruneSummary
		}
		rl.DrawText(fitTextToWidth("BRIDGE: "+bState, 11, innerW), x, y, 11, ColDim)
		y += 15
	}
	if y < maxY {
		y = d.drawPropHostRow(x, y, innerW, mouse)
	}
	if d.LoraNote != "" && y < maxY {
		rl.DrawText(fitTextToWidth(d.LoraNote, 11, innerW), x, y, 11, ColAmber)
		y += 15
	}

	if d.Status.RawError != "" && y < maxY {
		rl.DrawText(fitTextToWidth("RNS: "+d.Status.RawError, 11, innerW), x, y, 11, ColAmber)
		y += 16
	}
	for idx, iface := range d.Status.Interfaces {
		if y >= maxY {
			break
		}
		st := "[UP]"
		col := ColPhosphor
		if !iface.Status {
			st = "[DN]"
			col = ColAlert
		}
		selMark := "  "
		if idx == d.SelectedIface {
			selMark = "> "
		}
		rl.DrawText(fitTextToWidth(fmt.Sprintf("%s%s %s", selMark, st, iface.Name), 12, innerW), x, y, 12, col)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) &&
			rl.CheckCollisionPointRec(mouse, rl.NewRectangle(float32(x), float32(y), innerW, 16)) {
			d.SelectedIface = idx
			d.playChirp()
		}
		y += 15
		if y < maxY {
			stats := fmt.Sprintf("   RX:%dB TX:%dB", iface.RxB, iface.TxB)
			if iface.Noise != 0 {
				stats += fmt.Sprintf(" NOISE:%.1fdBm", iface.Noise)
			}
			if idx == d.SelectedIface {
				if iface.Bitrate > 0 {
					stats += fmt.Sprintf(" RATE:%dbps", iface.Bitrate)
				}
				if iface.AirtimeShort > 0 || iface.ChannelLoad > 0 {
					stats += fmt.Sprintf(" AIR:%.1f%% LOAD:%.1f%%", iface.AirtimeShort, iface.ChannelLoad)
				}
				if iface.BatteryPercent > 0 {
					stats += fmt.Sprintf(" BAT:%d%%", iface.BatteryPercent)
				}
			}
			rl.DrawText(fitTextToWidth(stats, 11, innerW), x, y, 11, ColDim)
			y += 17
		}
	}
	if y+24 < maxY {
		rl.DrawLine(x, y, x+int32(innerW)-2, y, ColDim)
		y += 7
		rl.DrawText(fitTextToWidth("LIVE ANNOUNCE STREAM:", 11, innerW-74), x, y, 11, ColAmber)
		rAddLastAnn := rl.NewRectangle(float32(x)+innerW-68, float32(y)-2, 68, 16)
		drawBevelBox(rAddLastAnn, ColTitleAct, ColPhosphor, ColBorderLo)
		drawCenteredLabel(rAddLastAnn, "+ADD PEER", int32(rAddLastAnn.Y)+3, 10, ColPhosphor)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rAddLastAnn) {
			d.mu.Lock()
			hasPeer := len(d.AnnouncedPeers) > 0
			var latestPeer AnnouncedPeer
			if hasPeer {
				latestPeer = d.AnnouncedPeers[len(d.AnnouncedPeers)-1]
			}
			d.mu.Unlock()
			if hasPeer {
				d.addDiscoveredPeerQuick(latestPeer)
				d.LoraNote = "SAVED PEER -> " + latestPeer.Label
			} else {
				d.LoraNote = "NO ANNOUNCES YET"
			}
			d.playChirp()
		}
		y += 15
		for _, a := range announces {
			if y >= maxY {
				break
			}
			cleanAnn := sanitizeArtForRaylib(a)
			rl.DrawText(fitTextToWidth(cleanAnn, 11, innerW), x, y, 11, ColPhosphor)
			y += 14
		}
	}

}
