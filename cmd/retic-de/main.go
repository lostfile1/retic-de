package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"
)

// Retro-Futuristic CRT & NeXTSTEP Palette
var (
	ColBg        = rl.NewColor(10, 14, 13, 255)
	ColPanel     = rl.NewColor(18, 24, 22, 255)
	ColTitleAct  = rl.NewColor(28, 72, 58, 255)
	ColTitleInac = rl.NewColor(26, 32, 30, 255)
	ColBorderHi  = rl.NewColor(88, 165, 135, 255)
	ColBorderLo  = rl.NewColor(8, 12, 10, 255)
	ColPhosphor  = rl.NewColor(110, 255, 185, 255)
	ColAmber     = rl.NewColor(255, 188, 66, 255)
	ColAlert     = rl.NewColor(255, 82, 82, 255)
	ColDim       = rl.NewColor(95, 135, 118, 255)
)

type Logger struct {
	out     io.Writer
	file    *os.File
	enabled bool
}

func newLogger(logPath string, enabled bool) *Logger {
	if !enabled {
		return &Logger{out: os.Stdout, enabled: false}
	}
	if logPath == "" {
		home, err := os.UserHomeDir()
		if err == nil && home != "" {
			logPath = filepath.Join(home, ".local", "state", "retic-de", "debug.log")
		} else {
			logPath = "retic-de-debug.log"
		}
	}
	if dir := filepath.Dir(logPath); dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o755)
	}
	if info, statErr := os.Stat(logPath); statErr == nil && info.Size() > 5*1024*1024 {
		_ = os.Rename(logPath, logPath+".1")
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[retic-de] warn: could not open log file %s: %v\n", logPath, err)
		return &Logger{out: io.MultiWriter(os.Stdout, os.Stderr), enabled: true}
	}
	l := &Logger{
		out:     io.MultiWriter(os.Stdout, os.Stderr, f),
		file:    f,
		enabled: true,
	}
	l.Logf("INFO", "debug log initialized at %s", logPath)
	return l
}

func (l *Logger) Close() {
	if l != nil && l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
}

func (l *Logger) Logf(level, format string, args ...any) {
	if l == nil || !l.enabled {
		return
	}
	ts := time.Now().Format("15:04:05.000")
	msg := fmt.Sprintf(format, args...)
	fmt.Fprintf(l.out, "[%s] [%s] %s\n", ts, level, msg)
}

type PanelID int

const (
	PanelTelemetry PanelID = iota
	PanelLXMF
	PanelMicron
	PanelRRC
	PanelShell
	PanelContacts
	PanelAlerts
	PanelTransfer
	PanelMap
	PanelAI
	PanelCapture
	PanelNotes
	PanelDM
)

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

type RNSInterface struct {
	Name           string  `json:"name"`
	Status         bool    `json:"status"`
	Type           string  `json:"type"`
	RxB            int64   `json:"rxb"`
	TxB            int64   `json:"txb"`
	Bitrate        int64   `json:"bitrate,omitempty"`
	AirtimeShort   float64 `json:"airtime_short,omitempty"`
	AirtimeLong    float64 `json:"airtime_long,omitempty"`
	ChannelLoad    float64 `json:"channel_load_short,omitempty"`
	Noise          float64 `json:"noise_floor,omitempty"`
	BatteryPercent int     `json:"battery_percent,omitempty"`
	BatteryState   string  `json:"battery_state,omitempty"`
	AnnounceRate   float64 `json:"incoming_announce_frequency,omitempty"`
}

type RNSStatus struct {
	TransportID string         `json:"transport_id"`
	Interfaces  []RNSInterface `json:"interfaces"`
	UpdatedAt   time.Time
	RawError    string
}

type LXMFMessage struct {
	ID             string `json:"id"`
	From           string `json:"from"`
	DestHash       string `json:"dest_hash"`
	Timestamp      string `json:"timestamp"`
	Subject        string `json:"subject"`
	Body           string `json:"body"`
	Verified       bool   `json:"verified"`
	DeliveryState  string `json:"delivery_state"`
	AttachmentPath string `json:"attachment_path"`
}

type DMMessage struct {
	ID             string `json:"id"`
	TS             string `json:"ts"`
	Sender         string `json:"sender"`
	Body           string `json:"body"`
	Outgoing       bool   `json:"outgoing"`
	Status         string `json:"status"`
	AttachmentPath string `json:"attachment_path,omitempty"`
}

type LXMFReceipt struct {
	ID     string `json:"id"`
	TS     string `json:"ts"`
	Dest   string `json:"dest"`
	Status string `json:"status"`
}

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

type AnnouncedPeer struct {
	DestHash string
	Label    string
	Hops     int
	TS       string
	LastSeen time.Time
}

func extractHexHash(s string) string {
	clean := strings.TrimSpace(s)
	clean = strings.TrimPrefix(clean, "<")
	clean = strings.TrimSuffix(clean, ">")
	var hexBuf strings.Builder
	for i := 0; i < len(clean); i++ {
		c := clean[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if isHex {
			hexBuf.WriteByte(c)
		} else if hexBuf.Len() >= 16 {
			break
		} else {
			hexBuf.Reset()
		}
	}
	h := hexBuf.String()
	if len(h) >= 16 {
		return h
	}
	return ""
}

func (d *Desktop) recordAnnouncePeer(ev BridgeEvent) {
	hash := extractHexHash(ev.Dest)
	if hash == "" {
		return
	}
	label := strings.TrimSpace(strings.ReplaceAll(ev.Data, "?", ""))
	if label == "" {
		if len(hash) > 12 {
			label = "node:" + hash[:12]
		} else {
			label = "node:" + hash
		}
	}
	for i, existing := range d.AnnouncedPeers {
		if strings.EqualFold(existing.DestHash, hash) {
			d.AnnouncedPeers[i].Label = label
			d.AnnouncedPeers[i].Hops = ev.Hops
			d.AnnouncedPeers[i].TS = ev.TS
			d.AnnouncedPeers[i].LastSeen = time.Now()
			return
		}
	}
	d.AnnouncedPeers = append(d.AnnouncedPeers, AnnouncedPeer{
		DestHash: hash,
		Label:    label,
		Hops:     ev.Hops,
		TS:       ev.TS,
		LastSeen: time.Now(),
	})
	if len(d.AnnouncedPeers) > 24 {
		d.AnnouncedPeers = d.AnnouncedPeers[len(d.AnnouncedPeers)-24:]
	}
}

func (d *Desktop) goBackMicronAsync() {
	d.mu.Lock()
	if len(d.MicronHistory) < 2 {
		d.MicronStatus = "NO PREVIOUS PAGE"
		d.mu.Unlock()
		return
	}
	cur := d.MicronHistory[len(d.MicronHistory)-1]
	d.MicronHistory = d.MicronHistory[:len(d.MicronHistory)-1]
	d.MicronForward = append(d.MicronForward, cur)
	if len(d.MicronForward) > 32 {
		d.MicronForward = d.MicronForward[len(d.MicronForward)-32:]
	}
	prev := d.MicronHistory[len(d.MicronHistory)-1]
	parts := strings.SplitN(prev, "|", 2)
	if len(parts) == 2 {
		if parts[0] != "" {
			d.MicronDest = parts[0]
		}
		if parts[1] != "" {
			d.MicronPath = parts[1]
		}
	}
	d.MicronNavHistory = true
	d.MicronURL = fmt.Sprintf("nomad://%s:%s", d.MicronDest, d.MicronPath)
	d.MicronStatus = "BACK -> " + d.MicronPath
	d.mu.Unlock()
	d.fetchMicronPageAsync()
}

func (d *Desktop) goForwardMicronAsync() {
	d.mu.Lock()
	if len(d.MicronForward) == 0 {
		d.MicronStatus = "NO FORWARD PAGE"
		d.mu.Unlock()
		return
	}
	nextEntry := d.MicronForward[len(d.MicronForward)-1]
	d.MicronForward = d.MicronForward[:len(d.MicronForward)-1]
	d.MicronHistory = append(d.MicronHistory, nextEntry)
	if len(d.MicronHistory) > 32 {
		d.MicronHistory = d.MicronHistory[len(d.MicronHistory)-32:]
	}
	parts := strings.SplitN(nextEntry, "|", 2)
	if len(parts) == 2 {
		if parts[0] != "" {
			d.MicronDest = parts[0]
		}
		if parts[1] != "" {
			d.MicronPath = parts[1]
		}
	}
	d.MicronNavHistory = true
	d.MicronURL = fmt.Sprintf("nomad://%s:%s", d.MicronDest, d.MicronPath)
	d.MicronStatus = "FWD -> " + d.MicronPath
	d.mu.Unlock()
	d.fetchMicronPageAsync()
}

func (d *Desktop) goHomeMicronAsync() {
	d.mu.Lock()
	d.MicronPath = "/page/index.mu"
	d.MicronURL = fmt.Sprintf("nomad://%s:%s", d.MicronDest, d.MicronPath)
	d.MicronStatus = "HOME -> /page/index.mu"
	d.mu.Unlock()
	d.fetchMicronPageAsync()
}

func (d *Desktop) bookmarkCurrentMicronPage() {
	d.mu.Lock()
	dest := strings.Trim(strings.TrimSpace(d.MicronDest), "<>")
	path := strings.TrimSpace(d.MicronPath)
	if path == "" {
		path = "/page/index.mu"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	entry := dest + "|" + path
	for i, bm := range d.MicronBookmarks {
		if bm == entry {
			d.MicronBookmarkIx = i
			d.MicronStatus = fmt.Sprintf("BOOKMARKED #%d (%s)", i+1, path)
			d.mu.Unlock()
			return
		}
	}
	d.MicronBookmarks = append(d.MicronBookmarks, entry)
	d.MicronBookmarkIx = len(d.MicronBookmarks) - 1
	d.MicronStatus = fmt.Sprintf("SAVED BM #%d (%s)", len(d.MicronBookmarks), path)
	d.mu.Unlock()
	d.saveConfig()
}

func (d *Desktop) removeCurrentMicronBookmark() {
	d.mu.Lock()
	if len(d.MicronBookmarks) == 0 {
		d.MicronStatus = "NO BOOKMARKS TO REMOVE"
		d.mu.Unlock()
		return
	}
	idx := d.MicronBookmarkIx
	if idx < 0 || idx >= len(d.MicronBookmarks) {
		idx = 0
	}
	removed := d.MicronBookmarks[idx]
	d.MicronBookmarks = append(d.MicronBookmarks[:idx], d.MicronBookmarks[idx+1:]...)
	if len(d.MicronBookmarks) == 0 {
		d.MicronBookmarkIx = -1
	} else if d.MicronBookmarkIx >= len(d.MicronBookmarks) {
		d.MicronBookmarkIx = 0
	}
	d.MicronStatus = "REMOVED BM: " + removed
	d.mu.Unlock()
	d.saveConfig()
}

func (d *Desktop) cycleMicronBookmarkAsync() {
	d.mu.Lock()
	if len(d.MicronBookmarks) == 0 {
		d.MicronStatus = "NO BOOKMARKS (click +BM)"
		d.mu.Unlock()
		return
	}
	d.MicronBookmarkIx = (d.MicronBookmarkIx + 1) % len(d.MicronBookmarks)
	bm := d.MicronBookmarks[d.MicronBookmarkIx]
	parts := strings.SplitN(bm, "|", 2)
	if len(parts) == 2 {
		if parts[0] != "" {
			d.MicronDest = parts[0]
		}
		if parts[1] != "" {
			d.MicronPath = parts[1]
		}
	}
	d.MicronURL = fmt.Sprintf("nomad://%s:%s", d.MicronDest, d.MicronPath)
	d.MicronStatus = fmt.Sprintf("BM %d/%d (%s)", d.MicronBookmarkIx+1, len(d.MicronBookmarks), d.MicronPath)
	d.mu.Unlock()
	d.fetchMicronPageAsync()
}

func (d *Desktop) cycleAnnouncePeerForMicron() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.AnnouncedPeers) == 0 {
		d.MicronStatus = "NO ANNOUNCES YET"
		return
	}
	d.MicronPeerIdx = (d.MicronPeerIdx + 1) % len(d.AnnouncedPeers)
	peer := d.AnnouncedPeers[d.MicronPeerIdx]
	d.MicronDest = peer.DestHash
	p := strings.TrimSpace(d.MicronPath)
	if p == "" {
		p = "/page/index.mu"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	d.MicronURL = fmt.Sprintf("nomad://%s:%s", peer.DestHash, p)
	d.MicronStatus = fmt.Sprintf("PEER %d/%d (%s)", d.MicronPeerIdx+1, len(d.AnnouncedPeers), peer.Label)
	d.log.Logf("DEBUG", "selected announce peer #%d for Micron: %s", d.MicronPeerIdx+1, peer.DestHash)
}

func (d *Desktop) cycleAnnouncePeerForRRC() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.AnnouncedPeers) == 0 {
		d.RRCNote = "NO ANNOUNCES YET"
		return
	}
	d.RRCPeerIdx = (d.RRCPeerIdx + 1) % len(d.AnnouncedPeers)
	peer := d.AnnouncedPeers[d.RRCPeerIdx]
	d.RRCTarget = peer.DestHash
	d.RRCNote = fmt.Sprintf("PEER %d/%d -> %s", d.RRCPeerIdx+1, len(d.AnnouncedPeers), peer.Label)
	d.log.Logf("DEBUG", "selected announce peer #%d for RRC: %s", d.RRCPeerIdx+1, peer.DestHash)
}

type BridgeEvent struct {
	Type string `json:"type"`
	TS   string `json:"ts"`
	Dest string `json:"dest"`
	Hops int    `json:"hops"`
	Data string `json:"data"`
}

type RRCWireMessage struct {
	TS   string `json:"ts"`
	Nick string `json:"nick"`
	Text string `json:"text"`
}

type AlertWireMessage struct {
	ID       string `json:"id"`
	TS       string `json:"ts"`
	From     string `json:"from"`
	DestHash string `json:"dest_hash"`
	Category string `json:"category"`
	Text     string `json:"text"`
	Verified bool   `json:"verified"`
}

type BridgePollResponse struct {
	OK              bool                  `json:"ok"`
	Session         string                `json:"session"`
	Pid             int                   `json:"pid"`
	Restart         string                `json:"restart"`
	Err             string                `json:"err"`
	Events          []BridgeEvent         `json:"events"`
	NextEvent       int                   `json:"next_event"`
	Messages        []LXMFMessage         `json:"messages"`
	NextMsg         int                   `json:"next_msg"`
	Alerts          []AlertWireMessage    `json:"alerts"`
	NextAlert       int                   `json:"next_alert"`
	Receipts        []LXMFReceipt         `json:"receipts"`
	NextReceipt     int                   `json:"next_receipt"`
	PropNodes       []string              `json:"prop_nodes"`
	RRCChannel      string                `json:"rrc_channel"`
	RRCMsgs         []RRCWireMessage      `json:"rrc_messages"`
	NextRRC         int                   `json:"next_rrc"`
	Lines           []string              `json:"lines"`
	Note            string                `json:"note"`
	LXMFDest        string                `json:"lxmf_dest"`
	IdentityHash    string                `json:"identity_hash"`
	PropagationNode string                `json:"propagation_node"`
	OutboxCount     int                   `json:"outbox_count"`
	PeerMetrics     map[string]PeerMetric `json:"peer_metrics"`
	VoiceState      string                `json:"voice_state"`
	VoicePeer       string                `json:"voice_peer"`
	VoiceAlias      string                `json:"voice_alias"`
	VoiceMuted      bool                  `json:"voice_muted"`
	VoiceRX         int                   `json:"voice_rx"`
	VoiceTX         int                   `json:"voice_tx"`
	VoiceNote       string                `json:"voice_note"`
	RNSHState       string                `json:"rnsh_state"`
	RNSHPeer        string                `json:"rnsh_peer"`
	RNSHAlias       string                `json:"rnsh_alias"`
	RNSHNote        string                `json:"rnsh_note"`
	RNSHHost        bool                  `json:"rnsh_host"`
	RNSHLines       []string              `json:"rnsh_lines"`
}

type PeerMetric struct {
	Hops int      `json:"hops"`
	RSSI *float64 `json:"rssi"`
	SNR  *float64 `json:"snr"`
	TS   string   `json:"ts"`
}

type Desktop struct {
	configPath       string
	contactsPath     string
	UserName         string
	Contacts         []Contact
	SelectedContact  int
	PeerScrollOffset int
	ContactField     int // 1 = your callsign, 2 = new alias, 3 = new dest hash, 4 = new note
	NewContactAlias  string
	NewContactDest   string
	NewContactNote   string
	ContactNote      string

	// File & Voice Transfer (XFR)
	TransferDest       string
	TransferPath       string
	TransferField      int // 1 = file path, 2 = dest hash
	TransferNote       string
	TransferContactIdx int

	// Screenshot & Webcam Capture (CAM)
	CamDevice       string
	LoraCompact     bool
	CaptureStamp    bool
	CaptureZoom     int // 0 = FIT, 1 = 1:1, 2 = 2X
	VideoDevices    []string
	VideoDevIdx     int
	CaptureFiles    []string
	CaptureIdx      int
	LastCapturePath string
	CaptureField    int // 1 = camera device, 2 = share target hash
	CaptureNote     string

	// Field Journal / Scratch Pad (NOT)
	NotesPath    string
	NotesLines   []string
	NoteInput    string
	SelectedNote int
	NoteStatus   string
	PreviewTex   rl.Texture2D
	PreviewPath  string

	// Mesh Topology & Maidenhead Waypoint Plotting (MAP)
	TopoNodes    []string // "dest|hops"
	TopoStatus   string
	MapWaypoints []MeshWaypoint

	// Local llama.cpp Operator Assistant (AI)
	LLMEndpoint string
	LLMModel    string
	LLMAPIKey   string
	LLMPrompt   string
	LLMReply    []string
	LLMBusy     bool

	// Session Lock & Exit Confirm (F12)
	Locked          bool
	LockPin         string
	LockInput       string
	ExitConfirm     bool
	log             *Logger
	Panels          []*Panel
	Focused         PanelID
	Scanlines       bool
	ThemeName       string
	WallpaperPath   string
	WallpaperTex    rl.Texture2D
	WallpaperLoaded string
	Status          RNSStatus
	Announces       []string
	Messages        []LXMFMessage
	SelectedMsg     int
	ComposeMode     bool
	ComposeField    int // 1 = dest hash, 2 = subject, 3 = body
	ComposeTo       string
	ComposeSubj     string
	ComposeBody     string
	ComposeNote     string

	// Dedicated Live 1-on-1 LXMF Chat Room (DM)
	ViaProp           bool
	SelectedWaypoint  int
	HelpOverlayOpen   bool
	KioskMode         bool
	DMUnreadPeers     map[string]bool
	dmThreadsPath     string
	DMThreads         map[string][]DMMessage
	DMTargetHash      string
	DMTargetAlias     string
	DMContactIdx      int
	DMInput           string
	DMNote            string
	DMField           int // 1 = chat input, 2 = target hash
	PropagationNode   string
	PropEditMode      bool
	PropNodeList      []string
	PropNodeIdx       int
	MsgPreviewTex     rl.Texture2D
	MsgPreviewPath    string
	nextReceipt       int
	LocalLXMFHash     string
	HardwareStatus    string
	LastHWPoll        time.Time
	ContactProbeOut   string
	MicronURL         string
	MicronLines       []string
	MicronHistory     []string
	MicronForward     []string
	MicronNavHistory  bool
	MicronBookmarks   []string
	MicronBookmarkIx  int
	MicronFormFields  map[string]string
	MicronFormKeys    []string
	MicronFormIdx     int
	MicronFormEditing bool
	OutboxCount       int
	PeerMetrics       map[string]PeerMetric
	RRCChannel        string
	RRCLines          []string
	RRCInput          string
	MicronDest        string
	MicronPath        string
	MicronField       int
	MicronStatus      string
	MicronFetching    bool
	RRCNick           string
	RRCTarget         string
	RRCField          int
	RRCNote           string
	AnnouncedPeers    []AnnouncedPeer
	MicronPeerIdx     int
	RRCPeerIdx        int
	ShellCmd          string
	ShellOut          []string
	BeepSound         rl.Sound
	SirenSound        rl.Sound
	LowBatSound       rl.Sound
	ParanormalSound   rl.Sound
	DeliverySound     rl.Sound
	AudioReady        bool
	lastDrawLog       time.Time

	// Emergency Broadcast Alerts (SOS / Weather / Disaster)
	AlertsEnabled    bool
	AlertCooldownSec int
	AlertCategory    string
	AlertTarget      string
	AlertCoords      string
	AlertInput       string
	AlertField       int // 1 = message text, 2 = target hash (blank = ALL)
	AlertNote        string
	AlertHistory     []AlertWireMessage
	ActiveAlert      *AlertWireMessage
	ActiveAlertUntil time.Time
	LastAlertSentAt  time.Time
	AlertSenderLast  map[string]time.Time

	// Regional LoRa RNode Config & Interface Inspector (RNS)
	LoraRegion          string
	LoraPort            string
	SerialPorts         []string
	SerialPortIdx       int
	LoraNote            string
	loraConfirmKey      string
	loraConfirmUntil    time.Time
	contactConfirmKey   string
	contactConfirmUntil time.Time
	SelectedIface       int

	// Inbox & Journal Search Filters
	MsgFilter        string
	MsgFilterActive  bool
	NoteFilter       string
	NoteFilterActive bool

	// Standalone Kiosk Power & Bridge Watchdog Menu ([PWR])
	PowerMenuOpen bool
	PowerNote     string

	// Zero-dependency Monochrome QR Code Modal
	QRModalTitle string
	QRModalData  string

	// Canned Field Templates & Periodic Auto-Beacon
	BeaconIntervalMin int
	AutoAckEnabled    bool
	MicronHostEnabled bool
	LastBeaconAt      time.Time
	TemplateIdx       int

	// Lightweight Periodic Background Task (TTY), Low-Battery Auto-Alert & Critical Shutdown (SOS)
	TaskCmd          string
	TaskIntervalMin  int
	LastTaskRunAt    time.Time
	TaskStatus       string
	LowBatThreshold  int
	LowBatAlerted    bool
	CritBatThreshold int
	CritBatTriggered bool

	// Voice Memo Dispatch (XFR/MSG), Micron Host (MCR), Auto-Ack (RNS), & Local Docs RAG (AI)
	VoiceRecording       bool
	VoiceSeconds         int
	AudioDevices         []string
	AudioDevIdx          int
	AudioDevice          string
	PendingDeliveryChime bool
	LastVoicePath        string
	VoiceNote            string

	// Live Network Voice Call State (RNS.Link retic_de.voice)
	VoiceCallState string
	VoiceCallPeer  string
	VoiceCallAlias string
	VoiceCallMuted bool
	VoiceCallRX    int
	VoiceCallTX    int

	// Remote Shell over RNS.Link (`retic_de.rnsh` + `rnsh` CLI interop)
	RNSHMode        bool
	RNSHHostEnabled bool
	RNSHState       string
	RNSHPeer        string
	RNSHAlias       string
	RNSHInput       string
	RNSHNote        string
	RNSHLines       []string
	RNSHField       int // 1 = remote cmd input, 2 = target hash

	// Bounded Dead-Drops (XFR [DROPS] mode)
	DropMode   bool
	DropSlot   string
	DropText   string
	DropItems  []string
	DropStatus string
	DropField  int // 1 = slot, 2 = payload text

	// Micron raw source toggle & Command Palette (Ctrl+K / F9)
	MicronRawMode    bool
	PaletteOpen      bool
	PaletteQuery     string
	PaletteSel       int
	DocsDir          string
	LastPropSync     time.Time
	LastPruneSummary string
	BridgeConnects   int
	BridgeLastSeen   time.Time
	MapShowRadar     bool
	bridgeSpawnAt    time.Time

	sockPath      string
	bridgeLive    bool
	bridgeSession string
	nextEvent     int
	nextMsg       int
	nextRRC       int
	nextAlert     int
	mu            sync.Mutex
	stopCh        chan struct{}
}

func defaultSocketPath() string {
	if envSock := os.Getenv("RETIC_BRIDGE_SOCK"); envSock != "" {
		return envSock
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		return filepath.Join(home, ".reticulum", "retic-de.sock")
	}
	return "/tmp/retic-de.sock"
}

func bridgeRequest(sockPath string, reqObj any) (BridgePollResponse, error) {
	return bridgeRequestWithTimeout(sockPath, reqObj, 15000*time.Millisecond)
}

func bridgeRequestWithTimeout(sockPath string, reqObj any, timeout time.Duration) (BridgePollResponse, error) {
	var resp BridgePollResponse
	conn, err := net.DialTimeout("unix", sockPath, 600*time.Millisecond)
	if err != nil {
		return resp, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	rawReq, err := json.Marshal(reqObj)
	if err != nil {
		return resp, err
	}
	rawReq = append(rawReq, '\n')
	if _, err := conn.Write(rawReq); err != nil {
		return resp, err
	}

	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil && err != io.EOF {
		return resp, err
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return resp, fmt.Errorf("empty bridge response")
	}
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		return resp, err
	}
	return resp, nil
}

func (d *Desktop) startBridgePoller() {
	d.stopCh = make(chan struct{})
	go func() {
		ticker := time.NewTicker(1200 * time.Millisecond)
		defer ticker.Stop()

		pollOnce := func() {
			d.mu.Lock()
			sock := d.sockPath
			evIdx := d.nextEvent
			msgIdx := d.nextMsg
			rrcCh := d.RRCChannel
			rrcIdx := d.nextRRC
			alertIdx := d.nextAlert
			d.mu.Unlock()

			d.mu.Lock()
			rcptIdx := d.nextReceipt
			d.mu.Unlock()
			resp, err := bridgeRequest(sock, map[string]any{
				"cmd":           "poll",
				"since_event":   evIdx,
				"since_msg":     msgIdx,
				"since_alert":   alertIdx,
				"since_receipt": rcptIdx,
				"rrc_channel":   rrcCh,
				"since_rrc":     rrcIdx,
			})
			if err != nil {
				d.mu.Lock()
				wasLive := d.bridgeLive
				d.bridgeLive = false
				// Bring the bridge back if it is missing or has died, but
				// at most twice a minute so a broken install cannot spin.
				shouldSpawn := time.Since(d.bridgeSpawnAt) > 30*time.Second
				if shouldSpawn {
					d.bridgeSpawnAt = time.Now()
				}
				d.mu.Unlock()
				if wasLive {
					d.log.Logf("WARN", "bridge socket %s disconnected: %v", sock, err)
				}
				if shouldSpawn {
					d.ensureBridgeStartedAsync()
				}
				return
			}

			d.mu.Lock()
			justConnected := !d.bridgeLive
			if justConnected {
				d.log.Logf("INFO", "connected to retic-bridge socket at %s", sock)
			}
			if !d.bridgeLive {
				d.BridgeConnects++
			}
			d.bridgeLive = true
			d.BridgeLastSeen = time.Now()
			propNode := d.PropagationNode
			d.mu.Unlock()
			if justConnected {
				if idResp, idErr := bridgeRequest(sock, map[string]any{"cmd": "get_identity"}); idErr == nil && idResp.OK {
					d.mu.Lock()
					d.LocalLXMFHash = idResp.LXMFDest
					d.mu.Unlock()
				}
				if propNode != "" {
					_, _ = bridgeRequest(sock, map[string]any{"cmd": "set_propagation", "node": propNode})
				}
				d.mu.Lock()
				aAck := d.AutoAckEnabled
				mHost := d.MicronHostEnabled
				d.mu.Unlock()
				_, _ = bridgeRequest(sock, map[string]any{"cmd": "set_auto_ack", "enabled": aAck})
				if mHost {
					_, _ = bridgeRequest(sock, map[string]any{"cmd": "set_micron_host", "enabled": true})
				}
				d.syncRNSHHostStateAsync()
			}
			d.mu.Lock()
			if resp.Session != "" && resp.Session != d.bridgeSession {
				// A different bridge process answered (it was restarted, or
				// this is our first contact). Its sequence numbers start
				// over, so ours must too; this reply was computed against
				// stale cursors and is dropped, the next poll replays cleanly.
				firstContact := d.bridgeSession == ""
				d.bridgeSession = resp.Session
				staleCursors := d.nextEvent != 0 || d.nextMsg != 0 || d.nextAlert != 0 || d.nextReceipt != 0 || d.nextRRC != 0
				if !firstContact || staleCursors {
					d.nextEvent, d.nextMsg, d.nextAlert, d.nextReceipt, d.nextRRC = 0, 0, 0, 0, 0
					d.RRCLines = nil
					d.log.Logf("INFO", "bridge session changed (%s); poll cursors reset", resp.Session)
					d.mu.Unlock()
					return
				}
			}
			// The bridge hands out monotonic sequence cursors: always adopt them.
			d.nextEvent = resp.NextEvent
			d.nextMsg = resp.NextMsg
			d.nextAlert = resp.NextAlert
			d.nextReceipt = resp.NextReceipt
			if len(resp.PropNodes) > 0 {
				d.PropNodeList = resp.PropNodes
			}
			d.OutboxCount = resp.OutboxCount
			triggerDelivery := false
			if resp.VoiceState != "" {
				prevCallState := d.VoiceCallState
				d.VoiceCallState = resp.VoiceState
				d.VoiceCallPeer = resp.VoicePeer
				d.VoiceCallAlias = resp.VoiceAlias
				d.VoiceCallMuted = resp.VoiceMuted
				d.VoiceCallRX = resp.VoiceRX
				d.VoiceCallTX = resp.VoiceTX
				if resp.VoiceNote != "" {
					d.VoiceNote = resp.VoiceNote
				}
				if resp.VoiceState == "RINGING" && prevCallState != "RINGING" {
					triggerDelivery = true
				}
			}
			if resp.RNSHState != "" {
				d.RNSHState = resp.RNSHState
				d.RNSHPeer = resp.RNSHPeer
				d.RNSHAlias = resp.RNSHAlias
				if resp.RNSHNote != "" {
					d.RNSHNote = resp.RNSHNote
				}
				if len(resp.RNSHLines) > 0 {
					d.RNSHLines = resp.RNSHLines
				}
			}
			if len(resp.PeerMetrics) > 0 {
				if d.PeerMetrics == nil {
					d.PeerMetrics = make(map[string]PeerMetric)
				}
				for k, v := range resp.PeerMetrics {
					d.PeerMetrics[strings.ToLower(k)] = v
				}
			}
			for _, rc := range resp.Receipts {
				for i := range d.Messages {
					if d.Messages[i].ID != "" && d.Messages[i].ID == rc.ID {
						d.Messages[i].DeliveryState = rc.Status
					}
				}
				dmStatusChanged := false
				for k, thr := range d.DMThreads {
					for i := range thr {
						if thr[i].ID != "" && thr[i].ID == rc.ID && thr[i].Status != rc.Status {
							thr[i].Status = rc.Status
							dmStatusChanged = true
						}
					}
					d.DMThreads[k] = thr
				}
				if dmStatusChanged {
					d.saveDMThreadsAsync()
				}
				if strings.EqualFold(strings.TrimSpace(rc.Status), "DELIVERED") {
					triggerDelivery = true
				}
				d.ComposeNote = fmt.Sprintf("LXMF [%s] -> %s", rc.ID, rc.Status)
			}
			triggerSiren := false
			for _, al := range resp.Alerts {
				if !d.AlertsEnabled {
					d.log.Logf("DEBUG", "ignored incoming emergency alert while alerts disabled (from=%s)", al.From)
					continue
				}
				senderKey := strings.ToLower(strings.Trim(strings.TrimSpace(al.DestHash), "<>"))
				if senderKey == "" {
					senderKey = strings.ToLower(strings.TrimSpace(al.From))
				}
				cd := time.Duration(d.AlertCooldownSec) * time.Second
				if cd < 5*time.Second {
					cd = 5 * time.Second
				}
				if d.AlertSenderLast == nil {
					d.AlertSenderLast = make(map[string]time.Time)
				} else if len(d.AlertSenderLast) > 256 {
					nowT := time.Now()
					for k, ts := range d.AlertSenderLast {
						if nowT.Sub(ts) > 2*time.Hour {
							delete(d.AlertSenderLast, k)
						}
					}
				}
				if last, ok := d.AlertSenderLast[senderKey]; ok && time.Since(last) < cd {
					d.log.Logf("WARN", "rate-limited duplicate alert from %s (cooldown %s)", senderKey, cd)
					continue
				}
				d.AlertSenderLast[senderKey] = time.Now()
				if al.TS == "" {
					al.TS = time.Now().Format("15:04:05")
				}
				if al.Category == "" {
					al.Category = "DISASTER"
				}
				d.AlertHistory = append([]AlertWireMessage{al}, d.AlertHistory...)
				if len(d.AlertHistory) > 25 {
					d.AlertHistory = d.AlertHistory[:25]
				}
				if lat, lon, ok := parseLatLonFromText(al.Text); ok {
					d.recordWaypointLocked(al.From, lat, lon, al.Category, al.TS)
				}
				alCopy := al
				d.ActiveAlert = &alCopy
				d.ActiveAlertUntil = time.Now().Add(18 * time.Second)
				triggerSiren = true
				d.log.Logf("WARN", "EMERGENCY ALERT [%s] from %s: %s", al.Category, al.From, al.Text)
			}
			if resp.RRCChannel == "" || strings.EqualFold(resp.RRCChannel, d.RRCChannel) || strings.EqualFold(resp.RRCChannel, "#"+d.RRCChannel) {
				d.nextRRC = resp.NextRRC
			} else {
				// Channel was switched while this poll was in flight.
				resp.RRCMsgs = nil
			}
			triggerChirp := false
			if len(resp.RRCMsgs) > 0 {
				d.markPanelUnread(PanelRRC)
				triggerChirp = true
			}
			for _, rm := range resp.RRCMsgs {
				ts := rm.TS
				if ts == "" {
					ts = time.Now().Format("15:04")
				}
				nick := rm.Nick
				if nick == "" {
					nick = "peer"
				}
				d.RRCLines = append(d.RRCLines, fmt.Sprintf("[%s] <%s> %s", ts, nick, rm.Text))
				if len(d.RRCLines) > 40 {
					d.RRCLines = d.RRCLines[len(d.RRCLines)-40:]
				}
			}

			for _, ev := range resp.Events {
				shortDest := ev.Dest
				if len(shortDest) > 12 {
					shortDest = shortDest[:12] + "..."
				}
				var line string
				switch ev.Type {
				case "announce":
					hopsVal := ev.Hops
					if hopsVal < 0 {
						hopsVal = 0
					}
					hopInfo := fmt.Sprintf("%d hops", hopsVal)
					cleanData := strings.TrimSpace(strings.ReplaceAll(ev.Data, "?", ""))
					if cleanData != "" {
						line = fmt.Sprintf("%s [DEST %s] %s (%s)", ev.TS, shortDest, cleanData, hopInfo)
					} else {
						line = fmt.Sprintf("%s [DEST %s] Announce (%s)", ev.TS, shortDest, hopInfo)
					}
				default:
					line = fmt.Sprintf("%s [%s %s] %s", ev.TS, strings.ToUpper(ev.Type), shortDest, ev.Data)
				}
				if ev.Type == "announce" {
					d.recordAnnouncePeer(ev)
				}
				d.Announces = append(d.Announces, line)
				if len(d.Announces) > 25 {
					d.Announces = d.Announces[len(d.Announces)-25:]
				}
			}

			if len(resp.Messages) > 0 {
				hasMail := false
				for _, m := range resp.Messages {
					if !strings.HasPrefix(m.Subject, "DM from ") && !strings.HasPrefix(m.From, "DM -> ") {
						hasMail = true
						break
					}
				}
				if hasMail {
					d.markPanelUnread(PanelLXMF)
					for _, pnl := range d.Panels {
						if pnl.ID == PanelLXMF {
							pnl.ScrollOffset = 0
						}
					}
				}
				triggerChirp = true
			}
			for _, m := range resp.Messages {
				if m.Timestamp == "" {
					m.Timestamp = time.Now().Format("2006-01-02 15:04")
				}
				noTitleDM := strings.TrimSpace(m.Subject) == ""
				isDM := noTitleDM || strings.HasPrefix(m.Subject, "DM from ") || strings.HasPrefix(m.From, "DM -> ")
				peerKey := strings.ToLower(strings.Trim(strings.TrimSpace(m.DestHash), "<>"))
				if peerKey == "" && noTitleDM {
					peerKey = strings.ToLower(strings.TrimSpace(m.From))
				}
				if peerKey != "" && !strings.HasPrefix(m.From, "OUT ->") && !strings.HasPrefix(m.From, "DM ->") {
					if d.DMThreads == nil {
						d.DMThreads = make(map[string][]DMMessage)
					}
					senderLbl := m.From
					for _, c := range d.Contacts {
						ch := strings.ToLower(strings.TrimSpace(c.DestHash))
						if ch != "" && (ch == peerKey || strings.HasPrefix(ch, peerKey) || strings.HasPrefix(peerKey, ch)) && c.Alias != "" {
							senderLbl = c.Alias
							peerKey = ch
							break
						}
					}
					if senderLbl == "" {
						if len(peerKey) > 12 {
							senderLbl = peerKey[:12] + "..."
						} else {
							senderLbl = peerKey
						}
					}
					shortTS := m.Timestamp
					if len(shortTS) > 5 {
						shortTS = shortTS[len(shortTS)-5:]
					}
					dmBody := m.Body
					if m.Subject != "" && !strings.HasPrefix(m.Subject, "DM from ") && m.Subject != "LXMF Dispatch" {
						dmBody = "[" + m.Subject + "] " + dmBody
					}
					thread := d.DMThreads[peerKey]
					isNewDM := false
					if m.ID == "" || !dmThreadContainsID(thread, m.ID) {
						thread = append(thread, DMMessage{
							ID:             m.ID,
							TS:             shortTS,
							Sender:         senderLbl,
							Body:           dmBody,
							Outgoing:       false,
							Status:         "RX",
							AttachmentPath: m.AttachmentPath,
						})
						if d.DMUnreadPeers == nil {
							d.DMUnreadPeers = make(map[string]bool)
						}
						if !noTitleDM || d.DMTargetHash != peerKey {
							d.DMUnreadPeers[peerKey] = true
						}
						if len(thread) > 80 {
							thread = thread[len(thread)-80:]
						}
						d.DMThreads[peerKey] = thread
						d.saveDMThreadsAsync()
						isNewDM = true
					}
					// A history replay of a message already in the thread gets
					// no pop-up and no unread badge.
					if isNewDM && noTitleDM {
						d.DMTargetHash = peerKey
						d.DMTargetAlias = senderLbl
						d.DMField = 1
						d.DMNote = "DM from " + senderLbl
						for i, pnl := range d.Panels {
							if pnl.ID == PanelDM {
								pnl.Open = true
								pnl.ScrollOffset = 0
								pnl.UnreadBadge = false
								d.Focused = PanelDM
								d.Panels = append(append([]*Panel{}, d.Panels[:i]...), append(d.Panels[i+1:], pnl)...)
								break
							}
						}
					} else if isNewDM {
						d.markPanelUnread(PanelDM)
					}
				}
				if lat, lon, ok := parseLatLonFromText(m.Subject + " " + m.Body); ok {
					d.recordWaypointLocked(m.From, lat, lon, "MSG", "")
				}
				if !isDM && m.ID != "" {
					for _, old := range d.Messages {
						if old.ID == m.ID {
							isDM = true // already listed (history replay): skip
							break
						}
					}
				}
				if !isDM {
					d.Messages = append([]LXMFMessage{m}, d.Messages...)
					if len(d.Messages) > 40 {
						d.Messages = d.Messages[:40]
					}
					d.SelectedMsg = 0
				}
				d.log.Logf("INFO", "received LXMF message from %s: %s (dm=%v, noTitle=%v)", m.From, m.Subject, isDM, noTitleDM)
			}
			d.mu.Unlock()
			if triggerSiren {
				d.mu.Lock()
				isPara := d.ActiveAlert != nil && strings.EqualFold(d.ActiveAlert.Category, "PARANORMAL")
				d.mu.Unlock()
				if isPara {
					d.playParanormalTone()
				} else {
					d.playSiren()
				}
			} else if triggerChirp {
				d.mu.Lock()
				muteSender := false
				prioSender := false
				for _, m := range resp.Messages {
					h := strings.ToLower(strings.Trim(strings.TrimSpace(m.DestHash), "<>"))
					for _, c := range d.Contacts {
						ch := strings.ToLower(strings.TrimSpace(c.DestHash))
						if ch != "" && (ch == h || strings.HasPrefix(ch, h) || strings.HasPrefix(h, ch)) {
							if c.Priority {
								prioSender = true
							}
							if c.Mute {
								muteSender = true
							}
						}
					}
				}
				d.mu.Unlock()
				if prioSender {
					d.playDeliveryChime()
				} else if !muteSender {
					d.playChirp()
				}
			} else if triggerDelivery {
				d.playDeliveryChime()
			}
			d.maybeAutoSyncAndPrune()
		}

		pollOnce()
		for {
			select {
			case <-d.stopCh:
				return
			case <-ticker.C:
				pollOnce()
			}
		}
	}()
}

func (d *Desktop) stopBridgePoller() {
	if d.stopCh != nil {
		close(d.stopCh)
		d.stopCh = nil
	}
}

func parseMicronFormFieldsFromLines(lines []string) ([]string, map[string]string) {
	var keys []string
	vals := make(map[string]string)
	seen := make(map[string]bool)
	for _, ln := range lines {
		rest := ln
		for {
			openIdx := strings.IndexByte(rest, '<')
			if openIdx == -1 {
				break
			}
			closeIdx := strings.IndexByte(rest[openIdx+1:], '>')
			if closeIdx == -1 {
				break
			}
			token := rest[openIdx+1 : openIdx+1+closeIdx]
			rest = rest[openIdx+1+closeIdx+1:]
			pipeIdx := strings.IndexByte(token, '|')
			if pipeIdx <= 0 {
				continue
			}
			rawName := strings.TrimSpace(token[:pipeIdx])
			defVal := strings.TrimSpace(token[pipeIdx+1:])
			// Strip optional width prefix e.g. `24|username` -> key `username`, default ""
			if colonOrPipe := strings.IndexByte(defVal, '|'); colonOrPipe != -1 {
				rawName = strings.TrimSpace(defVal[:colonOrPipe])
				defVal = strings.TrimSpace(defVal[colonOrPipe+1:])
			}
			if rawName == "" || strings.ContainsAny(rawName, " /:\t") {
				continue
			}
			if !seen[rawName] {
				seen[rawName] = true
				keys = append(keys, rawName)
				vals[rawName] = defVal
			}
		}
	}
	return keys, vals
}

func (d *Desktop) fetchMicronPageWithFormAsync(submitForm bool) {
	d.mu.Lock()
	if d.MicronFetching {
		d.mu.Unlock()
		return
	}
	dest := strings.Trim(strings.TrimSpace(d.MicronDest), "<>")
	d.MicronDest = dest
	path := strings.TrimSpace(d.MicronPath)
	if path == "" {
		path = "/page/index.mu"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	d.MicronPath = path
	d.MicronFetching = true
	d.MicronStatus = "FETCHING over RNS link..."
	d.MicronURL = fmt.Sprintf("nomad://%s:%s", dest, path)
	sock := d.sockPath
	var formCopy map[string]string
	if submitForm && len(d.MicronFormFields) > 0 {
		formCopy = make(map[string]string, len(d.MicronFormFields))
		for k, v := range d.MicronFormFields {
			formCopy[k] = v
		}
	}
	d.mu.Unlock()

	curEntry := dest + "|" + path
	d.mu.Lock()
	isNav := d.MicronNavHistory
	d.MicronNavHistory = false
	if !isNav {
		if len(d.MicronHistory) == 0 || d.MicronHistory[len(d.MicronHistory)-1] != curEntry {
			d.MicronHistory = append(d.MicronHistory, curEntry)
			if len(d.MicronHistory) > 32 {
				d.MicronHistory = d.MicronHistory[len(d.MicronHistory)-32:]
			}
			d.MicronForward = nil
		}
	}
	d.mu.Unlock()
	d.log.Logf("INFO", "fetching Micron page dest=%s path=%s form=%v", dest, path, len(formCopy) > 0)
	go func() {
		payload := map[string]any{
			"cmd":  "fetch_micron",
			"dest": dest,
			"path": path,
		}
		if len(formCopy) > 0 {
			payload["form_data"] = formCopy
		}
		resp, err := bridgeRequestWithTimeout(sock, payload, 30000*time.Millisecond)
		d.mu.Lock()
		defer d.mu.Unlock()
		d.MicronFetching = false
		if err != nil {
			d.MicronStatus = "ERR: bridge offline (" + err.Error() + ")"
			d.log.Logf("WARN", "fetch_micron bridge error: %v", err)
			return
		}
		if len(resp.Lines) > 0 {
			d.MicronLines = resp.Lines
			keys, vals := parseMicronFormFieldsFromLines(resp.Lines)
			d.MicronFormKeys = keys
			d.MicronFormFields = vals
			d.MicronFormIdx = 0
			d.MicronFormEditing = false
		}
		if resp.OK {
			if resp.Err != "" {
				d.MicronStatus = resp.Err
			} else {
				d.MicronStatus = fmt.Sprintf("LIVE .MU (%d lines)", len(resp.Lines))
			}
			d.log.Logf("INFO", "fetched Micron %s (%d lines)", path, len(resp.Lines))
		} else {
			d.MicronStatus = "ERR: " + resp.Err
			d.log.Logf("WARN", "fetch_micron status=%s", resp.Err)
		}
	}()
}

func (d *Desktop) fetchMicronPageAsync() {
	d.fetchMicronPageWithFormAsync(false)
}

func (d *Desktop) sendRRCMessageAsync() {
	d.mu.Lock()
	msgText := strings.TrimSpace(d.RRCInput)
	if msgText == "" {
		d.mu.Unlock()
		return
	}
	d.RRCInput = ""

	// Support `/join #channel` inline command in RRC input
	if strings.HasPrefix(strings.ToLower(msgText), "/join ") {
		newCh := strings.TrimSpace(msgText[6:])
		if newCh != "" {
			if !strings.HasPrefix(newCh, "#") {
				newCh = "#" + newCh
			}
			d.RRCChannel = newCh
			d.nextRRC = 0
			d.RRCLines = []string{fmt.Sprintf("[%s] <sys> Switched to %s", time.Now().Format("15:04"), newCh)}
			d.RRCNote = "CHANNEL -> " + newCh
		}
		d.mu.Unlock()
		return
	}

	ch := strings.TrimSpace(d.RRCChannel)
	if ch == "" {
		ch = "#mesh"
	}
	if !strings.HasPrefix(ch, "#") {
		ch = "#" + ch
	}
	d.RRCChannel = ch

	nick := strings.TrimSpace(d.UserName)
	if nick == "" {
		nick = strings.TrimSpace(d.RRCNick)
	}
	if nick == "" {
		nick = "local"
	}
	target := strings.TrimSpace(d.RRCTarget)
	sock := d.sockPath
	d.mu.Unlock()

	d.log.Logf("DEBUG", "sending RRC on %s as <%s>: %s", ch, nick, msgText)
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":     "send_rrc",
			"channel": ch,
			"nick":    nick,
			"text":    msgText,
			"dest":    target,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			ts := time.Now().Format("15:04")
			d.RRCLines = append(d.RRCLines, fmt.Sprintf("[%s] <%s> %s", ts, nick, msgText))
			if len(d.RRCLines) > 14 {
				d.RRCLines = d.RRCLines[len(d.RRCLines)-14:]
			}
			d.RRCNote = "LOCAL ONLY (bridge offline)"
			return
		}
		if resp.OK {
			if resp.Note != "" {
				d.RRCNote = "RRC -> " + resp.Note
			} else {
				d.RRCNote = "RRC SENT (" + ch + ")"
			}
		} else {
			d.RRCNote = "ERR: " + resp.Err
		}
	}()
}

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

func (d *Desktop) sendDistressSignalAsync() {
	d.mu.Lock()
	if !d.AlertsEnabled {
		d.AlertNote = "ERR: alerts & distress are disabled (enable toggle first)"
		d.mu.Unlock()
		return
	}
	cd := time.Duration(d.AlertCooldownSec) * time.Second
	if cd < 5*time.Second {
		cd = 5 * time.Second
	}
	if !d.LastAlertSentAt.IsZero() && time.Since(d.LastAlertSentAt) < cd {
		rem := int((cd - time.Since(d.LastAlertSentAt)).Seconds()) + 1
		d.AlertNote = fmt.Sprintf("COOLDOWN ACTIVE: wait %ds before sending another distress beacon", rem)
		d.mu.Unlock()
		return
	}
	text := strings.TrimSpace(d.AlertInput)
	if text == "" {
		text = "DISTRESS BEACON ACTIVE - ASSISTANCE REQUESTED"
	}
	coords := strings.TrimSpace(d.AlertCoords)
	target := strings.TrimSpace(d.AlertTarget)
	callsign := strings.TrimSpace(d.UserName)
	if callsign == "" {
		callsign = "OPERATOR"
	}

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
	d.AlertNote = "TRANSMITTING DISTRESS BEACON..."
	sock := d.sockPath
	d.mu.Unlock()

	d.log.Logf("WARN", "transmitting distress signal from %s coords=%q: %s", callsign, coords, text)
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":      "send_distress",
			"callsign": callsign,
			"coords":   coords,
			"text":     text,
			"dest":     target,
			"peers":    peers,
		})
		d.mu.Lock()
		dispBody := text
		if coords != "" {
			dispBody = fmt.Sprintf("%s [%s]", text, coords)
		}
		localRec := AlertWireMessage{
			ID:       fmt.Sprintf("sos-%d", time.Now().Unix()),
			TS:       time.Now().Format("15:04:05"),
			From:     callsign + " (DISTRESS)",
			DestHash: target,
			Category: "DISTRESS",
			Text:     dispBody,
			Verified: true,
		}
		d.AlertHistory = append([]AlertWireMessage{localRec}, d.AlertHistory...)
		if len(d.AlertHistory) > 25 {
			d.AlertHistory = d.AlertHistory[:25]
		}
		alCopy := localRec
		d.ActiveAlert = &alCopy
		d.ActiveAlertUntil = time.Now().Add(18 * time.Second)
		if err != nil {
			d.AlertNote = fmt.Sprintf("DISTRESS LOGGED locally (cooldown %ds; bridge offline)", d.AlertCooldownSec)
		} else if resp.OK {
			d.AlertNote = fmt.Sprintf("DISTRESS BEACON SENT (cooldown %ds started)", d.AlertCooldownSec)
		} else {
			d.AlertNote = "ERR: " + resp.Err
		}
		d.mu.Unlock()
		d.playSiren()
	}()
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

func pollOffGridHardware() string {
	batStr := "AC/PWR"
	if entries, err := os.ReadDir("/sys/class/power_supply"); err == nil {
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, "BAT") {
				capBytes, capErr := os.ReadFile(filepath.Join("/sys/class/power_supply", name, "capacity"))
				stBytes, _ := os.ReadFile(filepath.Join("/sys/class/power_supply", name, "status"))
				if capErr == nil {
					capVal := strings.TrimSpace(string(capBytes))
					stVal := strings.TrimSpace(string(stBytes))
					flag := ""
					if strings.EqualFold(stVal, "Charging") {
						flag = "+"
					} else if strings.EqualFold(stVal, "Discharging") {
						flag = "-"
					}
					batStr = fmt.Sprintf("BAT:%s%%%s", capVal, flag)
					break
				}
			}
		}
	}

	rnodeFound := false
	for _, pat := range []string{"/dev/ttyUSB*", "/dev/ttyACM*", "/dev/cu.usb*"} {
		if matches, err := filepath.Glob(pat); err == nil && len(matches) > 0 {
			rnodeFound = true
			break
		}
	}
	rnodeStr := "RNODE:NONE"
	if rnodeFound {
		rnodeStr = "RNODE:USB"
	}
	return batStr + " | " + rnodeStr
}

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

func (d *Desktop) probeContactAsync(destHash, alias string) {
	clean := strings.Trim(strings.TrimSpace(destHash), "<>")
	if clean == "" {
		d.ContactProbeOut = "ERR: select a contact first"
		return
	}
	label := alias
	if label == "" {
		label = clean
	}
	d.mu.Lock()
	d.ContactProbeOut = fmt.Sprintf("PROBING %s via rnpath...", label)
	d.mu.Unlock()

	go func() {
		start := time.Now()
		out, err := exec.Command("rnpath", clean).CombinedOutput()
		elapsed := time.Since(start).Round(time.Millisecond)
		txt := strings.TrimSpace(string(out))
		lines := strings.Split(txt, "\n")
		summary := ""
		for _, ln := range lines {
			ln = strings.TrimSpace(ln)
			if ln != "" {
				summary = ln
			}
		}
		if summary == "" {
			if err != nil {
				summary = "no path (" + err.Error() + ")"
			} else {
				summary = "path active"
			}
		}
		d.mu.Lock()
		d.ContactProbeOut = fmt.Sprintf("PING %s (%s): %s", label, elapsed, summary)
		d.mu.Unlock()
		d.log.Logf("INFO", "contact probe %s (%s): %s", label, clean, summary)
	}()
}

func (d *Desktop) syncPropagationNodeAsync() {
	d.mu.Lock()
	node := strings.TrimSpace(d.PropagationNode)
	sock := d.sockPath
	d.mu.Unlock()

	if node == "" {
		d.ComposeNote = "ERR: set propagation_node hash first ([PROP])"
		return
	}
	d.ComposeNote = "SYNCING LXMF with propagation node..."
	go func() {
		_, _ = bridgeRequest(sock, map[string]any{"cmd": "set_propagation", "node": node})
		resp, err := bridgeRequest(sock, map[string]any{"cmd": "sync_propagation", "node": node})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.ComposeNote = "ERR: bridge offline (" + err.Error() + ")"
			return
		}
		if resp.OK {
			d.ComposeNote = "PROP SYNC: " + resp.Note
		} else {
			d.ComposeNote = "ERR: " + resp.Err
		}
	}()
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

func (d *Desktop) sendFileAttachmentAsync() {
	d.mu.Lock()
	dest := strings.TrimSpace(d.TransferDest)
	if dest == "" {
		dest = strings.TrimSpace(d.ComposeTo)
	}
	fpath := strings.TrimSpace(d.TransferPath)
	sock := d.sockPath
	d.TransferNote = "SENDING FILE over LXMF..."
	d.mu.Unlock()

	if dest == "" || fpath == "" {
		d.TransferNote = "ERR: set destination hash and file path (<=64KB)"
		return
	}
	msgID := fmt.Sprintf("xfr-%d", time.Now().UnixMilli()%1000000)
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":    "send_file",
			"msg_id": msgID,
			"dest":   dest,
			"path":   fpath,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.TransferNote = "ERR: bridge offline (" + err.Error() + ")"
			return
		}
		if resp.OK {
			d.TransferNote = "QUEUED [" + msgID + "]: " + resp.Note
		} else {
			d.TransferNote = "ERR: " + resp.Err
		}
	}()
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

func (d *Desktop) refreshTopologyAsync() {
	d.mu.Lock()
	sock := d.sockPath
	d.TopoStatus = "REFRESHING RNS path_table..."
	d.mu.Unlock()

	go func() {
		resp, err := bridgeRequest(sock, map[string]any{"cmd": "get_topology"})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			// Fallback to AnnouncedPeers when bridge is offline
			var fallback []string
			for _, p := range d.AnnouncedPeers {
				fallback = append(fallback, fmt.Sprintf("%s|%d", p.DestHash, p.Hops))
			}
			d.TopoNodes = fallback
			d.TopoStatus = fmt.Sprintf("OFFLINE CACHE (%d peers)", len(fallback))
			return
		}
		d.TopoNodes = resp.Lines
		d.TopoStatus = fmt.Sprintf("LIVE MESH (%d routes)", len(resp.Lines))
	}()
}

func (d *Desktop) askLocalLLMAsync() {
	d.mu.Lock()
	if d.LLMBusy {
		d.mu.Unlock()
		return
	}
	prompt := strings.TrimSpace(d.LLMPrompt)
	if prompt == "" {
		prompt = "Summarize recent mesh dispatches and draft a concise <180-byte status update."
	}
	endpoint := strings.TrimSpace(d.LLMEndpoint)
	if endpoint == "" {
		endpoint = "http://127.0.0.1:8080/v1/chat/completions"
	}
	if !strings.Contains(endpoint, "/v1/") && !strings.HasSuffix(endpoint, "/completion") && !strings.HasSuffix(endpoint, "/chat") {
		endpoint = strings.TrimRight(endpoint, "/") + "/v1/chat/completions"
	}
	model := strings.TrimSpace(d.LLMModel)
	if model == "" {
		model = "local-model"
	}
	apiKey := strings.TrimSpace(d.LLMAPIKey)
	// Include context from latest LXMF message if available
	ctxMsg := ""
	if len(d.Messages) > 0 {
		m := d.Messages[0]
		ctxMsg = fmt.Sprintf("\nLatest LXMF from %s (%s): %s", m.From, m.Subject, m.Body)
	}
	ctxMsg += d.searchLocalDocsContext(prompt)
	d.LLMBusy = true
	d.LLMPrompt = ""
	d.LLMReply = []string{"Querying " + endpoint + " ..."}
	d.mu.Unlock()

	d.log.Logf("INFO", "AI query -> endpoint=%s model=%s promptLen=%d", endpoint, model, len(prompt)+len(ctxMsg))

	go func() {
		reqBody, _ := json.Marshal(map[string]any{
			"model": model,
			"messages": []map[string]string{
				{"role": "system", "content": "You are RETIC-DE, an off-grid Reticulum/LXMF radio operator assistant. Keep replies concise and low-bandwidth."},
				{"role": "user", "content": prompt + ctxMsg},
			},
			"max_tokens": 220,
		})
		httpReq, reqErr := http.NewRequest("POST", endpoint, bytes.NewReader(reqBody))
		if reqErr != nil {
			d.mu.Lock()
			d.LLMBusy = false
			d.LLMReply = []string{"Invalid AI endpoint URL: " + reqErr.Error()}
			d.mu.Unlock()
			return
		}
		httpReq.Header.Set("Content-Type", "application/json")
		if apiKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+apiKey)
		}
		// Disable proxy lookup so 127.0.0.1/LAN agents never route through HTTP_PROXY
		tr := &http.Transport{
			Proxy: nil,
			DialContext: (&net.Dialer{
				Timeout:   5 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
		}
		client := &http.Client{
			Transport: tr,
			Timeout:   60 * time.Second,
		}
		resp, err := client.Do(httpReq)
		d.mu.Lock()
		defer d.mu.Unlock()
		d.LLMBusy = false
		if err != nil {
			d.log.Logf("WARN", "AI request failed (%s): %v", endpoint, err)
			d.LLMReply = []string{
				"AI connect error (" + endpoint + "):",
				err.Error(),
			}
			return
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			d.log.Logf("WARN", "AI HTTP %d from %s: %s", resp.StatusCode, endpoint, string(raw))
			d.LLMReply = []string{
				fmt.Sprintf("AI HTTP %d from %s:", resp.StatusCode, endpoint),
				fitTextToWidth(strings.TrimSpace(string(raw)), 12, 520),
			}
			return
		}
		var parsed struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
				Text string `json:"text"`
			} `json:"choices"`
			Content string `json:"content"`
		}
		if jsonErr := json.Unmarshal(raw, &parsed); jsonErr == nil {
			var replyText string
			if len(parsed.Choices) > 0 {
				replyText = parsed.Choices[0].Message.Content
				if replyText == "" {
					replyText = parsed.Choices[0].Text
				}
			} else if parsed.Content != "" {
				replyText = parsed.Content
			}
			if strings.TrimSpace(replyText) != "" {
				d.LLMReply = strings.Split(strings.TrimSpace(replyText), "\n")
				return
			}
		}
		d.LLMReply = []string{"Response: " + fitTextToWidth(string(raw), 12, 520)}
	}()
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

func (d *Desktop) scanOrCycleVideoDevicesAsync() {
	d.mu.Lock()
	sock := d.sockPath
	devs := append([]string(nil), d.VideoDevices...)
	idx := d.VideoDevIdx
	d.mu.Unlock()

	if len(devs) == 0 {
		d.CaptureNote = "SCANNING /dev/video*..."
		go func() {
			resp, err := bridgeRequest(sock, map[string]any{"cmd": "list_cams"})
			d.mu.Lock()
			defer d.mu.Unlock()
			if err != nil || len(resp.Lines) == 0 {
				matches, _ := filepath.Glob("/dev/video*")
				for _, m := range matches {
					d.VideoDevices = append(d.VideoDevices, m+"|"+m)
				}
			} else {
				d.VideoDevices = resp.Lines
			}
			if len(d.VideoDevices) == 0 {
				d.CaptureNote = "NO /dev/video* devices found"
				return
			}
			d.VideoDevIdx = 0
			parts := strings.SplitN(d.VideoDevices[0], "|", 2)
			d.CamDevice = parts[0]
			if len(parts) == 2 {
				d.CaptureNote = "CAM 1/" + fmt.Sprintf("%d: %s", len(d.VideoDevices), parts[1])
			} else {
				d.CaptureNote = "CAM: " + d.CamDevice
			}
		}()
		return
	}

	d.mu.Lock()
	nextIdx := (idx + 1) % len(devs)
	d.VideoDevIdx = nextIdx
	parts := strings.SplitN(devs[nextIdx], "|", 2)
	d.CamDevice = parts[0]
	if len(parts) == 2 {
		d.CaptureNote = fmt.Sprintf("CAM %d/%d: %s", nextIdx+1, len(devs), parts[1])
	} else {
		d.CaptureNote = fmt.Sprintf("CAM %d/%d: %s", nextIdx+1, len(devs), d.CamDevice)
	}
	d.mu.Unlock()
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

func defaultNotesPath() string {
	if envPath := os.Getenv("RETIC_NOTES_FILE"); envPath != "" {
		return envPath
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		return filepath.Join(home, ".local", "share", "retic-de", "journal.txt")
	}
	return "journal.txt"
}

func loadJournalLines(path string) []string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return []string{"[SYS] Field scratch pad ready. Type a note and press ENTER to log."}
	}
	var out []string
	for _, ln := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(ln) != "" {
			out = append(out, ln)
		}
	}
	if len(out) == 0 {
		out = []string{"[SYS] Field scratch pad ready. Type a note and press ENTER to log."}
	}
	return out
}

func (d *Desktop) appendJournalEntryAsync() {
	d.mu.Lock()
	txt := strings.TrimSpace(d.NoteInput)
	if txt == "" {
		d.mu.Unlock()
		return
	}
	d.NoteInput = ""
	callsign := strings.TrimSpace(d.UserName)
	if callsign == "" {
		callsign = "OPERATOR"
	}
	line := fmt.Sprintf("[%s] <%s> %s", time.Now().Format("2006-01-02 15:04:05"), callsign, txt)
	d.NotesLines = append(d.NotesLines, line)
	if len(d.NotesLines) > 200 {
		d.NotesLines = d.NotesLines[len(d.NotesLines)-200:]
	}
	d.SelectedNote = len(d.NotesLines) - 1
	notesPath := d.NotesPath
	if notesPath == "" || strings.HasPrefix(notesPath, "/root/") {
		notesPath = defaultNotesPath()
		d.NotesPath = notesPath
	}
	d.mu.Unlock()

	go func() {
		if dir := filepath.Dir(notesPath); dir != "" && dir != "." {
			_ = os.MkdirAll(dir, 0o755)
		}
		f, err := os.OpenFile(notesPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.NoteStatus = "ERR saving journal: " + err.Error()
			return
		}
		defer f.Close()
		if _, werr := f.WriteString(line + "\n"); werr != nil {
			d.NoteStatus = "ERR writing journal: " + werr.Error()
			return
		}
		d.NoteStatus = "SAVED -> " + filepath.Base(notesPath)
	}()
}

func (d *Desktop) selectedNoteText() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.NotesLines) == 0 {
		return ""
	}
	idx := d.SelectedNote
	if idx < 0 || idx >= len(d.NotesLines) {
		idx = len(d.NotesLines) - 1
	}
	raw := d.NotesLines[idx]
	if gt := strings.Index(raw, "> "); gt != -1 && gt+2 < len(raw) {
		return strings.TrimSpace(raw[gt+2:])
	}
	return strings.TrimSpace(raw)
}

func (d *Desktop) cyclePropagationNodeFromAnnounces() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.PropNodeList) == 0 {
		if len(d.AnnouncedPeers) == 0 {
			d.ComposeNote = "NO PROPAGATION ANNOUNCES YET"
			return
		}
		d.PropNodeIdx = (d.PropNodeIdx + 1) % len(d.AnnouncedPeers)
		peer := d.AnnouncedPeers[d.PropNodeIdx]
		d.PropagationNode = peer.DestHash
		d.ComposeNote = fmt.Sprintf("PROP PEER %d/%d: %s", d.PropNodeIdx+1, len(d.AnnouncedPeers), peer.Label)
		return
	}
	d.PropNodeIdx = (d.PropNodeIdx + 1) % len(d.PropNodeList)
	parts := strings.SplitN(d.PropNodeList[d.PropNodeIdx], "|", 3)
	d.PropagationNode = parts[0]
	lbl := parts[0]
	if len(parts) >= 2 && parts[1] != "" {
		lbl = parts[1]
	}
	d.ComposeNote = fmt.Sprintf("PROP NODE %d/%d: %s", d.PropNodeIdx+1, len(d.PropNodeList), lbl)
}

func (d *Desktop) exportSelectedLXMFURI() {
	d.mu.Lock()
	if d.SelectedMsg < 0 || d.SelectedMsg >= len(d.Messages) {
		d.mu.Unlock()
		d.ComposeNote = "ERR: select a message first"
		return
	}
	m := d.Messages[d.SelectedMsg]
	d.mu.Unlock()

	cleanDest := strings.Trim(strings.TrimSpace(m.DestHash), "<>")
	uri := fmt.Sprintf("lxmf://%s?title=%s&body=%s",
		cleanDest,
		strings.ReplaceAll(m.Subject, " ", "%20"),
		strings.ReplaceAll(m.Body, " ", "%20"),
	)
	tool := copyToSystemClipboard(uri)
	d.openQRModal("LXMF DISPATCH URI QR", uri)
	if tool != "" {
		d.ComposeNote = fmt.Sprintf("COPIED URI (%s): %s", tool, uri)
	} else {
		d.ComposeNote = "URI: " + uri
	}
}

// Compact Zero-Dependency QR Code Matrix Generator (Byte mode, ECC Level L, Versions 1..6)
func generateQRMatrix(data string) [][]bool {
	raw := []byte(data)
	if len(raw) == 0 {
		return nil
	}
	if len(raw) > 134 {
		raw = raw[:134]
	}
	// Version capacities (Byte mode, ECC L): V1=17, V2=32, V3=53, V4=78, V5=106, V6=134
	type verSpec struct {
		ver      int
		size     int
		dataCW   int
		eccCW    int
		alignPos int
	}
	specs := []verSpec{
		{1, 21, 19, 7, 0},
		{2, 25, 34, 10, 18},
		{3, 29, 55, 15, 22},
		{4, 33, 80, 20, 26},
		{5, 37, 108, 26, 30},
		{6, 41, 136, 18, 34}, // 2 blocks of (68 data, 18 ecc) -> handled via single block fallback up to V5, cap V5=106B for clean single-block RS
	}
	if len(raw) > 106 {
		raw = raw[:106]
	}
	sp := specs[0]
	for _, s := range specs[:5] {
		if len(raw)+2 <= s.dataCW {
			sp = s
			break
		}
	}

	// Build bit stream: Mode 0100 (Byte), 8-bit length, payload, terminator, pad bytes 0xEC/0x11
	var bits []int
	pushBits := func(val, n int) {
		for i := n - 1; i >= 0; i-- {
			bits = append(bits, (val>>i)&1)
		}
	}
	pushBits(0x4, 4)
	pushBits(len(raw), 8)
	for _, b := range raw {
		pushBits(int(b), 8)
	}
	totalBits := sp.dataCW * 8
	for i := 0; i < 4 && len(bits) < totalBits; i++ {
		bits = append(bits, 0)
	}
	for len(bits)%8 != 0 {
		bits = append(bits, 0)
	}
	padBytes := []int{0xEC, 0x11}
	pIdx := 0
	for len(bits) < totalBits {
		pushBits(padBytes[pIdx%2], 8)
		pIdx++
	}
	dataBytes := make([]byte, sp.dataCW)
	for i := 0; i < sp.dataCW; i++ {
		var v byte
		for b := 0; b < 8; b++ {
			v = (v << 1) | byte(bits[i*8+b])
		}
		dataBytes[i] = v
	}

	// GF(256) Reed-Solomon ECC generator
	var expTbl [512]int
	var logTbl [256]int
	x := 1
	for i := 0; i < 255; i++ {
		expTbl[i] = x
		logTbl[x] = i
		x <<= 1
		if x >= 256 {
			x ^= 0x11D
		}
	}
	for i := 255; i < 512; i++ {
		expTbl[i] = expTbl[i-255]
	}
	gfMul := func(a, b int) int {
		if a == 0 || b == 0 {
			return 0
		}
		return expTbl[logTbl[a]+logTbl[b]]
	}
	gen := []int{1}
	for i := 0; i < sp.eccCW; i++ {
		next := make([]int, len(gen)+1)
		for j := range gen {
			next[j] ^= gen[j]
			next[j+1] ^= gfMul(gen[j], expTbl[i])
		}
		gen = next
	}
	rem := make([]int, sp.eccCW)
	for _, db := range dataBytes {
		factor := int(db) ^ rem[0]
		copy(rem, rem[1:])
		rem[sp.eccCW-1] = 0
		for j := 0; j < sp.eccCW; j++ {
			rem[j] ^= gfMul(gen[j+1], factor)
		}
	}
	codewords := append([]byte{}, dataBytes...)
	for _, r := range rem {
		codewords = append(codewords, byte(r))
	}

	n := sp.size
	mat := make([][]bool, n)
	funcMask := make([][]bool, n)
	for r := 0; r < n; r++ {
		mat[r] = make([]bool, n)
		funcMask[r] = make([]bool, n)
	}
	setFunc := func(r, c int, dark bool) {
		if r >= 0 && r < n && c >= 0 && c < n {
			mat[r][c] = dark
			funcMask[r][c] = true
		}
	}
	drawFinder := func(r0, c0 int) {
		for dr := -1; dr <= 7; dr++ {
			for dc := -1; dc <= 7; dc++ {
				dark := false
				if dr >= 0 && dr <= 6 && dc >= 0 && dc <= 6 {
					if dr == 0 || dr == 6 || dc == 0 || dc == 6 || (dr >= 2 && dr <= 4 && dc >= 2 && dc <= 4) {
						dark = true
					}
				}
				setFunc(r0+dr, c0+dc, dark)
			}
		}
	}
	drawFinder(0, 0)
	drawFinder(0, n-7)
	drawFinder(n-7, 0)

	if sp.alignPos > 0 {
		ap := sp.alignPos
		for dr := -2; dr <= 2; dr++ {
			for dc := -2; dc <= 2; dc++ {
				dark := dr == -2 || dr == 2 || dc == -2 || dc == 2 || (dr == 0 && dc == 0)
				setFunc(ap+dr, ap+dc, dark)
			}
		}
	}
	for i := 8; i < n-8; i++ {
		setFunc(6, i, i%2 == 0)
		setFunc(i, 6, i%2 == 0)
	}
	// Reserve format info cells & dark module
	for i := 0; i <= 8; i++ {
		if !funcMask[8][i] {
			setFunc(8, i, false)
		}
		if !funcMask[i][8] {
			setFunc(i, 8, false)
		}
	}
	for i := 0; i < 8; i++ {
		setFunc(8, n-1-i, false)
		setFunc(n-1-i, 8, false)
	}
	setFunc(n-8, 8, true)

	// Zig-zag data placement with Mask 0 ((r+c)%2 == 0)
	var allBits []int
	for _, cw := range codewords {
		for b := 7; b >= 0; b-- {
			allBits = append(allBits, int((cw>>b)&1))
		}
	}
	bitIdx := 0
	up := true
	for right := n - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for step := 0; step < n; step++ {
			r := n - 1 - step
			if !up {
				r = step
			}
			for dx := 0; dx < 2; dx++ {
				c := right - dx
				if funcMask[r][c] {
					continue
				}
				bit := false
				if bitIdx < len(allBits) {
					bit = allBits[bitIdx] == 1
					bitIdx++
				}
				if (r+c)%2 == 0 {
					bit = !bit
				}
				mat[r][c] = bit
			}
		}
		up = !up
	}

	// Format bits for ECC Level L (01) + Mask 0 (000) -> 0x77C4
	fmtBits := 0x77C4
	for i := 0; i <= 5; i++ {
		mat[8][i] = ((fmtBits >> i) & 1) == 1
	}
	mat[8][7] = ((fmtBits >> 6) & 1) == 1
	mat[8][8] = ((fmtBits >> 7) & 1) == 1
	mat[7][8] = ((fmtBits >> 8) & 1) == 1
	for i := 9; i < 15; i++ {
		mat[14-i][8] = ((fmtBits >> i) & 1) == 1
	}
	for i := 0; i < 8; i++ {
		mat[8][n-1-i] = ((fmtBits >> i) & 1) == 1
	}
	for i := 8; i < 15; i++ {
		mat[n-15+i][8] = ((fmtBits >> i) & 1) == 1
	}
	return mat
}

func (d *Desktop) openQRModal(title, data string) {
	d.mu.Lock()
	d.QRModalTitle = title
	d.QRModalData = data
	d.mu.Unlock()
	d.log.Logf("INFO", "opened QR modal: title=%q len=%d", title, len(data))
}

func (d *Desktop) cycleLoraRegion() {
	regions := []string{"US915", "US915_LR", "EU868", "EU433", "AU915", "AS923", "CN470", "OFF"}
	cur := strings.ToUpper(strings.TrimSpace(d.LoraRegion))
	next := regions[0]
	for i, r := range regions {
		if r == cur {
			next = regions[(i+1)%len(regions)]
			break
		}
	}
	d.LoraRegion = next
}

func loraRegionSummary(code string) string {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "OFF":
		return "OFF: no RNode interface managed by retic-de"
	case "US915_LR":
		return "US915_LR: 915.000 MHz | BW 125kHz | SF10 | CR 4:5 | 22dBm"
	case "EU868":
		return "EU868: 869.525 MHz | BW 125kHz | SF8 | CR 4:5 | 14dBm"
	case "EU433":
		return "EU433: 433.600 MHz | BW 125kHz | SF8 | CR 4:5 | 10dBm"
	case "AU915":
		return "AU915: 925.875 MHz | BW 250kHz | SF9 | CR 4:5 | 20dBm"
	case "AS923":
		return "AS923: 920.500 MHz | BW 125kHz | SF8 | CR 4:5 | 16dBm"
	case "CN470":
		return "CN470: 470.300 MHz | BW 125kHz | SF9 | CR 4:5 | 17dBm"
	default:
		return "US915: 914.875 MHz | BW 125kHz | SF8 | CR 4:5 | 22dBm"
	}
}

func (d *Desktop) scanOrCycleSerialPortsAsync() {
	d.mu.Lock()
	sock := d.sockPath
	ports := append([]string(nil), d.SerialPorts...)
	idx := d.SerialPortIdx
	d.mu.Unlock()

	if len(ports) == 0 {
		d.LoraNote = "SCANNING serial ports (/dev/ttyACM*, /dev/ttyUSB*)..."
		go func() {
			resp, err := bridgeRequest(sock, map[string]any{"cmd": "list_serial_ports"})
			d.mu.Lock()
			defer d.mu.Unlock()
			if err != nil || len(resp.Lines) == 0 {
				var found []string
				for _, pat := range []string{"/dev/ttyACM*", "/dev/ttyUSB*", "/dev/cu.usb*"} {
					if m, _ := filepath.Glob(pat); len(m) > 0 {
						found = append(found, m...)
					}
				}
				d.SerialPorts = found
			} else {
				d.SerialPorts = resp.Lines
			}
			if len(d.SerialPorts) == 0 {
				d.LoraNote = "NO USB/UART serial ports detected"
				return
			}
			d.SerialPortIdx = 0
			d.LoraPort = d.SerialPorts[0]
			d.LoraNote = fmt.Sprintf("SERIAL 1/%d: %s", len(d.SerialPorts), d.LoraPort)
		}()
		return
	}

	d.mu.Lock()
	nextIdx := (idx + 1) % len(ports)
	d.SerialPortIdx = nextIdx
	d.LoraPort = ports[nextIdx]
	d.LoraNote = fmt.Sprintf("SERIAL %d/%d: %s", nextIdx+1, len(ports), d.LoraPort)
	d.mu.Unlock()
}

// applyLoraRegionAsync writes an RNode interface for the selected band and
// serial port into the Reticulum config (through the bridge) and restarts the
// bridge so the radio comes up on it. It changes what the radio transmits on,
// so it takes two presses: the first only says what will happen.
func (d *Desktop) applyLoraRegionAsync() {
	d.mu.Lock()
	reg := strings.ToUpper(strings.TrimSpace(d.LoraRegion))
	if reg == "" {
		reg = "US915"
		d.LoraRegion = reg
	}
	port := strings.TrimSpace(d.LoraPort)
	sock := d.sockPath
	key := reg + "|" + port
	if d.loraConfirmKey != key || time.Now().After(d.loraConfirmUntil) {
		d.loraConfirmKey = key
		d.loraConfirmUntil = time.Now().Add(8 * time.Second)
		portLbl := port
		if portLbl == "" {
			portLbl = "auto-detected port"
		}
		if reg == "OFF" {
			d.LoraNote = "PRESS SET LORA AGAIN to remove the RNode interface from the Reticulum config"
		} else {
			d.LoraNote = "PRESS SET LORA AGAIN to set the radio on " + portLbl + " to " + loraRegionSummary(reg)
		}
		d.mu.Unlock()
		return
	}
	d.loraConfirmKey = ""
	d.LoraNote = "WRITING Reticulum config (" + reg + ")..."
	d.mu.Unlock()

	d.saveConfig()
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":    "set_lora_region",
			"region": reg,
			"port":   port,
		})
		d.mu.Lock()
		restartBridge := false
		switch {
		case err != nil:
			d.LoraNote = "ERR: bridge offline (" + err.Error() + ")"
		case !resp.OK:
			d.LoraNote = "ERR: " + resp.Err
		case resp.Restart == "bridge":
			d.LoraNote = "SAVED: " + resp.Note + " - restarting bridge to apply"
			restartBridge = true
		case resp.Restart == "rnsd":
			d.LoraNote = "SAVED: " + resp.Note + " - restart rnsd to apply (it owns the radio)"
		default:
			d.LoraNote = "OK: " + resp.Note
		}
		d.mu.Unlock()
		if restartBridge {
			d.restartBridgeProcessAsync()
		}
	}()
}

func (d *Desktop) insertNextCannedTemplate() {
	templates := []string{
		"STATUS NOMINAL - ALL SYSTEMS GREEN",
		"CHECK-IN: POSITION HELD, BATTERY OK",
		"CAMP ESTABLISHED - STANDING BY ON MESH",
		"LOW BATTERY WARNING - RTB IN 15 MIN",
		"RELAY LINK TEST - REQUESTING SIGNAL REPORT",
	}
	d.mu.Lock()
	msg := templates[d.TemplateIdx%len(templates)]
	d.TemplateIdx++
	d.ComposeBody = msg
	d.ComposeMode = true
	d.ComposeField = 3
	d.ComposeNote = "TEMPLATE LOADED -> press [SEND LXMF]"
	d.mu.Unlock()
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

func (d *Desktop) cycleTaskInterval() {
	steps := []int{0, 5, 15, 30, 60}
	next := steps[0]
	for i, v := range steps {
		if v == d.TaskIntervalMin {
			next = steps[(i+1)%len(steps)]
			break
		}
	}
	d.TaskIntervalMin = next
	d.LastTaskRunAt = time.Now()
	d.saveConfig()
	if next == 0 {
		d.TaskStatus = "CRON TASK: OFF"
	} else {
		d.TaskStatus = fmt.Sprintf("CRON TASK: every %dm -> %s", next, d.TaskCmd)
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

func (d *Desktop) scanOrCycleAudioDevicesAsync() {
	d.mu.Lock()
	sock := d.sockPath
	devs := append([]string(nil), d.AudioDevices...)
	idx := d.AudioDevIdx
	d.mu.Unlock()

	if len(devs) == 0 {
		d.VoiceNote = "SCANNING audio inputs (pactl / arecord)..."
		go func() {
			resp, err := bridgeRequest(sock, map[string]any{"cmd": "list_audio_inputs"})
			d.mu.Lock()
			defer d.mu.Unlock()
			if err != nil || len(resp.Lines) == 0 {
				d.AudioDevices = []string{"pulse:default|Pulse Default", "alsa:default|ALSA Default"}
			} else {
				d.AudioDevices = resp.Lines
			}
			d.AudioDevIdx = 0
			parts := strings.SplitN(d.AudioDevices[0], "|", 2)
			d.AudioDevice = parts[0]
			lbl := parts[0]
			if len(parts) == 2 {
				lbl = parts[1]
			}
			d.VoiceNote = fmt.Sprintf("MIC 1/%d: %s", len(d.AudioDevices), lbl)
		}()
		return
	}

	d.mu.Lock()
	nextIdx := (idx + 1) % len(devs)
	d.AudioDevIdx = nextIdx
	parts := strings.SplitN(devs[nextIdx], "|", 2)
	d.AudioDevice = parts[0]
	lbl := parts[0]
	if len(parts) == 2 {
		lbl = parts[1]
	}
	d.VoiceNote = fmt.Sprintf("MIC %d/%d: %s", nextIdx+1, len(devs), lbl)
	d.mu.Unlock()
}

func (d *Desktop) refreshDeadDropsAsync() {
	d.mu.Lock()
	sock := d.sockPath
	d.DropStatus = "LOADING dead-drop slots..."
	d.mu.Unlock()
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{"cmd": "list_drops"})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.DropStatus = "ERR: bridge offline"
			return
		}
		d.DropItems = resp.Lines
		d.DropStatus = fmt.Sprintf("%d active drop slots (/drop & /pickup)", len(resp.Lines))
	}()
}

func (d *Desktop) putDeadDropAsync() {
	d.mu.Lock()
	sock := d.sockPath
	slot := strings.TrimSpace(d.DropSlot)
	if slot == "" {
		slot = "general"
		d.DropSlot = slot
	}
	txt := strings.TrimSpace(d.DropText)
	if txt == "" {
		d.DropStatus = "ERR: enter drop payload text first"
		d.mu.Unlock()
		return
	}
	callsign := strings.TrimSpace(d.UserName)
	if callsign == "" {
		callsign = "OPERATOR"
	}
	d.DropText = ""
	d.DropStatus = "STORING drop [" + slot + "]..."
	d.mu.Unlock()

	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":      "put_drop",
			"slot":     slot,
			"text":     txt,
			"callsign": callsign,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.DropStatus = "ERR: bridge offline"
			return
		}
		if resp.OK {
			d.DropItems = resp.Lines
			d.DropStatus = resp.Note
		} else {
			d.DropStatus = "ERR: " + resp.Err
		}
	}()
}

func (d *Desktop) deleteDeadDropAsync(slot string) {
	d.mu.Lock()
	sock := d.sockPath
	d.mu.Unlock()
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":  "del_drop",
			"slot": slot,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err == nil && resp.OK {
			d.DropItems = resp.Lines
			d.DropStatus = resp.Note
		}
	}()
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
		{"Tile Default 4-Pane Layout", "Action: F4", func(d *Desktop, sw, sh int) { d.resetDefaultLayout(sw, sh) }},
		{"Cycle Phosphor Theme", "Action: F3", func(d *Desktop, _, _ int) { d.cycleTheme() }},
		{"Toggle CRT Scanlines", "Action: F2", func(d *Desktop, _, _ int) { d.Scanlines = !d.Scanlines; d.saveConfig() }},
		{"Export USB Backup Bundle", "Action: Backup", func(d *Desktop, _, _ int) { d.exportBackupBundleAsync() }},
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

// shellTrustedHashes returns the addresses of the contacts that were explicitly
// granted remote-shell access. Being a saved contact is not enough.
func shellTrustedHashes(contacts []Contact) []string {
	allowed := []string{}
	for _, c := range contacts {
		if !c.Shell {
			continue
		}
		h := strings.ToLower(strings.Trim(strings.TrimSpace(c.DestHash), "<>"))
		if h != "" {
			allowed = append(allowed, h)
		}
	}
	return allowed
}

// toggleContactRight flips one per-contact setting ("shell", "priority" or
// "mute") on the selected contact and saves. Granting shell access takes two
// presses; taking it away is immediate.
func (d *Desktop) toggleContactRight(right string) {
	d.mu.Lock()
	idx := d.SelectedContact
	if idx < 0 || idx >= len(d.Contacts) {
		d.mu.Unlock()
		d.ContactNote = "SELECT a contact first"
		return
	}
	c := &d.Contacts[idx]
	alias := c.Alias
	note := ""
	save := true
	switch right {
	case "shell":
		key := "shell|" + strings.ToLower(c.DestHash)
		switch {
		case c.Shell:
			c.Shell = false
			note = "SHELL ACCESS REVOKED for " + alias
		case len(strings.Trim(strings.TrimSpace(c.DestHash), "<>")) != 32:
			save = false
			note = "ERR: shell access needs the contact's full 32-character address"
		case d.contactConfirmKey != key || time.Now().After(d.contactConfirmUntil):
			d.contactConfirmKey = key
			d.contactConfirmUntil = time.Now().Add(8 * time.Second)
			save = false
			note = "PRESS SHELL AGAIN to let " + alias + " run commands on this machine as you (while RNSH HOST is on)"
		default:
			c.Shell = true
			d.contactConfirmKey = ""
			note = "SHELL ACCESS GRANTED to " + alias
			if !d.RNSHHostEnabled {
				note += " (takes effect when HOST:ON in TTY)"
			}
		}
	case "priority":
		c.Priority = !c.Priority
		if c.Priority {
			c.Mute = false
			note = "PRIORITY ON for " + alias + " (their mail always alerts)"
		} else {
			note = "PRIORITY OFF for " + alias
		}
	case "mute":
		c.Mute = !c.Mute
		if c.Mute {
			c.Priority = false
			note = "MUTED " + alias + " (no sound for their mail)"
		} else {
			note = "UNMUTED " + alias
		}
	default:
		save = false
	}
	d.mu.Unlock()
	d.ContactNote = note
	if save {
		d.saveContacts()
	}
}

func (d *Desktop) syncRNSHHostStateAsync() {
	d.mu.Lock()
	sock := d.sockPath
	enabled := d.RNSHHostEnabled
	allowed := shellTrustedHashes(d.Contacts)
	d.mu.Unlock()
	go func() {
		_, _ = bridgeRequest(sock, map[string]any{
			"cmd":            "set_rnsh_host",
			"enabled":        enabled,
			"allowed_hashes": allowed,
		})
	}()
}

func (d *Desktop) toggleRNSHHostAsync() {
	d.mu.Lock()
	next := !d.RNSHHostEnabled
	d.RNSHHostEnabled = next
	sock := d.sockPath
	var allowed []string
	for _, c := range d.Contacts {
		h := strings.ToLower(strings.Trim(strings.TrimSpace(c.DestHash), "<>"))
		if h != "" {
			allowed = append(allowed, h)
		}
	}
	d.RNSHNote = "UPDATING RNSH host..."
	d.mu.Unlock()

	d.saveConfig()
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":            "set_rnsh_host",
			"enabled":        next,
			"allowed_hashes": allowed,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.RNSHNote = "RNSH HOST ERR: bridge offline"
			return
		}
		if resp.OK {
			d.RNSHNote = resp.Note
		} else {
			d.RNSHNote = "RNSH HOST ERR: " + resp.Err
		}
	}()
}

func (d *Desktop) connectRNSHAsync(destHash, alias string) {
	d.mu.Lock()
	target := strings.Trim(strings.TrimSpace(destHash), "<>")
	if target == "" {
		target = strings.Trim(strings.TrimSpace(d.RNSHPeer), "<>")
	}
	if target == "" {
		d.RNSHNote = "ERR: enter peer hash or click [RNSH] in ADR"
		d.mu.Unlock()
		return
	}
	lbl := strings.TrimSpace(alias)
	if lbl == "" {
		lbl = d.resolveContactAlias(target)
	}
	if lbl == "" {
		if len(target) > 12 {
			lbl = target[:12] + "..."
		} else {
			lbl = target
		}
	}
	sock := d.sockPath
	d.RNSHMode = true
	d.RNSHPeer = target
	d.RNSHAlias = lbl
	d.RNSHField = 1
	d.RNSHState = "CONNECTING"
	d.RNSHNote = "DIALING RNSH -> " + lbl + "..."
	d.mu.Unlock()

	d.openPanelByID(PanelShell)
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":   "rnsh_connect",
			"dest":  target,
			"alias": lbl,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.RNSHState = "DISCONNECTED"
			d.RNSHNote = "RNSH ERR: bridge offline"
			return
		}
		if !resp.OK {
			d.RNSHState = "DISCONNECTED"
			d.RNSHNote = "RNSH ERR: " + resp.Err
		}
	}()
}

func (d *Desktop) sendRNSHLineAsync() {
	d.mu.Lock()
	line := strings.TrimSpace(d.RNSHInput)
	if line == "" {
		d.mu.Unlock()
		return
	}
	d.RNSHInput = ""
	sock := d.sockPath
	st := d.RNSHState
	peer := strings.TrimSpace(d.RNSHPeer)
	d.mu.Unlock()

	if st != "CONNECTED" {
		if peer == "" {
			d.RNSHNote = "ERR: not connected (enter target hash & click CONN)"
			return
		}
		d.RNSHNote = "EXEC via rnsh CLI -> " + peer[:minInt(12, len(peer))] + "..."
		go func() {
			resp, err := bridgeRequestWithTimeout(sock, map[string]any{
				"cmd":  "rnsh_cli_exec",
				"dest": peer,
				"line": line,
			}, 25000*time.Millisecond)
			d.mu.Lock()
			defer d.mu.Unlock()
			if err != nil {
				d.RNSHNote = "RNSH CLI ERR: " + err.Error()
				return
			}
			if resp.OK {
				d.RNSHLines = append(d.RNSHLines, "$ "+line)
				d.RNSHLines = append(d.RNSHLines, resp.Lines...)
				if len(d.RNSHLines) > 300 {
					d.RNSHLines = d.RNSHLines[len(d.RNSHLines)-300:]
				}
				d.RNSHNote = "RNSH CLI OK"
			} else {
				d.RNSHNote = "RNSH ERR: " + resp.Err
			}
		}()
		return
	}

	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":  "rnsh_send",
			"line": line,
		})
		if err != nil || !resp.OK {
			d.mu.Lock()
			if err != nil {
				d.RNSHNote = "RNSH SEND ERR: " + err.Error()
			} else {
				d.RNSHNote = "RNSH SEND ERR: " + resp.Err
			}
			d.mu.Unlock()
		}
	}()
}

func (d *Desktop) disconnectRNSHAsync() {
	d.mu.Lock()
	sock := d.sockPath
	d.RNSHState = "DISCONNECTED"
	d.RNSHNote = "DISCONNECTED"
	d.mu.Unlock()
	go func() {
		_, _ = bridgeRequest(sock, map[string]any{"cmd": "rnsh_disconnect"})
	}()
}

func (d *Desktop) startVoiceCallAsync(destHash, alias string) {
	d.mu.Lock()
	target := strings.TrimSpace(destHash)
	if target == "" {
		target = strings.TrimSpace(d.DMTargetHash)
	}
	if target == "" {
		target = strings.TrimSpace(d.TransferDest)
	}
	if target == "" {
		d.VoiceNote = "ERR: select a contact first to call"
		d.mu.Unlock()
		return
	}
	lbl := strings.TrimSpace(alias)
	if lbl == "" {
		lbl = d.resolveContactAlias(target)
	}
	if lbl == "" {
		if len(target) > 12 {
			lbl = target[:12] + "..."
		} else {
			lbl = target
		}
	}
	callsign := strings.TrimSpace(d.UserName)
	if callsign == "" {
		callsign = "OPERATOR"
	}
	audioDev := d.AudioDevice
	sock := d.sockPath
	d.VoiceCallState = "CALLING"
	d.VoiceCallPeer = target
	d.VoiceCallAlias = lbl
	d.VoiceNote = "DIALING " + lbl + "..."
	d.DMNote = "CALLING " + lbl + "..."
	d.mu.Unlock()

	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":          "voice_call",
			"dest":         target,
			"callsign":     callsign,
			"audio_device": audioDev,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.VoiceCallState = "IDLE"
			d.VoiceNote = "CALL ERR: bridge offline"
			d.DMNote = d.VoiceNote
			return
		}
		if !resp.OK {
			d.VoiceCallState = "IDLE"
			d.VoiceNote = "CALL ERR: " + resp.Err
			d.DMNote = d.VoiceNote
		} else {
			d.VoiceNote = "DIALING " + lbl + "..."
			d.DMNote = d.VoiceNote
		}
	}()
}

func (d *Desktop) answerVoiceCallAsync() {
	d.mu.Lock()
	sock := d.sockPath
	audioDev := d.AudioDevice
	d.mu.Unlock()
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":          "voice_answer",
			"audio_device": audioDev,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err == nil && resp.OK {
			d.VoiceCallState = "ACTIVE"
			d.VoiceNote = "CONNECTED (live audio)"
			d.DMNote = d.VoiceNote
		}
	}()
}

func (d *Desktop) hangupVoiceCallAsync() {
	d.mu.Lock()
	sock := d.sockPath
	d.VoiceCallState = "IDLE"
	d.VoiceNote = "CALL ENDED"
	d.DMNote = "CALL ENDED"
	d.mu.Unlock()
	go func() {
		_, _ = bridgeRequest(sock, map[string]any{"cmd": "voice_hangup"})
	}()
}

func (d *Desktop) toggleVoiceMuteAsync() {
	d.mu.Lock()
	sock := d.sockPath
	nextMute := !d.VoiceCallMuted
	d.VoiceCallMuted = nextMute
	d.mu.Unlock()
	go func() {
		_, _ = bridgeRequest(sock, map[string]any{
			"cmd":   "voice_mute",
			"muted": nextMute,
		})
	}()
}

func (d *Desktop) cycleVoiceSeconds() {
	steps := []int{5, 8, 15}
	cur := d.VoiceSeconds
	if cur <= 0 {
		cur = 8
	}
	next := steps[0]
	for i, v := range steps {
		if v == cur {
			next = steps[(i+1)%len(steps)]
			break
		}
	}
	d.VoiceSeconds = next
	d.VoiceNote = fmt.Sprintf("VOX duration set to %ds", next)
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

func (d *Desktop) cycleCritBatThreshold() {
	steps := []int{0, 5, 8, 10, 12}
	next := steps[0]
	for i, v := range steps {
		if v == d.CritBatThreshold {
			next = steps[(i+1)%len(steps)]
			break
		}
	}
	d.CritBatThreshold = next
	d.CritBatTriggered = false
	d.saveConfig()
	if next == 0 {
		d.AlertNote = "CRITICAL-BAT AUTO-SHUTDOWN: OFF"
	} else {
		d.AlertNote = fmt.Sprintf("CRITICAL-BAT AUTO-SHUTDOWN: <= %d%% (saves config & powers off)", next)
	}
}

func (d *Desktop) runPeriodicTaskNowAsync(manual bool) {
	d.mu.Lock()
	cmdStr := strings.TrimSpace(d.TaskCmd)
	if cmdStr == "" {
		cmdStr = "rnstatus"
		d.TaskCmd = cmdStr
	}
	notesPath := d.NotesPath
	if notesPath == "" || strings.HasPrefix(notesPath, "/root/") {
		notesPath = defaultNotesPath()
		d.NotesPath = notesPath
	}
	callsign := strings.TrimSpace(d.UserName)
	if callsign == "" {
		callsign = "OPERATOR"
	}
	d.TaskStatus = "RUNNING task: " + cmdStr
	d.mu.Unlock()

	go func() {
		lines := runShellCommand(d.log, cmdStr)
		summary := "(no output)"
		for _, ln := range lines {
			t := strings.TrimSpace(ln)
			if t != "" {
				summary = t
				break
			}
		}
		if len(summary) > 120 {
			summary = summary[:120] + "..."
		}
		ts := time.Now().Format("15:04:05")
		entry := fmt.Sprintf("[%s] <%s> [TASK:%s] %s", time.Now().Format("2006-01-02 15:04:05"), callsign, cmdStr, summary)

		if dir := filepath.Dir(notesPath); dir != "" && dir != "." {
			_ = os.MkdirAll(dir, 0o755)
		}
		if f, err := os.OpenFile(notesPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			_, _ = f.WriteString(entry + "\n")
			_ = f.Close()
		}

		d.mu.Lock()
		d.NotesLines = append(d.NotesLines, entry)
		if len(d.NotesLines) > 200 {
			d.NotesLines = d.NotesLines[len(d.NotesLines)-200:]
		}
		if manual && len(lines) > 0 {
			d.ShellOut = lines
		}
		d.TaskStatus = fmt.Sprintf("TASK @ %s: %s", ts, summary)
		d.mu.Unlock()
	}()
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

func (d *Desktop) cycleContactForTransfer() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.Contacts) == 0 {
		d.TransferNote = "NO SAVED CONTACTS (add peers in ADR)"
		return
	}
	d.TransferContactIdx = (d.TransferContactIdx + 1) % len(d.Contacts)
	c := d.Contacts[d.TransferContactIdx]
	d.TransferDest = c.DestHash
	d.TransferNote = fmt.Sprintf("TARGET %d/%d -> %s (%s)", d.TransferContactIdx+1, len(d.Contacts), c.Alias, c.DestHash[:12]+"...")
}

func (d *Desktop) recordAndSendVoiceAsync(destHash, alias string) {
	d.mu.Lock()
	if d.VoiceRecording {
		d.mu.Unlock()
		return
	}
	target := strings.TrimSpace(destHash)
	if target == "" {
		target = strings.TrimSpace(d.TransferDest)
	}
	if target == "" {
		target = strings.TrimSpace(d.ComposeTo)
	}
	if target == "" {
		d.VoiceNote = "ERR: select a contact in ADR or click TO CONTACT in XFR first"
		d.mu.Unlock()
		return
	}
	label := strings.TrimSpace(alias)
	if label == "" {
		for _, c := range d.Contacts {
			ch := strings.ToLower(strings.TrimSpace(c.DestHash))
			cln := strings.ToLower(target)
			if ch != "" && (ch == cln || strings.HasPrefix(ch, cln) || strings.HasPrefix(cln, ch)) && c.Alias != "" {
				label = c.Alias
				break
			}
		}
		if label == "" {
			if len(target) > 12 {
				label = target[:12] + "..."
			} else {
				label = target
			}
		}
	}
	VoiceSeconds := d.VoiceSeconds
	if VoiceSeconds <= 0 {
		VoiceSeconds = 8
	}
	sock := d.sockPath
	d.TransferDest = target
	d.VoiceRecording = true
	d.VoiceNote = fmt.Sprintf("RECORDING %ds voice memo for %s...", VoiceSeconds, label)
	d.TransferNote = fmt.Sprintf("PTT VOX -> recording %ds for %s...", VoiceSeconds, label)
	d.mu.Unlock()

	go func() {
		d.log.Logf("INFO", "vox: starting %ds recording for %s (%s)", VoiceSeconds, label, target)
		d.mu.Lock()
		audioDev := d.AudioDevice
		d.mu.Unlock()
		recResp, recErr := bridgeRequestWithTimeout(sock, map[string]any{
			"cmd":          "record_voice",
			"seconds":      VoiceSeconds,
			"audio_device": audioDev,
		}, time.Duration(VoiceSeconds+8)*time.Second)
		if recErr != nil || !recResp.OK || len(recResp.Lines) == 0 || recResp.Lines[0] == "" {
			d.mu.Lock()
			d.VoiceRecording = false
			if recErr != nil {
				d.VoiceNote = "ERR: voice capture (" + recErr.Error() + ")"
			} else {
				d.VoiceNote = "ERR: " + recResp.Note
			}
			d.TransferNote = d.VoiceNote
			d.mu.Unlock()
			d.log.Logf("WARN", "vox: recording failed for %s: err=%v note=%q", label, recErr, recResp.Note)
			return
		}
		voxPath := recResp.Lines[0]
		d.mu.Lock()
		d.LastVoicePath = voxPath
		d.TransferPath = voxPath
		d.VoiceNote = "SENDING voice memo to " + label + "..."
		d.TransferNote = "TRANSMITTING voice memo -> " + label + "..."
		d.mu.Unlock()
		d.log.Logf("INFO", "vox: recorded %s, sending via send_file to %s", voxPath, target)

		sendResp, sendErr := bridgeRequestWithTimeout(sock, map[string]any{
			"cmd":  "send_file",
			"dest": target,
			"path": voxPath,
		}, 12000*time.Millisecond)
		d.mu.Lock()
		defer d.mu.Unlock()
		d.VoiceRecording = false
		if sendErr != nil {
			d.VoiceNote = "SAVED locally (send err: " + sendErr.Error() + ")"
			d.TransferNote = d.VoiceNote
			d.log.Logf("WARN", "vox: send_file failed for %s: %v", label, sendErr)
			return
		}
		if sendResp.OK {
			d.VoiceNote = "SENT VOX -> " + label + " (" + sendResp.Note + ")"
			d.TransferNote = d.VoiceNote
			d.PendingDeliveryChime = true
			d.log.Logf("INFO", "vox: sent to %s (%s)", label, sendResp.Note)
		} else {
			d.VoiceNote = "SAVED locally (send err: " + sendResp.Err + ")"
			d.TransferNote = d.VoiceNote
			d.log.Logf("WARN", "vox: send_file rejected for %s: %s", label, sendResp.Err)
		}
	}()
}

func (d *Desktop) recordVoiceMemoAsync() {
	d.mu.Lock()
	if d.VoiceRecording {
		d.mu.Unlock()
		return
	}
	secs := d.VoiceSeconds
	if secs <= 0 {
		secs = 8
	}
	sock := d.sockPath
	d.VoiceRecording = true
	d.VoiceNote = fmt.Sprintf("RECORDING %ds mono Opus voice memo...", secs)
	d.mu.Unlock()

	go func() {
		d.mu.Lock()
		audioDev := d.AudioDevice
		d.mu.Unlock()
		resp, err := bridgeRequestWithTimeout(sock, map[string]any{
			"cmd":          "record_voice",
			"seconds":      secs,
			"audio_device": audioDev,
		}, time.Duration(secs+8)*time.Second)
		d.mu.Lock()
		defer d.mu.Unlock()
		d.VoiceRecording = false
		if err != nil {
			d.VoiceNote = "ERR: bridge offline (" + err.Error() + ")"
			return
		}
		if len(resp.Lines) > 0 && resp.Lines[0] != "" {
			d.LastVoicePath = resp.Lines[0]
			d.TransferPath = resp.Lines[0]
		}
		if resp.OK {
			d.VoiceNote = "VOICE: " + resp.Note
		} else {
			d.VoiceNote = "ERR: " + resp.Note
		}
	}()
}

func playAudioFileAsync(path string) {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return
	}
	go func() {
		candidates := [][]string{
			{"ffplay", "-nodisp", "-autoexit", "-loglevel", "quiet", clean},
			{"mpv", "--no-video", "--really-quiet", clean},
			{"mplayer", "-really-quiet", clean},
		}
		for _, args := range candidates {
			if bin, err := exec.LookPath(args[0]); err == nil && bin != "" {
				_ = exec.Command(bin, args[1:]...).Run()
				return
			}
		}
	}()
}

func (d *Desktop) toggleMicronHostAsync() {
	d.mu.Lock()
	next := !d.MicronHostEnabled
	d.MicronHostEnabled = next
	sock := d.sockPath
	d.MicronStatus = "UPDATING Micron host..."
	d.mu.Unlock()

	d.saveConfig()
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":     "set_micron_host",
			"enabled": next,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.MicronStatus = "HOST ERR: bridge offline"
			return
		}
		if resp.OK {
			d.MicronStatus = resp.Note
		} else {
			d.MicronStatus = "HOST ERR: " + resp.Err
		}
	}()
}

func (d *Desktop) toggleAutoAckAsync() {
	d.mu.Lock()
	next := !d.AutoAckEnabled
	d.AutoAckEnabled = next
	sock := d.sockPath
	d.mu.Unlock()

	d.saveConfig()
	go func() {
		_, _ = bridgeRequest(sock, map[string]any{
			"cmd":     "set_auto_ack",
			"enabled": next,
		})
	}()
}

func (d *Desktop) searchLocalDocsContext(query string) string {
	words := strings.Fields(strings.ToLower(query))
	var keywords []string
	for _, w := range words {
		w = strings.Trim(w, ".,?!:;\"'()[]{}")
		if len(w) >= 3 {
			keywords = append(keywords, w)
		}
	}
	if len(keywords) == 0 {
		return ""
	}
	home, _ := os.UserHomeDir()
	docsDir := d.DocsDir
	if docsDir == "" {
		docsDir = filepath.Join(home, ".local", "share", "retic-de", "docs")
	}
	var snippets []string
	scanFile := func(fp string) {
		raw, err := os.ReadFile(fp)
		if err != nil {
			return
		}
		base := filepath.Base(fp)
		for _, ln := range strings.Split(string(raw), "\n") {
			low := strings.ToLower(ln)
			for _, kw := range keywords {
				if strings.Contains(low, kw) {
					snippets = append(snippets, fmt.Sprintf("[%s] %s", base, strings.TrimSpace(ln)))
					break
				}
			}
			if len(snippets) >= 6 {
				return
			}
		}
	}
	if entries, err := os.ReadDir(docsDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				scanFile(filepath.Join(docsDir, e.Name()))
				if len(snippets) >= 6 {
					break
				}
			}
		}
	}
	if len(snippets) < 6 && d.NotesPath != "" {
		scanFile(d.NotesPath)
	}
	if len(snippets) == 0 {
		return ""
	}
	return "\nOffline Reference Notes:\n" + strings.Join(snippets, "\n")
}

const bridgeServiceUnit = "retic-de-bridge.service"

// bridgeScriptCandidates lists where bridge.py may live, most specific first.
func bridgeScriptCandidates() []string {
	var out []string
	if env := strings.TrimSpace(os.Getenv("RETIC_BRIDGE_SCRIPT")); env != "" {
		out = append(out, env)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		out = append(out, filepath.Join(home, ".local", "share", "retic-de", "bridge.py"))
	}
	if exe, err := os.Executable(); err == nil {
		out = append(out, filepath.Join(filepath.Dir(exe), "bridge.py"))
	}
	return append(out, "/usr/local/bin/retic-bridge.py", "cmd/retic-bridge/bridge.py", "bridge.py")
}

// spawnBridge starts bridge.py detached from the UI and returns the script
// used ("" if none was found). The child is reaped so it never lingers as a
// zombie, and its output goes to the bridge log instead of being discarded.
func (d *Desktop) spawnBridge() string {
	for _, p := range bridgeScriptCandidates() {
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			continue
		}
		cmd := exec.Command("python3", p)
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			logDir := filepath.Join(home, ".local", "share", "retic-de")
			_ = os.MkdirAll(logDir, 0o755)
			if lf, lerr := os.OpenFile(filepath.Join(logDir, "bridge.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); lerr == nil {
				cmd.Stdout, cmd.Stderr = lf, lf
				defer lf.Close()
			}
		}
		if err := cmd.Start(); err != nil {
			d.log.Logf("WARN", "could not start retic-bridge from %s: %v", p, err)
			return ""
		}
		go func() { _ = cmd.Wait() }()
		d.log.Logf("INFO", "auto-started retic-bridge from %s (pid %d)", p, cmd.Process.Pid)
		return p
	}
	d.log.Logf("WARN", "retic-bridge not running and bridge.py not found (run ./install.sh)")
	return ""
}

func bridgeServiceActive() bool {
	return exec.Command("systemctl", "--user", "is-active", "--quiet", bridgeServiceUnit).Run() == nil
}

func (d *Desktop) ensureBridgeStartedAsync() {
	go func() {
		// Prefer the systemd user unit when it is installed, so there is
		// exactly one supervisor for the bridge.
		if exec.Command("systemctl", "--user", "start", bridgeServiceUnit).Run() == nil {
			d.log.Logf("INFO", "started %s", bridgeServiceUnit)
			return
		}
		d.spawnBridge()
	}()
}

func (d *Desktop) pruneStalePeersAsync() {
	d.mu.Lock()
	sock := d.sockPath
	cutoff := time.Now().Add(-60 * time.Minute)
	var kept []AnnouncedPeer
	for _, p := range d.AnnouncedPeers {
		if p.LastSeen.IsZero() || p.LastSeen.After(cutoff) {
			kept = append(kept, p)
		}
	}
	prunedLocal := len(d.AnnouncedPeers) - len(kept)
	d.AnnouncedPeers = kept
	d.mu.Unlock()

	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":       "prune_peers",
			"max_age_s": 3600,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err == nil && resp.OK {
			sum := fmt.Sprintf("PRUNED (%s, local -%d)", resp.Note, prunedLocal)
			d.TopoStatus = sum
			d.LastPruneSummary = sum + " @ " + time.Now().Format("15:04:05")
		}
	}()
}

func (d *Desktop) maybeAutoSyncAndPrune() {
	d.mu.Lock()
	prop := strings.TrimSpace(d.PropagationNode)
	needSync := prop != "" && (d.LastPropSync.IsZero() || time.Since(d.LastPropSync) >= 10*time.Minute)
	if needSync {
		d.LastPropSync = time.Now()
	}
	d.mu.Unlock()
	if needSync {
		d.syncPropagationNodeAsync()
		d.pruneStalePeersAsync()
	}
}

func (d *Desktop) appendFieldChecklistAsync() {
	callsign := strings.TrimSpace(d.UserName)
	if callsign == "" {
		callsign = "OPERATOR"
	}
	portLbl := d.LoraPort
	if portLbl == "" {
		portLbl = "AUTO"
	}
	items := []string{
		fmt.Sprintf("[%s] <%s> === PRE-DEPLOYMENT FIELD CHECKLIST ===", time.Now().Format("2006-01-02 15:04:05"), callsign),
		fmt.Sprintf("[%s] <%s> [1] POWER: %s (verify solar/LiFePO4 charge)", time.Now().Format("2006-01-02 15:04:05"), callsign, d.HardwareStatus),
		fmt.Sprintf("[%s] <%s> [2] RADIO: Band=%s Port=%s (verify antenna & coax)", time.Now().Format("2006-01-02 15:04:05"), callsign, d.LoraRegion, portLbl),
		fmt.Sprintf("[%s] <%s> [3] COORDS/GPS: %s", time.Now().Format("2006-01-02 15:04:05"), callsign, d.AlertCoords),
		fmt.Sprintf("[%s] <%s> [4] SERVICES: AutoAck=%v MicronHost=%v Beacon=%dm", time.Now().Format("2006-01-02 15:04:05"), callsign, d.AutoAckEnabled, d.MicronHostEnabled, d.BeaconIntervalMin),
	}
	d.mu.Lock()
	d.NotesLines = append(d.NotesLines, items...)
	if len(d.NotesLines) > 200 {
		d.NotesLines = d.NotesLines[len(d.NotesLines)-200:]
	}
	d.SelectedNote = len(d.NotesLines) - 1
	notesPath := d.NotesPath
	if notesPath == "" || strings.HasPrefix(notesPath, "/root/") {
		notesPath = defaultNotesPath()
		d.NotesPath = notesPath
	}
	d.mu.Unlock()

	go func() {
		if dir := filepath.Dir(notesPath); dir != "" && dir != "." {
			_ = os.MkdirAll(dir, 0o755)
		}
		f, err := os.OpenFile(notesPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.NoteStatus = "ERR writing checklist: " + err.Error()
			return
		}
		defer f.Close()
		_, _ = f.WriteString(strings.Join(items, "\n") + "\n")
		d.NoteStatus = "ADDED 5-point field checklist -> journal.txt"
	}()
}

func detectBackupTargetRoot() (string, bool) {
	user := os.Getenv("USER")
	var roots []string
	if user != "" {
		roots = append(roots,
			filepath.Join("/media", user),
			filepath.Join("/run/media", user),
		)
	}
	roots = append(roots, "/media", "/mnt")

	for _, base := range roots {
		entries, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			cand := filepath.Join(base, e.Name())
			probe := filepath.Join(cand, ".retic_write_probe")
			if f, werr := os.OpenFile(probe, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); werr == nil {
				_ = f.Close()
				_ = os.Remove(probe)
				return cand, true
			}
		}
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		return filepath.Join(home, "retic-de-backups"), false
	}
	return "retic-de-backups", false
}

func copySingleFile(srcPath, dstPath string) error {
	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func (d *Desktop) exportBackupBundleAsync() {
	d.saveConfig()
	d.saveContacts()

	d.mu.Lock()
	cfgPath := d.configPath
	contactsPath := d.contactsPath
	notesPath := d.NotesPath
	callsign := strings.TrimSpace(d.UserName)
	d.PowerNote = "EXPORTING backup bundle..."
	d.ContactNote = "EXPORTING backup bundle..."
	d.mu.Unlock()

	go func() {
		home, _ := os.UserHomeDir()
		rootDir, isUSB := detectBackupTargetRoot()
		ts := time.Now().Format("20060102-150405")
		bundleDir := filepath.Join(rootDir, "retic-de-backup-"+ts)
		if err := os.MkdirAll(bundleDir, 0o700); err != nil {
			d.mu.Lock()
			d.PowerNote = "BACKUP ERR: " + err.Error()
			d.ContactNote = "BACKUP ERR: " + err.Error()
			d.mu.Unlock()
			return
		}

		type item struct {
			src string
			dst string
		}
		var files []item
		if home != "" {
			files = append(files,
				item{filepath.Join(home, ".reticulum", "retic_de_identity"), filepath.Join(bundleDir, "reticulum", "retic_de_identity")},
				item{filepath.Join(home, ".reticulum", "config"), filepath.Join(bundleDir, "reticulum", "config")},
				item{filepath.Join(home, ".local", "share", "retic-de", "history", "inbox.jsonl"), filepath.Join(bundleDir, "history", "inbox.jsonl")},
				item{filepath.Join(home, ".local", "share", "retic-de", "history", "rrc_history.jsonl"), filepath.Join(bundleDir, "history", "rrc_history.jsonl")},
			)
		}
		if cfgPath != "" {
			files = append(files, item{cfgPath, filepath.Join(bundleDir, "config", "config.toml")})
		}
		if contactsPath != "" {
			files = append(files, item{contactsPath, filepath.Join(bundleDir, "config", "contacts.toml")})
		}
		if notesPath != "" {
			files = append(files, item{notesPath, filepath.Join(bundleDir, "journal", "journal.txt")})
		}

		copied := 0
		var manifest strings.Builder
		manifest.WriteString(fmt.Sprintf("RETIC-DE BACKUP // %s // OPERATOR=%s\n\n", ts, callsign))
		for _, f := range files {
			if _, statErr := os.Stat(f.src); statErr != nil {
				continue
			}
			if cErr := copySingleFile(f.src, f.dst); cErr == nil {
				copied++
				manifest.WriteString(fmt.Sprintf("OK: %s -> %s\n", f.src, filepath.Base(f.dst)))
			}
		}
		_ = os.WriteFile(filepath.Join(bundleDir, "MANIFEST.txt"), []byte(manifest.String()), 0o600)

		destKind := "LOCAL"
		if isUSB {
			destKind = "USB"
		}
		note := fmt.Sprintf("%s BACKUP (%d files) -> %s", destKind, copied, bundleDir)
		d.mu.Lock()
		d.PowerNote = note
		d.ContactNote = note
		d.mu.Unlock()
		d.log.Logf("INFO", "exported %d backup files to %s (usb=%v)", copied, bundleDir, isUSB)
	}()
}

func findLatestBackupBundle() (string, bool) {
	user := os.Getenv("USER")
	var roots []string
	if user != "" {
		roots = append(roots,
			filepath.Join("/media", user),
			filepath.Join("/run/media", user),
		)
	}
	roots = append(roots, "/media", "/mnt")
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		roots = append(roots, filepath.Join(home, "retic-de-backups"))
	}

	var latestPath string
	var latestName string
	var latestIsUSB bool

	scanParent := func(dir string, isUSB bool) {
		entries, rerr := os.ReadDir(dir)
		if rerr != nil {
			return
		}
		for _, e := range entries {
			if e.IsDir() && strings.HasPrefix(e.Name(), "retic-de-backup-") {
				if e.Name() > latestName {
					latestName = e.Name()
					latestPath = filepath.Join(dir, e.Name())
					latestIsUSB = isUSB
				}
			}
		}
	}

	for _, base := range roots {
		isUSB := !strings.HasSuffix(base, "retic-de-backups")
		scanParent(base, isUSB)
		if isUSB {
			mounts, merr := os.ReadDir(base)
			if merr == nil {
				for _, m := range mounts {
					if m.IsDir() {
						scanParent(filepath.Join(base, m.Name()), true)
					}
				}
			}
		}
	}
	return latestPath, latestIsUSB
}

func (d *Desktop) restoreBackupBundleAsync() {
	d.mu.Lock()
	cfgPath := d.configPath
	contactsPath := d.contactsPath
	notesPath := d.NotesPath
	d.PowerNote = "SCANNING USB for backup bundle..."
	d.ContactNote = "SCANNING USB for backup bundle..."
	d.mu.Unlock()

	go func() {
		bundleDir, isUSB := findLatestBackupBundle()
		if bundleDir == "" {
			d.mu.Lock()
			d.PowerNote = "RESTORE: no retic-de-backup-* folder found"
			d.ContactNote = "RESTORE: no retic-de-backup-* folder found"
			d.mu.Unlock()
			return
		}

		home, _ := os.UserHomeDir()
		type item struct {
			src string
			dst string
		}
		var files []item
		if home != "" {
			files = append(files,
				item{filepath.Join(bundleDir, "reticulum", "retic_de_identity"), filepath.Join(home, ".reticulum", "retic_de_identity")},
				item{filepath.Join(bundleDir, "reticulum", "config"), filepath.Join(home, ".reticulum", "config")},
				item{filepath.Join(bundleDir, "history", "inbox.jsonl"), filepath.Join(home, ".local", "share", "retic-de", "history", "inbox.jsonl")},
				item{filepath.Join(bundleDir, "history", "rrc_history.jsonl"), filepath.Join(home, ".local", "share", "retic-de", "history", "rrc_history.jsonl")},
			)
		}
		if cfgPath != "" {
			files = append(files, item{filepath.Join(bundleDir, "config", "config.toml"), cfgPath})
		}
		if contactsPath != "" {
			files = append(files, item{filepath.Join(bundleDir, "config", "contacts.toml"), contactsPath})
		}
		if notesPath != "" {
			files = append(files, item{filepath.Join(bundleDir, "journal", "journal.txt"), notesPath})
		}

		restored := 0
		for _, f := range files {
			if _, statErr := os.Stat(f.src); statErr != nil {
				continue
			}
			if _, dstErr := os.Stat(f.dst); dstErr == nil {
				_ = copySingleFile(f.dst, f.dst+".bak")
			}
			if cErr := copySingleFile(f.src, f.dst); cErr == nil {
				restored++
			}
		}

		if cfg, ok := loadWorkbenchConfig(cfgPath, d.log); ok {
			d.mu.Lock()
			d.applyConfig(cfg)
			d.mu.Unlock()
		}
		reloadedContacts := loadContacts(contactsPath, d.log)
		reloadedNotes := loadJournalLines(notesPath)

		srcKind := "LOCAL"
		if isUSB {
			srcKind = "USB"
		}
		note := fmt.Sprintf("%s RESTORED (%d files) <- %s (restart bridge for ID)", srcKind, restored, filepath.Base(bundleDir))
		d.mu.Lock()
		if len(reloadedContacts) > 0 {
			d.Contacts = reloadedContacts
			d.SelectedContact = 0
		}
		if len(reloadedNotes) > 0 {
			d.NotesLines = reloadedNotes
			d.SelectedNote = len(reloadedNotes) - 1
		}
		d.PowerNote = note
		d.ContactNote = note
		d.mu.Unlock()
		d.log.Logf("INFO", "restored %d backup files from %s (usb=%v)", restored, bundleDir, isUSB)
	}()
}

func (d *Desktop) restartBridgeProcessAsync() {
	d.PowerNote = "RESTARTING retic-bridge..."
	d.mu.Lock()
	sock := d.sockPath
	d.mu.Unlock()
	go func() {
		setNote := func(n string) {
			d.mu.Lock()
			d.PowerNote = n
			d.mu.Unlock()
		}
		if bridgeServiceActive() {
			if err := exec.Command("systemctl", "--user", "restart", bridgeServiceUnit).Run(); err == nil {
				setNote("RESTARTED " + bridgeServiceUnit)
				return
			}
		}
		// Ask our own bridge to stop over its control socket. (This used to
		// be `pkill -f bridge.py`, which also killed any unrelated program
		// whose command line happened to contain "bridge.py".)
		stopResp, _ := bridgeRequestWithTimeout(sock, map[string]any{"cmd": "shutdown"}, 2*time.Second)
		// Wait until the old process is really gone (it still holds the
		// radio / serial interface while Reticulum shuts down) before
		// starting its replacement.
		for i := 0; i < 80; i++ {
			gone := true
			if stopResp.Pid > 0 {
				if _, err := os.Stat(fmt.Sprintf("/proc/%d", stopResp.Pid)); err == nil {
					gone = false
				}
			} else if c, err := net.DialTimeout("unix", sock, 200*time.Millisecond); err == nil {
				_ = c.Close()
				gone = false
			}
			if gone {
				break
			}
			time.Sleep(150 * time.Millisecond)
		}
		if p := d.spawnBridge(); p != "" {
			setNote("STARTED " + p)
			return
		}
		setNote("STOPPED old bridge (bridge.py not found - start it manually)")
	}()
}

func (d *Desktop) retryOutboxAsync() {
	d.mu.Lock()
	sock := d.sockPath
	d.ComposeNote = "RETRYING queued outbox dispatches..."
	d.mu.Unlock()
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{"cmd": "retry_outbox"})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.ComposeNote = "ERR: bridge offline (" + err.Error() + ")"
			return
		}
		if resp.OK {
			d.ComposeNote = "OUTBOX: " + resp.Note
		} else {
			d.ComposeNote = "ERR: " + resp.Err
		}
	}()
}

func (d *Desktop) shareOwnIDWithContactAsync(targetHash, alias string) {
	d.mu.Lock()
	lxmfHex := strings.TrimSpace(d.LocalLXMFHash)
	sock := d.sockPath
	callsign := strings.TrimSpace(d.UserName)
	d.mu.Unlock()
	if callsign == "" {
		callsign = "OPERATOR"
	}
	if lxmfHex == "" {
		if resp, err := bridgeRequest(sock, map[string]any{"cmd": "get_identity"}); err == nil && resp.OK && resp.LXMFDest != "" {
			lxmfHex = resp.LXMFDest
			d.mu.Lock()
			d.LocalLXMFHash = lxmfHex
			d.mu.Unlock()
		}
	}
	if lxmfHex == "" {
		d.ContactNote = "ERR: local LXMF identity not ready yet"
		return
	}
	card := fmt.Sprintf("retic-de://%s@%s", callsign, lxmfHex)
	d.ContactNote = "SHARING contact card with " + alias + "..."
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":     "send_lxmf",
			"msg_id":  fmt.Sprintf("id-%d", time.Now().UnixMilli()%1000000),
			"dest":    targetHash,
			"subject": "Contact Card: " + callsign,
			"body":    card,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.ContactNote = "ERR: bridge offline"
			return
		}
		if resp.OK {
			d.ContactNote = "SENT ID CARD -> " + alias
		} else if resp.Err == "path_requested" {
			d.ContactNote = "QUEUED ID CARD -> " + alias + " (waiting path)"
		} else {
			d.ContactNote = "ERR: " + resp.Err
		}
	}()
}

func defaultDMThreadsPath() string {
	if envPath := os.Getenv("RETIC_DM_THREADS_FILE"); envPath != "" {
		return envPath
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		return filepath.Join(home, ".local", "share", "retic-de", "history", "dm_threads.json")
	}
	return "dm_threads.json"
}

func loadDMThreadsFromDisk(path string, log *Logger) map[string][]DMMessage {
	out := make(map[string][]DMMessage)
	if path == "" {
		return out
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Logf("WARN", "could not read dm threads %s: %v", path, err)
		}
		return out
	}
	var parsed map[string][]DMMessage
	if jerr := json.Unmarshal(raw, &parsed); jerr != nil {
		log.Logf("WARN", "could not parse dm threads %s: %v", path, jerr)
		return out
	}
	for k, thr := range parsed {
		key := strings.ToLower(strings.Trim(strings.TrimSpace(k), "<>"))
		if key == "" || len(thr) == 0 {
			continue
		}
		if len(thr) > 80 {
			thr = thr[len(thr)-80:]
		}
		out[key] = thr
	}
	log.Logf("INFO", "loaded %d DM threads from %s", len(out), path)
	return out
}

// writeFileAtomic writes data to a temp file in the same directory and renames
// it into place, so a crash or power cut mid-write (this runs on battery
// powered field nodes) can never leave a truncated config or history file.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return nil
}

// dmSaveMu serialises DM history writes so overlapping saves cannot interleave
// or let an older snapshot overwrite a newer one.
var dmSaveMu sync.Mutex

// saveDMThreadsAsync persists DM history in the background. It never touches
// d.mu on the calling goroutine, so it is safe to call with d.mu held.
func (d *Desktop) saveDMThreadsAsync() {
	if d == nil {
		return
	}
	go d.saveDMThreads()
}

// saveDMThreads persists DM history and returns once it is on disk.
// Must not be called with d.mu held.
func (d *Desktop) saveDMThreads() {
	if d == nil {
		return
	}
	dmSaveMu.Lock()
	defer dmSaveMu.Unlock()
	d.mu.Lock()
	fp := d.dmThreadsPath
	if fp == "" {
		fp = defaultDMThreadsPath()
		d.dmThreadsPath = fp
	}
	snap := make(map[string][]DMMessage, len(d.DMThreads))
	for k, thr := range d.DMThreads {
		if len(thr) > 80 {
			thr = thr[len(thr)-80:]
		}
		cp := make([]DMMessage, len(thr))
		copy(cp, thr)
		snap[strings.ToLower(k)] = cp
	}
	d.mu.Unlock()

	if dir := filepath.Dir(fp); dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o700)
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		d.log.Logf("WARN", "marshal dm threads error: %v", err)
		return
	}
	if werr := writeFileAtomic(fp, raw, 0o600); werr != nil {
		d.log.Logf("WARN", "write dm threads error (%s): %v", fp, werr)
	}
}

func dmThreadContainsID(thread []DMMessage, id string) bool {
	for _, m := range thread {
		if m.ID == id {
			return true
		}
	}
	return false
}

func (d *Desktop) canonicalDMKeyLocked(destHash string) string {
	clean := strings.ToLower(strings.Trim(strings.TrimSpace(destHash), "<>"))
	if clean == "" {
		return ""
	}
	for _, c := range d.Contacts {
		ch := strings.ToLower(strings.TrimSpace(c.DestHash))
		if ch != "" && (ch == clean || strings.HasPrefix(ch, clean) || strings.HasPrefix(clean, ch)) {
			return ch
		}
	}
	return clean
}

func (d *Desktop) seedDMThreadFromMessagesLocked(peerKey string, alias string) {
	if peerKey == "" {
		return
	}
	if len(d.DMThreads[peerKey]) > 0 {
		return
	}
	var seeded []DMMessage
	for i := len(d.Messages) - 1; i >= 0; i-- {
		m := d.Messages[i]
		if !strings.HasPrefix(m.Subject, "DM from ") {
			continue
		}
		mh := strings.ToLower(strings.Trim(strings.TrimSpace(m.DestHash), "<>"))
		if mh == "" {
			continue
		}
		if mh == peerKey || strings.HasPrefix(mh, peerKey) || strings.HasPrefix(peerKey, mh) {
			out := strings.HasPrefix(m.From, "OUT ->") || strings.HasPrefix(m.From, "DM ->")
			snd := alias
			if out {
				snd = strings.TrimSpace(d.UserName)
				if snd == "" {
					snd = "me"
				}
			}
			ts := m.Timestamp
			if len(ts) > 5 {
				ts = ts[len(ts)-5:]
			}
			seeded = append(seeded, DMMessage{
				ID:       m.ID,
				TS:       ts,
				Sender:   snd,
				Body:     m.Body,
				Outgoing: out,
				Status:   m.DeliveryState,
			})
		}
	}
	if len(seeded) > 0 {
		d.DMThreads[peerKey] = seeded
	}
}

func (d *Desktop) openDirectMessageWithContact(destHash, alias string) {
	cleanDest := strings.ToLower(strings.Trim(strings.TrimSpace(destHash), "<>"))
	if cleanDest == "" {
		return
	}
	lbl := strings.TrimSpace(alias)
	if lbl == "" {
		lbl = d.resolveContactAlias(cleanDest)
	}
	if lbl == "" {
		if len(cleanDest) > 12 {
			lbl = cleanDest[:12] + "..."
		} else {
			lbl = cleanDest
		}
	}
	d.mu.Lock()
	key := d.canonicalDMKeyLocked(cleanDest)
	d.DMTargetHash = key
	d.DMTargetAlias = lbl
	d.DMField = 1
	d.DMNote = "CHAT ROOM -> " + lbl
	for i, c := range d.Contacts {
		if strings.EqualFold(c.DestHash, key) {
			d.DMContactIdx = i
			break
		}
	}
	if d.DMThreads == nil {
		d.DMThreads = make(map[string][]DMMessage)
	}
	d.seedDMThreadFromMessagesLocked(key, lbl)
	d.mu.Unlock()
	for _, pnl := range d.Panels {
		if pnl.ID == PanelDM {
			pnl.ScrollOffset = 0
		}
	}
	d.openPanelByID(PanelDM)
}

func (d *Desktop) cycleDMContact() {
	d.mu.Lock()
	if len(d.Contacts) == 0 {
		d.DMNote = "NO SAVED CONTACTS (add peers in ADR)"
		d.mu.Unlock()
		return
	}
	d.DMContactIdx = (d.DMContactIdx + 1) % len(d.Contacts)
	c := d.Contacts[d.DMContactIdx]
	key := d.canonicalDMKeyLocked(c.DestHash)
	d.DMTargetHash = key
	d.DMTargetAlias = c.Alias
	d.DMField = 1
	d.DMNote = fmt.Sprintf("CONTACT %d/%d -> %s", d.DMContactIdx+1, len(d.Contacts), c.Alias)
	if d.DMThreads == nil {
		d.DMThreads = make(map[string][]DMMessage)
	}
	d.seedDMThreadFromMessagesLocked(key, c.Alias)
	d.mu.Unlock()
}

func (d *Desktop) sendDirectChatMessage() {
	d.mu.Lock()
	dest := strings.ToLower(strings.Trim(strings.TrimSpace(d.DMTargetHash), "<>"))
	body := strings.TrimSpace(d.DMInput)
	alias := strings.TrimSpace(d.DMTargetAlias)
	callsign := strings.TrimSpace(d.UserName)
	sock := d.sockPath
	if callsign == "" {
		callsign = "OPERATOR"
	}
	if dest == "" || body == "" {
		d.DMNote = "ERR: pick a contact ([PEER]) & type a message"
		d.mu.Unlock()
		return
	}
	if alias == "" {
		for _, c := range d.Contacts {
			if strings.EqualFold(c.DestHash, dest) {
				alias = c.Alias
				break
			}
		}
		if alias == "" {
			if len(dest) > 12 {
				alias = dest[:12] + "..."
			} else {
				alias = dest
			}
		}
	}
	d.DMInput = ""
	key := d.canonicalDMKeyLocked(dest)
	msgID := fmt.Sprintf("dm-%d", time.Now().UnixMilli()%1000000)
	if d.DMThreads == nil {
		d.DMThreads = make(map[string][]DMMessage)
	}
	d.DMThreads[key] = append(d.DMThreads[key], DMMessage{
		ID:       msgID,
		TS:       time.Now().Format("15:04"),
		Sender:   callsign,
		Body:     body,
		Outgoing: true,
		Status:   "SENDING",
	})
	if len(d.DMThreads[key]) > 80 {
		d.DMThreads[key] = d.DMThreads[key][len(d.DMThreads[key])-80:]
	}
	d.DMNote = "SENDING -> " + alias + "..."
	d.saveDMThreadsAsync()
	d.mu.Unlock()

	subj := fmt.Sprintf("DM from %s", callsign)
	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":      "send_lxmf",
			"msg_id":   msgID,
			"dest":     dest,
			"subject":  subj,
			"body":     body,
			"via_prop": d.ViaProp,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		st := "QUEUED"
		if err != nil {
			st = "OFFLINE"
			d.DMNote = "ERR: bridge offline (" + err.Error() + ")"
		} else if !resp.OK {
			if resp.Err == "path_requested" {
				st = "WAIT_PATH"
				d.DMNote = "PATH REQUESTED; auto-retrying for " + alias
			} else {
				st = "ERR"
				d.DMNote = "ERR: " + resp.Err
			}
		} else {
			d.DMNote = "SENT -> " + alias
		}
		thr := d.DMThreads[key]
		for i := range thr {
			if thr[i].ID == msgID {
				thr[i].Status = st
			}
		}
		d.DMThreads[key] = thr
		d.saveDMThreadsAsync()
	}()
}

func (d *Desktop) sendLXMFDispatch() {
	dest := strings.TrimSpace(d.ComposeTo)
	subj := strings.TrimSpace(d.ComposeSubj)
	body := strings.TrimSpace(d.ComposeBody)
	if dest == "" || body == "" {
		d.ComposeNote = "ERR: destination hash and message body are required"
		return
	}
	msgID := fmt.Sprintf("tx-%d", time.Now().UnixMilli()%1000000)
	resp, err := bridgeRequest(d.sockPath, map[string]any{
		"cmd":      "send_lxmf",
		"msg_id":   msgID,
		"dest":     dest,
		"subject":  subj,
		"body":     body,
		"via_prop": d.ViaProp,
	})
	if err != nil {
		d.ComposeNote = "ERR: bridge offline (" + err.Error() + ")"
		d.log.Logf("WARN", "send_lxmf bridge error: %v", err)
		return
	}
	if !resp.OK {
		if resp.Err == "path_requested" {
			d.ComposeNote = "PATH REQUESTED over RNS; retry send once announce returns"
		} else {
			d.ComposeNote = "ERR: " + resp.Err
		}
		d.log.Logf("WARN", "send_lxmf rejected: %s", resp.Err)
		return
	}
	d.mu.Lock()
	d.Messages = append([]LXMFMessage{{
		ID:            msgID,
		From:          "OUT -> " + dest,
		DestHash:      dest,
		Timestamp:     time.Now().Format("2006-01-02 15:04"),
		Subject:       subj,
		Body:          body,
		Verified:      true,
		DeliveryState: "QUEUED",
	}}, d.Messages...)
	if len(d.Messages) > 40 {
		d.Messages = d.Messages[:40]
	}
	d.SelectedMsg = 0
	d.mu.Unlock()
	d.log.Logf("INFO", "queued outbound LXMF [%s] to %s (subject=%q)", msgID, dest, subj)
	d.ComposeNote = fmt.Sprintf("QUEUED [%s] -> %s", msgID, dest)
	d.ComposeBody = ""
}

func (d *Desktop) deleteSelectedLXMFMessage() {
	d.mu.Lock()
	idx := d.SelectedMsg
	if idx < 0 || idx >= len(d.Messages) {
		d.mu.Unlock()
		d.ComposeNote = "ERR: select a message first"
		return
	}
	removed := d.Messages[idx]
	d.Messages = append(d.Messages[:idx], d.Messages[idx+1:]...)
	if len(d.Messages) == 0 {
		d.SelectedMsg = -1
	} else if d.SelectedMsg >= len(d.Messages) {
		d.SelectedMsg = len(d.Messages) - 1
	}
	sock := d.sockPath
	d.mu.Unlock()

	subj := removed.Subject
	if subj == "" {
		subj = "(no subject)"
	}
	d.ComposeNote = "DELETED message: " + subj
	d.log.Logf("INFO", "deleted LXMF message id=%s subject=%q", removed.ID, removed.Subject)

	if removed.ID != "" {
		go func(msgID string) {
			_, _ = bridgeRequest(sock, map[string]any{
				"cmd":    "delete_msg",
				"msg_id": msgID,
			})
		}(removed.ID)
	}
}

func buildPCM16Wav(sampleRate uint32, samples []int16) []byte {
	numChannels := uint16(1)
	bitsPerSample := uint16(16)
	byteRate := sampleRate * uint32(numChannels) * uint32(bitsPerSample) / 8
	blockAlign := numChannels * (bitsPerSample / 8)
	dataSize := uint32(len(samples) * 2)
	chunkSize := 36 + dataSize

	buf := make([]byte, 44+dataSize)
	copy(buf[0:4], "RIFF")
	buf[4] = byte(chunkSize)
	buf[5] = byte(chunkSize >> 8)
	buf[6] = byte(chunkSize >> 16)
	buf[7] = byte(chunkSize >> 24)
	copy(buf[8:12], "WAVE")

	copy(buf[12:16], "fmt ")
	buf[16], buf[17], buf[18], buf[19] = 16, 0, 0, 0
	buf[20], buf[21] = 1, 0
	buf[22] = byte(numChannels)
	buf[23] = byte(numChannels >> 8)
	buf[24] = byte(sampleRate)
	buf[25] = byte(sampleRate >> 8)
	buf[26] = byte(sampleRate >> 16)
	buf[27] = byte(sampleRate >> 24)
	buf[28] = byte(byteRate)
	buf[29] = byte(byteRate >> 8)
	buf[30] = byte(byteRate >> 16)
	buf[31] = byte(byteRate >> 24)
	buf[32] = byte(blockAlign)
	buf[33] = byte(blockAlign >> 8)
	buf[34] = byte(bitsPerSample)
	buf[35] = byte(bitsPerSample >> 8)

	copy(buf[36:40], "data")
	buf[40] = byte(dataSize)
	buf[41] = byte(dataSize >> 8)
	buf[42] = byte(dataSize >> 16)
	buf[43] = byte(dataSize >> 24)

	for i, v := range samples {
		off := 44 + i*2
		buf[off] = byte(v)
		buf[off+1] = byte(v >> 8)
	}
	return buf
}

func generateBeep(log *Logger) (rl.Sound, bool) {
	if !rl.IsAudioDeviceReady() {
		log.Logf("WARN", "audio device not ready; skipping beep synthesis")
		return rl.Sound{}, false
	}
	sampleRate := uint32(22050)
	numSamples := int(sampleRate) / 25
	samples := make([]int16, numSamples)
	for i := 0; i < numSamples; i++ {
		t := float64(i) / float64(sampleRate)
		env := 1.0 - (float64(i) / float64(numSamples))
		val := math.Sin(2.0*math.Pi*980.0*t) * env * 6000.0
		samples[i] = int16(val)
	}
	wavBytes := buildPCM16Wav(sampleRate, samples)
	wave := rl.LoadWaveFromMemory(".wav", wavBytes, int32(len(wavBytes)))
	if wave.FrameCount == 0 {
		log.Logf("WARN", "LoadWaveFromMemory returned zero frames")
		return rl.Sound{}, false
	}
	snd := rl.LoadSoundFromWave(wave)
	rl.UnloadWave(wave)
	if snd.FrameCount == 0 {
		log.Logf("WARN", "LoadSoundFromWave returned zero frames")
		return rl.Sound{}, false
	}
	log.Logf("DEBUG", "synthesized beep sound (%d frames @ %dHz)", snd.FrameCount, sampleRate)
	return snd, true
}

func generateSiren(log *Logger) (rl.Sound, bool) {
	if !rl.IsAudioDeviceReady() {
		return rl.Sound{}, false
	}
	sampleRate := uint32(22050)
	numSamples := int(sampleRate) * 11 / 10
	samples := make([]int16, numSamples)
	phase := 0.0
	for i := 0; i < numSamples; i++ {
		t := float64(i) / float64(sampleRate)
		sweep := 0.5 - 0.5*math.Cos(2.0*math.Pi*1.82*t)
		freq := 620.0 + 660.0*sweep
		phase += 2.0 * math.Pi * freq / float64(sampleRate)
		env := 1.0
		if i < 600 {
			env = float64(i) / 600.0
		} else if numSamples-i < 1200 {
			env = float64(numSamples-i) / 1200.0
		}
		val := (0.75*math.Sin(phase) + 0.25*math.Sin(2.0*phase)) * env * 11500.0
		samples[i] = int16(val)
	}
	wavBytes := buildPCM16Wav(sampleRate, samples)
	wave := rl.LoadWaveFromMemory(".wav", wavBytes, int32(len(wavBytes)))
	if wave.FrameCount == 0 {
		log.Logf("WARN", "LoadWaveFromMemory returned zero frames for siren")
		return rl.Sound{}, false
	}
	snd := rl.LoadSoundFromWave(wave)
	rl.UnloadWave(wave)
	if snd.FrameCount == 0 {
		log.Logf("WARN", "LoadSoundFromWave returned zero frames for siren")
		return rl.Sound{}, false
	}
	log.Logf("DEBUG", "synthesized emergency siren (%d frames @ %dHz)", snd.FrameCount, sampleRate)
	return snd, true
}

func generateLowBatTone(log *Logger) (rl.Sound, bool) {
	if !rl.IsAudioDeviceReady() {
		return rl.Sound{}, false
	}
	sampleRate := uint32(22050)
	// Three short descending power-down pulses: 740Hz -> 554.37Hz -> 392Hz (~0.68s total)
	numSamples := int(sampleRate) * 68 / 100
	samples := make([]int16, numSamples)
	freqs := []float64{740.0, 554.37, 392.0}
	segLen := numSamples / 3
	for i := 0; i < numSamples; i++ {
		seg := i / segLen
		if seg > 2 {
			seg = 2
		}
		posInSeg := i % segLen
		activeLen := segLen * 72 / 100
		if posInSeg >= activeLen {
			samples[i] = 0
			continue
		}
		t := float64(i) / float64(sampleRate)
		env := 1.0
		if posInSeg < 220 {
			env = float64(posInSeg) / 220.0
		} else if activeLen-posInSeg < 440 {
			env = float64(activeLen-posInSeg) / 440.0
		}
		f := freqs[seg]
		val := (0.72*math.Sin(2.0*math.Pi*f*t) + 0.28*math.Sin(4.0*math.Pi*f*t)) * env * 9500.0
		samples[i] = int16(val)
	}
	wavBytes := buildPCM16Wav(sampleRate, samples)
	wave := rl.LoadWaveFromMemory(".wav", wavBytes, int32(len(wavBytes)))
	if wave.FrameCount == 0 {
		log.Logf("WARN", "LoadWaveFromMemory returned zero frames for low-battery tone")
		return rl.Sound{}, false
	}
	snd := rl.LoadSoundFromWave(wave)
	rl.UnloadWave(wave)
	if snd.FrameCount == 0 {
		log.Logf("WARN", "LoadSoundFromWave returned zero frames for low-battery tone")
		return rl.Sound{}, false
	}
	log.Logf("DEBUG", "synthesized low-battery descending tone (%d frames @ %dHz)", snd.FrameCount, sampleRate)
	return snd, true
}

func generateParanormalTone(log *Logger) (rl.Sound, bool) {
	if !rl.IsAudioDeviceReady() {
		return rl.Sound{}, false
	}
	sampleRate := uint32(22050)
	// Atmospheric 2.1s creepy horror synth:
	// 1) Low 62Hz/65.5Hz beating sub-bass drone
	// 2) Eerie descending theremin/tritone wail with tremolo & FM harmonic shimmer
	// 3) Sparse Geiger/CRT static ticks
	durSec := 2.10
	numSamples := int(float64(sampleRate) * durSec)
	samples := make([]int16, numSamples)
	pSub1, pSub2, pLead, pTritone, pMod := 0.0, 0.0, 0.0, 0.0, 0.0
	rng := uint32(0x5EED1987)

	for i := 0; i < numSamples; i++ {
		t := float64(i) / float64(sampleRate)
		prog := t / durSec

		// Master fade-in / spooky tail fade-out
		env := 1.0
		if t < 0.14 {
			env = t / 0.14
		} else if durSec-t < 0.42 {
			env = (durSec - t) / 0.42
		}

		// Sub-bass dread drone with 3.5Hz binaural beating
		pSub1 += 2.0 * math.Pi * 62.0 / float64(sampleRate)
		pSub2 += 2.0 * math.Pi * 65.5 / float64(sampleRate)
		subDrone := 0.5 * (math.Sin(pSub1) + math.Sin(pSub2)) * (0.75 + 0.25*math.Sin(2.0*math.Pi*1.4*t))

		// Eerie theremin wail: rises slightly then bends downward into a minor-second/tritone groan
		vibrato := math.Sin(2.0*math.Pi*(4.8+2.4*prog)*t) * (14.0 + 18.0*prog)
		fLead := 520.0 + 75.0*math.Sin(math.Pi*prog) - 245.0*prog*prog + vibrato
		fTri := fLead*1.4142 + 9.0*math.Cos(2.0*math.Pi*2.7*t)
		fMod := fLead * 2.5

		pLead += 2.0 * math.Pi * fLead / float64(sampleRate)
		pTritone += 2.0 * math.Pi * fTri / float64(sampleRate)
		pMod += 2.0 * math.Pi * fMod / float64(sampleRate)

		fmIndex := 0.35 + 0.45*math.Sin(2.0*math.Pi*2.1*t)
		tremolo := 0.65 + 0.35*math.Sin(2.0*math.Pi*7.5*t)
		wail := (0.62*math.Sin(pLead+fmIndex*math.Sin(pMod)) + 0.38*math.Sin(pTritone)) * tremolo

		// Deterministic pseudo-random sparse static/Geiger crackle
		rng = rng*1664525 + 1013904223
		noise := (float64(rng>>16)/32768.0 - 1.0)
		crackle := 0.0
		if (rng & 0x3FF) < 7 {
			crackle = noise * 0.42
		} else {
			crackle = noise * 0.035
		}

		mix := (0.34*subDrone + 0.56*wail + crackle) * env * 11200.0
		if mix > 32000 {
			mix = 32000
		} else if mix < -32000 {
			mix = -32000
		}
		samples[i] = int16(mix)
	}

	wavBytes := buildPCM16Wav(sampleRate, samples)
	wave := rl.LoadWaveFromMemory(".wav", wavBytes, int32(len(wavBytes)))
	if wave.FrameCount == 0 {
		log.Logf("WARN", "LoadWaveFromMemory returned zero frames for paranormal tone")
		return rl.Sound{}, false
	}
	snd := rl.LoadSoundFromWave(wave)
	rl.UnloadWave(wave)
	if snd.FrameCount == 0 {
		log.Logf("WARN", "LoadSoundFromWave returned zero frames for paranormal tone")
		return rl.Sound{}, false
	}
	log.Logf("DEBUG", "synthesized horror paranormal anomaly tone (%d frames @ %dHz)", snd.FrameCount, sampleRate)
	return snd, true
}

func (d *Desktop) playParanormalTone() {
	if d.AudioReady && d.ParanormalSound.FrameCount > 0 {
		rl.PlaySound(d.ParanormalSound)
		d.log.Logf("INFO", "played paranormal anomaly alert tone")
	} else {
		d.playSiren()
	}
}

func (d *Desktop) playLowBatTone() {
	if d.AudioReady && d.LowBatSound.FrameCount > 0 {
		rl.PlaySound(d.LowBatSound)
		d.log.Logf("INFO", "played low-battery descending alert tone")
	} else {
		d.playSiren()
	}
}

func generateDeliveryChime(log *Logger) (rl.Sound, bool) {
	if !rl.IsAudioDeviceReady() {
		return rl.Sound{}, false
	}
	sampleRate := uint32(22050)
	// Crisp ascending two-note confirmation chime: E5 (659.25Hz) -> B5 (987.77Hz) (~0.32s)
	numSamples := int(sampleRate) * 32 / 100
	samples := make([]int16, numSamples)
	half := numSamples / 2
	for i := 0; i < numSamples; i++ {
		t := float64(i) / float64(sampleRate)
		freq := 659.25
		localIdx := i
		segLen := half
		if i >= half {
			freq = 987.77
			localIdx = i - half
			segLen = numSamples - half
		}
		env := 1.0 - (float64(localIdx) / float64(segLen))
		if localIdx < 160 {
			env *= float64(localIdx) / 160.0
		}
		val := (0.78*math.Sin(2.0*math.Pi*freq*t) + 0.22*math.Sin(4.0*math.Pi*freq*t)) * env * 7800.0
		samples[i] = int16(val)
	}
	wavBytes := buildPCM16Wav(sampleRate, samples)
	wave := rl.LoadWaveFromMemory(".wav", wavBytes, int32(len(wavBytes)))
	if wave.FrameCount == 0 {
		log.Logf("WARN", "LoadWaveFromMemory returned zero frames for delivery chime")
		return rl.Sound{}, false
	}
	snd := rl.LoadSoundFromWave(wave)
	rl.UnloadWave(wave)
	if snd.FrameCount == 0 {
		log.Logf("WARN", "LoadSoundFromWave returned zero frames for delivery chime")
		return rl.Sound{}, false
	}
	log.Logf("DEBUG", "synthesized outbound delivery confirmation chime (%d frames @ %dHz)", snd.FrameCount, sampleRate)
	return snd, true
}

func (d *Desktop) playDeliveryChime() {
	if d.AudioReady && d.DeliverySound.FrameCount > 0 {
		rl.PlaySound(d.DeliverySound)
		d.log.Logf("INFO", "played outbound LXMF delivery confirmation chime")
	} else {
		d.playChirp()
	}
}

func (d *Desktop) playChirp() {
	if d.AudioReady && d.BeepSound.FrameCount > 0 {
		rl.PlaySound(d.BeepSound)
		d.log.Logf("TRACE", "played UI chirp")
	}
}

func (d *Desktop) playSiren() {
	if d.AudioReady && d.SirenSound.FrameCount > 0 {
		rl.PlaySound(d.SirenSound)
		d.log.Logf("INFO", "played emergency alert siren")
	}
}

func (d *Desktop) closeAudio() {
	if d.PreviewTex.ID > 0 {
		rl.UnloadTexture(d.PreviewTex)
		d.PreviewTex = rl.Texture2D{}
		d.PreviewPath = ""
	}
	if d.MsgPreviewTex.ID > 0 {
		rl.UnloadTexture(d.MsgPreviewTex)
		d.MsgPreviewTex = rl.Texture2D{}
		d.MsgPreviewPath = ""
	}
	if d.WallpaperTex.ID > 0 {
		rl.UnloadTexture(d.WallpaperTex)
		d.WallpaperTex = rl.Texture2D{}
		d.WallpaperLoaded = ""
	}
	if d.BeepSound.FrameCount > 0 {
		rl.UnloadSound(d.BeepSound)
		d.BeepSound = rl.Sound{}
	}
	if d.SirenSound.FrameCount > 0 {
		rl.UnloadSound(d.SirenSound)
		d.SirenSound = rl.Sound{}
	}
	if d.LowBatSound.FrameCount > 0 {
		rl.UnloadSound(d.LowBatSound)
		d.LowBatSound = rl.Sound{}
	}
	if d.ParanormalSound.FrameCount > 0 {
		rl.UnloadSound(d.ParanormalSound)
		d.ParanormalSound = rl.Sound{}
	}
	if d.DeliverySound.FrameCount > 0 {
		rl.UnloadSound(d.DeliverySound)
		d.DeliverySound = rl.Sound{}
	}
	d.AudioReady = false
	if rl.IsAudioDeviceReady() {
		rl.CloseAudioDevice()
		d.log.Logf("DEBUG", "closed audio device")
	}
}

func pollRNStatus(log *Logger) RNSStatus {
	start := time.Now()
	// rnstatus runs on the UI thread (startup and F5). Bound it so a hung
	// Reticulum instance can freeze the window for a few seconds at most,
	// instead of for as long as rnstatus cares to wait.
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "rnstatus", "-j")
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	if ctx.Err() != nil {
		err = fmt.Errorf("timed out after 4s")
	}
	if err != nil {
		log.Logf("WARN", "rnstatus -j failed (%v) in %s; no interface telemetry", err, time.Since(start).Round(time.Millisecond))
		// Report the failure as it is: no interfaces, no invented counters.
		reason := "rnstatus failed: " + err.Error()
		if errors.Is(err, exec.ErrNotFound) {
			reason = "rnstatus not installed (pip install rns)"
		}
		return RNSStatus{
			UpdatedAt: time.Now(),
			RawError:  reason,
		}
	}
	var st RNSStatus
	if jsonErr := json.Unmarshal(out.Bytes(), &st); jsonErr != nil {
		log.Logf("ERROR", "rnstatus JSON parse failed: %v", jsonErr)
		return RNSStatus{
			UpdatedAt: time.Now(),
			RawError:  "rnstatus parse error: " + jsonErr.Error(),
		}
	}
	st.UpdatedAt = time.Now()
	log.Logf("INFO", "rnstatus polled in %s (transport=%s, interfaces=%d)",
		time.Since(start).Round(time.Millisecond), st.TransportID, len(st.Interfaces))
	return st
}

func runShellCommand(log *Logger, cmdStr string) []string {
	parts := strings.Fields(cmdStr)
	if len(parts) == 0 {
		return nil
	}
	cmdName := strings.ToLower(parts[0])
	if cmdName == "help" || cmdName == "?" || cmdName == "commands" {
		return []string{
			"RETIC-DE // WORKBENCH TTY COMMANDS:",
			"  help | ?         - Show this command reference",
			"  clear | cls      - Clear terminal output buffer",
			"  rnstatus [-j]    - Show RNS transport & interface status",
			"  rnpath <dest>    - Query or request RNS path to destination",
			"  rnprobe <dest>   - Probe reachability/RTT to destination",
			"  rnid [args]      - Inspect or generate Reticulum identities",
			"  rnodeconf [args] - Inspect or configure RNode LoRa hardware",
			"  uptime           - Show system uptime & load average",
			"  ip <args>        - Show network interfaces & routes (e.g. ip a)",
			"  uname [-a]       - Show kernel & host architecture",
		}
	}
	if cmdName == "clear" || cmdName == "cls" {
		return []string{"Type 'help' for available workbench commands."}
	}
	allowed := map[string]bool{
		"rnstatus": true, "rnpath": true, "rnprobe": true,
		"rnid": true, "rnodeconf": true, "uptime": true,
		"ip": true, "uname": true,
	}
	if !allowed[cmdName] {
		log.Logf("WARN", "blocked restricted shell command: %s", parts[0])
		return []string{
			"ERR: command restricted in workbench shell (" + parts[0] + ")",
			"Type 'help' to list allowed diagnostic commands.",
		}
	}
	log.Logf("INFO", "exec shell command: %s", cmdStr)
	out, err := exec.Command(parts[0], parts[1:]...).CombinedOutput()
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	if err != nil {
		log.Logf("ERROR", "shell command failed (%s): %v", cmdStr, err)
		lines = append(lines, "EXIT: "+err.Error())
	} else {
		log.Logf("DEBUG", "shell command succeeded (%s), %d output lines", cmdStr, len(lines))
	}
	return lines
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

// Contact is a saved peer. Saving someone is not the same as trusting them:
// the rights a contact gets are set per contact, and all default to off.
type Contact struct {
	Alias    string
	DestHash string
	Note     string
	Mute     bool // no sound for their mail
	Priority bool // their mail always alerts
	Shell    bool // may open a remote shell on this machine while RNSH HOST is on
}

func defaultContactsPath() string {
	if envPath := os.Getenv("RETIC_CONTACTS_FILE"); envPath != "" {
		return envPath
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		return filepath.Join(home, ".config", "retic-de", "contacts.toml")
	}
	return "contacts.toml"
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

// legacySampleHashes are the invented addresses older versions shipped as
// demo contacts, peers and bookmarks.
var legacySampleHashes = map[string]bool{
	"4f91e02c8810ab44c9102e8831fa0911": true,
	"9b12a88140e27c118f09d23a551c04be": true,
	"c031ff09112233445566778899aabbcc": true,
}

func dropLegacySampleContacts(in []Contact) (kept []Contact, removed int) {
	for _, c := range in {
		if legacySampleHashes[strings.ToLower(strings.Trim(strings.TrimSpace(c.DestHash), "<>"))] {
			removed++
			continue
		}
		kept = append(kept, c)
	}
	return kept, removed
}

func dropLegacySampleBookmarks(in []string) (kept []string, removed int) {
	for _, bm := range in {
		dest := strings.ToLower(strings.TrimSpace(strings.SplitN(bm, "|", 2)[0]))
		if legacySampleHashes[dest] {
			removed++
			continue
		}
		kept = append(kept, bm)
	}
	return kept, removed
}

func loadContacts(path string, log *Logger) []Contact {
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Logf("WARN", "could not read contacts %s: %v", path, err)
		}
		return nil
	}
	var list []Contact
	var cur *Contact
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if trimmed == "[[contact]]" {
			if cur != nil && cur.DestHash != "" {
				list = append(list, *cur)
			}
			cur = &Contact{}
			continue
		}
		if cur == nil {
			continue
		}
		eq := strings.Index(trimmed, "=")
		if eq <= 0 {
			continue
		}
		k := strings.TrimSpace(trimmed[:eq])
		v := strings.Trim(strings.TrimSpace(trimmed[eq+1:]), "\"'")
		switch k {
		case "alias", "name":
			cur.Alias = strings.ReplaceAll(v, "?", "")
		case "dest", "dest_hash", "hash":
			cur.DestHash = strings.ToLower(strings.TrimSpace(v))
		case "note":
			cur.Note = strings.ReplaceAll(v, "?", "")
		case "mute":
			cur.Mute = (strings.ToLower(v) == "true" || v == "1")
		case "priority":
			cur.Priority = (strings.ToLower(v) == "true" || v == "1")
		case "trust":
			// trust = "shell" is the only elevated level so far; anything
			// else (or nothing) is an ordinary contact.
			cur.Shell = strings.EqualFold(v, "shell")
		}
	}
	if cur != nil && cur.DestHash != "" {
		list = append(list, *cur)
	}
	log.Logf("INFO", "loaded %d contacts from %s", len(list), path)
	return list
}

func (d *Desktop) saveContacts() {
	if d == nil || d.contactsPath == "" {
		return
	}
	if dir := filepath.Dir(d.contactsPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			d.log.Logf("WARN", "could not create contacts dir %s: %v", dir, err)
			return
		}
	}
	d.mu.Lock()
	snapshot := append([]Contact(nil), d.Contacts...)
	d.mu.Unlock()

	var b strings.Builder
	b.WriteString("# RETIC-DE Trusted Mesh Contacts\n\n")
	for _, c := range snapshot {
		alias := strings.ReplaceAll(c.Alias, "\"", "'")
		dest := strings.ReplaceAll(c.DestHash, "\"", "")
		note := strings.ReplaceAll(c.Note, "\"", "'")
		b.WriteString("[[contact]]\n")
		b.WriteString(fmt.Sprintf("alias = \"%s\"\n", alias))
		b.WriteString(fmt.Sprintf("dest = \"%s\"\n", dest))
		if note != "" {
			b.WriteString(fmt.Sprintf("note = \"%s\"\n", note))
		}
		if c.Mute {
			b.WriteString("mute = true\n")
		}
		if c.Priority {
			b.WriteString("priority = true\n")
		}
		if c.Shell {
			b.WriteString("trust = \"shell\"\n")
		}
		b.WriteString("\n")
	}
	if err := writeFileAtomic(d.contactsPath, []byte(b.String()), 0o600); err != nil {
		d.log.Logf("WARN", "failed to write contacts %s: %v", d.contactsPath, err)
		return
	}
	d.log.Logf("DEBUG", "saved %d contacts to %s", len(snapshot), d.contactsPath)
	// Contacts marked trust = "shell" are the remote-shell allowlist: push
	// every change to the bridge right away so a removed or downgraded
	// contact loses access immediately.
	d.syncRNSHHostStateAsync()
}

func (d *Desktop) resolveContactAlias(destHash string) string {
	clean := strings.ToLower(strings.Trim(strings.TrimSpace(destHash), "<>"))
	if clean == "" {
		return ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, c := range d.Contacts {
		ch := strings.ToLower(strings.TrimSpace(c.DestHash))
		if ch == "" {
			continue
		}
		if ch == clean || strings.HasPrefix(ch, clean) || strings.HasPrefix(clean, ch) {
			if c.Alias != "" {
				return c.Alias
			}
		}
	}
	return ""
}

func sanitizeContactAlias(raw, fallbackHash string) string {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "?", "")
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(strings.ToLower(s), "node:") {
		h := strings.ToUpper(strings.TrimSpace(fallbackHash))
		if len(h) > 10 {
			return "NODE-" + h[:10]
		}
		if h != "" {
			return "NODE-" + h
		}
		return "NODE-PEER"
	}
	return s
}

func (d *Desktop) upsertContact(alias, destHash, note string) {
	cleanDest := strings.ToLower(strings.Trim(strings.TrimSpace(destHash), "<>"))
	cleanAlias := sanitizeContactAlias(alias, cleanDest)
	cleanNote := strings.TrimSpace(strings.ReplaceAll(note, "?", ""))
	if cleanDest == "" {
		d.ContactNote = "ERR: destination hash required"
		return
	}
	d.mu.Lock()
	updated := false
	for i := range d.Contacts {
		if strings.EqualFold(d.Contacts[i].DestHash, cleanDest) {
			d.Contacts[i].Alias = cleanAlias
			if cleanNote != "" {
				d.Contacts[i].Note = cleanNote
			}
			d.SelectedContact = i
			updated = true
			break
		}
	}
	if !updated {
		d.Contacts = append(d.Contacts, Contact{
			Alias:    cleanAlias,
			DestHash: cleanDest,
			Note:     cleanNote,
		})
		d.SelectedContact = len(d.Contacts) - 1
	}
	d.mu.Unlock()
	d.saveContacts()
	if updated {
		d.ContactNote = "UPDATED contact: " + cleanAlias
	} else {
		d.ContactNote = "SAVED contact: " + cleanAlias
	}
	d.log.Logf("INFO", "saved contact %s (%s)", cleanAlias, cleanDest)
}

func (d *Desktop) deleteSelectedContact() {
	d.mu.Lock()
	if d.SelectedContact < 0 || d.SelectedContact >= len(d.Contacts) {
		d.mu.Unlock()
		return
	}
	removed := d.Contacts[d.SelectedContact]
	d.Contacts = append(d.Contacts[:d.SelectedContact], d.Contacts[d.SelectedContact+1:]...)
	if d.SelectedContact >= len(d.Contacts) && d.SelectedContact > 0 {
		d.SelectedContact--
	}
	d.mu.Unlock()
	d.saveContacts()
	d.ContactNote = "REMOVED contact: " + removed.Alias
	d.log.Logf("INFO", "deleted contact %s (%s)", removed.Alias, removed.DestHash)
}

func (d *Desktop) isContactSaved(destHash string) bool {
	clean := strings.ToLower(strings.Trim(strings.TrimSpace(destHash), "<>"))
	if clean == "" {
		return false
	}
	for _, c := range d.Contacts {
		ch := strings.ToLower(strings.TrimSpace(c.DestHash))
		if ch != "" && (ch == clean || strings.HasPrefix(ch, clean) || strings.HasPrefix(clean, ch)) {
			return true
		}
	}
	return false
}

func (d *Desktop) addDiscoveredPeerQuick(peer AnnouncedPeer) {
	cleanDest := strings.ToLower(strings.Trim(strings.TrimSpace(peer.DestHash), "<>"))
	if cleanDest == "" {
		return
	}
	alias := strings.TrimSpace(peer.Label)
	if alias == "" || strings.HasPrefix(strings.ToLower(alias), "node:") {
		if len(cleanDest) > 10 {
			alias = "NODE-" + strings.ToUpper(cleanDest[:10])
		} else {
			alias = "NODE-" + strings.ToUpper(cleanDest)
		}
	}
	note := fmt.Sprintf("discovered %s (%d hops)", peer.TS, peer.Hops)
	if peer.Hops < 0 {
		note = fmt.Sprintf("discovered %s", peer.TS)
	}
	d.upsertContact(alias, cleanDest, note)
}

func (d *Desktop) announceOnNetworkAsync(sourceTag string) {
	d.mu.Lock()
	sock := d.sockPath
	callsign := strings.TrimSpace(d.UserName)
	if callsign == "" {
		callsign = "OPERATOR"
	}
	d.ContactNote = "ANNOUNCING " + callsign + " on Reticulum mesh..."
	d.LoraNote = "ANNOUNCING " + callsign + " on Reticulum mesh..."
	d.mu.Unlock()

	go func() {
		resp, err := bridgeRequest(sock, map[string]any{
			"cmd":      "announce",
			"callsign": callsign,
			"name":     callsign,
		})
		d.mu.Lock()
		defer d.mu.Unlock()
		ts := time.Now().Format("15:04:05")
		if err != nil {
			d.Announces = append(d.Announces, fmt.Sprintf("%s [LOCAL ANNOUNCE] %s (bridge offline)", ts, callsign))
			if len(d.Announces) > 25 {
				d.Announces = d.Announces[len(d.Announces)-25:]
			}
			d.ContactNote = "LOCAL ANNOUNCE queued for " + callsign + " (bridge offline)"
			d.LoraNote = "LOCAL ANNOUNCE queued for " + callsign + " (bridge offline)"
			return
		}
		if resp.OK {
			note := "ANNOUNCED " + callsign + " on mesh"
			if resp.Note != "" {
				note = "ANNOUNCED: " + resp.Note
			}
			d.Announces = append(d.Announces, fmt.Sprintf("%s [SELF ANNOUNCE] %s", ts, callsign))
			if len(d.Announces) > 25 {
				d.Announces = d.Announces[len(d.Announces)-25:]
			}
			d.ContactNote = note
			d.LoraNote = note
		} else {
			errMsg := "ANNOUNCE ERR: " + resp.Err
			d.ContactNote = errMsg
			d.LoraNote = errMsg
		}
		_ = sourceTag
	}()
}

func (d *Desktop) scanNetworkPeersAsync() {
	d.mu.Lock()
	sock := d.sockPath
	d.ContactNote = "SCANNING RNS announce & path tables..."
	d.mu.Unlock()

	go func() {
		// 1. Trigger a local announce so nearby RNS/LXMF peers respond
		_, _ = bridgeRequest(sock, map[string]any{"cmd": "announce"})
		// 2. Fetch live topology / path_table routes
		resp, err := bridgeRequest(sock, map[string]any{"cmd": "get_topology"})
		added := 0
		d.mu.Lock()
		if err == nil {
			d.TopoNodes = resp.Lines
			for _, entry := range resp.Lines {
				parts := strings.SplitN(entry, "|", 2)
				hash := extractHexHash(parts[0])
				if hash == "" {
					continue
				}
				hops := 1
				if len(parts) == 2 {
					_, _ = fmt.Sscanf(parts[1], "%d", &hops)
				}
				exists := false
				for i := range d.AnnouncedPeers {
					if strings.EqualFold(d.AnnouncedPeers[i].DestHash, hash) {
						d.AnnouncedPeers[i].Hops = hops
						d.AnnouncedPeers[i].LastSeen = time.Now()
						exists = true
						break
					}
				}
				if !exists {
					shortLbl := hash
					if len(shortLbl) > 12 {
						shortLbl = "node:" + shortLbl[:12]
					}
					d.AnnouncedPeers = append(d.AnnouncedPeers, AnnouncedPeer{
						DestHash: hash,
						Label:    shortLbl,
						Hops:     hops,
						TS:       time.Now().Format("15:04:05"),
						LastSeen: time.Now(),
					})
					added++
				}
			}
			if len(d.AnnouncedPeers) > 24 {
				d.AnnouncedPeers = d.AnnouncedPeers[len(d.AnnouncedPeers)-24:]
			}
		}
		totalPeers := len(d.AnnouncedPeers)
		if err != nil {
			d.ContactNote = fmt.Sprintf("SCAN: bridge offline (%d cached peers)", totalPeers)
		} else {
			d.ContactNote = fmt.Sprintf("SCAN COMPLETE: %d active peers (+%d new from path_table)", totalPeers, added)
		}
		d.mu.Unlock()
		d.log.Logf("INFO", "peer discovery scan finished (total=%d, added_from_paths=%d)", totalPeers, added)
	}()
}

func (d *Desktop) importLatestAnnounceToContact() {
	d.mu.Lock()
	if len(d.AnnouncedPeers) == 0 {
		d.mu.Unlock()
		d.ContactNote = "NO ANNOUNCES AVAILABLE"
		return
	}
	peer := d.AnnouncedPeers[len(d.AnnouncedPeers)-1]
	d.mu.Unlock()
	d.NewContactAlias = peer.Label
	d.NewContactDest = peer.DestHash
	d.NewContactNote = fmt.Sprintf("imported %s", peer.TS)
	d.ContactNote = "LOADED latest announce into form -> press [SAVE]"
}

func (d *Desktop) openPanelByID(id PanelID) {
	for i, p := range d.Panels {
		if p.ID == id {
			p.Open = true
			d.Focused = id
			d.Panels = append(append([]*Panel{}, d.Panels[:i]...), append(d.Panels[i+1:], p)...)
			d.saveConfig()
			return
		}
	}
}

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
	b.WriteString(fmt.Sprintf("wallpaper = \"%s\"\n\n", wpVal))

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

func newDesktop(log *Logger) *Desktop {
	snd, ok := generateBeep(log)
	siren, _ := generateSiren(log)
	lowBatSnd, _ := generateLowBatTone(log)
	paraSnd, _ := generateParanormalTone(log)
	delivSnd, _ := generateDeliveryChime(log)
	d := &Desktop{
		log:              log,
		Focused:          PanelTelemetry,
		Scanlines:        true,
		ThemeName:        "green",
		UserName:         "OPERATOR",
		NotesPath:        defaultNotesPath(),
		NotesLines:       loadJournalLines(defaultNotesPath()),
		SelectedNote:     0,
		CamDevice:        "/dev/video0",
		LoraCompact:      true,
		CaptureStamp:     true,
		CaptureZoom:      0,
		VoiceSeconds:     8,
		MapShowRadar:     true,
		CaptureField:     1,
		ContactField:     1,
		AlertsEnabled:    true,
		AlertCooldownSec: 60,
		AlertCategory:    "DISASTER",
		AlertCoords:      "",
		AlertField:       1,
		AlertSenderLast:  make(map[string]time.Time),
		BeepSound:        snd,
		SirenSound:       siren,
		LowBatSound:      lowBatSnd,
		ParanormalSound:  paraSnd,
		DeliverySound:    delivSnd,
		AudioReady:       ok,
		sockPath:         defaultSocketPath(),
		ComposeField:     1,
		Panels: []*Panel{
			{ID: PanelTelemetry, Title: "MESH // TELEMETRY", Code: "RNS", Rect: rl.NewRectangle(16, 36, 470, 310), Open: true},
			{ID: PanelLXMF, Title: "LXMF // ENCRYPTED DISPATCH", Code: "MSG", Rect: rl.NewRectangle(502, 36, 660, 360), Open: true},
			{ID: PanelMicron, Title: "MICRON // NOMADNET NODE", Code: "MCR", Rect: rl.NewRectangle(16, 362, 470, 340), Open: true},
			{ID: PanelRRC, Title: "RRC // RELAY COMMS [#mesh]", Code: "RRC", Rect: rl.NewRectangle(502, 412, 660, 290), Open: true},
			{ID: PanelShell, Title: "SYS // RNPROBE & DIAGNOSTICS", Code: "TTY", Rect: rl.NewRectangle(220, 160, 560, 320), Open: false},
			{ID: PanelContacts, Title: "ADR // IDENTITY & CONTACTS", Code: "ADR", Rect: rl.NewRectangle(180, 110, 620, 380), Open: false},
			{ID: PanelAlerts, Title: "SOS // EMERGENCY BROADCASTS", Code: "SOS", Rect: rl.NewRectangle(210, 90, 620, 360), Open: false},
			{ID: PanelTransfer, Title: "XFR // FILE & PAYLOAD DROP", Code: "XFR", Rect: rl.NewRectangle(240, 120, 580, 310), Open: false},
			{ID: PanelMap, Title: "MAP // MESH HOP TOPOLOGY", Code: "MAP", Rect: rl.NewRectangle(260, 100, 620, 380), Open: false},
			{ID: PanelAI, Title: "AI // LLAMA.CPP OPERATOR", Code: "AI", Rect: rl.NewRectangle(280, 130, 600, 350), Open: false},
			{ID: PanelCapture, Title: "CAM // SCREENSHOT & WEBCAM", Code: "CAM", Rect: rl.NewRectangle(220, 120, 600, 320), Open: false},
			{ID: PanelNotes, Title: "NOT // JOURNAL & SCRATCH PAD", Code: "NOT", Rect: rl.NewRectangle(200, 110, 620, 360), Open: false},
			{ID: PanelDM, Title: "DM // LIVE CONTACT CHAT", Code: "DM", Rect: rl.NewRectangle(240, 96, 600, 370), Open: false},
		},
		DMThreads:        make(map[string][]DMMessage),
		DMContactIdx:     -1,
		DMField:          1,
		MicronPath:       "/page/index.mu",
		LoraRegion:       "US915",
		MicronBookmarkIx: -1,
		MicronFormFields: make(map[string]string),
		PeerMetrics:      make(map[string]PeerMetric),
		MicronField:      1,
		MicronStatus:     "READY (click PEER to pick an announced node)",
		RRCNick:          "local",
		RRCField:         1,
		MicronPeerIdx:    -1,
		RRCPeerIdx:       -1,
		MicronLines: []string{
			"No page loaded.",
			"",
			"Enter a NomadNet node address above, or click PEER to pick a node",
			"that has announced itself, then press FETCH.",
		},
		RRCChannel: "#mesh",
		ShellCmd:   "rnstatus",
		ShellOut:   []string{"Type 'help' for commands, or press ENTER to run rnstatus..."},
	}
	d.configPath = defaultConfigPath()
	d.dmThreadsPath = defaultDMThreadsPath()
	d.contactsPath = defaultContactsPath()
	d.Contacts = loadContacts(d.contactsPath, log)
	// Earlier versions wrote two made-up sample contacts into contacts.toml
	// on first run. They were never real peers, and contacts double as the
	// remote-shell allowlist, so drop them from existing installs.
	if kept, removed := dropLegacySampleContacts(d.Contacts); removed > 0 {
		d.Contacts = kept
		log.Logf("INFO", "removed %d legacy sample contact(s) from %s", removed, d.contactsPath)
		d.saveContacts()
	}
	// Apply the config, or its defaults when there is no file yet: several
	// defaults (LoRa region, LLM endpoint) used to exist only in the loader,
	// so a first run started with them blank.
	cfg, _ := loadWorkbenchConfig(d.configPath, log)
	d.applyConfig(cfg)
	if strings.TrimSpace(d.AlertCoords) == legacySampleCoords {
		// Earlier versions shipped this made-up position as the default and
		// saved it to config.toml; alerts would have sent it as yours.
		d.AlertCoords = ""
		log.Logf("INFO", "cleared legacy sample alert coordinates (%s)", legacySampleCoords)
	}
	if kept, removed := dropLegacySampleBookmarks(d.MicronBookmarks); removed > 0 {
		d.MicronBookmarks = kept
		d.MicronBookmarkIx = -1
		if len(kept) > 0 {
			d.MicronBookmarkIx = 0
		}
		log.Logf("INFO", "removed %d legacy sample Micron bookmark(s)", removed)
	}
	_ = os.MkdirAll(defaultWallpapersDir(), 0o755)
	var mailOnly []LXMFMessage
	for _, m := range d.Messages {
		if strings.HasPrefix(m.Subject, "DM from ") {
			peerKey := d.canonicalDMKeyLocked(m.DestHash)
			if peerKey != "" && !strings.HasPrefix(m.From, "OUT ->") && !strings.HasPrefix(m.From, "DM ->") {
				alias := d.resolveContactAlias(peerKey)
				if alias == "" {
					alias = m.From
				}
				shortTS := m.Timestamp
				if len(shortTS) > 5 {
					shortTS = shortTS[len(shortTS)-5:]
				}
				d.DMThreads[peerKey] = append(d.DMThreads[peerKey], DMMessage{
					ID:       m.ID,
					TS:       shortTS,
					Sender:   alias,
					Body:     m.Body,
					Outgoing: false,
					Status:   "RX",
				})
			}
			continue
		}
		mailOnly = append(mailOnly, m)
	}
	d.Messages = mailOnly
	d.DMThreads = loadDMThreadsFromDisk(d.dmThreadsPath, log)
	if len(d.Contacts) > 0 {
		d.DMContactIdx = 0
		d.DMTargetHash = d.Contacts[0].DestHash
		d.DMTargetAlias = d.Contacts[0].Alias
	}
	d.Status = pollRNStatus(log)
	d.HardwareStatus = pollOffGridHardware()
	d.LastHWPoll = time.Now()
	d.saveConfig()
	return d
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

func (d *Desktop) updateAndDraw(screenW, screenH int) {
	if screenW < 320 || screenH < 240 {
		if time.Since(d.lastDrawLog) > 2*time.Second {
			d.log.Logf("WARN", "small viewport clamped (%dx%d -> min 320x240)", screenW, screenH)
			d.lastDrawLog = time.Now()
		}
	}
	if screenW < 320 {
		screenW = 320
	}
	if screenH < 240 {
		screenH = 240
	}
	mouse := rl.GetMousePosition()
	d.drawWallpaper(screenW, screenH)

	d.mu.Lock()
	liveBridge := d.bridgeLive
	rrcChTitle := d.RRCChannel
	dmPeerTitle := d.DMTargetAlias
	if dmPeerTitle == "" {
		dmPeerTitle = "SELECT PEER"
	}
	d.mu.Unlock()
	for _, p := range d.Panels {
		if p.ID == PanelRRC {
			p.Title = fmt.Sprintf("RRC // RELAY COMMS [%s]", rrcChTitle)
		} else if p.ID == PanelDM {
			p.Title = fmt.Sprintf("DM // LIVE CHAT [%s]", dmPeerTitle)
		}
	}

	// Top NeXTSTEP / Retro Telemetry Menu Bar
	rl.DrawRectangle(0, 0, int32(screenW), 24, rl.NewColor(14, 20, 18, 255))
	rl.DrawLine(0, 24, int32(screenW), 24, ColBorderHi)
	rl.DrawText("RETIC-DE // OFF-GRID WORKBENCH", 10, 5, 14, ColPhosphor)

	bridgeBadge := "SOCK:DOWN"
	bridgeCol := ColDim
	if liveBridge {
		bridgeBadge = "SOCK:LIVE"
		bridgeCol = ColPhosphor
	}
	rl.DrawText(bridgeBadge, 290, 5, 13, bridgeCol)

	if time.Since(d.LastHWPoll) > 10*time.Second {
		d.HardwareStatus = pollOffGridHardware()
		d.LastHWPoll = time.Now()
		d.checkScheduledTasksAndBattery()
	}

	idShort := d.Status.TransportID
	if len(idShort) > 12 {
		idShort = idShort[:12] + "..."
	}
	callsign := strings.TrimSpace(d.UserName)
	if callsign == "" {
		callsign = "OPERATOR"
	}
	d.mu.Lock()
	needChime := d.PendingDeliveryChime
	d.PendingDeliveryChime = false
	d.mu.Unlock()
	if needChime {
		d.playDeliveryChime()
	}

	d.maybeRunAutoBeacon()

	pwrRect := rl.NewRectangle(float32(screenW-54), 2, 46, 20)
	drawBevelBox(pwrRect, ColTitleAct, ColAlert, ColBorderLo)
	rl.DrawText("PWR", int32(pwrRect.X)+11, 5, 12, ColAmber)
	if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, pwrRect) {
		d.PowerMenuOpen = !d.PowerMenuOpen
		d.playChirp()
	}

	statusTxt := fmt.Sprintf("ID:%s | %s | %s | %s[F3] | TILE[F4] | %s",
		callsign, d.HardwareStatus, d.LoraRegion, strings.ToUpper(normalizeThemeName(d.ThemeName)), time.Now().Format("15:04:05"))
	statusMaxW := float32(screenW - 445)
	statusFitted := fitTextToWidth(statusTxt, 13, statusMaxW)
	statusW := rl.MeasureText(statusFitted, 13)
	statusX := int32(screenW) - statusW - 62
	if statusX < 375 {
		statusX = 375
	}
	rl.DrawText(statusFitted, statusX, 5, 13, ColAmber)

	if rl.IsKeyPressed(rl.KeyF2) {
		d.Scanlines = !d.Scanlines
		d.log.Logf("INFO", "toggled CRT scanlines -> %v", d.Scanlines)
		d.saveConfig()
		d.playChirp()
	}
	if rl.IsKeyPressed(rl.KeyF3) {
		d.cycleTheme()
		d.playChirp()
	}
	if rl.IsKeyPressed(rl.KeyF4) {
		d.resetDefaultLayout(screenW, screenH)
		d.playChirp()
	}
	if rl.IsKeyPressed(rl.KeyF6) {
		d.cycleWallpaper()
		d.playChirp()
	}
	if rl.IsKeyPressed(rl.KeyF5) {
		d.log.Logf("INFO", "manual refresh triggered via F5")
		d.Status = pollRNStatus(d.log)
		d.HardwareStatus = pollOffGridHardware()
		d.LastHWPoll = time.Now()
		d.refreshTopologyAsync()
		d.playChirp()
	}
	if rl.IsKeyPressed(rl.KeyF1) {
		d.HelpOverlayOpen = !d.HelpOverlayOpen
		d.playChirp()
	}
	if rl.IsKeyPressed(rl.KeyF12) {
		d.Locked = !d.Locked
		d.LockInput = ""
		d.playChirp()
	}
	if rl.IsKeyPressed(rl.KeyF9) || ((rl.IsKeyDown(rl.KeyLeftControl) || rl.IsKeyDown(rl.KeyRightControl)) && rl.IsKeyPressed(rl.KeyK)) {
		d.PaletteOpen = !d.PaletteOpen
		d.PaletteQuery = ""
		d.PaletteSel = 0
		d.playChirp()
	}

	// Mouse-wheel scrolling on hovered panel
	wheel := rl.GetMouseWheelMove()
	if wheel != 0 {
		for i := len(d.Panels) - 1; i >= 0; i-- {
			p := d.Panels[i]
			if p.Open && rl.CheckCollisionPointRec(mouse, p.Rect) {
				if wheel > 0 && p.ScrollOffset > 0 {
					p.ScrollOffset--
				} else if wheel < 0 {
					p.ScrollOffset++
				}
				break
			}
		}
	}

	// Window Dragging, Corner Resizing & Focus Ordering (iterate front-to-back)
	for i := len(d.Panels) - 1; i >= 0; i-- {
		p := d.Panels[i]
		if !p.Open {
			continue
		}
		clampPanel(p, screenW, screenH)
		titleRect := rl.NewRectangle(p.Rect.X, p.Rect.Y, p.Rect.Width, 22)
		closeRect := rl.NewRectangle(p.Rect.X+p.Rect.Width-20, p.Rect.Y+2, 18, 18)
		resizeRect := rl.NewRectangle(p.Rect.X+p.Rect.Width-16, p.Rect.Y+p.Rect.Height-16, 16, 16)

		if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, p.Rect) {
			d.Focused = p.ID
			p.UnreadBadge = false
			d.Panels = append(append([]*Panel{}, d.Panels[:i]...), append(d.Panels[i+1:], p)...)
			if rl.CheckCollisionPointRec(mouse, closeRect) {
				p.Open = false
				p.Dragging = false
				p.Resizing = false
				d.log.Logf("DEBUG", "closed panel %s (%s)", p.Code, p.Title)
				d.saveConfig()
				d.playChirp()
			} else if rl.CheckCollisionPointRec(mouse, resizeRect) {
				p.Resizing = true
				p.ResizeOff = rl.NewVector2(p.Rect.X+p.Rect.Width-mouse.X, p.Rect.Y+p.Rect.Height-mouse.Y)
			} else if rl.CheckCollisionPointRec(mouse, titleRect) {
				p.Dragging = true
				p.DragOff = rl.NewVector2(mouse.X-p.Rect.X, mouse.Y-p.Rect.Y)
				d.log.Logf("TRACE", "started dragging panel %s at (%.0f, %.0f)", p.Code, mouse.X, mouse.Y)
			} else {
				d.log.Logf("TRACE", "focused panel %s", p.Code)
			}
			break
		}
	}

	for _, p := range d.Panels {
		if p.Dragging {
			if rl.IsMouseButtonDown(rl.MouseLeftButton) {
				p.Rect.X = mouse.X - p.DragOff.X
				p.Rect.Y = mouse.Y - p.DragOff.Y
			} else {
				p.Dragging = false
				d.log.Logf("TRACE", "dropped panel %s at (%.0f, %.0f)", p.Code, p.Rect.X, p.Rect.Y)
				d.saveConfig()
			}
		}
		if p.Resizing {
			if rl.IsMouseButtonDown(rl.MouseLeftButton) {
				newW := (mouse.X + p.ResizeOff.X) - p.Rect.X
				newH := (mouse.Y + p.ResizeOff.Y) - p.Rect.Y
				if newW < 360 {
					newW = 360
				}
				if newH < 180 {
					newH = 180
				}
				p.Rect.Width = newW
				p.Rect.Height = newH
			} else {
				p.Resizing = false
				d.saveConfig()
			}
		}
		if !p.Open {
			continue
		}
		if d.Focused == p.ID {
			p.UnreadBadge = false
		}
		clampPanel(p, screenW, screenH)
		drawBevelBox(p.Rect, ColPanel, ColBorderHi, ColBorderLo)
		tCol := ColTitleInac
		if d.Focused == p.ID {
			tCol = ColTitleAct
		}
		rl.DrawRectangle(int32(p.Rect.X)+1, int32(p.Rect.Y)+1, int32(p.Rect.Width)-2, 21, tCol)
		rl.DrawText(fitTextToWidth(p.Title, 13, p.Rect.Width-36), int32(p.Rect.X)+8, int32(p.Rect.Y)+4, 13, ColPhosphor)
		rl.DrawText("[X]", int32(p.Rect.X+p.Rect.Width-22), int32(p.Rect.Y)+4, 13, ColAmber)

		rl.BeginScissorMode(int32(p.Rect.X)+2, int32(p.Rect.Y)+23, int32(p.Rect.Width)-4, int32(p.Rect.Height)-25)
		d.drawPanelContent(p)
		rl.EndScissorMode()

		// Bottom-right corner resize grip (drawn on top of clipped content)
		gx := int32(p.Rect.X + p.Rect.Width - 12)
		gy := int32(p.Rect.Y + p.Rect.Height - 12)
		rl.DrawLine(gx+2, gy+10, gx+10, gy+2, ColBorderHi)
		rl.DrawLine(gx+6, gy+10, gx+10, gy+6, ColAmber)
	}

	// Right-Edge Window Maker / NeXTSTEP Dock Tiles (dynamically spaced so 10+ tiles never overlap)
	numTiles := len(d.Panels)
	dockTop := float32(30)
	dockBot := float32(screenH) - 8
	if dockBot < dockTop+120 {
		dockBot = dockTop + 120
	}
	availH := dockBot - dockTop
	gap := float32(6)
	tileH := float32(64)
	if numTiles > 0 {
		maxPerTile := (availH - float32(numTiles-1)*gap) / float32(numTiles)
		if maxPerTile < tileH {
			tileH = maxPerTile
		}
		if tileH < 36 {
			tileH = 36
			gap = (availH - float32(numTiles)*tileH) / float32(maxInt(1, numTiles-1))
			if gap < 1 {
				gap = 1
			}
		}
	}
	dockX := clampFloat(float32(screenW-76), 8, float32(screenW-68))
	for idx, p := range d.Panels {
		tileY := dockTop + float32(idx)*(tileH+gap)
		tile := rl.NewRectangle(dockX, tileY, 64, tileH)
		hi := ColBorderHi
		state := "IDLE"
		stateCol := ColDim
		if p.Open {
			hi = ColAmber
			state = "LIVE"
		}
		if p.UnreadBadge {
			hi = ColAlert
			state = "NEW!"
			stateCol = ColAlert
		}
		drawBevelBox(tile, rl.NewColor(16, 22, 20, 255), hi, ColBorderLo)
		codeY := int32(tile.Y) + int32(tileH)/2 - 14
		if codeY < int32(tile.Y)+4 {
			codeY = int32(tile.Y) + 4
		}
		stateY := codeY + 20
		if stateY > int32(tile.Y+tileH)-12 {
			stateY = int32(tile.Y+tileH) - 12
		}
		drawCenteredLabel(tile, p.Code, codeY, 15, ColPhosphor)
		drawCenteredLabel(tile, state, stateY, 10, stateCol)

		if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, tile) {
			p.Open = !p.Open
			if p.Open {
				d.Focused = p.ID
				p.UnreadBadge = false
			}
			d.log.Logf("DEBUG", "dock tile %s toggled Open=%v", p.Code, p.Open)
			d.saveConfig()
			d.playChirp()
		}
	}

	// Emergency Broadcast Banner Overlay (flashes while active & alerts enabled)
	d.mu.Lock()
	activeAl := d.ActiveAlert
	activeUntil := d.ActiveAlertUntil
	alertsOn := d.AlertsEnabled
	d.mu.Unlock()

	d.mu.Lock()
	vState := d.VoiceCallState
	vPeer := d.VoiceCallPeer
	vAlias := d.VoiceCallAlias
	vMuted := d.VoiceCallMuted
	vRX := d.VoiceCallRX
	vTX := d.VoiceCallTX
	d.mu.Unlock()

	if vState == "RINGING" || vState == "CALLING" || vState == "ACTIVE" {
		vBannerY := float32(28)
		if activeAl != nil {
			vBannerY = 76
		}
		vRect := rl.NewRectangle(12, vBannerY, float32(screenW-96), 34)
		vFill := rl.NewColor(18, 48, 38, 248)
		vBdr := ColPhosphor
		if vState == "RINGING" {
			vFill = rl.NewColor(54, 42, 14, 250)
			vBdr = ColAmber
		}
		drawBevelBox(vRect, vFill, vBdr, ColBorderLo)
		callerName := vAlias
		if a := d.resolveContactAlias(vPeer); a != "" {
			callerName = a
		}
		if callerName == "" {
			callerName = vPeer
		}
		statusDesc := fmt.Sprintf("VOICE %s // %s [TX:%d RX:%d]", vState, callerName, vTX, vRX)
		rl.DrawText(fitTextToWidth(statusDesc, 12, vRect.Width-215), int32(vRect.X)+10, int32(vRect.Y)+10, 12, ColPhosphor)

		btnX := vRect.X + vRect.Width - 202
		if vState == "RINGING" {
			rAns := rl.NewRectangle(btnX, vRect.Y+6, 62, 22)
			drawBevelBox(rAns, ColTitleAct, ColPhosphor, ColBorderLo)
			drawCenteredLabel(rAns, "ANSWER", int32(rAns.Y)+5, 10, ColPhosphor)
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rAns) {
				d.answerVoiceCallAsync()
				d.playChirp()
			}
		}
		rMute := rl.NewRectangle(btnX+66, vRect.Y+6, 58, 22)
		muteLbl := "MUTE"
		muteCol := ColAmber
		if vMuted {
			muteLbl = "UNMUTE"
			muteCol = ColAlert
		}
		drawBevelBox(rMute, ColBg, muteCol, ColBorderLo)
		drawCenteredLabel(rMute, muteLbl, int32(rMute.Y)+5, 10, muteCol)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rMute) {
			d.toggleVoiceMuteAsync()
			d.playChirp()
		}

		rHang := rl.NewRectangle(btnX+128, vRect.Y+6, 66, 22)
		drawBevelBox(rHang, rl.NewColor(115, 18, 18, 255), ColAlert, ColBorderLo)
		drawCenteredLabel(rHang, "HANGUP", int32(rHang.Y)+5, 10, ColAmber)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rHang) {
			d.hangupVoiceCallAsync()
			d.playChirp()
		}
	}

	if activeAl != nil {
		if !alertsOn || time.Now().After(activeUntil) {
			d.mu.Lock()
			d.ActiveAlert = nil
			d.mu.Unlock()
		} else {
			bannerRect := rl.NewRectangle(12, 28, float32(screenW-96), 44)
			flash := (time.Now().UnixMilli()/350)%2 == 0
			fillCol := rl.NewColor(92, 16, 16, 248)
			borderCol := ColAlert
			if flash {
				fillCol = rl.NewColor(145, 22, 22, 252)
				borderCol = ColAmber
			}
			drawBevelBox(bannerRect, fillCol, borderCol, ColBorderLo)
			sender := activeAl.From
			if alias := d.resolveContactAlias(activeAl.DestHash); alias != "" {
				sender = alias
			}
			hdr := fmt.Sprintf("!! EMERGENCY [%s] FROM %s @ %s !!", activeAl.Category, sender, activeAl.TS)
			rl.DrawText(fitTextToWidth(hdr, 13, bannerRect.Width-86), int32(bannerRect.X)+10, int32(bannerRect.Y)+5, 13, ColAmber)
			rl.DrawText(fitTextToWidth(activeAl.Text, 13, bannerRect.Width-86), int32(bannerRect.X)+10, int32(bannerRect.Y)+23, 13, rl.White)

			ackBtn := rl.NewRectangle(bannerRect.X+bannerRect.Width-74, bannerRect.Y+10, 64, 24)
			drawBevelBox(ackBtn, ColBg, ColAmber, ColBorderLo)
			drawCenteredLabel(ackBtn, "ACK [X]", int32(ackBtn.Y)+6, 11, ColAmber)
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, ackBtn) {
				d.mu.Lock()
				d.ActiveAlert = nil
				d.mu.Unlock()
				d.playChirp()
			}
		}
	}

	if d.PowerMenuOpen {
		pm := rl.NewRectangle(float32(screenW-220), 28, 208, 166)
		drawBevelBox(pm, ColPanel, ColAmber, ColBorderLo)
		rl.DrawText("SESSION & KIOSK POWER", int32(pm.X)+10, int32(pm.Y)+8, 12, ColAmber)

		bBak := rl.NewRectangle(pm.X+10, pm.Y+28, 188, 22)
		bImp := rl.NewRectangle(pm.X+10, pm.Y+54, 188, 22)
		bRst := rl.NewRectangle(pm.X+10, pm.Y+80, 188, 22)
		bExt := rl.NewRectangle(pm.X+10, pm.Y+106, 188, 22)
		bReb := rl.NewRectangle(pm.X+10, pm.Y+132, 91, 22)
		bOff := rl.NewRectangle(pm.X+107, pm.Y+132, 91, 22)
		drawBevelBox(bBak, ColTitleAct, ColAmber, ColBorderLo)
		drawBevelBox(bImp, ColBg, ColPhosphor, ColBorderLo)
		drawBevelBox(bRst, ColTitleAct, ColPhosphor, ColBorderLo)
		drawBevelBox(bExt, ColBg, ColAmber, ColBorderLo)
		drawBevelBox(bReb, ColBg, ColAlert, ColBorderLo)
		drawBevelBox(bOff, rl.NewColor(115, 18, 18, 255), ColAlert, ColBorderLo)

		drawCenteredLabel(bBak, "USB BACKUP EXPORT", int32(bBak.Y)+5, 11, ColAmber)
		drawCenteredLabel(bImp, "USB BACKUP RESTORE", int32(bImp.Y)+5, 11, ColPhosphor)
		drawCenteredLabel(bRst, "RESTART BRIDGE", int32(bRst.Y)+5, 11, ColPhosphor)
		drawCenteredLabel(bExt, "EXIT RETIC-DE", int32(bExt.Y)+5, 11, ColAmber)
		drawCenteredLabel(bReb, "REBOOT", int32(bReb.Y)+5, 11, ColAlert)
		drawCenteredLabel(bOff, "POWEROFF", int32(bOff.Y)+5, 11, ColAmber)

		if d.PowerNote != "" {
			rl.DrawText(fitTextToWidth(d.PowerNote, 10, 188), int32(pm.X)+10, int32(pm.Y)+162, 10, ColDim)
		}
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			switch {
			case rl.CheckCollisionPointRec(mouse, bBak):
				d.exportBackupBundleAsync()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, bImp):
				d.restoreBackupBundleAsync()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, bRst):
				d.restartBridgeProcessAsync()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, bExt):
				d.saveConfig()
				os.Exit(0)
			case rl.CheckCollisionPointRec(mouse, bReb):
				d.saveConfig()
				_ = exec.Command("systemctl", "reboot").Start()
			case rl.CheckCollisionPointRec(mouse, bOff):
				d.saveConfig()
				_ = exec.Command("systemctl", "poweroff").Start()
			}
		}
	}

	if d.QRModalData != "" {
		qrMat := generateQRMatrix(d.QRModalData)
		boxW := float32(310)
		boxH := float32(350)
		bx := float32(screenW)/2 - boxW/2
		by := float32(screenH)/2 - boxH/2
		qBox := rl.NewRectangle(bx, by, boxW, boxH)
		drawBevelBox(qBox, ColPanel, ColAmber, ColBorderLo)
		rl.DrawText(fitTextToWidth(d.QRModalTitle, 13, boxW-68), int32(bx)+12, int32(by)+10, 13, ColAmber)

		qClose := rl.NewRectangle(bx+boxW-56, by+6, 46, 20)
		drawBevelBox(qClose, ColBg, ColAlert, ColBorderLo)
		drawCenteredLabel(qClose, "CLOSE", int32(qClose.Y)+4, 10, ColAlert)
		if (rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, qClose)) || rl.IsKeyPressed(rl.KeyEscape) {
			d.QRModalData = ""
			d.playChirp()
		} else if len(qrMat) > 0 {
			n := len(qrMat)
			quiet := 2
			totalMods := n + quiet*2
			cell := int32(236) / int32(totalMods)
			if cell < 4 {
				cell = 4
			}
			qrPx := cell * int32(totalMods)
			ox := int32(bx) + (int32(boxW)-qrPx)/2
			oy := int32(by) + 38
			rl.DrawRectangle(ox, oy, qrPx, qrPx, rl.White)
			for r := 0; r < n; r++ {
				for c := 0; c < n; c++ {
					if qrMat[r][c] {
						rl.DrawRectangle(ox+int32(c+quiet)*cell, oy+int32(r+quiet)*cell, cell, cell, rl.Black)
					}
				}
			}
			rl.DrawText(fitTextToWidth(d.QRModalData, 10, boxW-24), int32(bx)+12, oy+qrPx+10, 10, ColPhosphor)
		}
	}

	if d.Locked {
		rl.DrawRectangle(0, 0, int32(screenW), int32(screenH), rl.NewColor(8, 12, 11, 248))
		box := rl.NewRectangle(float32(screenW)/2-210, float32(screenH)/2-70, 420, 140)
		drawBevelBox(box, ColPanel, ColAmber, ColBorderLo)
		rl.DrawText("RETIC-DE // SCREEN COVERED", int32(box.X)+16, int32(box.Y)+16, 14, ColAmber)
		rl.DrawText("Operator: "+callsign, int32(box.X)+16, int32(box.Y)+44, 13, ColPhosphor)
		rl.DrawText(time.Now().Format("Mon 2 Jan  15:04"), int32(box.X)+16, int32(box.Y)+66, 13, ColPhosphor)
		rl.DrawText("Press Enter or F12 to return (this is not a lock)", int32(box.X)+16, int32(box.Y)+104, 11, ColDim)
		if rl.IsKeyPressed(rl.KeyEnter) {
			d.Locked = false
			d.playChirp()
		}
	}

	if d.HelpOverlayOpen {
		helpRows := [][2]string{
			{"Ctrl+K / F9", "Command palette"},
			{"F1", "This help"},
			{"F2", "CRT scanlines on/off"},
			{"F3", "Cycle theme (green, amber, mono)"},
			{"F4", "Reset to the default layout"},
			{"F5", "Refresh telemetry and topology"},
			{"F6", "Next wallpaper"},
			{"F12", "Cover the screen (Enter returns)"},
			{"Tab / Enter / Esc", "Next field / submit / close"},
			{"", ""},
			{"--kiosk", "Start without window decorations"},
			{"--check", "Check config and bridge, then exit"},
			{"--log <path>", "Write the debug log there"},
		}
		const rowH = 19
		hBox := rl.NewRectangle(float32(screenW)/2-240, 0, 480, float32(64+len(helpRows)*rowH+26))
		hBox.Y = float32(screenH)/2 - hBox.Height/2
		drawBevelBox(hBox, ColPanel, ColAmber, ColBorderLo)
		rl.DrawText("RETIC-DE // KEYS & FLAGS", int32(hBox.X)+18, int32(hBox.Y)+14, 14, ColAmber)
		rl.DrawLine(int32(hBox.X)+18, int32(hBox.Y)+38, int32(hBox.X+hBox.Width)-18, int32(hBox.Y)+38, ColDim)
		keyX := int32(hBox.X) + 18
		descX := int32(hBox.X) + 178
		for i, row := range helpRows {
			ry := int32(hBox.Y) + 50 + int32(i*rowH)
			if row[0] == "" {
				continue
			}
			keyCol := ColAmber
			if strings.HasPrefix(row[0], "--") {
				keyCol = ColPhosphor
			}
			rl.DrawText(row[0], keyX, ry, 12, keyCol)
			rl.DrawText(fitTextToWidth(row[1], 12, hBox.Width-178-18), descX, ry, 12, ColPhosphor)
		}
		rl.DrawText("F1 or Esc to close", int32(hBox.X)+18, int32(hBox.Y+hBox.Height)-22, 11, ColDim)
		if rl.IsKeyPressed(rl.KeyEscape) {
			d.HelpOverlayOpen = false
		}
	}

	if d.PaletteOpen {
		pBox := rl.NewRectangle(float32(screenW)/2-230, float32(screenH)/2-155, 460, 310)
		drawBevelBox(pBox, ColPanel, ColAmber, ColBorderLo)
		rl.DrawText("RETIC-DE // COMMAND PALETTE [Ctrl+K / F9]", int32(pBox.X)+14, int32(pBox.Y)+10, 13, ColAmber)
		qRect := rl.NewRectangle(pBox.X+14, pBox.Y+32, pBox.Width-28, 22)
		drawBevelBox(qRect, ColBg, ColPhosphor, ColBorderLo)
		rl.DrawText(fitTextToWidth("> "+d.PaletteQuery+"_", 13, qRect.Width-12), int32(qRect.X)+6, int32(qRect.Y)+4, 13, ColPhosphor)
		readLineInput(&d.PaletteQuery, 48)
		items := d.filteredPaletteEntries()
		if d.PaletteSel >= len(items) {
			d.PaletteSel = 0
		}
		if rl.IsKeyPressed(rl.KeyDown) && len(items) > 0 {
			d.PaletteSel = (d.PaletteSel + 1) % len(items)
		}
		if rl.IsKeyPressed(rl.KeyUp) && len(items) > 0 {
			d.PaletteSel = (d.PaletteSel - 1 + len(items)) % len(items)
		}
		py := int32(pBox.Y) + 64
		maxShow := 11
		startP := 0
		if d.PaletteSel >= maxShow {
			startP = d.PaletteSel - maxShow + 1
		}
		for idx := startP; idx < len(items) && idx < startP+maxShow; idx++ {
			it := items[idx]
			rowR := rl.NewRectangle(pBox.X+14, float32(py), pBox.Width-28, 19)
			col := ColPhosphor
			pref := "  "
			if idx == d.PaletteSel {
				rl.DrawRectangleRec(rowR, ColTitleAct)
				col = ColAmber
				pref = "> "
			}
			rl.DrawText(fitTextToWidth(pref+it.Label, 12, rowR.Width-110), int32(rowR.X)+4, py+3, 12, col)
			rl.DrawText(fitTextToWidth(it.Hint, 10, 100), int32(rowR.X+rowR.Width)-104, py+4, 10, ColDim)
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rowR) {
				d.PaletteOpen = false
				it.Run(d, screenW, screenH)
				d.playChirp()
			}
			py += 20
		}
		if rl.IsKeyPressed(rl.KeyEnter) && len(items) > 0 {
			chosen := items[d.PaletteSel]
			d.PaletteOpen = false
			chosen.Run(d, screenW, screenH)
			d.playChirp()
		}
		if rl.IsKeyPressed(rl.KeyEscape) {
			d.PaletteOpen = false
		}
	}

	// Optional CRT Scanline Pass
	if d.Scanlines {
		for y := int32(0); y < int32(screenH); y += 3 {
			rl.DrawLine(0, y, int32(screenW), y, rl.NewColor(0, 0, 0, 55))
		}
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

func parseMicronHexColor(code string, fallback rl.Color) rl.Color {
	if len(code) != 3 {
		return fallback
	}
	hexNib := func(b byte) (uint8, bool) {
		switch {
		case b >= '0' && b <= '9':
			return (b - '0') * 17, true
		case b >= 'a' && b <= 'f':
			return (b - 'a' + 10) * 17, true
		case b >= 'A' && b <= 'F':
			return (b - 'A' + 10) * 17, true
		default:
			return 0, false
		}
	}
	r, ok1 := hexNib(code[0])
	g, ok2 := hexNib(code[1])
	b, ok3 := hexNib(code[2])
	if !ok1 || !ok2 || !ok3 {
		return fallback
	}
	return rl.NewColor(r, g, b, 255)
}

func drawMicronFormattedLine(raw string, x, y int32, maxWidth float32, defaultCol rl.Color) {
	cleanRaw := sanitizeArtForRaylib(raw)
	trimmed := strings.TrimSpace(cleanRaw)
	if trimmed == "---" || trimmed == "===" || strings.HasPrefix(trimmed, "====") || strings.HasPrefix(trimmed, "----") || strings.HasPrefix(trimmed, "____") {
		rl.DrawLine(x, y+6, x+int32(maxWidth)-4, y+6, ColDim)
		return
	}

	indent := int32(0)
	fontSize := int32(12)
	baseCol := defaultCol
	text := cleanRaw
	centered := false

	if strings.HasPrefix(trimmed, "`=") {
		centered = true
		text = strings.TrimPrefix(strings.TrimSpace(text), "`=")
	}

	switch {
	case strings.HasPrefix(strings.TrimSpace(text), ">>> "):
		text = strings.TrimPrefix(strings.TrimSpace(text), ">>> ")
		fontSize = 13
		baseCol = ColAmber
	case strings.HasPrefix(strings.TrimSpace(text), ">> "):
		text = strings.TrimPrefix(strings.TrimSpace(text), ">> ")
		indent = 8
		baseCol = ColAmber
	case strings.HasPrefix(strings.TrimSpace(text), "> "):
		text = strings.TrimPrefix(strings.TrimSpace(text), "> ")
		indent = 14
		baseCol = ColPhosphor
	}

	// Strip Micron link label brackets `[Label]:/path` -> `Label :/path` for cleaner reading
	if idx := strings.Index(text, "]:/"); idx > 0 {
		openB := strings.LastIndex(text[:idx], "[")
		if openB >= 0 {
			lbl := text[openB+1 : idx]
			rest := text[idx+1:]
			text = text[:openB] + lbl + " " + rest
		}
	}

	type styledSeg struct {
		txt string
		col rl.Color
		bg  *rl.Color
		bld bool
	}

	var segs []styledSeg
	curCol := baseCol
	var curBg *rl.Color
	bold := false
	var seg strings.Builder

	flush := func() {
		if seg.Len() == 0 {
			return
		}
		var bgCopy *rl.Color
		if curBg != nil {
			c := *curBg
			bgCopy = &c
		}
		segs = append(segs, styledSeg{
			txt: seg.String(),
			col: curCol,
			bg:  bgCopy,
			bld: bold,
		})
		seg.Reset()
	}

	for i := 0; i < len(text); i++ {
		if text[i] == '`' {
			// Foreground `Fxxx`
			if i+5 < len(text) && (text[i+1] == 'F' || text[i+1] == 'f') && text[i+5] == '`' {
				flush()
				curCol = parseMicronHexColor(text[i+2:i+5], ColAmber)
				i += 5
				continue
			}
			// Background `Bxxx`
			if i+5 < len(text) && (text[i+1] == 'B' || text[i+1] == 'b') && text[i+5] == '`' {
				flush()
				bgc := parseMicronHexColor(text[i+2:i+5], ColTitleAct)
				curBg = &bgc
				i += 5
				continue
			}
			// Reset foreground/color `f` or `c`
			if i+2 < len(text) && (text[i+1] == 'f' || text[i+1] == 'F' || text[i+1] == 'c' || text[i+1] == 'C') && text[i+2] == '`' {
				flush()
				curCol = baseCol
				curBg = nil
				bold = false
				i += 2
				continue
			}
			// Bold/accent toggle `!`
			if i+1 < len(text) && text[i+1] == '!' {
				flush()
				bold = !bold
				if bold {
					curCol = ColAmber
				} else {
					curCol = baseCol
				}
				i++
				continue
			}
		}
		seg.WriteByte(text[i])
	}
	flush()

	totalW := int32(0)
	for _, s := range segs {
		totalW += rl.MeasureText(s.txt, fontSize)
	}

	curX := float32(x + indent)
	if centered && float32(totalW) < maxWidth {
		curX = float32(x) + (maxWidth-float32(totalW))*0.5
	}
	limitX := float32(x) + maxWidth

	for _, s := range segs {
		avail := limitX - curX
		if avail <= 8 {
			break
		}
		piece := fitTextToWidth(s.txt, fontSize, avail)
		if piece != "" {
			pw := rl.MeasureText(piece, fontSize)
			if s.bg != nil {
				rl.DrawRectangle(int32(curX)-1, y-1, pw+2, fontSize+2, *s.bg)
			}
			rl.DrawText(piece, int32(curX), y, fontSize, s.col)
			if s.bld {
				rl.DrawText(piece, int32(curX)+1, y, fontSize, s.col)
			}
			curX += float32(pw)
		}
	}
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

	case PanelLXMF:
		innerW := p.Rect.Width - 20
		if innerW < 120 {
			innerW = 120
		}
		bGap := float32(4)
		bUnit := (innerW - 6*bGap) / 7
		if bUnit > 66 {
			bUnit = 66
		}
		inboxBtn := rl.NewRectangle(float32(x), float32(y), bUnit, 20)
		compBtn := rl.NewRectangle(float32(x)+(bUnit+bGap), float32(y), bUnit, 20)
		propBtn := rl.NewRectangle(float32(x)+2*(bUnit+bGap), float32(y), bUnit, 20)
		syncBtn := rl.NewRectangle(float32(x)+3*(bUnit+bGap), float32(y), bUnit, 20)
		uriBtn := rl.NewRectangle(float32(x)+4*(bUnit+bGap), float32(y), bUnit, 20)
		retBtn := rl.NewRectangle(float32(x)+5*(bUnit+bGap), float32(y), bUnit, 20)
		delMsgBtn := rl.NewRectangle(float32(x)+6*(bUnit+bGap), float32(y), bUnit, 20)
		drawBevelBox(inboxBtn, ColBg, ternaryCol(!d.ComposeMode && !d.PropEditMode, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(compBtn, ColBg, ternaryCol(d.ComposeMode && !d.PropEditMode, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(propBtn, ColBg, ternaryCol(d.PropEditMode, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(syncBtn, ColTitleAct, ColPhosphor, ColBorderLo)
		drawBevelBox(uriBtn, ColBg, ColAmber, ColBorderLo)
		drawBevelBox(retBtn, ColBg, ternaryCol(d.OutboxCount > 0, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(delMsgBtn, ColBg, ColAlert, ColBorderLo)
		retLbl := "RETRY"
		if d.OutboxCount > 0 {
			retLbl = fmt.Sprintf("Q(%d)", d.OutboxCount)
		}
		drawCenteredLabel(inboxBtn, "INBOX", int32(inboxBtn.Y)+5, 10, ColPhosphor)
		drawCenteredLabel(compBtn, "COMPOSE", int32(compBtn.Y)+5, 10, ColAmber)
		drawCenteredLabel(propBtn, "PROP", int32(propBtn.Y)+5, 10, ColAmber)
		drawCenteredLabel(syncBtn, "SYNC", int32(syncBtn.Y)+5, 10, ColPhosphor)
		drawCenteredLabel(uriBtn, "URI", int32(uriBtn.Y)+5, 10, ColAmber)
		drawCenteredLabel(retBtn, retLbl, int32(retBtn.Y)+5, 10, ternaryCol(d.OutboxCount > 0, ColAmber, ColDim))
		drawCenteredLabel(delMsgBtn, "DEL", int32(delMsgBtn.Y)+5, 10, ColAlert)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			switch {
			case rl.CheckCollisionPointRec(mouse, inboxBtn):
				d.ComposeMode = false
				d.PropEditMode = false
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, compBtn):
				d.ComposeMode = true
				d.PropEditMode = false
				d.Focused = PanelLXMF
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, propBtn):
				d.PropEditMode = !d.PropEditMode
				d.Focused = PanelLXMF
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, syncBtn):
				d.syncPropagationNodeAsync()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, uriBtn):
				d.exportSelectedLXMFURI()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, retBtn):
				d.retryOutboxAsync()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, delMsgBtn):
				d.deleteSelectedLXMFMessage()
				d.playChirp()
			}
		}
		y += 26

		if d.PropEditMode {
			peerW := float32(60)
			propBoxW := innerW - peerW - 6
			if propBoxW < 90 {
				propBoxW = 90
			}
			rProp := rl.NewRectangle(float32(x), float32(y), propBoxW, 22)
			rPropPeer := rl.NewRectangle(float32(x)+propBoxW+6, float32(y), peerW, 22)
			drawBevelBox(rProp, ColBg, ColAmber, ColBorderLo)
			drawBevelBox(rPropPeer, ColTitleAct, ColPhosphor, ColBorderLo)
			rl.DrawText(fitTextToWidth("PROP NODE: "+d.PropagationNode+"_", 12, propBoxW-10), int32(rProp.X)+6, int32(rProp.Y)+4, 12, ColPhosphor)
			drawCenteredLabel(rPropPeer, "PEER", int32(rPropPeer.Y)+5, 11, ColPhosphor)
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rPropPeer) {
				d.cyclePropagationNodeFromAnnounces()
				d.playChirp()
			}
			if d.Focused == PanelLXMF {
				readLineInput(&d.PropagationNode, 64)
				if rl.IsKeyPressed(rl.KeyEnter) {
					d.saveConfig()
					d.syncPropagationNodeAsync()
					d.PropEditMode = false
					d.playChirp()
				}
			}
			y += 28
			rl.DrawText(fitTextToWidth("Click PEER to cycle discovered propagation nodes, or paste hash + ENTER.", 11, innerW), x, y, 11, ColDim)
			y += 18
			if d.ComposeNote != "" && y < maxY {
				rl.DrawText(fitTextToWidth(d.ComposeNote, 12, innerW), x, y, 12, ColAmber)
			}
		} else if !d.ComposeMode {
			clrW := float32(46)
			fltW := innerW - clrW - 6
			if fltW < 80 {
				fltW = 80
			}
			rFlt := rl.NewRectangle(float32(x), float32(y), fltW, 19)
			rClr := rl.NewRectangle(float32(x)+fltW+6, float32(y), clrW, 19)
			drawBevelBox(rFlt, ColBg, ternaryCol(d.MsgFilterActive, ColAmber, ColDim), ColBorderLo)
			drawBevelBox(rClr, ColBg, ColDim, ColBorderLo)
			cursorM := ""
			if d.MsgFilterActive && d.Focused == PanelLXMF {
				cursorM = "_"
			}
			rl.DrawText(fitTextToWidth("FILTER: "+d.MsgFilter+cursorM, 11, fltW-8), int32(rFlt.X)+5, int32(rFlt.Y)+3, 11, ColAmber)
			drawCenteredLabel(rClr, "CLR", int32(rClr.Y)+3, 11, ColDim)
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
				if rl.CheckCollisionPointRec(mouse, rFlt) {
					d.MsgFilterActive = true
					d.Focused = PanelLXMF
				} else if rl.CheckCollisionPointRec(mouse, rClr) {
					d.MsgFilter = ""
					d.MsgFilterActive = false
					p.ScrollOffset = 0
					d.playChirp()
				} else {
					d.MsgFilterActive = false
				}
			}
			if d.Focused == PanelLXMF && d.MsgFilterActive {
				readLineInput(&d.MsgFilter, 48)
			} else if d.Focused == PanelLXMF && rl.IsKeyPressed(rl.KeyDelete) {
				d.deleteSelectedLXMFMessage()
				d.playChirp()
			}
			y += 24

			var filteredIdx []int
			qMsg := strings.ToLower(strings.TrimSpace(d.MsgFilter))
			for i, m := range messages {
				if qMsg == "" {
					filteredIdx = append(filteredIdx, i)
					continue
				}
				alias := strings.ToLower(d.resolveContactAlias(m.DestHash))
				if strings.Contains(strings.ToLower(m.From), qMsg) ||
					strings.Contains(strings.ToLower(m.DestHash), qMsg) ||
					strings.Contains(alias, qMsg) ||
					strings.Contains(strings.ToLower(m.Subject), qMsg) ||
					strings.Contains(strings.ToLower(m.Body), qMsg) {
					filteredIdx = append(filteredIdx, i)
				}
			}

			startIdx := p.ScrollOffset
			if startIdx >= len(filteredIdx) {
				startIdx = 0
				p.ScrollOffset = 0
			}
			if selectedMsg < 0 && len(messages) > 0 {
				selectedMsg = 0
			}
			if len(messages) == 0 && y < maxY-20 {
				rl.DrawText(fitTextToWidth("Inbox empty. Messages received over the mesh will appear here.", 12, innerW), x, y, 12, ColDim)
			}
			for fi := startIdx; fi < len(filteredIdx); fi++ {
				i := filteredIdx[fi]
				m := messages[i]
				if y >= maxY-64 {
					break
				}
				prefix := "  "
				col := ColDim
				if i == selectedMsg {
					prefix = "> "
					col = ColPhosphor
				}
				senderLabel := m.From
				if alias := d.resolveContactAlias(m.DestHash); alias != "" && !strings.HasPrefix(m.From, "OUT ->") {
					senderLabel = alias
				} else if alias := d.resolveContactAlias(m.From); alias != "" {
					senderLabel = alias
				}
				stateBadge := ""
				if m.DeliveryState != "" {
					stateBadge = " [" + m.DeliveryState + "]"
				}
				hdr := fmt.Sprintf("%s[%s] %s :: %s%s", prefix, m.Timestamp, senderLabel, m.Subject, stateBadge)
				rl.DrawText(fitTextToWidth(hdr, 12, innerW), x, y, 12, col)
				if rl.IsMouseButtonPressed(rl.MouseLeftButton) &&
					rl.CheckCollisionPointRec(mouse, rl.NewRectangle(float32(x), float32(y), innerW, 16)) {
					d.mu.Lock()
					d.SelectedMsg = i
					d.mu.Unlock()
					d.log.Logf("DEBUG", "selected LXMF message #%d (%s)", i, m.Subject)
					d.playChirp()
				}
				y += 18
			}
			if y+36 < maxY && selectedMsg >= 0 && selectedMsg < len(messages) {
				rl.DrawLine(x, y+4, x+int32(innerW)-2, y+4, ColDim)
				y += 12
				msg := messages[selectedMsg]
				msgSender := msg.From
				if alias := d.resolveContactAlias(msg.DestHash); alias != "" && !strings.HasPrefix(msg.From, "OUT ->") {
					msgSender = alias
				} else if alias := d.resolveContactAlias(msg.From); alias != "" {
					msgSender = alias
				}
				verTag := "UNVERIFIED"
				if msg.Verified {
					verTag = "ED25519 VERIFIED"
				}
				if msg.DeliveryState != "" {
					verTag += " | " + msg.DeliveryState
				}
				destLine := "DEST HASH: " + msg.DestHash + " [" + verTag + "]"
				rReplyVox := rl.NewRectangle(float32(x)+innerW-68, float32(y)-2, 68, 16)
				rQuickDm := rl.NewRectangle(float32(x)+innerW-114, float32(y)-2, 42, 16)
				drawBevelBox(rQuickDm, ColTitleAct, ColPhosphor, ColBorderLo)
				drawBevelBox(rReplyVox, ColTitleAct, ColAmber, ColBorderLo)
				drawCenteredLabel(rQuickDm, "DM", int32(rQuickDm.Y)+3, 10, ColPhosphor)
				drawCenteredLabel(rReplyVox, "REPLY VOX", int32(rReplyVox.Y)+3, 10, ColAmber)
				rl.DrawText(fitTextToWidth(destLine, 11, innerW-120), x, y, 11, ColAmber)
				if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
					if rl.CheckCollisionPointRec(mouse, rQuickDm) {
						d.openDirectMessageWithContact(msg.DestHash, msgSender)
						d.playChirp()
					} else if rl.CheckCollisionPointRec(mouse, rReplyVox) {
						d.openPanelByID(PanelTransfer)
						d.recordAndSendVoiceAsync(msg.DestHash, msgSender)
						d.playChirp()
					}
				}
				y += 16
				if y < maxY {
					bodyDisp := strings.TrimSpace(msg.Body)
					if bodyDisp == "" {
						bodyDisp = "(empty dispatch)"
					}
					for _, wln := range wrapTextToWidth(bodyDisp, 13, innerW) {
						if y >= maxY-22 {
							break
						}
						rl.DrawText(wln, x, y, 13, ColPhosphor)
						y += 16
					}
					y += 2
				}
				if cardIdx := strings.Index(msg.Body, "retic-de://"); cardIdx != -1 && y+22 < maxY {
					cardRaw := strings.Fields(msg.Body[cardIdx+len("retic-de://"):])[0]
					if atIdx := strings.IndexByte(cardRaw, '@'); atIdx > 0 && atIdx+1 < len(cardRaw) {
						cAlias := cardRaw[:atIdx]
						cHash := extractHexHash(cardRaw[atIdx+1:])
						if cHash != "" {
							rAddCard := rl.NewRectangle(float32(x), float32(y), 164, 20)
							drawBevelBox(rAddCard, ColTitleAct, ColAmber, ColBorderLo)
							rl.DrawText(fitTextToWidth("+ADD CARD: "+cAlias, 10, 154), int32(rAddCard.X)+8, int32(rAddCard.Y)+5, 10, ColAmber)
							if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rAddCard) {
								d.upsertContact(cAlias, cHash, "shared via LXMF card")
								d.ComposeNote = "ADDED CONTACT: " + cAlias
								d.playChirp()
							}
							y += 24
						}
					}
				}
				att := strings.TrimSpace(msg.AttachmentPath)
				lowerAtt := strings.ToLower(att)
				if att != "" && (strings.HasSuffix(lowerAtt, ".ogg") || strings.HasSuffix(lowerAtt, ".opus") || strings.HasSuffix(lowerAtt, ".wav")) && y+24 < maxY {
					rPlayV := rl.NewRectangle(float32(x), float32(y), 146, 22)
					drawBevelBox(rPlayV, ColTitleAct, ColAmber, ColBorderLo)
					drawCenteredLabel(rPlayV, "PLAY VOICE MEMO", int32(rPlayV.Y)+5, 11, ColAmber)
					if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rPlayV) {
						playAudioFileAsync(att)
						d.playChirp()
					}
					y += 26
				}
				if att != "" && (strings.HasSuffix(lowerAtt, ".png") || strings.HasSuffix(lowerAtt, ".jpg") || strings.HasSuffix(lowerAtt, ".jpeg")) {
					if att != d.MsgPreviewPath {
						if d.MsgPreviewTex.ID > 0 {
							rl.UnloadTexture(d.MsgPreviewTex)
							d.MsgPreviewTex = rl.Texture2D{}
						}
						tex := rl.LoadTexture(att)
						if tex.ID > 0 {
							d.MsgPreviewTex = tex
						}
						d.MsgPreviewPath = att
					}
					availH := maxY - y - 4
					if d.MsgPreviewTex.ID > 0 && availH > 28 && d.MsgPreviewTex.Width > 0 && d.MsgPreviewTex.Height > 0 {
						scaleW := innerW / float32(d.MsgPreviewTex.Width)
						scaleH := float32(availH) / float32(d.MsgPreviewTex.Height)
						scale := scaleW
						if scaleH < scale {
							scale = scaleH
						}
						drawW := float32(d.MsgPreviewTex.Width) * scale
						drawH := float32(d.MsgPreviewTex.Height) * scale
						prevRect := rl.NewRectangle(float32(x), float32(y), drawW, drawH)
						rl.DrawTexturePro(
							d.MsgPreviewTex,
							rl.NewRectangle(0, 0, float32(d.MsgPreviewTex.Width), float32(d.MsgPreviewTex.Height)),
							prevRect,
							rl.NewVector2(0, 0),
							0,
							rl.White,
						)
						rl.DrawRectangleLinesEx(prevRect, 1, ColBorderHi)
					}
				}
			}
		} else {
			fieldW := innerW
			rTo := rl.NewRectangle(float32(x), float32(y), fieldW, 20)
			rSubj := rl.NewRectangle(float32(x), float32(y+26), fieldW, 20)
			rBody := rl.NewRectangle(float32(x), float32(y+52), fieldW, 22)
			rSend := rl.NewRectangle(float32(x), float32(y+82), 120, 22)

			drawBevelBox(rTo, ColBg, ternaryCol(d.ComposeField == 1, ColAmber, ColDim), ColBorderLo)
			drawBevelBox(rSubj, ColBg, ternaryCol(d.ComposeField == 2, ColAmber, ColDim), ColBorderLo)
			drawBevelBox(rBody, ColBg, ternaryCol(d.ComposeField == 3, ColAmber, ColDim), ColBorderLo)
			drawBevelBox(rSend, ColTitleAct, ColPhosphor, ColBorderLo)

			rl.DrawText(fitTextToWidth("TO: "+d.ComposeTo, 12, fieldW-12), int32(rTo.X)+6, int32(rTo.Y)+3, 12, ColPhosphor)
			rl.DrawText(fitTextToWidth("SUBJ: "+d.ComposeSubj, 12, fieldW-12), int32(rSubj.X)+6, int32(rSubj.Y)+3, 12, ColPhosphor)
			rl.DrawText(fitTextToWidth("MSG: "+d.ComposeBody, 12, fieldW-12), int32(rBody.X)+6, int32(rBody.Y)+4, 12, ColAmber)
			rl.DrawText(fitTextToWidth("[SEND LXMF]", 12, rSend.Width-12), int32(rSend.X)+14, int32(rSend.Y)+4, 12, ColPhosphor)

			rTmpl := rl.NewRectangle(float32(x)+126, float32(y+82), 54, 22)
			bcnLbl := "BCN:OFF"
			if d.BeaconIntervalMin > 0 {
				bcnLbl = fmt.Sprintf("BCN:%dm", d.BeaconIntervalMin)
			}
			rBcn := rl.NewRectangle(float32(x)+185, float32(y+82), 64, 22)
			drawBevelBox(rTmpl, ColBg, ColAmber, ColBorderLo)
			drawBevelBox(rBcn, ColBg, ternaryCol(d.BeaconIntervalMin > 0, ColPhosphor, ColDim), ColBorderLo)
			drawCenteredLabel(rTmpl, "TMPL", int32(rTmpl.Y)+5, 11, ColAmber)
			drawCenteredLabel(rBcn, bcnLbl, int32(rBcn.Y)+5, 11, ColPhosphor)
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
				if rl.CheckCollisionPointRec(mouse, rTmpl) {
					d.insertNextCannedTemplate()
					d.playChirp()
				} else if rl.CheckCollisionPointRec(mouse, rBcn) {
					d.cycleAutoBeaconInterval()
					d.playChirp()
				}
			}

			rViaProp := rl.NewRectangle(float32(x)+254, float32(y+82), 68, 22)
			viaCol := ColDim
			if d.ViaProp {
				viaCol = ColAmber
			}
			drawBevelBox(rViaProp, ColBg, viaCol, ColBorderLo)
			drawCenteredLabel(rViaProp, "VIA PROP", int32(rViaProp.Y)+6, 10, viaCol)
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rViaProp) {
				d.ViaProp = !d.ViaProp
				d.playChirp()
			}

			payloadBytes := len(d.ComposeSubj) + len(d.ComposeBody)
			pktTag := fmt.Sprintf("%dB [1-PKT]", payloadBytes)
			pktCol := ColPhosphor
			if payloadBytes > 270 {
				pktTag = fmt.Sprintf("%dB [LINK]", payloadBytes)
				pktCol = ColAmber
			}
			rl.DrawText(fitTextToWidth(pktTag, 11, fieldW-330), int32(rViaProp.X)+74, int32(rSend.Y)+5, 11, pktCol)

			if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
				switch {
				case rl.CheckCollisionPointRec(mouse, rTo):
					d.ComposeField = 1
				case rl.CheckCollisionPointRec(mouse, rSubj):
					d.ComposeField = 2
				case rl.CheckCollisionPointRec(mouse, rBody):
					d.ComposeField = 3
				case rl.CheckCollisionPointRec(mouse, rSend):
					d.sendLXMFDispatch()
					d.playChirp()
				}
			}

			if d.Focused == PanelLXMF {
				if rl.IsKeyPressed(rl.KeyTab) {
					d.ComposeField = (d.ComposeField % 3) + 1
				}
				switch d.ComposeField {
				case 1:
					readLineInput(&d.ComposeTo, 64)
				case 2:
					readLineInput(&d.ComposeSubj, 80)
				case 3:
					readLineInput(&d.ComposeBody, 240)
				}
				if rl.IsKeyPressed(rl.KeyEnter) {
					d.sendLXMFDispatch()
					d.playChirp()
				}
			}

			if d.ComposeNote != "" && y+114 < maxY {
				rl.DrawText(fitTextToWidth(d.ComposeNote, 12, innerW), x, y+112, 12, ColAmber)
			}
		}

	case PanelMicron:
		innerW := p.Rect.Width - 20
		if innerW < 150 {
			innerW = 150
		}
		hostW := float32(60)
		fetchW := float32(50)
		peerW := float32(44)
		pathW := float32(94)
		destW := innerW - pathW - peerW - fetchW - hostW - 16
		if destW < 64 {
			destW = 64
			pathW = innerW - destW - peerW - fetchW - hostW - 16
			if pathW < 52 {
				pathW = 52
			}
		}

		rDest := rl.NewRectangle(float32(x), float32(y), destW, 20)
		rPath := rl.NewRectangle(float32(x)+destW+4, float32(y), pathW, 20)
		rPeer := rl.NewRectangle(float32(x)+destW+pathW+8, float32(y), peerW, 20)
		rFetch := rl.NewRectangle(float32(x)+destW+pathW+peerW+12, float32(y), fetchW, 20)
		rHost := rl.NewRectangle(float32(x)+destW+pathW+peerW+fetchW+16, float32(y), hostW, 20)

		hostCol := ColDim
		hostLbl := "HOST:OFF"
		if d.MicronHostEnabled {
			hostCol = ColPhosphor
			hostLbl = "HOST:ON"
		}
		drawBevelBox(rDest, ColBg, ternaryCol(d.MicronField == 1, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rPath, ColBg, ternaryCol(d.MicronField == 2, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rPeer, ColBg, ColAmber, ColBorderLo)
		drawBevelBox(rFetch, ColTitleAct, ColPhosphor, ColBorderLo)
		drawBevelBox(rHost, ColBg, hostCol, ColBorderLo)

		dispDest := d.MicronDest
		if alias := d.resolveContactAlias(d.MicronDest); alias != "" {
			dispDest = alias
		}
		rl.DrawText(fitTextToWidth("N:"+dispDest, 11, destW-8), int32(rDest.X)+4, int32(rDest.Y)+3, 11, ColPhosphor)
		rl.DrawText(fitTextToWidth(d.MicronPath, 11, pathW-8), int32(rPath.X)+4, int32(rPath.Y)+3, 11, ColAmber)
		rl.DrawText(fitTextToWidth("PEER", 11, peerW-4), int32(rPeer.X)+8, int32(rPeer.Y)+4, 11, ColAmber)
		drawCenteredLabel(rFetch, "FETCH", int32(rFetch.Y)+4, 11, ColPhosphor)
		drawCenteredLabel(rHost, hostLbl, int32(rHost.Y)+5, 10, hostCol)

		// Second navigation bar: [BACK] [FWD] [HOME] [+BM] [-BM] [BM(N)] + bookmark path readout
		navY := float32(y) + 23
		backW := float32(38)
		fwdW := float32(32)
		homeW := float32(38)
		addBmW := float32(32)
		delBmW := float32(32)
		cycleBmW := float32(48)
		srcBtnW := float32(36)
		rBack := rl.NewRectangle(float32(x), navY, backW, 18)
		rFwd := rl.NewRectangle(float32(x)+backW+3, navY, fwdW, 18)
		rHome := rl.NewRectangle(float32(x)+backW+fwdW+6, navY, homeW, 18)
		rAddBm := rl.NewRectangle(float32(x)+backW+fwdW+homeW+9, navY, addBmW, 18)
		rDelBm := rl.NewRectangle(float32(x)+backW+fwdW+homeW+addBmW+12, navY, delBmW, 18)
		rCycleBm := rl.NewRectangle(float32(x)+backW+fwdW+homeW+addBmW+delBmW+15, navY, cycleBmW, 18)
		rRawSrc := rl.NewRectangle(float32(x)+backW+fwdW+homeW+addBmW+delBmW+cycleBmW+18, navY, srcBtnW, 18)
		canBack := len(d.MicronHistory) >= 2
		canFwd := len(d.MicronForward) > 0
		drawBevelBox(rBack, ColBg, ternaryCol(canBack, ColPhosphor, ColDim), ColBorderLo)
		drawBevelBox(rFwd, ColBg, ternaryCol(canFwd, ColPhosphor, ColDim), ColBorderLo)
		drawBevelBox(rHome, ColBg, ColPhosphor, ColBorderLo)
		drawBevelBox(rAddBm, ColBg, ColAmber, ColBorderLo)
		drawBevelBox(rDelBm, ColBg, ColAlert, ColBorderLo)
		drawBevelBox(rCycleBm, ColTitleAct, ColPhosphor, ColBorderLo)
		drawCenteredLabel(rBack, "BACK", int32(rBack.Y)+4, 10, ternaryCol(canBack, ColPhosphor, ColDim))
		drawCenteredLabel(rFwd, "FWD", int32(rFwd.Y)+4, 10, ternaryCol(canFwd, ColPhosphor, ColDim))
		drawCenteredLabel(rHome, "HOME", int32(rHome.Y)+4, 10, ColPhosphor)
		drawCenteredLabel(rAddBm, "+BM", int32(rAddBm.Y)+4, 10, ColAmber)
		drawCenteredLabel(rDelBm, "-BM", int32(rDelBm.Y)+4, 10, ColAlert)
		drawCenteredLabel(rCycleBm, fmt.Sprintf("BM(%d)", len(d.MicronBookmarks)), int32(rCycleBm.Y)+4, 10, ColPhosphor)
		drawBevelBox(rRawSrc, ColBg, ternaryCol(d.MicronRawMode, ColAmber, ColDim), ColBorderLo)
		drawCenteredLabel(rRawSrc, "SRC", int32(rRawSrc.Y)+4, 10, ternaryCol(d.MicronRawMode, ColAmber, ColDim))

		bmSummary := "Click +BM to save page"
		if len(d.MicronBookmarks) > 0 {
			curIdx := d.MicronBookmarkIx
			if curIdx < 0 || curIdx >= len(d.MicronBookmarks) {
				curIdx = 0
			}
			bmParts := strings.SplitN(d.MicronBookmarks[curIdx], "|", 2)
			if len(bmParts) == 2 {
				bmSummary = bmParts[1]
			}
		}
		bmInfoX := float32(x) + backW + fwdW + homeW + addBmW + delBmW + cycleBmW + srcBtnW + 22
		if float32(x)+innerW-bmInfoX > 24 {
			rl.DrawText(fitTextToWidth(bmSummary, 10, float32(x)+innerW-bmInfoX), int32(bmInfoX), int32(navY)+4, 10, ColDim)
		}

		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			switch {
			case rl.CheckCollisionPointRec(mouse, rDest):
				d.MicronField = 1
			case rl.CheckCollisionPointRec(mouse, rPath):
				d.MicronField = 2
			case rl.CheckCollisionPointRec(mouse, rPeer):
				d.cycleAnnouncePeerForMicron()
				p.ScrollOffset = 0
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rFetch):
				d.log.Logf("DEBUG", "Micron FETCH clicked dest=%q path=%q", d.MicronDest, d.MicronPath)
				p.ScrollOffset = 0
				d.fetchMicronPageAsync()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rHost):
				d.toggleMicronHostAsync()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rBack):
				p.ScrollOffset = 0
				d.goBackMicronAsync()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rFwd):
				p.ScrollOffset = 0
				d.goForwardMicronAsync()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rHome):
				p.ScrollOffset = 0
				d.goHomeMicronAsync()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rAddBm):
				d.bookmarkCurrentMicronPage()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rDelBm):
				d.removeCurrentMicronBookmark()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rCycleBm):
				p.ScrollOffset = 0
				d.cycleMicronBookmarkAsync()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rRawSrc):
				d.MicronRawMode = !d.MicronRawMode
				d.playChirp()
			default:
				if rl.CheckCollisionPointRec(mouse, p.Rect) {
					d.MicronField = 0
					d.MicronFormEditing = false
				}
			}
		}
		if d.Focused == PanelMicron {
			if rl.IsKeyPressed(rl.KeyEscape) {
				d.MicronField = 0
				d.MicronFormEditing = false
			}
			if rl.IsKeyPressed(rl.KeyTab) {
				d.MicronField = (d.MicronField % 2) + 1
			}
			if d.MicronField == 1 {
				readLineInput(&d.MicronDest, 64)
			} else if d.MicronField == 2 {
				readLineInput(&d.MicronPath, 96)
			} else if !d.MicronFormEditing && rl.IsKeyPressed(rl.KeyBackspace) {
				p.ScrollOffset = 0
				d.goBackMicronAsync()
				d.playChirp()
			}
			if rl.IsKeyPressed(rl.KeyEnter) {
				p.ScrollOffset = 0
				d.fetchMicronPageAsync()
				d.playChirp()
			}
		}
		y += 22

		d.mu.Lock()
		micronLines := append([]string(nil), d.MicronLines...)
		micronStatus := d.MicronStatus
		micronURL := d.MicronURL
		d.mu.Unlock()

		y += 24
		if y < maxY {
			urlLine := fmt.Sprintf("%s [%s]", micronURL, micronStatus)
			rl.DrawText(fitTextToWidth(urlLine, 11, innerW), x, y, 11, ColDim)
			y += 16
		}
		d.mu.Lock()
		fKeys := append([]string(nil), d.MicronFormKeys...)
		fIdx := d.MicronFormIdx
		fVal := ""
		fKey := ""
		if len(fKeys) > 0 {
			if fIdx < 0 || fIdx >= len(fKeys) {
				fIdx = 0
				d.MicronFormIdx = 0
			}
			fKey = fKeys[fIdx]
			fVal = d.MicronFormFields[fKey]
		}
		d.mu.Unlock()
		if len(fKeys) > 0 && y+22 < maxY {
			fCycleW := float32(46)
			fSubW := float32(54)
			fBoxW := innerW - fCycleW - fSubW - 8
			if fBoxW < 70 {
				fBoxW = 70
			}
			rFormBox := rl.NewRectangle(float32(x), float32(y), fBoxW, 19)
			rFormNext := rl.NewRectangle(float32(x)+fBoxW+4, float32(y), fCycleW, 19)
			rFormSub := rl.NewRectangle(float32(x)+fBoxW+fCycleW+8, float32(y), fSubW, 19)
			drawBevelBox(rFormBox, ColBg, ternaryCol(d.MicronFormEditing, ColAmber, ColDim), ColBorderLo)
			drawBevelBox(rFormNext, ColBg, ColAmber, ColBorderLo)
			drawBevelBox(rFormSub, ColTitleAct, ColPhosphor, ColBorderLo)
			curF := ""
			if d.MicronFormEditing && d.Focused == PanelMicron {
				curF = "_"
			}
			rl.DrawText(fitTextToWidth(fmt.Sprintf("FIELD %s: %s%s", fKey, fVal, curF), 10, fBoxW-8), int32(rFormBox.X)+5, int32(rFormBox.Y)+4, 10, ColAmber)
			drawCenteredLabel(rFormNext, fmt.Sprintf("FLD %d/%d", fIdx+1, len(fKeys)), int32(rFormNext.Y)+4, 10, ColAmber)
			drawCenteredLabel(rFormSub, "SUBMIT", int32(rFormSub.Y)+4, 10, ColPhosphor)
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
				switch {
				case rl.CheckCollisionPointRec(mouse, rFormBox):
					d.MicronFormEditing = true
					d.MicronField = 0
				case rl.CheckCollisionPointRec(mouse, rFormNext):
					d.mu.Lock()
					d.MicronFormIdx = (d.MicronFormIdx + 1) % len(fKeys)
					d.mu.Unlock()
					d.playChirp()
				case rl.CheckCollisionPointRec(mouse, rFormSub):
					p.ScrollOffset = 0
					d.fetchMicronPageWithFormAsync(true)
					d.playChirp()
				}
			}
			if d.Focused == PanelMicron && d.MicronFormEditing {
				curVal := fVal
				readLineInput(&curVal, 96)
				d.mu.Lock()
				d.MicronFormFields[fKey] = curVal
				d.mu.Unlock()
				if rl.IsKeyPressed(rl.KeyEnter) {
					p.ScrollOffset = 0
					d.fetchMicronPageWithFormAsync(true)
					d.playChirp()
				}
			}
			y += 22
		}
		startLine := p.ScrollOffset
		if startLine >= len(micronLines) {
			startLine = 0
			p.ScrollOffset = 0
		}
		for i := startLine; i < len(micronLines); i++ {
			line := micronLines[i]
			if y >= maxY {
				break
			}
			col := ColPhosphor
			linkIdx := strings.Index(line, ":/page/")
			if linkIdx == -1 {
				linkIdx = strings.Index(line, ":/")
			}
			if strings.HasPrefix(line, "  ->") || linkIdx != -1 {
				col = ColAmber
			}
			if d.MicronRawMode {
				rl.DrawText(fitTextToWidth(sanitizeArtForRaylib(line), 11, innerW), x, y, 11, ColDim)
			} else {
				drawMicronFormattedLine(line, x, y, innerW, col)
			}
			if linkIdx != -1 && rl.IsMouseButtonPressed(rl.MouseLeftButton) &&
				rl.CheckCollisionPointRec(mouse, rl.NewRectangle(float32(x), float32(y), innerW, 15)) {
				sub := strings.Fields(line[linkIdx+1:])[0]
				isFormLink := strings.Contains(sub, "*")
				sub = strings.TrimRight(sub, `]`+`"'`+`.,)*`+"`")
				if strings.HasPrefix(sub, "/") {
					d.MicronPath = sub
					p.ScrollOffset = 0
					d.fetchMicronPageWithFormAsync(isFormLink || len(d.MicronFormFields) > 0)
					d.playChirp()
				}
			}
			y += 16
		}

	case PanelRRC:
		innerW := p.Rect.Width - 20
		if innerW < 150 {
			innerW = 150
		}
		chW := float32(82)
		peerW := float32(52)
		destW := innerW - chW - peerW - 10
		if destW < 76 {
			destW = 76
			chW = innerW - destW - peerW - 10
			if chW < 54 {
				chW = 54
			}
		}
		rChan := rl.NewRectangle(float32(x), float32(y), chW, 20)
		rDest := rl.NewRectangle(float32(x)+chW+5, float32(y), destW, 20)
		rPeer := rl.NewRectangle(float32(x)+chW+destW+10, float32(y), peerW, 20)
		drawBevelBox(rChan, ColBg, ternaryCol(d.RRCField == 2, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rDest, ColBg, ternaryCol(d.RRCField == 3, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rPeer, ColTitleAct, ColPhosphor, ColBorderLo)

		dispTgt := d.RRCTarget
		if alias := d.resolveContactAlias(d.RRCTarget); alias != "" {
			dispTgt = alias
		}
		rl.DrawText(fitTextToWidth(d.RRCChannel, 11, chW-8), int32(rChan.X)+5, int32(rChan.Y)+3, 11, ColPhosphor)
		rl.DrawText(fitTextToWidth("TO:"+dispTgt, 11, destW-10), int32(rDest.X)+5, int32(rDest.Y)+3, 11, ColDim)
		rl.DrawText(fitTextToWidth("PEER", 11, peerW-6), int32(rPeer.X)+10, int32(rPeer.Y)+4, 11, ColPhosphor)

		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			switch {
			case rl.CheckCollisionPointRec(mouse, rChan):
				d.RRCField = 2
			case rl.CheckCollisionPointRec(mouse, rDest):
				d.RRCField = 3
			case rl.CheckCollisionPointRec(mouse, rPeer):
				d.cycleAnnouncePeerForRRC()
				d.playChirp()
			}
		}

		d.mu.Lock()
		rrcLines := append([]string(nil), d.RRCLines...)
		rrcNote := d.RRCNote
		d.mu.Unlock()

		if rrcNote != "" && y+24 < maxY {
			rl.DrawText(fitTextToWidth(rrcNote, 11, innerW), x, y+22, 11, ColAmber)
			y += 38
		} else {
			y += 24
		}

		inputY := int32(p.Rect.Y+p.Rect.Height) - 30
		maxVisible := int((inputY - 18 - y) / 18)
		if maxVisible < 1 {
			maxVisible = 1
		}
		startRRC := len(rrcLines) - maxVisible - p.ScrollOffset
		if startRRC < 0 {
			startRRC = 0
			if len(rrcLines) <= maxVisible {
				p.ScrollOffset = 0
			}
		}
		for i := startRRC; i < len(rrcLines); i++ {
			if y >= inputY-18 {
				break
			}
			rl.DrawText(fitTextToWidth(rrcLines[i], 13, innerW), x, y, 13, ColPhosphor)
			y += 18
		}
		if inputY > int32(p.Rect.Y)+48 {
			inputBox := rl.NewRectangle(float32(x), float32(inputY), innerW, 22)
			drawBevelBox(inputBox, ColBg, ternaryCol(d.RRCField == 1, ColAmber, ColDim), ColBorderLo)
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, inputBox) {
				d.RRCField = 1
			}
			rrcByteTag := fmt.Sprintf("[%dB]", len(d.RRCInput))
			rrcTagW := float32(rl.MeasureText(rrcByteTag, 11) + 10)
			rl.DrawText(fitTextToWidth("> "+d.RRCInput+"_", 13, innerW-rrcTagW-14), x+6, inputY+4, 13, ColAmber)
			rl.DrawText(rrcByteTag, int32(float32(x)+innerW-rrcTagW+2), inputY+5, 11, ternaryCol(len(d.RRCInput) <= 220, ColDim, ColAmber))
			if d.Focused == PanelRRC {
				if rl.IsKeyPressed(rl.KeyTab) {
					d.RRCField = (d.RRCField % 3) + 1
				}
				switch d.RRCField {
				case 1:
					readLineInput(&d.RRCInput, 160)
					if rl.IsKeyPressed(rl.KeyEnter) && strings.TrimSpace(d.RRCInput) != "" {
						p.ScrollOffset = 0
						d.sendRRCMessageAsync()
						d.playChirp()
					}
				case 2:
					readLineInput(&d.RRCChannel, 32)
					if rl.IsKeyPressed(rl.KeyEnter) {
						d.mu.Lock()
						if !strings.HasPrefix(d.RRCChannel, "#") && d.RRCChannel != "" {
							d.RRCChannel = "#" + d.RRCChannel
						}
						d.nextRRC = 0
						d.RRCLines = nil
						d.mu.Unlock()
						p.ScrollOffset = 0
						d.RRCField = 1
						d.playChirp()
					}
				case 3:
					readLineInput(&d.RRCTarget, 64)
					if rl.IsKeyPressed(rl.KeyEnter) {
						d.RRCField = 1
					}
				}
			}
		}

	case PanelShell:
		innerW := p.Rect.Width - 20
		if innerW < 120 {
			innerW = 120
		}
		rLocalTab := rl.NewRectangle(float32(x), float32(y), 92, 18)
		rRnshTab := rl.NewRectangle(float32(x)+96, float32(y), 104, 18)
		rRnshHost := rl.NewRectangle(float32(x)+innerW-76, float32(y), 76, 18)
		hostCol := ColDim
		hostLbl := "HOST:OFF"
		if d.RNSHHostEnabled {
			hostCol = ColPhosphor
			hostLbl = "HOST:ON"
		}
		drawBevelBox(rLocalTab, ColBg, ternaryCol(!d.RNSHMode, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rRnshTab, ColBg, ternaryCol(d.RNSHMode, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rRnshHost, ColBg, hostCol, ColBorderLo)
		drawCenteredLabel(rLocalTab, "LOCAL TTY", int32(rLocalTab.Y)+4, 10, ternaryCol(!d.RNSHMode, ColAmber, ColDim))
		drawCenteredLabel(rRnshTab, "REMOTE RNSH", int32(rRnshTab.Y)+4, 10, ternaryCol(d.RNSHMode, ColAmber, ColDim))
		drawCenteredLabel(rRnshHost, hostLbl, int32(rRnshHost.Y)+4, 10, hostCol)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			switch {
			case rl.CheckCollisionPointRec(mouse, rLocalTab):
				d.RNSHMode = false
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rRnshTab):
				d.RNSHMode = true
				if d.RNSHField == 0 {
					d.RNSHField = 1
				}
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rRnshHost):
				d.toggleRNSHHostAsync()
				d.playChirp()
			}
		}
		y += 23

		if d.RNSHMode {
			connW := float32(54)
			discW := float32(54)
			peerBoxW := innerW - connW - discW - 8
			if peerBoxW < 90 {
				peerBoxW = 90
			}
			rRnshPeer := rl.NewRectangle(float32(x), float32(y), peerBoxW, 20)
			rRnshConn := rl.NewRectangle(float32(x)+peerBoxW+4, float32(y), connW, 20)
			rRnshDisc := rl.NewRectangle(float32(x)+peerBoxW+connW+8, float32(y), discW, 20)
			drawBevelBox(rRnshPeer, ColBg, ternaryCol(d.RNSHField == 2, ColAmber, ColDim), ColBorderLo)
			drawBevelBox(rRnshConn, ColTitleAct, ColPhosphor, ColBorderLo)
			drawBevelBox(rRnshDisc, ColBg, ColAlert, ColBorderLo)
			peerDisp := d.RNSHPeer
			if a := d.resolveContactAlias(d.RNSHPeer); a != "" && d.RNSHPeer != "" {
				peerDisp = fmt.Sprintf("%s (%s)", a, d.RNSHPeer)
			}
			rl.DrawText(fitTextToWidth("HOST HASH: "+peerDisp, 10, peerBoxW-8), int32(rRnshPeer.X)+5, int32(rRnshPeer.Y)+5, 10, ColPhosphor)
			drawCenteredLabel(rRnshConn, "CONN", int32(rRnshConn.Y)+5, 10, ColPhosphor)
			drawCenteredLabel(rRnshDisc, "DISC", int32(rRnshDisc.Y)+5, 10, ColAlert)
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
				switch {
				case rl.CheckCollisionPointRec(mouse, rRnshPeer):
					d.RNSHField = 2
				case rl.CheckCollisionPointRec(mouse, rRnshConn):
					d.connectRNSHAsync(d.RNSHPeer, "")
					d.playChirp()
				case rl.CheckCollisionPointRec(mouse, rRnshDisc):
					d.disconnectRNSHAsync()
					d.playChirp()
				}
			}
			y += 24
			rRnshIn := rl.NewRectangle(float32(x), float32(y), innerW, 22)
			drawBevelBox(rRnshIn, ColBg, ternaryCol(d.RNSHField == 1, ColAmber, ColDim), ColBorderLo)
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rRnshIn) {
				d.RNSHField = 1
			}
			promptPrefix := "rnsh$ "
			if d.RNSHState == "CONNECTED" && d.RNSHAlias != "" {
				promptPrefix = d.RNSHAlias + "$ "
			}
			curR := ""
			if d.Focused == PanelShell && d.RNSHField == 1 {
				curR = "_"
			}
			rl.DrawText(fitTextToWidth(promptPrefix+d.RNSHInput+curR, 12, innerW-10), int32(rRnshIn.X)+6, int32(rRnshIn.Y)+4, 12, ColAmber)
			if d.Focused == PanelShell {
				if rl.IsKeyPressed(rl.KeyTab) {
					if d.RNSHField == 1 {
						d.RNSHField = 2
					} else {
						d.RNSHField = 1
					}
				}
				if d.RNSHField == 1 {
					readLineInput(&d.RNSHInput, 180)
					if rl.IsKeyPressed(rl.KeyEnter) {
						p.ScrollOffset = 0
						d.sendRNSHLineAsync()
						d.playChirp()
					}
				} else {
					readLineInput(&d.RNSHPeer, 64)
					if rl.IsKeyPressed(rl.KeyEnter) {
						d.connectRNSHAsync(d.RNSHPeer, "")
						d.playChirp()
					}
				}
			}
			y += 26
			if d.RNSHNote != "" && y < maxY {
				rl.DrawText(fitTextToWidth("STATUS: "+d.RNSHNote+" (HOST:ON allows saved ADR contacts)", 11, innerW), x, y, 11, ColDim)
				y += 15
			}
			d.mu.Lock()
			rLines := append([]string(nil), d.RNSHLines...)
			d.mu.Unlock()
			if len(rLines) == 0 && y < maxY {
				rl.DrawText(fitTextToWidth("Click [RNSH] on a contact in ADR (or paste hash above & click CONN).", 11, innerW), x, y, 11, ColDim)
			} else {
				visR := int((maxY - y) / 15)
				if visR < 1 {
					visR = 1
				}
				startR := len(rLines) - visR - p.ScrollOffset
				if startR < 0 {
					startR = 0
					if len(rLines) <= visR {
						p.ScrollOffset = 0
					}
				}
				for i := startR; i < len(rLines); i++ {
					if y >= maxY {
						break
					}
					lnCol := ColPhosphor
					if strings.HasPrefix(rLines[i], "$ ") {
						lnCol = ColAmber
					} else if strings.HasPrefix(rLines[i], "ERR:") {
						lnCol = ColAlert
					}
					rl.DrawText(fitTextToWidth(sanitizeArtForRaylib(rLines[i]), 12, innerW), x, y, 12, lnCol)
					y += 15
				}
			}
			break
		}
		drawBevelBox(rl.NewRectangle(float32(x), float32(y), innerW, 22), ColBg, ColAmber, ColBorderLo)
		rl.DrawText(fitTextToWidth("$ "+d.ShellCmd+"_", 13, innerW-12), x+6, y+4, 13, ColAmber)
		if d.Focused == PanelShell {
			readLineInput(&d.ShellCmd, 160)
			if rl.IsKeyPressed(rl.KeyEnter) {
				p.ScrollOffset = 0
				d.ShellOut = runShellCommand(d.log, d.ShellCmd)
				d.playChirp()
			}
		}
		y += 26

		cronLbl := "CRON:OFF"
		cronCol := ColDim
		if d.TaskIntervalMin > 0 {
			cronLbl = fmt.Sprintf("CRON:%dm", d.TaskIntervalMin)
			cronCol = ColPhosphor
		}
		rCron := rl.NewRectangle(float32(x), float32(y), 78, 20)
		rSetT := rl.NewRectangle(float32(x)+84, float32(y), 76, 20)
		rRunT := rl.NewRectangle(float32(x)+166, float32(y), 74, 20)
		drawBevelBox(rCron, ColBg, cronCol, ColBorderLo)
		drawBevelBox(rSetT, ColTitleAct, ColPhosphor, ColBorderLo)
		drawBevelBox(rRunT, ColBg, ColAmber, ColBorderLo)
		drawCenteredLabel(rCron, cronLbl, int32(rCron.Y)+4, 11, cronCol)
		drawCenteredLabel(rSetT, "SET TASK", int32(rSetT.Y)+4, 11, ColPhosphor)
		drawCenteredLabel(rRunT, "RUN LOG", int32(rRunT.Y)+4, 11, ColAmber)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			switch {
			case rl.CheckCollisionPointRec(mouse, rCron):
				d.cycleTaskInterval()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rSetT):
				if strings.TrimSpace(d.ShellCmd) != "" {
					d.TaskCmd = strings.TrimSpace(d.ShellCmd)
					d.saveConfig()
					d.TaskStatus = "SET TASK -> " + d.TaskCmd
				}
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rRunT):
				d.runPeriodicTaskNowAsync(true)
				d.playChirp()
			}
		}
		y += 24
		if d.TaskStatus != "" && y < maxY {
			rl.DrawText(fitTextToWidth(d.TaskStatus, 11, innerW), x, y, 11, ColDim)
			y += 16
		}
		startOut := p.ScrollOffset
		if startOut >= len(d.ShellOut) {
			startOut = 0
			p.ScrollOffset = 0
		}
		for i := startOut; i < len(d.ShellOut); i++ {
			if y >= maxY {
				break
			}
			rl.DrawText(fitTextToWidth(d.ShellOut[i], 12, innerW), x, y, 12, ColPhosphor)
			y += 15
		}

	case PanelContacts:
		innerW := p.Rect.Width - 20
		if innerW < 160 {
			innerW = 160
		}

		// Row 1: Local Operator Callsign + [SET ID] + [ANNOUNCE] + [COPY MY ID]
		copyIdW := float32(76)
		annIdW := float32(74)
		saveIdW := float32(56)
		idBoxW := innerW - saveIdW - annIdW - copyIdW - 18
		if idBoxW < 72 {
			idBoxW = 72
		}
		rCallsign := rl.NewRectangle(float32(x), float32(y), idBoxW, 22)
		rSaveId := rl.NewRectangle(float32(x)+idBoxW+6, float32(y), saveIdW, 22)
		rAnnId := rl.NewRectangle(float32(x)+idBoxW+saveIdW+12, float32(y), annIdW, 22)
		rCopyId := rl.NewRectangle(float32(x)+idBoxW+saveIdW+annIdW+18, float32(y), copyIdW, 22)
		drawBevelBox(rCallsign, ColBg, ternaryCol(d.ContactField == 1, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rSaveId, ColTitleAct, ColPhosphor, ColBorderLo)
		drawBevelBox(rAnnId, ColTitleAct, ColAmber, ColBorderLo)
		drawBevelBox(rCopyId, ColBg, ColAmber, ColBorderLo)
		rl.DrawText(fitTextToWidth("NAME: "+d.UserName, 12, idBoxW-10), int32(rCallsign.X)+6, int32(rCallsign.Y)+4, 12, ColPhosphor)
		drawCenteredLabel(rSaveId, "SET ID", int32(rSaveId.Y)+6, 10, ColPhosphor)
		drawCenteredLabel(rAnnId, "ANNOUNCE", int32(rAnnId.Y)+6, 10, ColAmber)
		drawCenteredLabel(rCopyId, "COPY ID", int32(rCopyId.Y)+6, 10, ColAmber)

		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			switch {
			case rl.CheckCollisionPointRec(mouse, rCallsign):
				d.ContactField = 1
			case rl.CheckCollisionPointRec(mouse, rSaveId):
				d.saveConfig()
				d.ContactNote = "SAVED callsign: " + d.UserName
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rAnnId):
				d.saveConfig()
				d.announceOnNetworkAsync("ADR")
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rCopyId):
				d.exportOwnIdentityToClipboard()
				d.playChirp()
			}
		}
		y += 28

		// Row 2-3: Add / Update Contact Form (Alias, Dest Hash, Note + [SAVE] [+ANN])
		aliasW := float32(150)
		if aliasW > innerW*0.34 {
			aliasW = innerW * 0.34
		}
		destW := innerW - aliasW - 6
		rAlias := rl.NewRectangle(float32(x), float32(y), aliasW, 20)
		rDest := rl.NewRectangle(float32(x)+aliasW+6, float32(y), destW, 20)
		drawBevelBox(rAlias, ColBg, ternaryCol(d.ContactField == 2, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rDest, ColBg, ternaryCol(d.ContactField == 3, ColAmber, ColDim), ColBorderLo)
		rl.DrawText(fitTextToWidth("ALIAS: "+d.NewContactAlias, 11, aliasW-8), int32(rAlias.X)+5, int32(rAlias.Y)+4, 11, ColPhosphor)
		rl.DrawText(fitTextToWidth("HASH: "+d.NewContactDest, 11, destW-8), int32(rDest.X)+5, int32(rDest.Y)+4, 11, ColAmber)
		y += 24

		btnSaveW := float32(58)
		btnAnnW := float32(68)
		noteW := innerW - btnSaveW - btnAnnW - 12
		if noteW < 70 {
			noteW = 70
		}
		rNote := rl.NewRectangle(float32(x), float32(y), noteW, 20)
		rAddBtn := rl.NewRectangle(float32(x)+noteW+6, float32(y), btnSaveW, 20)
		rAnnBtn := rl.NewRectangle(float32(x)+noteW+btnSaveW+12, float32(y), btnAnnW, 20)
		drawBevelBox(rNote, ColBg, ternaryCol(d.ContactField == 4, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rAddBtn, ColTitleAct, ColPhosphor, ColBorderLo)
		drawBevelBox(rAnnBtn, ColBg, ColAmber, ColBorderLo)
		rl.DrawText(fitTextToWidth("NOTE: "+d.NewContactNote, 11, noteW-8), int32(rNote.X)+5, int32(rNote.Y)+4, 11, ColDim)
		drawCenteredLabel(rAddBtn, "SAVE", int32(rAddBtn.Y)+4, 11, ColPhosphor)
		drawCenteredLabel(rAnnBtn, "SCAN", int32(rAnnBtn.Y)+4, 11, ColAmber)

		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			switch {
			case rl.CheckCollisionPointRec(mouse, rAlias):
				d.ContactField = 2
			case rl.CheckCollisionPointRec(mouse, rDest):
				d.ContactField = 3
			case rl.CheckCollisionPointRec(mouse, rNote):
				d.ContactField = 4
			case rl.CheckCollisionPointRec(mouse, rAddBtn):
				d.upsertContact(d.NewContactAlias, d.NewContactDest, d.NewContactNote)
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rAnnBtn):
				d.scanNetworkPeersAsync()
				d.playChirp()
			}
		}

		if d.Focused == PanelContacts {
			if rl.IsKeyPressed(rl.KeyTab) {
				d.ContactField = (d.ContactField % 4) + 1
			}
			switch d.ContactField {
			case 1:
				readLineInput(&d.UserName, 32)
				if rl.IsKeyPressed(rl.KeyEnter) {
					d.saveConfig()
					d.ContactNote = "SAVED callsign: " + d.UserName
					d.playChirp()
				}
			case 2:
				readLineInput(&d.NewContactAlias, 32)
				if rl.IsKeyPressed(rl.KeyEnter) {
					d.ContactField = 3
				}
			case 3:
				readLineInput(&d.NewContactDest, 64)
				if rl.IsKeyPressed(rl.KeyEnter) {
					d.upsertContact(d.NewContactAlias, d.NewContactDest, d.NewContactNote)
					d.playChirp()
				}
			case 4:
				readLineInput(&d.NewContactNote, 80)
				if rl.IsKeyPressed(rl.KeyEnter) {
					d.upsertContact(d.NewContactAlias, d.NewContactDest, d.NewContactNote)
					d.playChirp()
				}
			}
		}
		y += 26

		// Two-row action bar so every button label fits cleanly without horizontal clipping:
		// Row 1: [->MSG] [VOX] [->MCR] [->RRC] [PING]
		// Row 2: [DEL] [PURGE] [BACKUP] [RESTORE]
		gap := float32(4)
		row1W := (innerW - 5*gap) / 6
		if row1W > 74 {
			row1W = 74
		}
		rActMsg := rl.NewRectangle(float32(x), float32(y), row1W, 20)
		rActVox := rl.NewRectangle(float32(x)+(row1W+gap), float32(y), row1W, 20)
		rActMcr := rl.NewRectangle(float32(x)+2*(row1W+gap), float32(y), row1W, 20)
		rActRrc := rl.NewRectangle(float32(x)+3*(row1W+gap), float32(y), row1W, 20)
		rActRnsh := rl.NewRectangle(float32(x)+4*(row1W+gap), float32(y), row1W, 20)
		rActPng := rl.NewRectangle(float32(x)+5*(row1W+gap), float32(y), row1W, 20)
		voxBtnCol := ColAmber
		voxBtnLbl := "VOX"
		if d.VoiceRecording {
			voxBtnCol = ColAlert
			voxBtnLbl = "REC"
		}
		drawBevelBox(rActMsg, ColBg, ColPhosphor, ColBorderLo)
		drawBevelBox(rActVox, ColTitleAct, voxBtnCol, ColBorderLo)
		drawBevelBox(rActMcr, ColBg, ColPhosphor, ColBorderLo)
		drawBevelBox(rActRrc, ColBg, ColPhosphor, ColBorderLo)
		drawBevelBox(rActRnsh, ColTitleAct, ColPhosphor, ColBorderLo)
		drawBevelBox(rActPng, ColTitleAct, ColAmber, ColBorderLo)
		drawCenteredLabel(rActMsg, "->MSG", int32(rActMsg.Y)+5, 10, ColPhosphor)
		drawCenteredLabel(rActVox, voxBtnLbl, int32(rActVox.Y)+5, 10, voxBtnCol)
		drawCenteredLabel(rActMcr, "->MCR", int32(rActMcr.Y)+5, 10, ColPhosphor)
		drawCenteredLabel(rActRrc, "->RRC", int32(rActRrc.Y)+5, 10, ColPhosphor)
		drawCenteredLabel(rActRnsh, "RNSH", int32(rActRnsh.Y)+5, 10, ColPhosphor)
		drawCenteredLabel(rActPng, "PING", int32(rActPng.Y)+5, 10, ColAmber)

		y += 24
		row2W := (innerW - 5*gap) / 6
		if row2W > 74 {
			row2W = 74
		}
		rActCall := rl.NewRectangle(float32(x), float32(y), row2W, 20)
		rActSendId := rl.NewRectangle(float32(x)+(row2W+gap), float32(y), row2W, 20)
		rActDel := rl.NewRectangle(float32(x)+2*(row2W+gap), float32(y), row2W, 20)
		rActPrg := rl.NewRectangle(float32(x)+3*(row2W+gap), float32(y), row2W, 20)
		rActBak := rl.NewRectangle(float32(x)+4*(row2W+gap), float32(y), row2W, 20)
		rActRes := rl.NewRectangle(float32(x)+5*(row2W+gap), float32(y), row2W, 20)
		drawBevelBox(rActCall, ColTitleAct, ColPhosphor, ColBorderLo)
		drawBevelBox(rActSendId, ColBg, ColPhosphor, ColBorderLo)
		drawBevelBox(rActDel, ColBg, ColAlert, ColBorderLo)
		drawBevelBox(rActPrg, ColBg, ColAlert, ColBorderLo)
		drawBevelBox(rActBak, ColTitleAct, ColAmber, ColBorderLo)
		drawBevelBox(rActRes, ColBg, ColPhosphor, ColBorderLo)
		drawCenteredLabel(rActCall, "CALL", int32(rActCall.Y)+5, 10, ColPhosphor)
		drawCenteredLabel(rActSendId, "SEND ID", int32(rActSendId.Y)+5, 10, ColPhosphor)
		drawCenteredLabel(rActDel, "DEL", int32(rActDel.Y)+5, 10, ColAlert)
		drawCenteredLabel(rActPrg, "PURGE", int32(rActPrg.Y)+5, 10, ColAlert)
		drawCenteredLabel(rActBak, "BACKUP", int32(rActBak.Y)+5, 10, ColAmber)
		drawCenteredLabel(rActRes, "RESTORE", int32(rActRes.Y)+5, 10, ColPhosphor)

		d.mu.Lock()
		contactsSnap := append([]Contact(nil), d.Contacts...)
		selIdx := d.SelectedContact
		probeOut := d.ContactProbeOut
		d.mu.Unlock()

		if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rActPrg) {
			d.mu.Lock()
			var kept []Contact
			for _, c := range d.Contacts {
				if !strings.HasPrefix(c.Note, "discovered ") {
					kept = append(kept, c)
				}
			}
			removedCnt := len(d.Contacts) - len(kept)
			d.Contacts = kept
			d.SelectedContact = 0
			d.mu.Unlock()
			d.saveContacts()
			d.ContactNote = fmt.Sprintf("PURGED %d auto-discovered contacts", removedCnt)
			d.playChirp()
		}
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rActBak) {
			d.exportBackupBundleAsync()
			d.playChirp()
		}
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rActRes) {
			d.restoreBackupBundleAsync()
			d.playChirp()
		}
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) && selIdx >= 0 && selIdx < len(contactsSnap) {
			c := contactsSnap[selIdx]
			switch {
			case rl.CheckCollisionPointRec(mouse, rActMsg):
				d.openDirectMessageWithContact(c.DestHash, c.Alias)
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rActVox):
				d.ContactNote = "VOX PTT -> recording 8s memo for " + c.Alias + "..."
				d.openPanelByID(PanelTransfer)
				d.recordAndSendVoiceAsync(c.DestHash, c.Alias)
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rActMcr):
				d.MicronDest = c.DestHash
				d.MicronURL = fmt.Sprintf("nomad://%s:%s", c.DestHash, d.MicronPath)
				d.MicronStatus = "CONTACT: " + c.Alias
				d.openPanelByID(PanelMicron)
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rActRrc):
				d.RRCTarget = c.DestHash
				d.RRCNote = "TARGET -> " + c.Alias
				d.openPanelByID(PanelRRC)
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rActRnsh):
				d.connectRNSHAsync(c.DestHash, c.Alias)
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rActPng):
				d.probeContactAsync(c.DestHash, c.Alias)
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rActCall):
				d.startVoiceCallAsync(c.DestHash, c.Alias)
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rActSendId):
				d.shareOwnIDWithContactAsync(c.DestHash, c.Alias)
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rActDel):
				d.deleteSelectedContact()
				d.playChirp()
			}
		}
		y += 24

		// Row 3: what the selected contact is allowed to do / how their mail
		// is treated. Everything is off for a newly saved contact.
		var selC Contact
		haveSel := selIdx >= 0 && selIdx < len(contactsSnap)
		if haveSel {
			selC = contactsSnap[selIdx]
		}
		rightW := (innerW - 2*gap) / 3
		if rightW > 152 {
			rightW = 152
		}
		rRightShell := rl.NewRectangle(float32(x), float32(y), rightW, 20)
		rRightPrio := rl.NewRectangle(float32(x)+(rightW+gap), float32(y), rightW, 20)
		rRightMute := rl.NewRectangle(float32(x)+2*(rightW+gap), float32(y), rightW, 20)
		drawRight := func(r rl.Rectangle, label string, on bool, onCol rl.Color) {
			col := ColDim
			bg := ColBg
			if on {
				col = onCol
				bg = ColTitleAct
			}
			drawBevelBox(r, bg, col, ColBorderLo)
			state := "NO"
			if on {
				state = "YES"
			}
			drawCenteredLabel(r, label+":"+state, int32(r.Y)+5, 10, col)
		}
		drawRight(rRightShell, "SHELL", selC.Shell, ColAlert)
		drawRight(rRightPrio, "PRIO", selC.Priority, ColAmber)
		drawRight(rRightMute, "MUTE", selC.Mute, ColPhosphor)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) && haveSel {
			switch {
			case rl.CheckCollisionPointRec(mouse, rRightShell):
				d.toggleContactRight("shell")
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rRightPrio):
				d.toggleContactRight("priority")
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rRightMute):
				d.toggleContactRight("mute")
				d.playChirp()
			}
		}
		y += 25

		if probeOut != "" && y < maxY {
			rl.DrawText(fitTextToWidth(probeOut, 11, innerW), x, y, 11, ColPhosphor)
			y += 15
		}
		if d.ContactNote != "" && y < maxY {
			rl.DrawText(fitTextToWidth(d.ContactNote, 11, innerW), x, y, 11, ColAmber)
			y += 16
		}
		// Discovered Mesh Peers (live announces & path_table) with one-click [+ ADD]
		d.mu.Lock()
		var unsavedPeers []AnnouncedPeer
		for i := len(d.AnnouncedPeers) - 1; i >= 0; i-- {
			ap := d.AnnouncedPeers[i]
			if !d.isContactSaved(ap.DestHash) {
				unsavedPeers = append(unsavedPeers, ap)
			}
		}
		d.mu.Unlock()

		rl.DrawLine(x, y, x+int32(innerW)-2, y, ColDim)
		y += 5
		if y+18 < maxY {
			maxDisc := 4
			availDiscRows := int((maxY - y - 40) / 18)
			if availDiscRows < maxDisc {
				maxDisc = availDiscRows
			}
			if maxDisc < 1 {
				maxDisc = 1
			}
			maxPeerScroll := len(unsavedPeers) - maxDisc
			if maxPeerScroll < 0 {
				maxPeerScroll = 0
			}
			if d.PeerScrollOffset < 0 {
				d.PeerScrollOffset = 0
			} else if d.PeerScrollOffset > maxPeerScroll {
				d.PeerScrollOffset = maxPeerScroll
			}

			discArea := rl.NewRectangle(float32(x), float32(y), innerW, float32(maxDisc*18+20))
			if rl.CheckCollisionPointRec(mouse, discArea) {
				w := rl.GetMouseWheelMove()
				if w > 0 && d.PeerScrollOffset > 0 {
					d.PeerScrollOffset--
				} else if w < 0 && d.PeerScrollOffset < maxPeerScroll {
					d.PeerScrollOffset++
				}
			}
			if d.Focused == PanelContacts {
				if rl.IsKeyPressed(rl.KeyRight) && d.PeerScrollOffset < maxPeerScroll {
					d.PeerScrollOffset++
				}
				if rl.IsKeyPressed(rl.KeyLeft) && d.PeerScrollOffset > 0 {
					d.PeerScrollOffset--
				}
			}

			discHdr := fmt.Sprintf("DISCOVERED PEERS (%d new):", len(unsavedPeers))
			if maxPeerScroll > 0 {
				discHdr = fmt.Sprintf("DISCOVERED PEERS (%d) [%d-%d]:", len(unsavedPeers), d.PeerScrollOffset+1, minInt(len(unsavedPeers), d.PeerScrollOffset+maxDisc))
			}
			addAllW := float32(58)
			stepBtnW := float32(22)
			rAddAll := rl.NewRectangle(float32(x)+innerW-addAllW, float32(y)-1, addAllW, 16)
			rPeerDn := rl.NewRectangle(float32(x)+innerW-addAllW-stepBtnW-4, float32(y)-1, stepBtnW, 16)
			rPeerUp := rl.NewRectangle(float32(x)+innerW-addAllW-2*stepBtnW-8, float32(y)-1, stepBtnW, 16)
			hdrMaxW := innerW - addAllW - 12
			if len(unsavedPeers) > maxDisc {
				hdrMaxW = innerW - addAllW - 2*stepBtnW - 18
			}
			rl.DrawText(fitTextToWidth(discHdr, 11, hdrMaxW), x, y, 11, ColAmber)
			if len(unsavedPeers) > maxDisc {
				drawBevelBox(rPeerUp, ColBg, ternaryCol(d.PeerScrollOffset > 0, ColAmber, ColDim), ColBorderLo)
				drawBevelBox(rPeerDn, ColBg, ternaryCol(d.PeerScrollOffset < maxPeerScroll, ColAmber, ColDim), ColBorderLo)
				drawCenteredLabel(rPeerUp, "^", int32(rPeerUp.Y)+2, 11, ColAmber)
				drawCenteredLabel(rPeerDn, "v", int32(rPeerDn.Y)+2, 11, ColAmber)
			}
			if len(unsavedPeers) > 0 {
				drawBevelBox(rAddAll, ColTitleAct, ColPhosphor, ColBorderLo)
				drawCenteredLabel(rAddAll, "+ADD ALL", int32(rAddAll.Y)+3, 10, ColPhosphor)
				if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
					if rl.CheckCollisionPointRec(mouse, rPeerUp) && d.PeerScrollOffset > 0 {
						d.PeerScrollOffset--
						d.playChirp()
					} else if rl.CheckCollisionPointRec(mouse, rPeerDn) && d.PeerScrollOffset < maxPeerScroll {
						d.PeerScrollOffset++
						d.playChirp()
					} else if rl.CheckCollisionPointRec(mouse, rAddAll) {
						for _, up := range unsavedPeers {
							d.addDiscoveredPeerQuick(up)
						}
						d.ContactNote = fmt.Sprintf("ADDED %d discovered peers to contacts", len(unsavedPeers))
						d.playChirp()
					}
				}
			}
			y += 16
			if len(unsavedPeers) == 0 {
				rl.DrawText(fitTextToWidth("  All announced peers are saved (click SCAN to probe mesh).", 11, innerW), x, y, 11, ColDim)
				y += 16
			} else {
				shown := 0
				for idx := d.PeerScrollOffset; idx < len(unsavedPeers); idx++ {
					if shown >= maxDisc || y+18 >= maxY {
						break
					}
					up := unsavedPeers[idx]
					addBtnW := float32(48)
					infoW := innerW - addBtnW - 6
					hopStr := fmt.Sprintf("%dh", up.Hops)
					if up.Hops < 0 {
						hopStr = "0h"
					}
					shortH := up.DestHash
					if len(shortH) > 12 {
						shortH = shortH[:12] + "..."
					}
					cleanLbl := strings.TrimSpace(strings.ReplaceAll(up.Label, "?", ""))
					if cleanLbl == "" {
						if len(shortH) > 12 {
							cleanLbl = "node:" + up.DestHash[:12]
						} else {
							cleanLbl = "node:" + up.DestHash
						}
					}
					teleStr := hopStr
					d.mu.Lock()
					if pm, ok := d.PeerMetrics[strings.ToLower(up.DestHash)]; ok {
						if pm.SNR != nil {
							teleStr += fmt.Sprintf(" SNR:%.1f", *pm.SNR)
						}
						if pm.RSSI != nil {
							teleStr += fmt.Sprintf(" RSSI:%.0f", *pm.RSSI)
						}
					}
					d.mu.Unlock()
					pLine := fmt.Sprintf("* %s [%s] %s", cleanLbl, shortH, teleStr)
					rl.DrawText(fitTextToWidth(pLine, 11, infoW), x, y+2, 11, ColPhosphor)
					rQuickAdd := rl.NewRectangle(float32(x)+innerW-addBtnW, float32(y), addBtnW, 16)
					drawBevelBox(rQuickAdd, ColTitleAct, ColAmber, ColBorderLo)
					drawCenteredLabel(rQuickAdd, "+ ADD", int32(rQuickAdd.Y)+3, 10, ColAmber)
					if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rQuickAdd) {
						d.addDiscoveredPeerQuick(up)
						d.playChirp()
					}
					y += 18
					shown++
				}
			}
		}

		rl.DrawLine(x, y+2, x+int32(innerW)-2, y+2, ColDim)
		y += 7
		if y < maxY {
			visRows := int((maxY - y - 16) / 17)
			if visRows < 1 {
				visRows = 1
			}
			maxScroll := len(contactsSnap) - visRows
			if maxScroll < 0 {
				maxScroll = 0
			}
			if p.ScrollOffset < 0 {
				p.ScrollOffset = 0
			} else if p.ScrollOffset > maxScroll {
				p.ScrollOffset = maxScroll
			}
			if d.Focused == PanelContacts {
				if rl.IsKeyPressed(rl.KeyDown) && p.ScrollOffset < maxScroll {
					p.ScrollOffset++
				}
				if rl.IsKeyPressed(rl.KeyUp) && p.ScrollOffset > 0 {
					p.ScrollOffset--
				}
			}
			hdrTxt := fmt.Sprintf("SAVED CONTACTS (%d) [WHEEL/UP/DN]:", len(contactsSnap))
			if maxScroll > 0 {
				hdrTxt = fmt.Sprintf("SAVED CONTACTS (%d) [%d-%d]:", len(contactsSnap), p.ScrollOffset+1, minInt(len(contactsSnap), p.ScrollOffset+visRows))
			}
			rl.DrawText(fitTextToWidth(hdrTxt, 11, innerW), x, y, 11, ColAmber)
			y += 15
		}

		for i := p.ScrollOffset; i < len(contactsSnap); i++ {
			c := contactsSnap[i]
			if y >= maxY {
				break
			}
			prefix := "  "
			col := ColDim
			if i == selIdx {
				prefix = "> "
				col = ColPhosphor
				rl.DrawRectangle(x-4, y-2, int32(innerW)+4, 16, ColTitleAct)
			}
			cleanAlias := sanitizeArtForRaylib(c.Alias)
			cleanNote := sanitizeArtForRaylib(c.Note)
			row := fmt.Sprintf("%s%-14s | %s", prefix, cleanAlias, c.DestHash)
			var marks []string
			if c.Shell {
				marks = append(marks, "SHELL")
			}
			if c.Priority {
				marks = append(marks, "PRIO")
			}
			if c.Mute {
				marks = append(marks, "MUTE")
			}
			if len(marks) > 0 {
				row += " [" + strings.Join(marks, ",") + "]"
			}
			if cleanNote != "" {
				row += " (" + cleanNote + ")"
			}
			rl.DrawText(fitTextToWidth(row, 12, innerW), x, y, 12, col)
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) &&
				rl.CheckCollisionPointRec(mouse, rl.NewRectangle(float32(x), float32(y), innerW, 16)) {
				d.mu.Lock()
				d.SelectedContact = i
				d.mu.Unlock()
				d.NewContactAlias = cleanAlias
				d.NewContactDest = c.DestHash
				d.NewContactNote = cleanNote
				d.playChirp()
			}
			y += 17
		}

	case PanelAlerts:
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

	case PanelTransfer:
		innerW := p.Rect.Width - 20
		if innerW < 180 {
			innerW = 180
		}
		rModeXfr := rl.NewRectangle(float32(x), float32(y), 104, 18)
		rModeDrp := rl.NewRectangle(float32(x)+110, float32(y), 104, 18)
		drawBevelBox(rModeXfr, ColBg, ternaryCol(!d.DropMode, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rModeDrp, ColBg, ternaryCol(d.DropMode, ColAmber, ColDim), ColBorderLo)
		drawCenteredLabel(rModeXfr, "FILES & VOX", int32(rModeXfr.Y)+4, 10, ternaryCol(!d.DropMode, ColAmber, ColDim))
		drawCenteredLabel(rModeDrp, "DEAD-DROPS", int32(rModeDrp.Y)+4, 10, ternaryCol(d.DropMode, ColAmber, ColDim))
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			if rl.CheckCollisionPointRec(mouse, rModeXfr) {
				d.DropMode = false
				d.playChirp()
			} else if rl.CheckCollisionPointRec(mouse, rModeDrp) {
				d.DropMode = true
				d.refreshDeadDropsAsync()
				d.playChirp()
			}
		}
		y += 24
		if d.DropMode {
			slotW := float32(118)
			storeW := float32(62)
			refDW := float32(62)
			payloadW := innerW - slotW - storeW - refDW - 12
			if payloadW < 80 {
				payloadW = 80
			}
			rSlot := rl.NewRectangle(float32(x), float32(y), slotW, 20)
			rDropTxt := rl.NewRectangle(float32(x)+slotW+4, float32(y), payloadW, 20)
			rStoreD := rl.NewRectangle(float32(x)+slotW+payloadW+8, float32(y), storeW, 20)
			rRefD := rl.NewRectangle(float32(x)+slotW+payloadW+storeW+12, float32(y), refDW, 20)
			drawBevelBox(rSlot, ColBg, ternaryCol(d.DropField == 1, ColAmber, ColDim), ColBorderLo)
			drawBevelBox(rDropTxt, ColBg, ternaryCol(d.DropField == 2, ColAmber, ColDim), ColBorderLo)
			drawBevelBox(rStoreD, ColTitleAct, ColPhosphor, ColBorderLo)
			drawBevelBox(rRefD, ColBg, ColAmber, ColBorderLo)
			rl.DrawText(fitTextToWidth("SLOT:"+d.DropSlot, 10, slotW-8), int32(rSlot.X)+5, int32(rSlot.Y)+5, 10, ColAmber)
			rl.DrawText(fitTextToWidth("TXT:"+d.DropText, 10, payloadW-8), int32(rDropTxt.X)+5, int32(rDropTxt.Y)+5, 10, ColPhosphor)
			drawCenteredLabel(rStoreD, "STORE", int32(rStoreD.Y)+5, 10, ColPhosphor)
			drawCenteredLabel(rRefD, "LIST", int32(rRefD.Y)+5, 10, ColAmber)
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
				switch {
				case rl.CheckCollisionPointRec(mouse, rSlot):
					d.DropField = 1
				case rl.CheckCollisionPointRec(mouse, rDropTxt):
					d.DropField = 2
				case rl.CheckCollisionPointRec(mouse, rStoreD):
					d.putDeadDropAsync()
					d.playChirp()
				case rl.CheckCollisionPointRec(mouse, rRefD):
					d.refreshDeadDropsAsync()
					d.playChirp()
				}
			}
			if d.Focused == PanelTransfer {
				if rl.IsKeyPressed(rl.KeyTab) {
					if d.DropField == 1 {
						d.DropField = 2
					} else {
						d.DropField = 1
					}
				}
				if d.DropField == 1 {
					readLineInput(&d.DropSlot, 32)
				} else {
					readLineInput(&d.DropText, 180)
				}
				if rl.IsKeyPressed(rl.KeyEnter) {
					d.putDeadDropAsync()
					d.playChirp()
				}
			}
			y += 25
			rl.DrawText(fitTextToWidth("Peers send LXMF '/drop <slot> <msg>' or '/pickup <slot>' to retrieve.", 10, innerW), x, y, 10, ColDim)
			y += 15
			if d.DropStatus != "" && y < maxY {
				rl.DrawText(fitTextToWidth(d.DropStatus, 11, innerW), x, y, 11, ColAmber)
				y += 16
			}
			d.mu.Lock()
			dropsSnap := append([]string(nil), d.DropItems...)
			d.mu.Unlock()
			for _, rawItem := range dropsSnap {
				if y >= maxY {
					break
				}
				parts := strings.SplitN(rawItem, "|", 4)
				if len(parts) < 4 {
					continue
				}
				delW := float32(36)
				rowLine := fmt.Sprintf("[%s] (%s %s): %s", parts[0], parts[2], parts[1], parts[3])
				rl.DrawText(fitTextToWidth(rowLine, 11, innerW-delW-6), x, y+2, 11, ColPhosphor)
				rDelD := rl.NewRectangle(float32(x)+innerW-delW, float32(y), delW, 16)
				drawBevelBox(rDelD, ColBg, ColAlert, ColBorderLo)
				drawCenteredLabel(rDelD, "DEL", int32(rDelD.Y)+3, 9, ColAlert)
				if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rDelD) {
					d.deleteDeadDropAsync(parts[0])
					d.playChirp()
				}
				y += 18
			}
			break
		}
		contactBtnW := float32(74)
		sendBtnW := float32(78)
		destBoxW := innerW - contactBtnW - sendBtnW - 10
		if destBoxW < 90 {
			destBoxW = 90
		}
		rFile := rl.NewRectangle(float32(x), float32(y), innerW, 20)
		rDest := rl.NewRectangle(float32(x), float32(y+26), destBoxW, 20)
		rPickC := rl.NewRectangle(float32(x)+destBoxW+5, float32(y+26), contactBtnW, 20)
		rSendF := rl.NewRectangle(float32(x)+destBoxW+contactBtnW+10, float32(y+26), sendBtnW, 20)
		drawBevelBox(rFile, ColBg, ternaryCol(d.TransferField == 1, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rDest, ColBg, ternaryCol(d.TransferField == 2, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rPickC, ColBg, ColAmber, ColBorderLo)
		drawBevelBox(rSendF, ColTitleAct, ColPhosphor, ColBorderLo)
		rl.DrawText(fitTextToWidth("FILE (<=64KB): "+d.TransferPath, 11, innerW-10), int32(rFile.X)+6, int32(rFile.Y)+4, 11, ColPhosphor)
		xfrDestDisp := d.TransferDest
		if alias := d.resolveContactAlias(d.TransferDest); alias != "" {
			xfrDestDisp = fmt.Sprintf("%s (%s)", alias, d.TransferDest)
		}
		rl.DrawText(fitTextToWidth("TO: "+xfrDestDisp, 11, destBoxW-10), int32(rDest.X)+6, int32(rDest.Y)+4, 11, ColAmber)
		drawCenteredLabel(rPickC, "CONTACT", int32(rPickC.Y)+4, 11, ColAmber)
		drawCenteredLabel(rSendF, "SEND FILE", int32(rSendF.Y)+4, 11, ColPhosphor)

		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			switch {
			case rl.CheckCollisionPointRec(mouse, rFile):
				d.TransferField = 1
			case rl.CheckCollisionPointRec(mouse, rDest):
				d.TransferField = 2
			case rl.CheckCollisionPointRec(mouse, rPickC):
				d.cycleContactForTransfer()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rSendF):
				d.sendFileAttachmentAsync()
				d.playChirp()
			}
		}
		if d.Focused == PanelTransfer {
			if rl.IsKeyPressed(rl.KeyTab) {
				if d.TransferField == 1 {
					d.TransferField = 2
				} else {
					d.TransferField = 1
				}
			}
			if d.TransferField == 1 {
				readLineInput(&d.TransferPath, 140)
			} else {
				readLineInput(&d.TransferDest, 64)
			}
			if rl.IsKeyPressed(rl.KeyEnter) {
				d.sendFileAttachmentAsync()
				d.playChirp()
			}
		}
		y += 54
		vGap := float32(4)
		vBtnW := (innerW - 4*vGap) / 5
		if vBtnW > 110 {
			vBtnW = 110
		}
		rPttVox := rl.NewRectangle(float32(x), float32(y), vBtnW, 22)
		rRecVox := rl.NewRectangle(float32(x)+(vBtnW+vGap), float32(y), vBtnW, 22)
		rLenVox := rl.NewRectangle(float32(x)+2*(vBtnW+vGap), float32(y), vBtnW, 22)
		rMicVox := rl.NewRectangle(float32(x)+3*(vBtnW+vGap), float32(y), vBtnW, 22)
		rPlayVox := rl.NewRectangle(float32(x)+4*(vBtnW+vGap), float32(y), vBtnW, 22)
		pttLbl := "PTT -> SEND"
		recLbl := fmt.Sprintf("REC %ds", d.VoiceSeconds)
		recCol := ColAmber
		if d.VoiceRecording {
			pttLbl = "REC..."
			recLbl = "REC..."
			recCol = ColAlert
		}
		micLbl := "MIC:AUTO"
		if d.AudioDevice != "" {
			micLbl = "MIC:" + d.AudioDevice
		}
		drawBevelBox(rPttVox, ColTitleAct, recCol, ColBorderLo)
		drawBevelBox(rRecVox, ColBg, recCol, ColBorderLo)
		drawBevelBox(rLenVox, ColBg, ColAmber, ColBorderLo)
		drawBevelBox(rMicVox, ColBg, ColPhosphor, ColBorderLo)
		drawBevelBox(rPlayVox, ColBg, ColPhosphor, ColBorderLo)
		drawCenteredLabel(rPttVox, pttLbl, int32(rPttVox.Y)+6, 10, recCol)
		drawCenteredLabel(rRecVox, recLbl, int32(rRecVox.Y)+6, 10, recCol)
		drawCenteredLabel(rLenVox, fmt.Sprintf("LEN:%ds", d.VoiceSeconds), int32(rLenVox.Y)+6, 10, ColAmber)
		drawCenteredLabel(rMicVox, micLbl, int32(rMicVox.Y)+6, 10, ColPhosphor)
		drawCenteredLabel(rPlayVox, "PLAY VOX", int32(rPlayVox.Y)+6, 10, ColPhosphor)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			switch {
			case rl.CheckCollisionPointRec(mouse, rPttVox):
				d.recordAndSendVoiceAsync("", "")
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rRecVox):
				d.recordVoiceMemoAsync()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rLenVox):
				d.cycleVoiceSeconds()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rMicVox):
				d.scanOrCycleAudioDevicesAsync()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rPlayVox):
				if d.LastVoicePath != "" {
					playAudioFileAsync(d.LastVoicePath)
					d.VoiceNote = "PLAYING: " + filepath.Base(d.LastVoicePath)
					d.playChirp()
				} else {
					d.VoiceNote = "ERR: no voice memo recorded yet"
				}
			}
		}
		y += 28
		if d.VoiceNote != "" && y < maxY {
			rl.DrawText(fitTextToWidth(d.VoiceNote, 11, innerW), x, y, 11, ColPhosphor)
			y += 16
		}
		if y < maxY {
			rl.DrawText(fitTextToWidth("Incoming files save to ~/.local/share/retic-de/downloads/", 11, innerW), x, y, 11, ColDim)
			y += 16
		}
		if d.TransferNote != "" && y < maxY {
			rl.DrawText(fitTextToWidth(d.TransferNote, 12, innerW), x, y, 12, ColAmber)
		}

	case PanelMap:
		innerW := p.Rect.Width - 20
		if innerW < 180 {
			innerW = 180
		}
		rRef := rl.NewRectangle(float32(x), float32(y), 86, 20)
		rPrune := rl.NewRectangle(float32(x)+90, float32(y), 52, 20)
		rPin := rl.NewRectangle(float32(x)+146, float32(y), 64, 20)
		rClrWp := rl.NewRectangle(float32(x)+214, float32(y), 54, 20)
		drawBevelBox(rRef, ColTitleAct, ColPhosphor, ColBorderLo)
		drawBevelBox(rPrune, ColBg, ColAmber, ColBorderLo)
		drawBevelBox(rPin, ColBg, ColPhosphor, ColBorderLo)
		drawBevelBox(rClrWp, ColBg, ColAlert, ColBorderLo)
		drawCenteredLabel(rRef, "REFRESH", int32(rRef.Y)+4, 11, ColPhosphor)
		drawCenteredLabel(rPrune, "PRUNE", int32(rPrune.Y)+4, 11, ColAmber)
		drawCenteredLabel(rPin, "PLOT GPS", int32(rPin.Y)+4, 11, ColPhosphor)
		drawCenteredLabel(rClrWp, "CLR WP", int32(rClrWp.Y)+4, 11, ColAlert)
		rl.DrawText(fitTextToWidth(d.TopoStatus, 11, innerW-274), x+274, y+4, 11, ColAmber)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			switch {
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

		// Draw concentric hop-ring + Maidenhead bearing/range radar
		mapH := int32(p.Rect.Y+p.Rect.Height) - y - 16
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

	case PanelAI:
		innerW := p.Rect.Width - 20
		if innerW < 180 {
			innerW = 180
		}
		askW := float32(72)
		boxW := innerW - askW - 6
		if boxW < 90 {
			boxW = 90
		}
		rAskIn := rl.NewRectangle(float32(x), float32(y), boxW, 22)
		rAskBtn := rl.NewRectangle(float32(x)+boxW+6, float32(y), askW, 22)
		drawBevelBox(rAskIn, ColBg, ColAmber, ColBorderLo)
		drawBevelBox(rAskBtn, ColTitleAct, ColPhosphor, ColBorderLo)
		rl.DrawText(fitTextToWidth("ASK AI: "+d.LLMPrompt+"_", 12, boxW-10), int32(rAskIn.X)+6, int32(rAskIn.Y)+4, 12, ColPhosphor)
		drawCenteredLabel(rAskBtn, "QUERY", int32(rAskBtn.Y)+5, 11, ColPhosphor)

		if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rAskBtn) {
			d.askLocalLLMAsync()
			d.playChirp()
		}
		if d.Focused == PanelAI {
			readLineInput(&d.LLMPrompt, 180)
			if rl.IsKeyPressed(rl.KeyEnter) {
				d.askLocalLLMAsync()
				d.playChirp()
			}
		}
		y += 28

		d.mu.Lock()
		replyLines := append([]string(nil), d.LLMReply...)
		endpoint := d.LLMEndpoint
		d.mu.Unlock()
		if len(replyLines) == 0 {
			for _, hl := range []string{
				"Ask a question and press Enter. Your latest message, the field journal",
				"and matching lines from ~/.local/share/retic-de/docs/ are sent as context.",
				"",
				"Endpoint: " + endpoint,
			} {
				if y >= maxY {
					break
				}
				rl.DrawText(fitTextToWidth(hl, 11, innerW), x, y, 11, ColDim)
				y += 15
			}
		}
		for _, rlLine := range replyLines {
			if y >= maxY {
				break
			}
			rl.DrawText(fitTextToWidth(rlLine, 12, innerW), x, y, 12, ColAmber)
			y += 16
		}

	case PanelCapture:
		innerW := p.Rect.Width - 20
		if innerW < 180 {
			innerW = 180
		}
		btnW := (innerW - 24) / 5
		if btnW < 54 {
			btnW = 54
		}
		gap := float32(6)
		rSnapScr := rl.NewRectangle(float32(x), float32(y), btnW, 22)
		rSnapCam := rl.NewRectangle(float32(x)+(btnW+gap), float32(y), btnW, 22)
		rLora := rl.NewRectangle(float32(x)+2*(btnW+gap), float32(y), btnW, 22)
		rShare := rl.NewRectangle(float32(x)+3*(btnW+gap), float32(y), btnW, 22)
		rWall := rl.NewRectangle(float32(x)+4*(btnW+gap), float32(y), btnW, 22)

		loraLbl := "LORA:OFF"
		loraCol := ColDim
		if d.LoraCompact {
			loraLbl = "LORA:ON"
			loraCol = ColAmber
		}
		drawBevelBox(rSnapScr, ColTitleAct, ColPhosphor, ColBorderLo)
		drawBevelBox(rSnapCam, ColTitleAct, ColAmber, ColBorderLo)
		drawBevelBox(rLora, ColBg, loraCol, ColBorderLo)
		drawBevelBox(rShare, ColBg, ColPhosphor, ColBorderLo)
		drawBevelBox(rWall, ColBg, ColAmber, ColBorderLo)

		drawCenteredLabel(rSnapScr, "SCREEN", int32(rSnapScr.Y)+6, 10, ColPhosphor)
		drawCenteredLabel(rSnapCam, "WEBCAM", int32(rSnapCam.Y)+6, 10, ColAmber)
		drawCenteredLabel(rLora, loraLbl, int32(rLora.Y)+6, 10, loraCol)
		drawCenteredLabel(rShare, "SHARE", int32(rShare.Y)+6, 10, ColPhosphor)
		drawCenteredLabel(rWall, "WALLPPR", int32(rWall.Y)+6, 10, ColAmber)

		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			switch {
			case rl.CheckCollisionPointRec(mouse, rSnapScr):
				d.captureScreenAsync()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rSnapCam):
				d.captureWebcamAsync()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rLora):
				d.LoraCompact = !d.LoraCompact
				if d.LoraCompact {
					d.CaptureNote = "LORA COMPACT ON (320x240 gray JPG for low-bitrate RF)"
				} else {
					d.CaptureNote = "LORA COMPACT OFF (full resolution capture)"
				}
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rShare):
				d.shareLastCaptureAsync()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rWall):
				if d.LastCapturePath != "" {
					d.setWallpaper(d.LastCapturePath)
					d.saveConfig()
					d.CaptureNote = "WALLPAPER SET -> " + filepath.Base(d.LastCapturePath)
				} else {
					d.cycleWallpaper()
					d.CaptureNote = "CYCLED wallpaper (F6)"
				}
				d.playChirp()
			}
		}
		y += 30

		scanW := float32(74)
		halfW := (innerW - scanW - 16) / 2
		if halfW < 80 {
			halfW = 80
		}
		rDev := rl.NewRectangle(float32(x), float32(y), halfW, 20)
		rScan := rl.NewRectangle(float32(x)+halfW+8, float32(y), scanW, 20)
		rTgt := rl.NewRectangle(float32(x)+halfW+scanW+16, float32(y), halfW, 20)
		drawBevelBox(rDev, ColBg, ternaryCol(d.CaptureField == 1, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rScan, ColTitleAct, ColPhosphor, ColBorderLo)
		drawBevelBox(rTgt, ColBg, ternaryCol(d.CaptureField == 2, ColAmber, ColDim), ColBorderLo)
		rl.DrawText(fitTextToWidth("DEV: "+d.CamDevice, 11, halfW-8), int32(rDev.X)+5, int32(rDev.Y)+4, 11, ColPhosphor)
		drawCenteredLabel(rScan, "SCAN CAM", int32(rScan.Y)+4, 11, ColPhosphor)
		rl.DrawText(fitTextToWidth("TO: "+d.TransferDest, 11, halfW-8), int32(rTgt.X)+5, int32(rTgt.Y)+4, 11, ColAmber)

		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			switch {
			case rl.CheckCollisionPointRec(mouse, rDev):
				d.CaptureField = 1
			case rl.CheckCollisionPointRec(mouse, rScan):
				d.scanOrCycleVideoDevicesAsync()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rTgt):
				d.CaptureField = 2
			}
		}
		if d.Focused == PanelCapture {
			if rl.IsKeyPressed(rl.KeyTab) {
				if d.CaptureField == 1 {
					d.CaptureField = 2
				} else {
					d.CaptureField = 1
				}
			}
			if d.CaptureField == 1 {
				readLineInput(&d.CamDevice, 64)
			} else {
				readLineInput(&d.TransferDest, 64)
			}
		}
		y += 26

		d.mu.Lock()
		if len(d.CaptureFiles) == 0 {
			d.refreshCaptureGalleryLocked("")
		}
		capCount := len(d.CaptureFiles)
		capPos := d.CaptureIdx
		d.mu.Unlock()

		if y+22 < maxY {
			prevW := float32(52)
			nextW := float32(52)
			delPW := float32(46)
			rPrevCap := rl.NewRectangle(float32(x), float32(y), prevW, 18)
			rNextCap := rl.NewRectangle(float32(x)+prevW+5, float32(y), nextW, 18)
			rDelCap := rl.NewRectangle(float32(x)+prevW+nextW+10, float32(y), delPW, 18)
			drawBevelBox(rPrevCap, ColBg, ternaryCol(capCount > 1, ColPhosphor, ColDim), ColBorderLo)
			drawBevelBox(rNextCap, ColBg, ternaryCol(capCount > 1, ColPhosphor, ColDim), ColBorderLo)
			drawBevelBox(rDelCap, ColBg, ternaryCol(capCount > 0, ColAlert, ColDim), ColBorderLo)
			drawCenteredLabel(rPrevCap, "< PREV", int32(rPrevCap.Y)+4, 10, ternaryCol(capCount > 1, ColPhosphor, ColDim))
			drawCenteredLabel(rNextCap, "NEXT >", int32(rNextCap.Y)+4, 10, ternaryCol(capCount > 1, ColPhosphor, ColDim))
			drawCenteredLabel(rDelCap, "DEL", int32(rDelCap.Y)+4, 10, ternaryCol(capCount > 0, ColAlert, ColDim))
			stpW := float32(54)
			zomW := float32(44)
			rStpCap := rl.NewRectangle(float32(x)+prevW+nextW+delPW+15, float32(y), stpW, 18)
			rZomCap := rl.NewRectangle(float32(x)+prevW+nextW+delPW+stpW+20, float32(y), zomW, 18)
			stpLbl := "STP:OFF"
			stpCol := ColDim
			if d.CaptureStamp {
				stpLbl = "STP:ON"
				stpCol = ColPhosphor
			}
			zomLbl := "FIT"
			if d.CaptureZoom == 1 {
				zomLbl = "1:1"
			} else if d.CaptureZoom == 2 {
				zomLbl = "2X"
			}
			drawBevelBox(rStpCap, ColBg, stpCol, ColBorderLo)
			drawBevelBox(rZomCap, ColBg, ternaryCol(d.CaptureZoom > 0, ColAmber, ColDim), ColBorderLo)
			drawCenteredLabel(rStpCap, stpLbl, int32(rStpCap.Y)+4, 10, stpCol)
			drawCenteredLabel(rZomCap, zomLbl, int32(rZomCap.Y)+4, 10, ternaryCol(d.CaptureZoom > 0, ColAmber, ColDim))
			galLbl := ""
			if capCount > 0 {
				galLbl = fmt.Sprintf("%d/%d", capPos+1, capCount)
			}
			rl.DrawText(fitTextToWidth(galLbl, 10, innerW-prevW-nextW-delPW-stpW-zomW-28), int32(rZomCap.X+zomW)+6, int32(rPrevCap.Y)+4, 10, ColDim)
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
				if rl.CheckCollisionPointRec(mouse, rStpCap) {
					d.CaptureStamp = !d.CaptureStamp
					d.CaptureNote = ternaryStr(d.CaptureStamp, "FIELD STAMP ON (callsign + Maidenhead grid + time)", "FIELD STAMP OFF")
					d.playChirp()
				} else if rl.CheckCollisionPointRec(mouse, rZomCap) {
					d.CaptureZoom = (d.CaptureZoom + 1) % 3
					d.playChirp()
				}
			}
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
				if rl.CheckCollisionPointRec(mouse, rPrevCap) {
					d.stepCaptureGallery(-1)
					d.playChirp()
				} else if rl.CheckCollisionPointRec(mouse, rNextCap) {
					d.stepCaptureGallery(1)
					d.playChirp()
				} else if rl.CheckCollisionPointRec(mouse, rDelCap) {
					d.deleteCurrentCapturePhoto()
					d.playChirp()
				}
			}
			if d.Focused == PanelCapture {
				if rl.IsKeyPressed(rl.KeyLeft) {
					d.stepCaptureGallery(-1)
					d.playChirp()
				} else if rl.IsKeyPressed(rl.KeyRight) {
					d.stepCaptureGallery(1)
					d.playChirp()
				}
			}
			y += 22
		}

		if d.CaptureNote != "" && y < maxY {
			rl.DrawText(fitTextToWidth(d.CaptureNote, 11, innerW), x, y, 11, ColAmber)
			y += 16
		}
		if d.LastCapturePath != "" && y < maxY {
			rl.DrawText(fitTextToWidth("FILE: "+d.LastCapturePath, 11, innerW), x, y, 11, ColPhosphor)
			y += 16
			if d.LastCapturePath != d.PreviewPath {
				if d.PreviewTex.ID > 0 {
					rl.UnloadTexture(d.PreviewTex)
					d.PreviewTex = rl.Texture2D{}
				}
				tex := rl.LoadTexture(d.LastCapturePath)
				if tex.ID > 0 {
					d.PreviewTex = tex
				}
				d.PreviewPath = d.LastCapturePath
			}
		}

		availH := maxY - y - 4
		if d.PreviewTex.ID > 0 && availH > 32 && d.PreviewTex.Width > 0 && d.PreviewTex.Height > 0 {
			scaleW := innerW / float32(d.PreviewTex.Width)
			scaleH := float32(availH) / float32(d.PreviewTex.Height)
			scale := scaleW
			if scaleH < scale {
				scale = scaleH
			}
			if d.CaptureZoom == 1 {
				scale = 1.0
			} else if d.CaptureZoom == 2 {
				scale = 2.0
			}
			drawW := float32(d.PreviewTex.Width) * scale
			drawH := float32(d.PreviewTex.Height) * scale
			panX := float32(x)
			panY := float32(y)
			if drawW > innerW {
				panX -= float32(p.ScrollOffset) * 18
			}
			prevRect := rl.NewRectangle(panX, panY, drawW, drawH)
			rl.DrawTexturePro(
				d.PreviewTex,
				rl.NewRectangle(0, 0, float32(d.PreviewTex.Width), float32(d.PreviewTex.Height)),
				prevRect,
				rl.NewVector2(0, 0),
				0,
				rl.White,
			)
			rl.DrawRectangleLinesEx(prevRect, 1, ColBorderHi)
		} else if y < maxY {
			rl.DrawText(fitTextToWidth("Saved to ~/.local/share/retic-de/captures/ (LORA ON by default for RF)", 11, innerW), x, y, 11, ColDim)
		}

	case PanelNotes:
		innerW := p.Rect.Width - 20
		if innerW < 180 {
			innerW = 180
		}
		btnW := float32(74)
		gap := float32(5)
		rLogBtn := rl.NewRectangle(float32(x), float32(y), btnW, 20)
		rChkBtn := rl.NewRectangle(float32(x)+(btnW+gap), float32(y), btnW, 20)
		rToMsg := rl.NewRectangle(float32(x)+2*(btnW+gap), float32(y), btnW, 20)
		rToRrc := rl.NewRectangle(float32(x)+3*(btnW+gap), float32(y), btnW, 20)
		rToSos := rl.NewRectangle(float32(x)+4*(btnW+gap), float32(y), btnW, 20)
		if innerW < 5*btnW+4*gap {
			rToRrc = rl.NewRectangle(float32(x), float32(y)+24, btnW, 20)
			rToSos = rl.NewRectangle(float32(x)+(btnW+gap), float32(y)+24, btnW, 20)
			y += 24
		}
		drawBevelBox(rLogBtn, ColTitleAct, ColPhosphor, ColBorderLo)
		drawBevelBox(rChkBtn, ColBg, ColAmber, ColBorderLo)
		drawBevelBox(rToMsg, ColBg, ColPhosphor, ColBorderLo)
		drawBevelBox(rToRrc, ColBg, ColPhosphor, ColBorderLo)
		drawBevelBox(rToSos, ColBg, ColAlert, ColBorderLo)
		drawCenteredLabel(rLogBtn, "LOG", int32(rLogBtn.Y)+4, 11, ColPhosphor)
		drawCenteredLabel(rChkBtn, "CHKLIST", int32(rChkBtn.Y)+4, 11, ColAmber)
		drawCenteredLabel(rToMsg, "->MSG", int32(rToMsg.Y)+4, 11, ColPhosphor)
		drawCenteredLabel(rToRrc, "->RRC", int32(rToRrc.Y)+4, 11, ColPhosphor)
		drawCenteredLabel(rToSos, "->SOS", int32(rToSos.Y)+4, 11, ColAlert)

		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			switch {
			case rl.CheckCollisionPointRec(mouse, rLogBtn):
				d.appendJournalEntryAsync()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rChkBtn):
				d.appendFieldChecklistAsync()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rToMsg):
				if sn := d.selectedNoteText(); sn != "" {
					d.ComposeBody = sn
					d.ComposeMode = true
					d.openPanelByID(PanelLXMF)
					d.playChirp()
				}
			case rl.CheckCollisionPointRec(mouse, rToRrc):
				if sn := d.selectedNoteText(); sn != "" {
					d.RRCInput = sn
					d.RRCField = 1
					d.openPanelByID(PanelRRC)
					d.playChirp()
				}
			case rl.CheckCollisionPointRec(mouse, rToSos):
				if sn := d.selectedNoteText(); sn != "" {
					d.AlertInput = sn
					d.AlertField = 1
					d.openPanelByID(PanelAlerts)
					d.playChirp()
				}
			}
		}
		y += 26

		rNoteIn := rl.NewRectangle(float32(x), float32(y), innerW, 22)
		drawBevelBox(rNoteIn, ColBg, ColAmber, ColBorderLo)
		rl.DrawText(fitTextToWidth("SCRATCH: "+d.NoteInput+"_", 12, innerW-10), int32(rNoteIn.X)+6, int32(rNoteIn.Y)+4, 12, ColPhosphor)
		if d.Focused == PanelNotes {
			readLineInput(&d.NoteInput, 220)
			if rl.IsKeyPressed(rl.KeyEnter) {
				d.appendJournalEntryAsync()
				d.playChirp()
			}
		}
		y += 28

		if d.NoteStatus != "" && y < maxY {
			rl.DrawText(fitTextToWidth(d.NoteStatus, 11, innerW), x, y, 11, ColAmber)
			y += 16
		}

		nClrW := float32(44)
		nEndW := float32(44)
		nCpyW := float32(48)
		nFltW := innerW - nClrW - nEndW - nCpyW - 18
		if nFltW < 70 {
			nFltW = 70
		}
		rNFlt := rl.NewRectangle(float32(x), float32(y), nFltW, 19)
		rNClr := rl.NewRectangle(float32(x)+nFltW+6, float32(y), nClrW, 19)
		rNEnd := rl.NewRectangle(float32(x)+nFltW+nClrW+12, float32(y), nEndW, 19)
		rNCpy := rl.NewRectangle(float32(x)+nFltW+nClrW+nEndW+18, float32(y), nCpyW, 19)
		drawBevelBox(rNFlt, ColBg, ternaryCol(d.NoteFilterActive, ColAmber, ColDim), ColBorderLo)
		drawBevelBox(rNClr, ColBg, ColDim, ColBorderLo)
		drawBevelBox(rNEnd, ColBg, ColPhosphor, ColBorderLo)
		drawBevelBox(rNCpy, ColBg, ColAmber, ColBorderLo)
		cursorN := ""
		if d.NoteFilterActive && d.Focused == PanelNotes {
			cursorN = "_"
		}
		rl.DrawText(fitTextToWidth("FILTER: "+d.NoteFilter+cursorN, 11, nFltW-8), int32(rNFlt.X)+5, int32(rNFlt.Y)+3, 11, ColAmber)
		drawCenteredLabel(rNClr, "CLR", int32(rNClr.Y)+3, 11, ColDim)
		drawCenteredLabel(rNEnd, "END", int32(rNEnd.Y)+3, 11, ColPhosphor)
		drawCenteredLabel(rNCpy, "COPY", int32(rNCpy.Y)+3, 11, ColAmber)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			switch {
			case rl.CheckCollisionPointRec(mouse, rNFlt):
				d.NoteFilterActive = true
				d.Focused = PanelNotes
			case rl.CheckCollisionPointRec(mouse, rNClr):
				d.NoteFilter = ""
				d.NoteFilterActive = false
				p.ScrollOffset = 0
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rNEnd):
				if len(d.NotesLines) > 0 {
					p.ScrollOffset = maxInt(0, len(d.NotesLines)-4)
					d.SelectedNote = len(d.NotesLines) - 1
				}
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rNCpy):
				if sn := d.selectedNoteText(); sn != "" {
					copyToSystemClipboard(sn)
					d.NoteStatus = "COPIED selected note to clipboard"
				}
				d.playChirp()
			default:
				d.NoteFilterActive = false
			}
		}
		if d.Focused == PanelNotes && d.NoteFilterActive {
			readLineInput(&d.NoteFilter, 48)
		}
		y += 24

		d.mu.Lock()
		notesSnap := append([]string(nil), d.NotesLines...)
		selNote := d.SelectedNote
		d.mu.Unlock()

		var filteredNotes []int
		qNote := strings.ToLower(strings.TrimSpace(d.NoteFilter))
		for i, ln := range notesSnap {
			if qNote == "" || strings.Contains(strings.ToLower(ln), qNote) {
				filteredNotes = append(filteredNotes, i)
			}
		}

		startN := p.ScrollOffset
		if startN >= len(filteredNotes) {
			startN = 0
			p.ScrollOffset = 0
		}
		for fn := startN; fn < len(filteredNotes); fn++ {
			i := filteredNotes[fn]
			if y >= maxY {
				break
			}
			prefix := "  "
			col := ColPhosphor
			if i == selNote {
				prefix = "> "
				col = ColAmber
			}
			rl.DrawText(fitTextToWidth(prefix+notesSnap[i], 12, innerW), x, y, 12, col)
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) &&
				rl.CheckCollisionPointRec(mouse, rl.NewRectangle(float32(x), float32(y), innerW, 15)) {
				d.mu.Lock()
				d.SelectedNote = i
				d.mu.Unlock()
				d.playChirp()
			}
			y += 16
		}

	case PanelDM:
		innerW := p.Rect.Width - 20
		if innerW < 160 {
			innerW = 160
		}
		d.mu.Lock()
		dmHash := d.DMTargetHash
		dmAlias := d.DMTargetAlias
		dmNote := d.DMNote
		delete(d.DMUnreadPeers, strings.ToLower(dmHash))
		thread := append([]DMMessage(nil), d.DMThreads[strings.ToLower(dmHash)]...)
		var peerKeys []string
		for k := range d.DMThreads {
			if len(d.DMThreads[k]) > 0 {
				peerKeys = append(peerKeys, k)
			}
		}
		sort.Strings(peerKeys)
		unreadMap := make(map[string]bool, len(d.DMUnreadPeers))
		for k, v := range d.DMUnreadPeers {
			unreadMap[k] = v
		}
		d.mu.Unlock()

		if len(peerKeys) > 1 {
			tabX := float32(x)
			for _, pk := range peerKeys {
				if tabX+58 > float32(x)+innerW {
					break
				}
				lbl := d.resolveContactAlias(pk)
				if lbl == "" {
					if len(pk) > 8 {
						lbl = pk[:8]
					} else {
						lbl = pk
					}
				}
				badge := ""
				bCol := ColDim
				if unreadMap[pk] {
					badge = "*"
					bCol = ColAlert
				} else if strings.EqualFold(pk, dmHash) {
					bCol = ColAmber
				}
				rTab := rl.NewRectangle(tabX, float32(y), 56, 16)
				drawBevelBox(rTab, ColBg, bCol, ColBorderLo)
				drawCenteredLabel(rTab, lbl+badge, int32(rTab.Y)+3, 9, bCol)
				if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rTab) {
					d.openDirectMessageWithContact(pk, lbl)
					d.playChirp()
				}
				tabX += 60
			}
			y += 20
		}

		// Top chat header bar: [CONTACT: Alias / Hash] [PEER] [CALL] [VOX] [CLR]
		peerBtnW := float32(46)
		callBtnW := float32(46)
		voxBtnW := float32(42)
		clrBtnW := float32(38)
		hdrBoxW := innerW - peerBtnW - callBtnW - voxBtnW - clrBtnW - 16
		if hdrBoxW < 68 {
			hdrBoxW = 68
		}
		rDmPeerBox := rl.NewRectangle(float32(x), float32(y), hdrBoxW, 20)
		rDmPeerBtn := rl.NewRectangle(float32(x)+hdrBoxW+4, float32(y), peerBtnW, 20)
		rDmCallBtn := rl.NewRectangle(float32(x)+hdrBoxW+peerBtnW+8, float32(y), callBtnW, 20)
		rDmVoxBtn := rl.NewRectangle(float32(x)+hdrBoxW+peerBtnW+callBtnW+12, float32(y), voxBtnW, 20)
		rDmClrBtn := rl.NewRectangle(float32(x)+hdrBoxW+peerBtnW+callBtnW+voxBtnW+16, float32(y), clrBtnW, 20)

		callActive := d.VoiceCallState != "" && d.VoiceCallState != "IDLE"
		drawBevelBox(rDmPeerBox, ColBg, ternaryCol(d.DMField == 2, ColAmber, ColPhosphor), ColBorderLo)
		drawBevelBox(rDmPeerBtn, ColTitleAct, ColPhosphor, ColBorderLo)
		drawBevelBox(rDmCallBtn, ternaryCol(callActive, rl.NewColor(115, 18, 18, 255), ColTitleAct), ternaryCol(callActive, ColAlert, ColPhosphor), ColBorderLo)
		drawBevelBox(rDmVoxBtn, ColTitleAct, ColAmber, ColBorderLo)
		drawBevelBox(rDmClrBtn, ColBg, ColAlert, ColBorderLo)

		dispPeer := dmHash
		if dmAlias != "" && dmHash != "" {
			shortH := dmHash
			if len(shortH) > 10 {
				shortH = shortH[:10] + "..."
			}
			dispPeer = fmt.Sprintf("%s (%s)", dmAlias, shortH)
		} else if dispPeer == "" {
			dispPeer = "click PEER or paste LXMF hash"
		}
		rl.DrawText(fitTextToWidth("TO: "+dispPeer, 11, hdrBoxW-8), int32(rDmPeerBox.X)+5, int32(rDmPeerBox.Y)+4, 11, ColPhosphor)
		drawCenteredLabel(rDmPeerBtn, "PEER", int32(rDmPeerBtn.Y)+4, 11, ColPhosphor)
		drawCenteredLabel(rDmCallBtn, ternaryStr(callActive, "END", "CALL"), int32(rDmCallBtn.Y)+4, 11, ternaryCol(callActive, ColAmber, ColPhosphor))
		drawCenteredLabel(rDmVoxBtn, "VOX", int32(rDmVoxBtn.Y)+4, 11, ColAmber)
		drawCenteredLabel(rDmClrBtn, "CLR", int32(rDmClrBtn.Y)+4, 11, ColAlert)

		if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
			switch {
			case rl.CheckCollisionPointRec(mouse, rDmPeerBox):
				d.DMField = 2
			case rl.CheckCollisionPointRec(mouse, rDmPeerBtn):
				d.cycleDMContact()
				p.ScrollOffset = 0
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rDmCallBtn):
				if callActive {
					d.hangupVoiceCallAsync()
				} else {
					d.startVoiceCallAsync(dmHash, dmAlias)
				}
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, rDmVoxBtn):
				if dmHash != "" {
					d.openPanelByID(PanelTransfer)
					d.recordAndSendVoiceAsync(dmHash, dmAlias)
					d.playChirp()
				} else {
					d.DMNote = "ERR: select a contact first"
				}
			case rl.CheckCollisionPointRec(mouse, rDmClrBtn):
				if dmHash != "" {
					d.mu.Lock()
					delete(d.DMThreads, strings.ToLower(dmHash))
					d.DMNote = "CLEARED chat history"
					d.mu.Unlock()
					d.saveDMThreadsAsync()
					p.ScrollOffset = 0
					d.playChirp()
				}
			}
		}

		if dmNote != "" && y+22 < maxY {
			rl.DrawText(fitTextToWidth(dmNote, 11, innerW), x, y+22, 11, ColAmber)
			y += 38
		} else {
			y += 24
		}

		// Live chat transcript area (auto-scrolled to bottom, mouse wheel scrolls up)
		inputY := int32(p.Rect.Y+p.Rect.Height) - 30
		lineH := int32(18)
		maxVisible := int((inputY - 12 - y) / lineH)
		if maxVisible < 1 {
			maxVisible = 1
		}
		if len(thread) == 0 {
			if y < inputY-18 {
				rl.DrawText(fitTextToWidth("No messages yet. Type below and press ENTER to chat over LXMF.", 12, innerW), x, y, 12, ColDim)
			}
		} else {
			startIdx := len(thread) - maxVisible - p.ScrollOffset
			if startIdx < 0 {
				startIdx = 0
				if len(thread) <= maxVisible {
					p.ScrollOffset = 0
				}
			}
			for i := startIdx; i < len(thread); i++ {
				if y >= inputY-16 {
					break
				}
				m := thread[i]
				rowCol := ColPhosphor
				badge := ""
				if m.Outgoing {
					rowCol = ColAmber
					if m.Status != "" {
						badge = " [" + m.Status + "]"
					}
				}
				bodyTxt := strings.TrimSpace(m.Body)
				if bodyTxt == "" {
					bodyTxt = "(empty message)"
				}
				chatLine := fmt.Sprintf("[%s] <%s> %s%s", m.TS, m.Sender, bodyTxt, badge)
				rowW := innerW
				hasAtt := strings.TrimSpace(m.AttachmentPath) != ""
				if hasAtt {
					rowW -= 52
				}
				wrappedDM := wrapTextToWidth(chatLine, 13, rowW)
				if len(wrappedDM) == 0 {
					wrappedDM = []string{chatLine}
				}
				for wi, wln := range wrappedDM {
					if y >= inputY-16 {
						break
					}
					rl.DrawText(wln, x, y, 13, rowCol)
					if wi == 0 && hasAtt {
						rAttPlay := rl.NewRectangle(float32(x)+innerW-48, float32(y), 48, 15)
						drawBevelBox(rAttPlay, ColTitleAct, ColAmber, ColBorderLo)
						drawCenteredLabel(rAttPlay, "PLAY", int32(rAttPlay.Y)+3, 9, ColAmber)
						if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, rAttPlay) {
							playAudioFileAsync(m.AttachmentPath)
							d.playChirp()
						}
					}
					y += lineH
				}
			}
		}

		// Bottom chat input bar + [SEND] button
		if inputY > int32(p.Rect.Y)+48 {
			sendBtnW := float32(54)
			inW := innerW - sendBtnW - 6
			if inW < 80 {
				inW = 80
			}
			inputBox := rl.NewRectangle(float32(x), float32(inputY), inW, 22)
			sendBox := rl.NewRectangle(float32(x)+inW+6, float32(inputY), sendBtnW, 22)
			drawBevelBox(inputBox, ColBg, ternaryCol(d.DMField == 1, ColAmber, ColDim), ColBorderLo)
			drawBevelBox(sendBox, ColTitleAct, ColPhosphor, ColBorderLo)
			if rl.IsMouseButtonPressed(rl.MouseLeftButton) {
				if rl.CheckCollisionPointRec(mouse, inputBox) {
					d.DMField = 1
				} else if rl.CheckCollisionPointRec(mouse, sendBox) && strings.TrimSpace(d.DMInput) != "" {
					p.ScrollOffset = 0
					d.sendDirectChatMessage()
					d.playChirp()
				}
			}
			curIn := ""
			if d.Focused == PanelDM && d.DMField == 1 {
				curIn = "_"
			}
			rl.DrawText(fitTextToWidth("> "+d.DMInput+curIn, 13, inW-10), x+6, inputY+4, 13, ColAmber)
			drawCenteredLabel(sendBox, "SEND", int32(sendBox.Y)+5, 11, ColPhosphor)
			if d.Focused == PanelDM {
				if rl.IsKeyPressed(rl.KeyTab) {
					if d.DMField == 1 {
						d.DMField = 2
					} else {
						d.DMField = 1
					}
				}
				if d.DMField == 1 {
					readLineInput(&d.DMInput, 240)
					if rl.IsKeyPressed(rl.KeyEnter) && strings.TrimSpace(d.DMInput) != "" {
						p.ScrollOffset = 0
						d.sendDirectChatMessage()
						d.playChirp()
					}
				} else {
					readLineInput(&d.DMTargetHash, 64)
					if rl.IsKeyPressed(rl.KeyEnter) {
						d.mu.Lock()
						key := d.canonicalDMKeyLocked(d.DMTargetHash)
						d.DMTargetHash = key
						d.DMTargetAlias = ""
						for _, c := range d.Contacts {
							if strings.EqualFold(c.DestHash, key) && c.Alias != "" {
								d.DMTargetAlias = c.Alias
								break
							}
						}
						d.DMField = 1
						d.mu.Unlock()
						d.playChirp()
					}
				}
			}
		}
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

func parseCLIArgs(args []string) (logEnabled bool, logPath string, kiosk bool, checkOnly bool) {
	logEnabled = true
	if envPath := os.Getenv("RETIC_LOG_FILE"); envPath != "" {
		logPath = envPath
	}
	if strings.EqualFold(os.Getenv("RETIC_DEBUG"), "0") || strings.EqualFold(os.Getenv("RETIC_DEBUG"), "false") {
		logEnabled = false
	}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--no-log", "--quiet":
			logEnabled = false
		case "--kiosk", "--borderless":
			kiosk = true
		case "--check":
			checkOnly = true
		case "--log":
			logEnabled = true
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				logPath = args[i+1]
				i++
			}
		default:
			if strings.HasPrefix(args[i], "--log=") {
				logEnabled = true
				logPath = strings.TrimPrefix(args[i], "--log=")
			}
		}
	}
	return logEnabled, logPath, kiosk, checkOnly
}

func main() {
	logEnabled, logPath, kiosk, checkOnly := parseCLIArgs(os.Args[1:])
	log := newLogger(logPath, logEnabled)
	defer log.Close()

	if checkOnly {
		cfgPath := defaultConfigPath()
		_, cfgOk := loadWorkbenchConfig(cfgPath, log)
		cts := loadContacts(defaultContactsPath(), log)
		_, sockErr := bridgeRequestWithTimeout(defaultSocketPath(), map[string]any{"cmd": "get_identity"}, 500*time.Millisecond)
		fmt.Printf("CHECK: config=%v (%s) contacts=%d sock_reachable=%v\n", cfgOk, cfgPath, len(cts), sockErr == nil)
		if !cfgOk {
			os.Exit(1)
		}
		return
	}

	if kiosk {
		rl.SetConfigFlags(rl.FlagWindowUndecorated)
	}
	w, h := 1280, 720
	log.Logf("INFO", "starting retic-de (DISPLAY=%q, LIBGL_ALWAYS_SOFTWARE=%q, target=%dx%d)",
		os.Getenv("DISPLAY"), os.Getenv("LIBGL_ALWAYS_SOFTWARE"), w, h)

	rl.InitWindow(int32(w), int32(h), "retic-de")
	// raylib quits on Esc by default. Esc closes dialogs here, so a stray
	// press must not take the whole workbench (or X session) down with it;
	// exit goes through the PWR menu or the window manager.
	rl.SetExitKey(0)
	if !rl.IsWindowReady() {
		log.Logf("ERROR", "rl.InitWindow reported IsWindowReady() == false")
	}

	rl.InitAudioDevice()
	desk := newDesktop(log)
	defer func() {
		desk.stopBridgePoller()
		desk.closeAudio()
		log.Logf("DEBUG", "closing raylib window")
		rl.CloseWindow()
	}()
	desk.startBridgePoller()

	log.Logf("INFO", "window ready=%v screen=%dx%d render=%dx%d audioReady=%v sock=%s",
		rl.IsWindowReady(), rl.GetScreenWidth(), rl.GetScreenHeight(),
		rl.GetRenderWidth(), rl.GetRenderHeight(), desk.AudioReady, desk.sockPath)

	rl.SetTargetFPS(60)

	frame := uint64(0)
	for !rl.WindowShouldClose() {
		sw := int(rl.GetScreenWidth())
		sh := int(rl.GetScreenHeight())
		if sw != w || sh != h {
			log.Logf("DEBUG", "viewport size changed: %dx%d -> %dx%d (render=%dx%d)",
				w, h, sw, sh, rl.GetRenderWidth(), rl.GetRenderHeight())
		}
		if sw > 0 && sh > 0 {
			w, h = sw, sh
		}
		if frame == 0 || frame%300 == 0 {
			log.Logf("DEBUG", "frame=%d screen=%dx%d render=%dx%d panels=%d focused=%d",
				frame, w, h, rl.GetRenderWidth(), rl.GetRenderHeight(), len(desk.Panels), desk.Focused)
		}
		rl.BeginDrawing()
		rl.ClearBackground(ColBg)
		desk.updateAndDraw(w, h)
		rl.EndDrawing()
		frame++
	}
	desk.saveConfig()
	desk.saveDMThreads() // synchronous: the process exits right after
	log.Logf("INFO", "exiting cleanly after %d frames", frame)
}
