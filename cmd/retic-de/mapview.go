package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"
)

// Geographic map view: Web Mercator, centred on your position (or the newest
// peer report), with offline "slippy map" tiles when you provide them in
// ~/.local/share/retic-de/tiles/{z}/{x}/{y}.png (or .jpg). Nothing is ever
// downloaded. Peers come from Sideband location reports (bridge: positions),
// alerts and pinned points from the existing waypoint list.

// PeerPosition is one peer's latest reported location.
type PeerPosition struct {
	Dest    string  `json:"dest"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
	Alt     float64 `json:"alt"`
	Speed   float64 `json:"speed"`
	Bearing float64 `json:"bearing"`
	Acc     float64 `json:"acc"`
	TS      int64   `json:"ts"`
	Via     string  `json:"via"`
}

const (
	tileSize       = 256
	mapMinZoom     = 2
	mapMaxZoom     = 18
	mapDefaultZoom = 12
	tileCacheMax   = 96
)

// mercatorPx converts a position to world pixel coordinates at zoom z.
func mercatorPx(lat, lon float64, z int) (float64, float64) {
	lat = math.Max(-85.05112878, math.Min(85.05112878, lat))
	n := float64(tileSize) * math.Exp2(float64(z))
	x := (lon + 180.0) / 360.0 * n
	r := lat * math.Pi / 180.0
	y := (1.0 - math.Log(math.Tan(r)+1.0/math.Cos(r))/math.Pi) / 2.0 * n
	return x, y
}

// metersPerPixel at a latitude and zoom (Web Mercator).
func metersPerPixel(lat float64, z int) float64 {
	return 156543.03392 * math.Cos(lat*math.Pi/180.0) / math.Exp2(float64(z))
}

// niceScale picks a round distance (1, 2 or 5 x 10^n meters) that fits in
// at most maxPx pixels, and returns its label and length in pixels.
func niceScale(mpp float64, maxPx float64) (string, float64) {
	if mpp <= 0 {
		return "", 0
	}
	target := mpp * maxPx
	pow := math.Pow(10, math.Floor(math.Log10(target)))
	best := pow
	for _, m := range []float64{5, 2, 1} {
		if m*pow <= target {
			best = m * pow
			break
		}
	}
	label := fmt.Sprintf("%.0f m", best)
	if best >= 1000 {
		label = fmt.Sprintf("%g km", best/1000)
	}
	return label, best / mpp
}

func shortAge(ts int64) string {
	if ts <= 0 {
		return "?"
	}
	d := time.Since(time.Unix(ts, 0))
	switch {
	case d < 0:
		return "now"
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

func defaultTilesDir() string {
	if dir := strings.TrimSpace(os.Getenv("RETIC_TILES_DIR")); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "tiles"
	}
	return filepath.Join(home, ".local", "share", "retic-de", "tiles")
}

type tileEntry struct {
	tex     rl.Texture2D
	ok      bool
	lastUse time.Time
}

type tileCache struct {
	dir     string
	entries map[string]*tileEntry
	any     *bool // whether the folder has any tiles at all (checked once)
}

func (tc *tileCache) has() bool {
	if tc.any == nil {
		found := false
		if ents, err := os.ReadDir(tc.dir); err == nil {
			for _, e := range ents {
				if e.IsDir() {
					found = true
					break
				}
			}
		}
		tc.any = &found
	}
	return *tc.any
}

// get returns the texture for tile z/x/y, loading it on first use. Missing
// tiles are remembered so the disk is not checked every frame.
func (tc *tileCache) get(z, x, y int) (rl.Texture2D, bool) {
	key := fmt.Sprintf("%d/%d/%d", z, x, y)
	if e, ok := tc.entries[key]; ok {
		e.lastUse = time.Now()
		return e.tex, e.ok
	}
	e := &tileEntry{lastUse: time.Now()}
	for _, ext := range []string{".png", ".jpg", ".jpeg"} {
		p := filepath.Join(tc.dir, fmt.Sprint(z), fmt.Sprint(x), fmt.Sprint(y)+ext)
		if _, err := os.Stat(p); err == nil {
			tex := rl.LoadTexture(p)
			if tex.ID != 0 {
				e.tex, e.ok = tex, true
			}
			break
		}
	}
	tc.entries[key] = e
	tc.evict()
	return e.tex, e.ok
}

func (tc *tileCache) evict() {
	if len(tc.entries) <= tileCacheMax {
		return
	}
	keys := make([]string, 0, len(tc.entries))
	for k := range tc.entries {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return tc.entries[keys[i]].lastUse.Before(tc.entries[keys[j]].lastUse) })
	for _, k := range keys[:len(keys)-tileCacheMax] {
		if e := tc.entries[k]; e.ok {
			rl.UnloadTexture(e.tex)
		}
		delete(tc.entries, k)
	}
}

func (d *Desktop) mapTiles() *tileCache {
	if d.tiles == nil {
		d.tiles = &tileCache{dir: defaultTilesDir(), entries: map[string]*tileEntry{}}
	}
	return d.tiles
}

// drawGeoMap draws the geographic view inside the rectangle (x, y, w, h).
func (d *Desktop) drawGeoMap(x, y int32, w float32, h int32, localLat, localLon float64, hasLocal bool, waypoints []MeshWaypoint, mouse rl.Vector2) {
	area := rl.NewRectangle(float32(x), float32(y), w, float32(h))
	d.mu.Lock()
	peers := append([]PeerPosition(nil), d.PeerPositions...)
	d.mu.Unlock()
	sort.Slice(peers, func(i, j int) bool { return peers[i].TS > peers[j].TS })

	if d.MapZoom < mapMinZoom || d.MapZoom > mapMaxZoom {
		d.MapZoom = mapDefaultZoom
	}
	cLat, cLon := localLat, localLon
	switch {
	case hasLocal:
	case len(peers) > 0:
		cLat, cLon = peers[0].Lat, peers[0].Lon
	default:
		cLat, cLon = 20, 0
		if d.MapZoom > 3 {
			d.MapZoom = 3
		}
	}
	z := d.MapZoom
	cwx, cwy := mercatorPx(cLat, cLon, z)
	cx := area.X + area.Width/2
	cy := area.Y + area.Height/2
	toScreen := func(lat, lon float64) (float32, float32) {
		wx, wy := mercatorPx(lat, lon, z)
		return cx + float32(wx-cwx), cy + float32(wy-cwy)
	}

	rl.DrawRectangleRec(area, rl.NewColor(10, 16, 14, 255))
	rl.BeginScissorMode(int32(area.X), int32(area.Y), int32(area.Width), int32(area.Height))
	tc := d.mapTiles()
	drewTiles := false
	if tc.has() {
		n := 1 << uint(z)
		left := cwx - float64(area.Width)/2
		top := cwy - float64(area.Height)/2
		tx0, ty0 := int(math.Floor(left/tileSize)), int(math.Floor(top/tileSize))
		tx1 := int(math.Floor((left + float64(area.Width)) / tileSize))
		ty1 := int(math.Floor((top + float64(area.Height)) / tileSize))
		for ty := ty0; ty <= ty1; ty++ {
			if ty < 0 || ty >= n {
				continue
			}
			for tx := tx0; tx <= tx1; tx++ {
				wrapped := ((tx % n) + n) % n
				tex, ok := tc.get(z, wrapped, ty)
				if !ok {
					continue
				}
				sx := cx + float32(float64(tx*tileSize)-cwx)
				sy := cy + float32(float64(ty*tileSize)-cwy)
				src := rl.NewRectangle(0, 0, float32(tex.Width), float32(tex.Height))
				dst := rl.NewRectangle(sx, sy, tileSize, tileSize)
				rl.DrawTexturePro(tex, src, dst, rl.NewVector2(0, 0), 0, rl.NewColor(190, 215, 200, 255))
				drewTiles = true
			}
		}
		if drewTiles {
			// darken a little so the phosphor markers and text stay readable
			rl.DrawRectangleRec(area, rl.NewColor(6, 12, 10, 90))
		}
	}
	if !drewTiles {
		// lat/lon graticule
		step := 10.0
		for _, s := range []float64{10, 5, 2, 1, 0.5, 0.2, 0.1, 0.05, 0.02, 0.01, 0.005} {
			if float64(tileSize)*math.Exp2(float64(z))*s/360.0 >= 60 {
				step = s
			} else {
				break
			}
		}
		gridCol := rl.NewColor(40, 70, 58, 200)
		for lon := math.Floor((cLon-180)/step) * step; lon <= cLon+180; lon += step {
			sx, _ := toScreen(cLat, lon)
			if sx >= area.X && sx <= area.X+area.Width {
				rl.DrawLine(int32(sx), int32(area.Y), int32(sx), int32(area.Y+area.Height), gridCol)
			}
		}
		for lat := math.Max(-80, math.Floor((cLat-80)/step)*step); lat <= 80; lat += step {
			_, sy := toScreen(lat, cLon)
			if sy >= area.Y && sy <= area.Y+area.Height {
				rl.DrawLine(int32(area.X), int32(sy), int32(area.X+area.Width), int32(sy), gridCol)
			}
		}
	}

	// alert waypoints and pinned points (diamonds)
	for _, wp := range waypoints {
		sx, sy := toScreen(wp.Lat, wp.Lon)
		col := ColPhosphor
		switch wp.Category {
		case "DISTRESS", "SOS", "DISASTER", "PARANORMAL", "EVAC":
			col = ColAlert
		}
		ix, iy := int32(sx), int32(sy)
		rl.DrawLine(ix, iy-5, ix+5, iy, col)
		rl.DrawLine(ix+5, iy, ix, iy+5, col)
		rl.DrawLine(ix, iy+5, ix-5, iy, col)
		rl.DrawLine(ix-5, iy, ix, iy-5, col)
		rl.DrawText(fitTextToWidth(wp.Label, 10, 110), ix+7, iy-5, 10, col)
	}
	// Sideband peers (dots with name and age)
	for i, pp := range peers {
		if i >= 64 {
			break
		}
		sx, sy := toScreen(pp.Lat, pp.Lon)
		name := d.resolveContactAlias(pp.Dest)
		if name == "" && len(pp.Dest) >= 8 {
			name = pp.Dest[:8]
		}
		col := ColAmber
		if time.Since(time.Unix(pp.TS, 0)) > 2*time.Hour {
			col = ColDim
		}
		rl.DrawCircle(int32(sx), int32(sy), 4, col)
		if pp.Acc > 0 {
			if r := float32(pp.Acc / metersPerPixel(pp.Lat, z)); r > 6 && r < 400 {
				rl.DrawCircleLines(int32(sx), int32(sy), r, rl.Fade(col, 0.5))
			}
		}
		rl.DrawText(fitTextToWidth(name+" "+shortAge(pp.TS), 10, 120), int32(sx)+7, int32(sy)-5, 10, col)
	}
	// you
	if hasLocal {
		sx, sy := toScreen(localLat, localLon)
		rl.DrawLine(int32(sx)-8, int32(sy), int32(sx)+8, int32(sy), ColPhosphor)
		rl.DrawLine(int32(sx), int32(sy)-8, int32(sx), int32(sy)+8, ColPhosphor)
		rl.DrawCircleLines(int32(sx), int32(sy), 5, ColPhosphor)
	}
	rl.EndScissorMode()

	// overlay: zoom buttons, scale bar, status
	zIn := rl.NewRectangle(area.X+area.Width-30, area.Y+6, 24, 20)
	zOut := rl.NewRectangle(area.X+area.Width-30, area.Y+30, 24, 20)
	drawBevelBox(zIn, ColBg, ColPhosphor, ColBorderLo)
	drawBevelBox(zOut, ColBg, ColPhosphor, ColBorderLo)
	drawCenteredLabel(zIn, "+", int32(zIn.Y)+4, 12, ColPhosphor)
	drawCenteredLabel(zOut, "-", int32(zOut.Y)+4, 12, ColPhosphor)
	if label, px := niceScale(metersPerPixel(cLat, z), float64(area.Width)/4); px > 0 {
		sx0 := int32(area.X) + 8
		sy0 := int32(area.Y+area.Height) - 10
		rl.DrawLine(sx0, sy0, sx0+int32(px), sy0, ColPhosphor)
		rl.DrawLine(sx0, sy0-4, sx0, sy0, ColPhosphor)
		rl.DrawLine(sx0+int32(px), sy0-4, sx0+int32(px), sy0, ColPhosphor)
		rl.DrawText(label, sx0+int32(px)+6, sy0-6, 10, ColPhosphor)
	}
	status := fmt.Sprintf("Z%d | %d peer positions", z, len(peers))
	if !hasLocal {
		status += " | no position of your own (set one in SOS)"
	}
	if !drewTiles {
		status += " | no map tiles (see README)"
	}
	rl.DrawText(fitTextToWidth(status, 10, area.Width-50), int32(area.X)+8, int32(area.Y)+6, 10, ColDim)

	if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
		switch {
		case rl.CheckCollisionPointRec(mouse, zIn) && d.MapZoom < mapMaxZoom:
			d.MapZoom++
		case rl.CheckCollisionPointRec(mouse, zOut) && d.MapZoom > mapMinZoom:
			d.MapZoom--
		}
	}
	if rl.CheckCollisionPointRec(mouse, area) {
		if wheel := rl.GetMouseWheelMove(); wheel > 0 && d.MapZoom < mapMaxZoom {
			d.MapZoom++
		} else if wheel < 0 && d.MapZoom > mapMinZoom {
			d.MapZoom--
		}
	}
}
