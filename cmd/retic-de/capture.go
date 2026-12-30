package main

import (
	"fmt"
	rl "github.com/gen2brain/raylib-go/raylib"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func copyToSystemClipboard(text string) string {
	candidates := [][]string{
		{"wl-copy"},
		{"xclip", "-selection", "clipboard"},
		{"xsel", "--clipboard", "--input"},
	}
	for _, args := range candidates {
		if path, err := exec.LookPath(args[0]); err == nil && path != "" {
			cmd := exec.Command(path, args[1:]...)
			cmd.Stdin = strings.NewReader(text)
			if runErr := cmd.Run(); runErr == nil {
				return args[0]
			}
		}
	}
	return ""
}

func (d *Desktop) exportOwnIdentityToClipboard() {
	d.mu.Lock()
	lxmfHex := strings.TrimSpace(d.LocalLXMFHash)
	sock := d.sockPath
	callsign := strings.TrimSpace(d.UserName)
	d.mu.Unlock()

	if lxmfHex == "" {
		if resp, err := bridgeRequest(sock, map[string]any{"cmd": "get_identity"}); err == nil && resp.OK && resp.LXMFDest != "" {
			lxmfHex = resp.LXMFDest
			d.mu.Lock()
			d.LocalLXMFHash = lxmfHex
			d.mu.Unlock()
		}
	}
	if lxmfHex == "" {
		// Without the bridge there is no address to share. (This used to
		// fall back to the RNS transport id, which is not an LXMF address.)
		d.ContactNote = "ERR: bridge offline - no LXMF address to export yet"
		return
	}
	if callsign == "" {
		callsign = "OPERATOR"
	}
	card := fmt.Sprintf("retic-de://%s@%s", callsign, lxmfHex)
	tool := copyToSystemClipboard(card)
	if tool != "" {
		d.ContactNote = fmt.Sprintf("COPIED (%s): %s", tool, card)
	} else {
		d.ContactNote = "MY ID: " + card
	}
	d.openQRModal("LOCAL IDENTITY QR CARD", card)
	d.log.Logf("INFO", "exported local identity card: %s (clipboard=%q)", card, tool)
}

func (d *Desktop) refreshCaptureGalleryLocked(preferredPath string) {
	home, err := os.UserHomeDir()
	capDir := "captures"
	if err == nil && home != "" {
		capDir = filepath.Join(home, ".local", "share", "retic-de", "captures")
	}
	entries, rerr := os.ReadDir(capDir)
	if rerr != nil {
		return
	}
	var imgs []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		low := strings.ToLower(e.Name())
		if strings.HasSuffix(low, ".png") || strings.HasSuffix(low, ".jpg") || strings.HasSuffix(low, ".jpeg") || strings.HasSuffix(low, ".bmp") {
			imgs = append(imgs, filepath.Join(capDir, e.Name()))
		}
	}
	// Newest first based on filename timestamp / name order
	for i, j := 0, len(imgs)-1; i < j; i, j = i+1, j-1 {
		imgs[i], imgs[j] = imgs[j], imgs[i]
	}
	d.CaptureFiles = imgs
	if len(imgs) == 0 {
		d.CaptureIdx = 0
		return
	}
	target := strings.TrimSpace(preferredPath)
	if target == "" {
		target = strings.TrimSpace(d.LastCapturePath)
	}
	foundIdx := 0
	for i, fp := range imgs {
		if fp == target {
			foundIdx = i
			break
		}
	}
	d.CaptureIdx = foundIdx
	d.LastCapturePath = imgs[foundIdx]
}

func (d *Desktop) stepCaptureGallery(delta int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.refreshCaptureGalleryLocked("")
	if len(d.CaptureFiles) == 0 {
		d.CaptureNote = "NO captured photos in ~/.local/share/retic-de/captures/"
		return
	}
	n := len(d.CaptureFiles)
	d.CaptureIdx = (d.CaptureIdx + delta + n) % n
	d.LastCapturePath = d.CaptureFiles[d.CaptureIdx]
	d.CaptureNote = fmt.Sprintf("PHOTO %d/%d: %s", d.CaptureIdx+1, n, filepath.Base(d.LastCapturePath))
}

