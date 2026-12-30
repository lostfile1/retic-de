package main

import (
	"fmt"
	"math"
	"strings"
	"time"
)

type MeshWaypoint struct {
	Label    string
	Lat      float64
	Lon      float64
	Grid     string
	Category string
	TS       string
}

func latLonToMaidenhead(lat, lon float64) string {
	if lat < -90.0 {
		lat = -90.0
	} else if lat > 89.9999 {
		lat = 89.9999
	}
	if lon < -180.0 {
		lon = -180.0
	} else if lon > 179.9999 {
		lon = 179.9999
	}
	adjLon := lon + 180.0
	adjLat := lat + 90.0

	fieldLon := int(adjLon / 20.0)
	fieldLat := int(adjLat / 10.0)
	remLon := adjLon - float64(fieldLon)*20.0
	remLat := adjLat - float64(fieldLat)*10.0

	sqLon := int(remLon / 2.0)
	sqLat := int(remLat / 1.0)
	remLon -= float64(sqLon) * 2.0
	remLat -= float64(sqLat) * 1.0

	subLon := int(remLon * 12.0)
	subLat := int(remLat * 24.0)
	if subLon > 23 {
		subLon = 23
	}
	if subLat > 23 {
		subLat = 23
	}

	return fmt.Sprintf("%c%c%d%d%c%c",
		byte('A'+fieldLon),
		byte('A'+fieldLat),
		sqLon,
		sqLat,
		byte('a'+subLon),
		byte('a'+subLat),
	)
}

func parseLatLonFromText(s string) (float64, float64, bool) {
	// Scan for comma-separated or bracketed decimal pairs like "26.0523, -80.1439"
	clean := strings.NewReplacer("[", " ", "]", " ", "(", " ", ")", " ", ";", " ", "|", " ").Replace(s)
	tokens := strings.Fields(clean)
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if comma := strings.Index(tok, ","); comma > 0 && comma < len(tok)-1 {
			var lat, lon float64
			if _, err1 := fmt.Sscanf(tok[:comma], "%f", &lat); err1 == nil {
				if _, err2 := fmt.Sscanf(strings.TrimRight(tok[comma+1:], ".,!?"), "%f", &lon); err2 == nil {
					if lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 && (lat != 0 || lon != 0) {
						return lat, lon, true
					}
				}
			}
		}
		if strings.HasSuffix(tok, ",") && i+1 < len(tokens) {
			var lat, lon float64
			if _, err1 := fmt.Sscanf(strings.TrimSuffix(tok, ","), "%f", &lat); err1 == nil {
				if _, err2 := fmt.Sscanf(strings.TrimRight(tokens[i+1], ".,!?"), "%f", &lon); err2 == nil {
					if lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 && (lat != 0 || lon != 0) {
						return lat, lon, true
					}
				}
			}
		}
	}
	return 0, 0, false
}

func (d *Desktop) recordWaypointLocked(label string, lat, lon float64, category, ts string) {
	grid := latLonToMaidenhead(lat, lon)
	if ts == "" {
		ts = time.Now().Format("15:04")
	}
	for i := range d.MapWaypoints {
		if strings.EqualFold(d.MapWaypoints[i].Label, label) {
			d.MapWaypoints[i].Lat = lat
			d.MapWaypoints[i].Lon = lon
			d.MapWaypoints[i].Grid = grid
			d.MapWaypoints[i].Category = category
			d.MapWaypoints[i].TS = ts
			return
		}
	}
	d.MapWaypoints = append(d.MapWaypoints, MeshWaypoint{
		Label:    label,
		Lat:      lat,
		Lon:      lon,
		Grid:     grid,
		Category: category,
		TS:       ts,
	})
	if len(d.MapWaypoints) > 20 {
		d.MapWaypoints = d.MapWaypoints[len(d.MapWaypoints)-20:]
	}
}

func (d *Desktop) fetchGPSFixAsync() {
	d.mu.Lock()
	sock := d.sockPath
	d.AlertNote = "POLLING GPS fix (gpsd :2947)..."
	d.mu.Unlock()

	go func() {
		resp, err := bridgeRequest(sock, map[string]any{"cmd": "get_gps"})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.AlertNote = "GPS ERR: bridge offline"
			return
		}
		if resp.OK && resp.Note != "" {
			d.AlertCoords = resp.Note
			d.saveConfig()
			d.AlertNote = "GPS FIX LOCKED: " + resp.Note
		} else {
			d.AlertNote = "GPS: " + resp.Note
		}
	}()
}

func haversineKmAndBearing(lat1, lon1, lat2, lon2 float64) (float64, float64) {
	const rEarth = 6371.0
	p1 := lat1 * math.Pi / 180.0
	p2 := lat2 * math.Pi / 180.0
	dp := (lat2 - lat1) * math.Pi / 180.0
	dl := (lon2 - lon1) * math.Pi / 180.0
	a := math.Sin(dp/2)*math.Sin(dp/2) + math.Cos(p1)*math.Cos(p2)*math.Sin(dl/2)*math.Sin(dl/2)
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	dist := rEarth * c

	y := math.Sin(dl) * math.Cos(p2)
	x := math.Cos(p1)*math.Sin(p2) - math.Sin(p1)*math.Cos(p2)*math.Cos(dl)
	brng := math.Atan2(y, x) * 180.0 / math.Pi
	if brng < 0 {
		brng += 360.0
	}
	return dist, brng
}
