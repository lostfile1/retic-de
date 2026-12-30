package main

import (
	"fmt"
	rl "github.com/gen2brain/raylib-go/raylib"
	"strings"
	"time"
)

// drawAlertsPanel draws the Alerts panel's contents and handles its input.
func (d *Desktop) drawAlertsPanel(p *Panel, x, y, maxY int32, mouse rl.Vector2, announces []string, messages []LXMFMessage, selectedMsg int) {
	innerW := p.Rect.Width - 20
	if innerW < 180 {
		innerW = 180
	}

	// Row 1a: [ALERTS: ON/OFF] [CD: 60s] [SIREN]
	// Row 1b: [BAT: 20%] [OFF: 5%]
	aGap := float32(4)
	a1W := (innerW - 2*aGap) / 3
	if a1W > 130 {
		a1W = 130
	}
	rTog := rl.NewRectangle(float32(x), float32(y), a1W, 20)
	rCd := rl.NewRectangle(float32(x)+(a1W+aGap), float32(y), a1W, 20)
	rTest := rl.NewRectangle(float32(x)+2*(a1W+aGap), float32(y), a1W, 20)

	togLabel := "ALERTS:OFF"
	togFill := ColBg
	togBorder := ColAlert
	if d.AlertsEnabled {
		togLabel = "ALERTS:ON"
		togFill = ColTitleAct
		togBorder = ColPhosphor
	}
	batLbl := "BAT:OFF"
	batCol := ColDim
	if d.LowBatThreshold > 0 {
		batLbl = fmt.Sprintf("BAT:%d%%", d.LowBatThreshold)
		batCol = ColAmber
	}
	critLbl := "OFF:NO"
	critCol := ColDim
	if d.CritBatThreshold > 0 {
		critLbl = fmt.Sprintf("OFF:%d%%", d.CritBatThreshold)
		critCol = ColAlert
	}
	drawBevelBox(rTog, togFill, togBorder, ColBorderLo)
	drawBevelBox(rCd, ColBg, ColAmber, ColBorderLo)
	drawBevelBox(rTest, ColBg, ColAlert, ColBorderLo)

	drawCenteredLabel(rTog, togLabel, int32(rTog.Y)+5, 10, ColPhosphor)
	drawCenteredLabel(rCd, fmt.Sprintf("CD:%ds", d.AlertCooldownSec), int32(rCd.Y)+5, 10, ColAmber)
	drawCenteredLabel(rTest, "SIREN", int32(rTest.Y)+5, 10, ColAlert)

	y += 24
	a2W := (innerW - aGap) / 2
	if a2W > 180 {
		a2W = 180
	}
	rBat := rl.NewRectangle(float32(x), float32(y), a2W, 20)
	rCrit := rl.NewRectangle(float32(x)+(a2W+aGap), float32(y), a2W, 20)
	drawBevelBox(rBat, ColBg, batCol, ColBorderLo)
	drawBevelBox(rCrit, ColBg, critCol, ColBorderLo)
	drawCenteredLabel(rBat, batLbl, int32(rBat.Y)+5, 10, batCol)
	drawCenteredLabel(rCrit, critLbl, int32(rCrit.Y)+5, 10, critCol)

	if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
		switch {
		case rl.CheckCollisionPointRec(mouse, rTog):
			d.AlertsEnabled = !d.AlertsEnabled
			if !d.AlertsEnabled {
				d.ActiveAlert = nil
				d.AlertNote = "Emergency alerts & siren DISABLED (opt-out saved)"
			} else {
				d.AlertNote = "Emergency alerts & siren ENABLED (opt-in saved)"
			}
			d.saveConfig()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rCd):
			presets := []int{30, 60, 180, 300}
			nextCd := presets[0]
			for i, v := range presets {
				if v == d.AlertCooldownSec {
					nextCd = presets[(i+1)%len(presets)]
					break
				}
			}
			d.AlertCooldownSec = nextCd
			d.saveConfig()
			d.AlertNote = fmt.Sprintf("Alert anti-spam cooldown set to %ds", nextCd)
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rTest):
			d.triggerLocalTestAlert()
		case rl.CheckCollisionPointRec(mouse, rBat):
			d.cycleLowBatThreshold()
			if d.LowBatThreshold > 0 {
				d.playLowBatTone()
			} else {
				d.playChirp()
			}
		case rl.CheckCollisionPointRec(mouse, rCrit):
			d.cycleCritBatThreshold()
			d.playChirp()
		}
	}
	y += 24
	rDryLow := rl.NewRectangle(float32(x), float32(y), a2W, 18)
	rDryOff := rl.NewRectangle(float32(x)+(a2W+aGap), float32(y), a2W, 18)
	drawBevelBox(rDryLow, ColBg, ColDim, ColBorderLo)
	drawBevelBox(rDryOff, ColBg, ColDim, ColBorderLo)
	drawCenteredLabel(rDryLow, "DRY-RUN LOW-BAT", int32(rDryLow.Y)+4, 10, ColAmber)
	drawCenteredLabel(rDryOff, "DRY-RUN SHUTDOWN", int32(rDryOff.Y)+4, 10, ColAlert)
	if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
		if rl.CheckCollisionPointRec(mouse, rDryLow) {
			d.runBatterySafetyDryRun(false)
			d.playChirp()
		} else if rl.CheckCollisionPointRec(mouse, rDryOff) {
			d.runBatterySafetyDryRun(true)
			d.playChirp()
		}
	}
	y += 24

	// Row 2: Category selector [DISASTER/WEATHER/SOS...] + Optional target hash (blank = ALL peers)
	catLabel := "TYPE: " + d.AlertCategory
	catW := float32(rl.MeasureText(catLabel, 11)) + 16
	if catW < 114 {
		catW = 114
	}
	if catW > innerW*0.48 {
		catW = innerW * 0.48
	}
	tgtW := innerW - catW - 6
	if tgtW < 80 {
		tgtW = 80
	}
	rCat := rl.NewRectangle(float32(x), float32(y), catW, 20)
	rTgt := rl.NewRectangle(float32(x)+catW+6, float32(y), tgtW, 20)
	drawBevelBox(rCat, ColBg, ColAmber, ColBorderLo)
	drawBevelBox(rTgt, ColBg, ternaryCol(d.AlertField == 2, ColAmber, ColDim), ColBorderLo)
	drawCenteredLabel(rCat, catLabel, int32(rCat.Y)+4, 11, ColAmber)
	tgtShow := d.AlertTarget
	if tgtShow == "" {
		tgtShow = "ALL MESH PEERS"
	} else if alias := d.resolveContactAlias(tgtShow); alias != "" {
		tgtShow = alias
	}
	rl.DrawText(fitTextToWidth("TO: "+tgtShow, 11, tgtW-8), int32(rTgt.X)+6, int32(rTgt.Y)+4, 11, ColDim)
	y += 24

	// Row 2b: Distress Coordinates / Location field + [GPS FIX]
	gpsBtnW := float32(76)
	coordBoxW := innerW - gpsBtnW - 6
	if coordBoxW < 90 {
		coordBoxW = 90
	}
	rCoord := rl.NewRectangle(float32(x), float32(y), coordBoxW, 20)
	rGps := rl.NewRectangle(float32(x)+coordBoxW+6, float32(y), gpsBtnW, 20)
	drawBevelBox(rCoord, ColBg, ternaryCol(d.AlertField == 3, ColAmber, ColDim), ColBorderLo)
	drawBevelBox(rGps, ColTitleAct, ColPhosphor, ColBorderLo)
	coordDisp := d.AlertCoords
	if strings.TrimSpace(coordDisp) == "" {
		coordDisp = "none - press GPS FIX or type lat, lon"
	}
	if lat, lon, ok := parseLatLonFromText(d.AlertCoords); ok {
		coordDisp = fmt.Sprintf("%s [%s]", d.AlertCoords, latLonToMaidenhead(lat, lon))
	}
	rl.DrawText(fitTextToWidth("LOC / COORDS: "+coordDisp, 11, coordBoxW-10), int32(rCoord.X)+6, int32(rCoord.Y)+4, 11, ColPhosphor)
	drawCenteredLabel(rGps, "GPS FIX", int32(rGps.Y)+4, 11, ColAmber)
	if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rGps) {
		d.fetchGPSFixAsync()
		d.playChirp()
	}
	y += 24

	// Row 3: Alert/Distress Message Input + [BCAST] + [ANOMALY] + [SOS MAYDAY] buttons
	distressW := float32(82)
	paraW := float32(72)
	bcastW := float32(62)
	msgW := innerW - distressW - paraW - bcastW - 15
	if msgW < 76 {
		msgW = 76
	}
	rMsg := rl.NewRectangle(float32(x), float32(y), msgW, 22)
	rSend := rl.NewRectangle(float32(x)+msgW+5, float32(y), bcastW, 22)
	rPara := rl.NewRectangle(float32(x)+msgW+bcastW+10, float32(y), paraW, 22)
	rDistress := rl.NewRectangle(float32(x)+msgW+bcastW+paraW+15, float32(y), distressW, 22)
	drawBevelBox(rMsg, ColBg, ternaryCol(d.AlertField == 1, ColAmber, ColDim), ColBorderLo)
	drawBevelBox(rSend, ColTitleAct, ColPhosphor, ColBorderLo)
	drawBevelBox(rPara, rl.NewColor(56, 22, 82, 255), ColAmber, ColBorderLo)
	drawBevelBox(rDistress, rl.NewColor(125, 18, 18, 255), ColAlert, ColBorderLo)
	rl.DrawText(fitTextToWidth("MSG: "+d.AlertInput+"_", 12, msgW-8), int32(rMsg.X)+5, int32(rMsg.Y)+4, 12, ColPhosphor)
	rl.DrawText(fitTextToWidth("BCAST", 10, bcastW-4), int32(rSend.X)+12, int32(rSend.Y)+6, 10, ColPhosphor)
	drawCenteredLabel(rPara, "ANOMALY", int32(rPara.Y)+6, 10, ColAmber)
	drawCenteredLabel(rDistress, "SOS MAYDAY", int32(rDistress.Y)+6, 10, ColAmber)

	if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
		switch {
		case rl.CheckCollisionPointRec(mouse, rCat):
			d.cycleAlertCategory()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rTgt):
			d.AlertField = 2
		case rl.CheckCollisionPointRec(mouse, rCoord):
			d.AlertField = 3
		case rl.CheckCollisionPointRec(mouse, rMsg):
			d.AlertField = 1
		case rl.CheckCollisionPointRec(mouse, rSend):
			d.sendEmergencyAlertAsync()
		case rl.CheckCollisionPointRec(mouse, rPara):
			d.AlertCategory = "PARANORMAL"
			if strings.TrimSpace(d.AlertInput) == "" {
				coords := strings.TrimSpace(d.AlertCoords)
				if coords != "" {
					d.AlertInput = "PARANORMAL ACTIVITY WARNING @ " + coords + ": DO NOT INTERACT - VACATE AREA IMMEDIATELY"
				} else {
					d.AlertInput = "PARANORMAL ACTIVITY WARNING: DO NOT INTERACT - VACATE AREA IMMEDIATELY"
				}
			}
			d.playParanormalTone()
			d.sendEmergencyAlertAsync()
		case rl.CheckCollisionPointRec(mouse, rDistress):
			d.sendDistressSignalAsync()
		}
	}

	if d.Focused == PanelAlerts {
		if rl.IsKeyPressed(rl.KeyTab) {
			d.AlertField = (d.AlertField % 3) + 1
		}
		switch d.AlertField {
		case 1:
			readLineInput(&d.AlertInput, 140)
			if rl.IsKeyPressed(rl.KeyEnter) {
				d.sendEmergencyAlertAsync()
			}
		case 2:
			readLineInput(&d.AlertTarget, 64)
			if rl.IsKeyPressed(rl.KeyEnter) {
				d.AlertField = 3
			}
		case 3:
			readLineInput(&d.AlertCoords, 64)
			if rl.IsKeyPressed(rl.KeyEnter) {
				d.saveConfig()
				d.AlertField = 1
			}
		}
	}
	y += 28

	// Show live cooldown timer or status note
	statusLine := d.AlertNote
	cd := time.Duration(d.AlertCooldownSec) * time.Second
	if !d.LastAlertSentAt.IsZero() && time.Since(d.LastAlertSentAt) < cd {
		rem := int((cd - time.Since(d.LastAlertSentAt)).Seconds()) + 1
		statusLine = fmt.Sprintf("COOLDOWN: %ds remaining (%s)", rem, d.AlertNote)
	}
	if statusLine != "" && y < maxY {
		rl.DrawText(fitTextToWidth(statusLine, 11, innerW), x, y, 11, ColAmber)
		y += 16
	}
	rl.DrawLine(x, y, x+int32(innerW)-2, y, ColDim)
	y += 6

	d.mu.Lock()
	histSnap := append([]AlertWireMessage(nil), d.AlertHistory...)
	d.mu.Unlock()

	if len(histSnap) == 0 && y < maxY {
		rl.DrawText(fitTextToWidth("No emergency alerts received or broadcast yet.", 12, innerW), x, y, 12, ColDim)
	}
	for _, item := range histSnap {
		if y >= maxY {
			break
		}
		fromLbl := item.From
		if alias := d.resolveContactAlias(item.DestHash); alias != "" {
			fromLbl = alias
		}
		line := fmt.Sprintf("[%s] [%s] %s: %s", item.TS, item.Category, fromLbl, item.Text)
		rl.DrawText(fitTextToWidth(line, 12, innerW), x, y, 12, ColAlert)
		y += 17
	}

}