func (d *Desktop) deleteCurrentCapturePhoto() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.refreshCaptureGalleryLocked("")
	if len(d.CaptureFiles) == 0 || d.CaptureIdx < 0 || d.CaptureIdx >= len(d.CaptureFiles) {
		d.CaptureNote = "NO photo to delete"
		return
	}
	target := d.CaptureFiles[d.CaptureIdx]
	if err := os.Remove(target); err != nil {
		d.CaptureNote = "ERR deleting " + filepath.Base(target) + ": " + err.Error()
		return
	}
	if d.WallpaperPath == target {
		d.WallpaperPath = ""
		d.WallpaperLoaded = ""
		if d.WallpaperTex.ID > 0 {
			rl.UnloadTexture(d.WallpaperTex)
			d.WallpaperTex = rl.Texture2D{}
		}
	}
	if d.PreviewPath == target {
		d.PreviewPath = ""
		if d.PreviewTex.ID > 0 {
			rl.UnloadTexture(d.PreviewTex)
			d.PreviewTex = rl.Texture2D{}
		}
	}
	prevIdx := d.CaptureIdx
	d.LastCapturePath = ""
	d.refreshCaptureGalleryLocked("")
	if len(d.CaptureFiles) > 0 {
		if prevIdx >= len(d.CaptureFiles) {
			prevIdx = len(d.CaptureFiles) - 1
		}
		d.CaptureIdx = prevIdx
		d.LastCapturePath = d.CaptureFiles[prevIdx]
		d.CaptureNote = fmt.Sprintf("DELETED %s | PHOTO %d/%d", filepath.Base(target), d.CaptureIdx+1, len(d.CaptureFiles))
	} else {
		d.LastCapturePath = ""
		d.CaptureNote = "DELETED " + filepath.Base(target) + " (gallery empty)"
	}
}

func (d *Desktop) buildCaptureStampText() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.CaptureStamp {
		return ""
	}
	cs := strings.TrimSpace(d.UserName)
	if cs == "" {
		cs = "OPERATOR"
	}
	grid := "NO-FIX"
	if lat, lon, ok := parseLatLonFromText(d.AlertCoords); ok {
		grid = latLonToMaidenhead(lat, lon)
	}
	return fmt.Sprintf("%s | %s | %s", cs, grid, time.Now().Format("15:04:05"))
}

func (d *Desktop) captureScreenAsync() {
	d.mu.Lock()
	sock := d.sockPath
	compact := d.LoraCompact
	d.CaptureNote = "CAPTURING screenshot..."
	d.mu.Unlock()
	stampTxt := d.buildCaptureStampText()

	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":          "capture_screen",
			"lora_compact": compact,
			"stamp_text":   stampTxt,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.CaptureNote = "ERR: bridge offline (" + err.Error() + ")"
			return
		}
		if len(resp.Lines) > 0 && resp.Lines[0] != "" {
			d.LastCapturePath = resp.Lines[0]
			d.refreshCaptureGalleryLocked(resp.Lines[0])
		}
		if resp.OK {
			d.CaptureNote = "SCREEN: " + resp.Note
		} else {
			d.CaptureNote = "ERR: " + resp.Note
		}
	}()
}

func (d *Desktop) captureWebcamAsync() {
	d.mu.Lock()
	sock := d.sockPath
	compact := d.LoraCompact
	dev := strings.TrimSpace(d.CamDevice)
	if dev == "" {
		dev = "/dev/video0"
		d.CamDevice = dev
	}
	d.CaptureNote = "CAPTURING webcam (" + dev + ")..."
	d.mu.Unlock()
	stampTxt := d.buildCaptureStampText()

	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":          "capture_cam",
			"device":       dev,
			"lora_compact": compact,
			"stamp_text":   stampTxt,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.CaptureNote = "ERR: bridge offline (" + err.Error() + ")"
			return
		}
		if len(resp.Lines) > 0 && resp.Lines[0] != "" {
			d.LastCapturePath = resp.Lines[0]
			d.refreshCaptureGalleryLocked(resp.Lines[0])
		}
		if resp.OK {
			d.CaptureNote = "WEBCAM: " + resp.Note
		} else {
			d.CaptureNote = "ERR: " + resp.Note
		}
	}()
}

func (d *Desktop) shareLastCaptureAsync() {
	d.mu.Lock()
	sock := d.sockPath
	capPath := strings.TrimSpace(d.LastCapturePath)
	dest := strings.TrimSpace(d.TransferDest)
	if dest == "" {
		dest = strings.TrimSpace(d.ComposeTo)
	}
	d.mu.Unlock()

	if capPath == "" {
		d.CaptureNote = "ERR: snap a screenshot or webcam photo first"
		return
	}
	if dest == "" {
		d.CaptureNote = "ERR: set TO HASH in XFR/MSG or click field below"
		return
	}
	d.CaptureNote = "SHARING capture over LXMF..."
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":  "send_file",
			"dest": dest,
			"path": capPath,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.CaptureNote = "ERR: bridge offline (" + err.Error() + ")"
			return
		}
		if resp.OK {
			d.CaptureNote = "SHARED: " + resp.Note
		} else {
			d.CaptureNote = "ERR: " + resp.Err
		}
	}()
}

