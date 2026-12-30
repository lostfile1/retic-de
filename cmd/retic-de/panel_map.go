package main

import (
	"fmt"
	rl "github.com/gen2brain/raylib-go/raylib"
	"math"
	"strings"
	"time"
)

// drawMapPanel draws the Map panel's contents and handles its input.
func (d *Desktop) drawMapPanel(p *Panel, x, y, maxY int32, mouse rl.Vector2, announces []string, messages []LXMFMessage, selectedMsg int) {
	innerW := p.Rect.Width - 20
	if innerW < 180 {
		innerW = 180
	}
	rRef := rl.NewRectangle(float32(x), float32(y), 86, 20)
	rPrune := rl.NewRectangle(float32(x)+90, float32(y), 52, 20)
	rPin := rl.NewRectangle(float32(x)+146, float32(y), 64, 20)
	rClrWp := rl.NewRectangle(float32(x)+214, float32(y), 54, 20)
	rView := rl.NewRectangle(float32(x)+272, float32(y), 72, 20)
	drawBevelBox(rView, ternaryCol(d.MapGeoView, ColTitleAct, ColBg), ColAmber, ColBorderLo)
	drawCenteredLabel(rView, ternaryStr(d.MapGeoView, "VIEW:GEO", "VIEW:HOPS"), int32(rView.Y)+4, 11, ColAmber)
	drawBevelBox(rRef, ColTitleAct, ColPhosphor, ColBorderLo)
	drawBevelBox(rPrune, ColBg, ColAmber, ColBorderLo)
	drawBevelBox(rPin, ColBg, ColPhosphor, ColBorderLo)
	drawBevelBox(rClrWp, ColBg, ColAlert, ColBorderLo)
	drawCenteredLabel(rRef, "REFRESH", int32(rRef.Y)+4, 11, ColPhosphor)
	drawCenteredLabel(rPrune, "PRUNE", int32(rPrune.Y)+4, 11, ColAmber)
	drawCenteredLabel(rPin, "PLOT GPS", int32(rPin.Y)+4, 11, ColPhosphor)
	drawCenteredLabel(rClrWp, "CLR WP", int32(rClrWp.Y)+4, 11, ColAlert)
	rl.DrawText(fitTextToWidth(d.TopoStatus, 11, innerW-350), x+350, y+4, 11, ColAmber)
	if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
		switch {
		case rl.CheckCollisionPointRec(mouse, rView):
			d.MapGeoView = !d.MapGeoView
			d.saveConfig()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rRef):
			d.refreshTopologyAsync()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rPrune):
			d.pruneStalePeersAsync()
			d.refreshTopologyAsync()
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rPin):
			if lat, lon, ok := parseLatLonFromText(d.AlertCoords); ok {
				cs := strings.TrimSpace(d.UserName)
				if cs == "" {
					cs = "LOCAL"
				}
				d.mu.Lock()
				d.recordWaypointLocked(cs, lat, lon, "SELF", time.Now().Format("15:04"))
				d.mu.Unlock()
				d.TopoStatus = fmt.Sprintf("GRID %s (%.4f, %.4f)", latLonToMaidenhead(lat, lon), lat, lon)
			} else {
				d.TopoStatus = "ERR: set valid lat, lon in SOS"
			}
			d.playChirp()
		case rl.CheckCollisionPointRec(mouse, rClrWp):
			d.mu.Lock()
			d.MapWaypoints = nil
			d.mu.Unlock()
			d.TopoStatus = "CLEARED waypoints"
			d.playChirp()
		}
	}
	y += 24

	// Show local Maidenhead Grid Square & active waypoint summary bar
	localLat, localLon, hasLocalGPS := parseLatLonFromText(d.AlertCoords)
	localGrid := "NO-FIX"
	if hasLocalGPS {
		localGrid = latLonToMaidenhead(localLat, localLon)
	}
	d.mu.Lock()
	nodes := append([]string(nil), d.TopoNodes...)
	waypoints := append([]MeshWaypoint(nil), d.MapWaypoints...)
	d.mu.Unlock()

	distInfo := ""
	if len(waypoints) > 0 {
		wpIdx := d.SelectedWaypoint % len(waypoints)
		if wpIdx < 0 {
			wpIdx = len(waypoints) - 1
		}
		tgtWp := waypoints[wpIdx]
		if hasLocalGPS {
			dKm, brg := haversineKmAndBearing(localLat, localLon, tgtWp.Lat, tgtWp.Lon)
			distInfo = fmt.Sprintf(" | TGT #%d %s [%s]: %.1fkm @ %.0f°", wpIdx+1, tgtWp.Label, tgtWp.Grid, dKm, brg)
		} else {
			distInfo = fmt.Sprintf(" | TGT #%d %s [%s]", wpIdx+1, tgtWp.Label, tgtWp.Grid)
		}
	}
	gridHdr := fmt.Sprintf("GRID: %s (%s) | WP:%d%s", localGrid, d.AlertCoords, len(waypoints), distInfo)
	if !hasLocalGPS {
		gridHdr = fmt.Sprintf("GRID: NO-FIX (set a position in SOS) | WP:%d%s", len(waypoints), distInfo)
	}
	rl.DrawText(fitTextToWidth(gridHdr, 11, innerW), x, y, 11, ColPhosphor)
	y += 16

	mapH := int32(p.Rect.Y+p.Rect.Height) - y - 16
	if d.MapGeoView {
		if mapH > 60 {
			d.drawGeoMap(x, y, innerW, mapH, localLat, localLon, hasLocalGPS, waypoints, mouse)
		}
		return
	}
	// Draw concentric hop-ring + Maidenhead bearing/range radar
	if mapH > 90 {
		cx := x + int32(innerW)/2
		cy := y + mapH/2
		maxR := float32(mapH)/2 - 10
		if innerW/2-16 < maxR {
			maxR = innerW/2 - 16
		}
		if maxR < 42 {
			maxR = 42
		}
		rl.DrawCircleLines(cx, cy, maxR*0.35, ColPhosphor)
		rl.DrawCircleLines(cx, cy, maxR*0.68, ColAmber)
		rl.DrawCircleLines(cx, cy, maxR, ColDim)
		rl.DrawLine(cx-int32(maxR), cy, cx+int32(maxR), cy, rl.NewColor(45, 75, 62, 140))
		rl.DrawLine(cx, cy-int32(maxR), cx, cy+int32(maxR), rl.NewColor(45, 75, 62, 140))
		gw := rl.MeasureText(localGrid, 11)
		rl.DrawText(localGrid, cx-gw/2, cy-5, 11, ColPhosphor)
		// Ring legend, on the 45-degree diagonal so it stays clear of the axes.
		for _, rg := range []struct {
			frac float32
			txt  string
			col  rl.Color
		}{{0.35, "DIRECT", ColPhosphor}, {0.68, "1 HOP", ColAmber}, {1.0, "2+ HOPS", ColDim}} {
			lx := cx + int32(maxR*rg.frac*0.7071) + 3
			ly := cy - int32(maxR*rg.frac*0.7071) - 12
			rl.DrawText(rg.txt, lx, ly, 9, rg.col)
		}
		if len(nodes) == 0 {
			hint := "No routes yet - nodes appear here as they announce (F5 to refresh)"
			hw := rl.MeasureText(fitTextToWidth(hint, 11, innerW), 11)
			rl.DrawText(fitTextToWidth(hint, 11, innerW), cx-hw/2, cy+int32(maxR)+4, 11, ColDim)
		}

		for idx, entry := range nodes {
			if idx >= 16 {
				break
			}
			parts := strings.SplitN(entry, "|", 2)
			destH := parts[0]
			hops := 1
			if len(parts) == 2 {
				_, _ = fmt.Sscanf(parts[1], "%d", &hops)
			}
			radius := float64(maxR * 0.68)
			nCol := ColAmber
			if hops > 1 {
				radius = float64(maxR)
				nCol = ColDim
			} else if hops == 0 {
				radius = float64(maxR * 0.35)
				nCol = ColPhosphor
			}
			angle := float64(idx) * (2.0 * math.Pi / 8.0)
			nx := float32(cx) + float32(math.Cos(angle)*radius)
			ny := float32(cy) + float32(math.Sin(angle)*radius)
			rl.DrawLine(cx, cy, int32(nx), int32(ny), ColDim)
			rl.DrawCircle(int32(nx), int32(ny), 4, nCol)
			lbl := destH
			if alias := d.resolveContactAlias(destH); alias != "" {
				lbl = alias
			} else if len(lbl) > 8 {
				lbl = lbl[:8]
			}
			rl.DrawText(fitTextToWidth(lbl, 10, 84), int32(nx)+6, int32(ny)-5, 10, nCol)
		}

		// Plot Maidenhead waypoints relative to local lat/lon (or distributed if no local fix)
		for wIdx, wp := range waypoints {
			if wIdx >= 12 {
				break
			}
			var wx, wy float32
			if hasLocalGPS {
				dLat := wp.Lat - localLat
				dLon := (wp.Lon - localLon) * math.Cos(localLat*math.Pi/180.0)
				// Scale ~0.5 deg (~55km) to outer radar ring
				sx := float32(dLon/0.5) * maxR
				sy := -float32(dLat/0.5) * maxR
				dist := float32(math.Hypot(float64(sx), float64(sy)))
				if dist > maxR-6 && dist > 0 {
					sx = sx * (maxR - 6) / dist
					sy = sy * (maxR - 6) / dist
				}
				wx = float32(cx) + sx
				wy = float32(cy) + sy
			} else {
				ang := float64(wIdx)*(2.0*math.Pi/6.0) + 0.4
				wx = float32(cx) + float32(math.Cos(ang))*maxR*0.75
				wy = float32(cy) + float32(math.Sin(ang))*maxR*0.75
			}
			wCol := ColPhosphor
			if wp.Category == "DISTRESS" || wp.Category == "SOS" || wp.Category == "DISASTER" || wp.Category == "PARANORMAL" {
				wCol = ColAlert
			}
			// Draw diamond waypoint marker + [Label Grid]
			ix, iy := int32(wx), int32(wy)
			rl.DrawLine(ix, iy-5, ix+5, iy, wCol)
			rl.DrawLine(ix+5, iy, ix, iy+5, wCol)
			rl.DrawLine(ix, iy+5, ix-5, iy, wCol)
			rl.DrawLine(ix-5, iy, ix, iy-5, wCol)
			wTag := fmt.Sprintf("%s [%s]", wp.Label, wp.Grid)
			rl.DrawText(fitTextToWidth(wTag, 10, 110), ix+7, iy-5, 10, wCol)
		}
	}

}
