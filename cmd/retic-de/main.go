package main

import (
	"fmt"
	rl "github.com/gen2brain/raylib-go/raylib"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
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
	Locked    bool
	LockPin   string
	LockInput string
	// Passphrase lock (lock.go). LockHash is what config.toml stores;
	// lockSecret is the passphrase, in memory only, after an unlock.
	LockHash        string
	lockSecret      string
	lockChecking    bool
	lockNote        string
	lockFails       int
	lockUntil       time.Time
	PassDialog      passDialogState
	Wizard          wizardState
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
	PropHostEnabled   bool
	PropStoreMB       int
	PropHost          PropHostStats
	Groups            map[string][]string // group channels, as the bridge reports them
	PeerPositions     []PeerPosition      // Sideband location reports, from the bridge
	MapGeoView        bool
	MapZoom           int
	tiles             *tileCache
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
	cfg, haveConfig := loadWorkbenchConfig(d.configPath, log)
	d.applyConfig(cfg)
	if !haveConfig {
		d.openWizard() // first run
	}
	// With a passphrase set, the desktop starts locked.
	d.Locked = d.LockHash != ""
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

// backgroundTick does the periodic work that must not stop while the screen
// is locked: hardware and battery checks (including critical-battery
// shutdown), scheduled tasks, the auto-beacon and the delivery chime.
func (d *Desktop) backgroundTick() {
	if time.Since(d.LastHWPoll) > 10*time.Second {
		d.HardwareStatus = pollOffGridHardware()
		d.LastHWPoll = time.Now()
		d.checkScheduledTasksAndBattery()
	}
	d.mu.Lock()
	needChime := d.PendingDeliveryChime
	d.PendingDeliveryChime = false
	d.mu.Unlock()
	if needChime {
		d.playDeliveryChime()
	}
	d.maybeRunAutoBeacon()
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
	// Timers, battery protection and beacons keep running under the lock.
	d.backgroundTick()
	if d.modalScreen(screenW, screenH) {
		return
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

	idShort := d.Status.TransportID
	if len(idShort) > 12 {
		idShort = idShort[:12] + "..."
	}
	callsign := strings.TrimSpace(d.UserName)
	if callsign == "" {
		callsign = "OPERATOR"
	}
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
		d.lockScreenNow() // with no passphrase set this is a plain cover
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
		pmH := float32(192)
		if d.PowerNote != "" {
			pmH += 16
		}
		pm := rl.NewRectangle(float32(screenW-220), 28, 208, pmH)
		drawBevelBox(pm, ColPanel, ColAmber, ColBorderLo)
		rl.DrawText("SESSION & KIOSK POWER", int32(pm.X)+10, int32(pm.Y)+8, 12, ColAmber)

		bBak := rl.NewRectangle(pm.X+10, pm.Y+28, 188, 22)
		bImp := rl.NewRectangle(pm.X+10, pm.Y+54, 188, 22)
		bRst := rl.NewRectangle(pm.X+10, pm.Y+80, 188, 22)
		bExt := rl.NewRectangle(pm.X+10, pm.Y+106, 188, 22)
		bLock := rl.NewRectangle(pm.X+10, pm.Y+132, 91, 22)
		bPass := rl.NewRectangle(pm.X+107, pm.Y+132, 91, 22)
		bReb := rl.NewRectangle(pm.X+10, pm.Y+158, 91, 22)
		bOff := rl.NewRectangle(pm.X+107, pm.Y+158, 91, 22)
		d.mu.Lock()
		hasLock := d.LockHash != ""
		d.mu.Unlock()
		passLbl := "SET PASS"
		if hasLock {
			passLbl = "PASSPHRASE"
		}
		drawBevelBox(bLock, ColTitleAct, ColPhosphor, ColBorderLo)
		drawBevelBox(bPass, ColBg, ColAmber, ColBorderLo)
		drawCenteredLabel(bLock, ternaryStr(hasLock, "LOCK NOW", "COVER"), int32(bLock.Y)+5, 11, ColPhosphor)
		drawCenteredLabel(bPass, passLbl, int32(bPass.Y)+5, 11, ColAmber)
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
			rl.DrawText(fitTextToWidth(d.PowerNote, 10, 188), int32(pm.X)+10, int32(pm.Y)+188, 10, ColDim)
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
			case rl.CheckCollisionPointRec(mouse, bLock):
				d.PowerMenuOpen = false
				d.lockScreenNow()
				d.playChirp()
			case rl.CheckCollisionPointRec(mouse, bPass):
				d.PowerMenuOpen = false
				d.openPassDialog(passDialogSet, nil)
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

	if d.HelpOverlayOpen {
		helpRows := [][2]string{
			{"Ctrl+K / F9", "Command palette"},
			{"F1", "This help"},
			{"F2", "CRT scanlines on/off"},
			{"F3", "Cycle theme (green, amber, mono)"},
			{"F4", "Reset to the default layout"},
			{"F5", "Refresh telemetry and topology"},
			{"F6", "Next wallpaper"},
			{"F12", "Lock the screen (a cover if no passphrase)"},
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