func defaultWallpapersDir() string {
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		return filepath.Join(home, ".local", "share", "retic-de", "wallpapers")
	}
	return "wallpapers"
}

func (d *Desktop) setWallpaper(path string) {
	clean := strings.TrimSpace(path)
	if clean != "" && strings.HasPrefix(clean, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			clean = filepath.Join(home, clean[2:])
		}
	}
	d.WallpaperPath = clean
	if clean == "" {
		if d.WallpaperTex.ID > 0 {
			rl.UnloadTexture(d.WallpaperTex)
			d.WallpaperTex = rl.Texture2D{}
		}
		d.WallpaperLoaded = ""
		return
	}
	if clean == d.WallpaperLoaded && d.WallpaperTex.ID > 0 {
		return
	}
	if d.WallpaperTex.ID > 0 {
		rl.UnloadTexture(d.WallpaperTex)
		d.WallpaperTex = rl.Texture2D{}
	}
	d.WallpaperLoaded = clean
	if _, err := os.Stat(clean); err != nil {
		d.log.Logf("WARN", "wallpaper file not found: %s (%v)", clean, err)
		return
	}
	tex := rl.LoadTexture(clean)
	if tex.ID > 0 {
		d.WallpaperTex = tex
		d.log.Logf("INFO", "loaded wallpaper texture: %s (%dx%d)", clean, tex.Width, tex.Height)
	} else {
		d.log.Logf("WARN", "failed to load wallpaper image: %s", clean)
	}
}

func (d *Desktop) cycleWallpaper() {
	wpDir := defaultWallpapersDir()
	_ = os.MkdirAll(wpDir, 0o755)
	var candidates []string
	if entries, err := os.ReadDir(wpDir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			low := strings.ToLower(e.Name())
			if strings.HasSuffix(low, ".png") || strings.HasSuffix(low, ".jpg") || strings.HasSuffix(low, ".jpeg") || strings.HasSuffix(low, ".bmp") {
				candidates = append(candidates, filepath.Join(wpDir, e.Name()))
			}
		}
	}
	if len(candidates) == 0 {
		d.setWallpaper("")
		d.saveConfig()
		d.PowerNote = "Add .png/.jpg to ~/.local/share/retic-de/wallpapers"
		return
	}
	// Cycle: candidate[0] -> ... -> candidate[n-1] -> "" (off)
	if d.WallpaperPath == "" {
		d.setWallpaper(candidates[0])
	} else {
		nextIdx := -1
		for i, c := range candidates {
			if c == d.WallpaperPath {
				nextIdx = i + 1
				break
			}
		}
		if nextIdx < 0 {
			d.setWallpaper(candidates[0])
		} else if nextIdx >= len(candidates) {
			d.setWallpaper("")
		} else {
			d.setWallpaper(candidates[nextIdx])
		}
	}
	d.saveConfig()
}

func (d *Desktop) drawWallpaper(screenW, screenH int) {
	if d.WallpaperPath == "" {
		return
	}
	if d.WallpaperPath != d.WallpaperLoaded {
		d.setWallpaper(d.WallpaperPath)
	}
	if d.WallpaperTex.ID == 0 || d.WallpaperTex.Width <= 0 || d.WallpaperTex.Height <= 0 {
		return
	}
	// Cover-fit image onto desktop background and apply subtle dark phosphor tint so panel text stays readable
	sw := float32(screenW)
	sh := float32(screenH)
	tw := float32(d.WallpaperTex.Width)
	th := float32(d.WallpaperTex.Height)
	scale := sw / tw
	if sh/th > scale {
		scale = sh / th
	}
	dw := tw * scale
	dh := th * scale
	dx := (sw - dw) * 0.5
	dy := (sh - dh) * 0.5
	rl.DrawTexturePro(
		d.WallpaperTex,
		rl.NewRectangle(0, 0, tw, th),
		rl.NewRectangle(dx, dy, dw, dh),
		rl.NewVector2(0, 0),
		0,
		rl.NewColor(190, 210, 200, 255),
	)
	rl.DrawRectangle(0, 0, int32(screenW), int32(screenH), rl.NewColor(8, 12, 11, 110))
}
