package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLatLonToMaidenhead(t *testing.T) {
	cases := []struct {
		lat, lon float64
		want     string
	}{
		{41.714775, -72.727260, "FN31pr"}, // ARRL HQ, Newington CT
		{51.4779, -0.0015, "IO91xl"},      // Greenwich
		{-33.8568, 151.2153, "QF56od"},    // Sydney
		{90, 180, "RR99xx"},               // clamped at the edge
		{-90, -180, "AA00aa"},
	}
	for _, c := range cases {
		if got := latLonToMaidenhead(c.lat, c.lon); got != c.want {
			t.Errorf("latLonToMaidenhead(%v, %v) = %q, want %q", c.lat, c.lon, got, c.want)
		}
	}
}

func TestHaversineKmAndBearing(t *testing.T) {
	// London -> Paris is ~344 km, heading roughly south-east.
	km, brg := haversineKmAndBearing(51.5074, -0.1278, 48.8566, 2.3522)
	if math.Abs(km-343.5) > 3 {
		t.Errorf("distance = %.1f km, want ~343.5", km)
	}
	if brg < 140 || brg > 155 {
		t.Errorf("bearing = %.1f deg, want ~148", brg)
	}
	if km, _ := haversineKmAndBearing(10, 20, 10, 20); km != 0 {
		t.Errorf("same point distance = %v, want 0", km)
	}
}

func TestExtractHexHash(t *testing.T) {
	const h = "4f91e02c8810ab44c9102e8831fa0911"
	for in, want := range map[string]string{
		"<" + h + ">":            h,
		"  " + h + "  ":          h,
		"peer " + h + " (2 hop)": h,
		"too short deadbeef":     "",
		"":                       "",
	} {
		if got := extractHexHash(in); got != want {
			t.Errorf("extractHexHash(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseLatLonFromText(t *testing.T) {
	lat, lon, ok := parseLatLonFromText("SOS at 41.7148, -72.7273 need help")
	if !ok || math.Abs(lat-41.7148) > 1e-6 || math.Abs(lon+72.7273) > 1e-6 {
		t.Errorf("got %v %v %v", lat, lon, ok)
	}
	if _, _, ok := parseLatLonFromText("no coordinates here"); ok {
		t.Error("expected no coordinates")
	}
}

func TestWorkbenchShellOnlyRunsAllowlistedCommands(t *testing.T) {
	log := newLogger("", false)
	defer log.Close()
	for _, cmd := range []string{"rm -rf /tmp/x", "sh -c id", "/bin/ls", "uname;id", "python3 -c 1"} {
		out := strings.Join(runShellCommand(log, cmd), "\n")
		if !strings.Contains(out, "restricted") {
			t.Errorf("command %q was not blocked: %q", cmd, out)
		}
	}
	if out := runShellCommand(log, "help"); len(out) == 0 {
		t.Error("help returned nothing")
	}
}

func TestWriteFileAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := writeFileAtomic(path, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(path, []byte("two"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "two" {
		t.Fatalf("content = %q, err = %v", got, err)
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", st.Mode().Perm())
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("temp files left behind: %v", entries)
	}
	if err := writeFileAtomic(filepath.Join(dir, "missing", "x"), []byte("x"), 0o600); err == nil {
		t.Error("expected an error for a missing directory")
	}
}

func TestParseCLIArgs(t *testing.T) {
	t.Setenv("RETIC_LOG_FILE", "")
	t.Setenv("RETIC_DEBUG", "")
	logOn, path, kiosk, check := parseCLIArgs([]string{"--kiosk", "--log", "/tmp/x.log", "--check"})
	if !logOn || path != "/tmp/x.log" || !kiosk || !check {
		t.Errorf("got %v %q %v %v", logOn, path, kiosk, check)
	}
	if logOn, _, _, _ := parseCLIArgs([]string{"--quiet"}); logOn {
		t.Error("--quiet should disable logging")
	}
}

func TestLegacySampleDataIsDropped(t *testing.T) {
	contacts := []Contact{
		{Alias: "RELAY-NORTH", DestHash: "4f91e02c8810ab44c9102e8831fa0911"},
		{Alias: "Real Friend", DestHash: "00112233445566778899aabbccddeeff"},
		{Alias: "FIELD-UNIT-02", DestHash: "<9B12A88140E27C118F09D23A551C04BE>"},
	}
	kept, removed := dropLegacySampleContacts(contacts)
	if removed != 2 || len(kept) != 1 || kept[0].Alias != "Real Friend" {
		t.Errorf("contacts: kept=%v removed=%d", kept, removed)
	}
	bms, removed := dropLegacySampleBookmarks([]string{
		"4f91e02c8810ab44c9102e8831fa0911|/page/index.mu",
		"00112233445566778899aabbccddeeff|/page/index.mu",
	})
	if removed != 1 || len(bms) != 1 {
		t.Errorf("bookmarks: kept=%v removed=%d", bms, removed)
	}
}

func TestOnlyShellTrustedContactsReachTheAllowlist(t *testing.T) {
	contacts := []Contact{
		{Alias: "Stranger from +ADD ALL", DestHash: "00112233445566778899aabbccddeeff"},
		{Alias: "Admin", DestHash: "<AABBCCDDEEFF00112233445566778899>", Shell: true},
		{Alias: "Loud friend", DestHash: "ffeeddccbbaa99887766554433221100", Priority: true},
		{Alias: "No address", DestHash: "", Shell: true},
	}
	got := shellTrustedHashes(contacts)
	if len(got) != 1 || got[0] != "aabbccddeeff00112233445566778899" {
		t.Errorf("allowlist = %v", got)
	}
	if got := shellTrustedHashes(nil); got == nil || len(got) != 0 {
		t.Errorf("empty contact list must give an empty (non-nil) allowlist, got %#v", got)
	}
}

func TestContactTrustSurvivesSaveAndLoad(t *testing.T) {
	dir := t.TempDir()
	log := newLogger("", false)
	defer log.Close()
	d := &Desktop{log: log, contactsPath: filepath.Join(dir, "contacts.toml")}
	d.Contacts = []Contact{
		{Alias: "Admin", DestHash: "aabbccddeeff00112233445566778899", Shell: true, Priority: true},
		{Alias: "Plain", DestHash: "00112233445566778899aabbccddeeff", Mute: true},
	}
	d.saveContacts()
	got := loadContacts(d.contactsPath, log)
	if len(got) != 2 || !got[0].Shell || !got[0].Priority || got[1].Shell || !got[1].Mute {
		t.Fatalf("round trip lost settings: %+v", got)
	}
	// A contacts file from before trust levels grants nobody a shell.
	old := "[[contact]]\nalias = \"Old\"\ndest = \"00112233445566778899aabbccddeeff\"\npriority = true\n"
	if err := os.WriteFile(d.contactsPath, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadContacts(d.contactsPath, log); len(got) != 1 || got[0].Shell {
		t.Fatalf("legacy contact must not be shell-trusted: %+v", got)
	}
}

func TestGrantingShellAccessTakesTwoPresses(t *testing.T) {
	dir := t.TempDir()
	log := newLogger("", false)
	defer log.Close()
	d := &Desktop{log: log, contactsPath: filepath.Join(dir, "contacts.toml")}
	d.Contacts = []Contact{
		{Alias: "Admin", DestHash: "aabbccddeeff00112233445566778899"},
		{Alias: "Short", DestHash: "aabbccdd"},
	}
	d.toggleContactRight("shell")
	if d.Contacts[0].Shell {
		t.Fatal("one press must not grant shell access")
	}
	d.toggleContactRight("shell")
	if !d.Contacts[0].Shell {
		t.Fatalf("second press should grant: %q", d.ContactNote)
	}
	d.toggleContactRight("shell")
	if d.Contacts[0].Shell {
		t.Fatal("revoking should be immediate")
	}
	d.SelectedContact = 1
	d.toggleContactRight("shell")
	d.toggleContactRight("shell")
	if d.Contacts[1].Shell {
		t.Fatal("a truncated address must never be shell-trusted")
	}
	d.toggleContactRight("priority")
	d.toggleContactRight("mute")
	if d.Contacts[1].Priority || !d.Contacts[1].Mute {
		t.Fatalf("mute should replace priority: %+v", d.Contacts[1])
	}
}

func TestFirstRunGetsConfigDefaults(t *testing.T) {
	log := newLogger("", false)
	defer log.Close()
	cfg, ok := loadWorkbenchConfig(filepath.Join(t.TempDir(), "missing.toml"), log)
	if ok {
		t.Fatal("a missing file should report ok=false")
	}
	if cfg.LoraRegion != "US915" || cfg.LLMEndpoint == "" {
		t.Errorf("defaults missing: region=%q endpoint=%q", cfg.LoraRegion, cfg.LLMEndpoint)
	}
	if cfg.AlertCoords != "" {
		t.Errorf("there must be no default position, got %q", cfg.AlertCoords)
	}
	if got := positionOrUnknown("  "); got != "position unknown" {
		t.Errorf("positionOrUnknown = %q", got)
	}
}

func TestPBKDF2MatchesRFC7914Vector(t *testing.T) {
	// RFC 7914 section 11: PBKDF2-HMAC-SHA256, P="passwd", S="salt", c=1, dkLen=64.
	want := "55ac046e56e3089fec1691c22544b605f94185216dde0465e68b9d57c20dacbc" +
		"49ca9cccf179b645991664b39d77ef317c71b845b1e30bd509112041d3a19783"
	got := fmt.Sprintf("%x", pbkdf2SHA256([]byte("passwd"), []byte("salt"), 1, 64))
	if got != want {
		t.Fatalf("pbkdf2 = %s", got)
	}
	// RFC 7914: P="Password", S="NaCl", c=80000, dkLen=64.
	want = "4ddcd8f60b98be21830cee5ef22701f9641a4418d04c0414aeff08876b34ab56" +
		"a1d425a1225833549adb841b51c9b3176a272bdebba1d078478f62b397f33c8d"
	got = fmt.Sprintf("%x", pbkdf2SHA256([]byte("Password"), []byte("NaCl"), 80000, 64))
	if got != want {
		t.Fatalf("pbkdf2 (80000) = %s", got)
	}
}

func TestPassphraseHashVerify(t *testing.T) {
	h, err := hashPassphrase("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "pbkdf2-sha256$600000$") || strings.Contains(h, "correct") {
		t.Fatalf("unexpected hash format: %s", h)
	}
	if !verifyPassphrase(h, "correct horse") {
		t.Fatal("right passphrase rejected")
	}
	for _, bad := range []string{"correct hors", "Correct horse", ""} {
		if verifyPassphrase(h, bad) {
			t.Fatalf("wrong passphrase %q accepted", bad)
		}
	}
	h2, _ := hashPassphrase("correct horse")
	if h2 == h {
		t.Fatal("hashes must be salted")
	}
	for _, junk := range []string{"", "plain", "pbkdf2-sha256$1$aa$bb", "pbkdf2-sha256$600000$!!$??", "md5$1$a$b"} {
		if verifyPassphrase(junk, "x") {
			t.Fatalf("malformed hash %q accepted", junk)
		}
	}
}

func TestBackupEncryption(t *testing.T) {
	data := []byte("identity key bytes \x00\x01\x02")
	blob, err := encryptBackup("hunter22", data)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(blob), "identity key") {
		t.Fatal("ciphertext contains the plaintext")
	}
	got, err := decryptBackup("hunter22", blob)
	if err != nil || string(got) != string(data) {
		t.Fatalf("round trip failed: %v", err)
	}
	if _, err := decryptBackup("hunter23", blob); err == nil {
		t.Fatal("wrong passphrase decrypted")
	}
	tampered := append([]byte(nil), blob...)
	tampered[len(tampered)-1] ^= 1
	if _, err := decryptBackup("hunter22", tampered); err == nil {
		t.Fatal("tampered file decrypted")
	}
	if _, err := decryptBackup("hunter22", []byte("not a backup")); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestLockDelayBacksOff(t *testing.T) {
	for fails, want := range map[int]time.Duration{0: 0, 2: 0, 3: 2 * time.Second, 4: 4 * time.Second, 8: time.Minute, 50: time.Minute} {
		if got := lockDelay(fails); got != want {
			t.Errorf("lockDelay(%d) = %v, want %v", fails, got, want)
		}
	}
}

func TestLockHashSurvivesConfigSaveAndStartsLocked(t *testing.T) {
	dir := t.TempDir()
	log := newLogger("", false)
	defer log.Close()
	h, _ := hashPassphrase("long enough")
	d := &Desktop{log: log, configPath: filepath.Join(dir, "config.toml"), LockHash: h}
	d.saveConfig()
	cfg, ok := loadWorkbenchConfig(d.configPath, log)
	if !ok || cfg.LockHash != h {
		t.Fatalf("lock hash not round-tripped: %q", cfg.LockHash)
	}
	raw, _ := os.ReadFile(d.configPath)
	if strings.Contains(string(raw), "long enough") {
		t.Fatal("passphrase written to config")
	}
}

func TestEncryptedBackupExportAndRestore(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	backups := filepath.Join(t.TempDir(), "usb")
	t.Setenv("RETIC_BACKUP_DIR", backups)
	log := newLogger("", false)
	defer log.Close()
	idPath := filepath.Join(home, ".reticulum", "retic_de_identity")
	if err := os.MkdirAll(filepath.Dir(idPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(idPath, []byte("SECRET-IDENTITY"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &Desktop{log: log, configPath: filepath.Join(home, "config.toml"), contactsPath: filepath.Join(home, "contacts.toml"), lockSecret: "field passphrase"}
	d.exportBackupBundleAsync()
	waitFor(t, func() bool { d.mu.Lock(); defer d.mu.Unlock(); return strings.Contains(d.PowerNote, "BACKUP (") })
	var bundle string
	for i := 0; i < 100 && bundle == ""; i++ {
		time.Sleep(50 * time.Millisecond)
		bundle, _ = findLatestBackupBundle()
		if bundle != "" {
			if _, err := os.Stat(filepath.Join(bundle, "MANIFEST.txt")); err != nil {
				bundle = ""
			}
		}
	}
	if bundle == "" {
		t.Fatal("no backup bundle written")
	}
	enc, err := os.ReadFile(filepath.Join(bundle, "reticulum", "retic_de_identity.enc"))
	if err != nil || strings.Contains(string(enc), "SECRET") {
		t.Fatalf("identity not stored encrypted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(bundle, "reticulum", "retic_de_identity")); err == nil {
		t.Fatal("plaintext identity left in the bundle")
	}

	// Wrong passphrase: nothing is written, the prompt opens.
	if err := os.WriteFile(idPath, []byte("NEW-IDENTITY"), 0o600); err != nil {
		t.Fatal(err)
	}
	d.restoreBackupBundleWith("not it")
	waitFor(t, func() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.PassDialog.Open })
	if b, _ := os.ReadFile(idPath); string(b) != "NEW-IDENTITY" {
		t.Fatal("wrong passphrase must not change any file")
	}
	// Right passphrase restores it.
	d.PassDialog = passDialogState{}
	d.restoreBackupBundleWith("field passphrase")
	// Wait for the restore to finish completely (it also writes .bak files),
	// not just for the identity file, or temp-dir cleanup races it.
	waitFor(t, func() bool { d.mu.Lock(); defer d.mu.Unlock(); return strings.Contains(d.PowerNote, "RESTORED") })
	if b, _ := os.ReadFile(idPath); string(b) != "SECRET-IDENTITY" {
		t.Fatal("identity not restored")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	// Generous: key stretching is slow on emulated CI machines (the FreeBSD
	// VM), and the loop returns as soon as the condition holds.
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("condition not met in time")
}

func TestGuessLoraRegionFromTimeZone(t *testing.T) {
	for tz, want := range map[string]string{
		"America/New_York": "US915", "US/Pacific": "US915", "Europe/Berlin": "EU868",
		"Australia/Sydney": "AU915", "Asia/Tokyo": "AS923", "Asia/Shanghai": "CN470",
		"Africa/Lagos": "EU868", "": "", "Etc/UTC": "",
	} {
		if got := guessLoraRegion(tz); got != want {
			t.Errorf("guessLoraRegion(%q) = %q, want %q", tz, got, want)
		}
	}
	for _, r := range loraRegions {
		if r != "OFF" && !strings.HasPrefix(loraRegionSummary(r), r+":") {
			t.Errorf("region %s has no summary", r)
		}
	}
}

func TestPropHostSummaryAndConfig(t *testing.T) {
	if s := propHostSummary(false, PropHostStats{}, 500); !strings.Contains(s, "off") {
		t.Errorf("off summary: %q", s)
	}
	if s := propHostSummary(true, PropHostStats{}, 500); !strings.Contains(s, "starts when") {
		t.Errorf("pending summary: %q", s)
	}
	s := propHostSummary(true, PropHostStats{On: true, Count: 3, Bytes: 2048, Peers: 1, Served: 2}, 50)
	for _, want := range []string{"3 msg", "2.0 KB / 50 MB", "1 peers", "served 2"} {
		if !strings.Contains(s, want) {
			t.Errorf("summary %q lacks %q", s, want)
		}
	}
	dir := t.TempDir()
	log := newLogger("", false)
	defer log.Close()
	d := &Desktop{log: log, configPath: filepath.Join(dir, "config.toml"), PropHostEnabled: true, PropStoreMB: 64}
	d.saveConfig()
	cfg, _ := loadWorkbenchConfig(d.configPath, log)
	if !cfg.PropHostEnabled || cfg.PropStoreMB != 64 {
		t.Fatalf("prop host settings not round-tripped: %+v %d", cfg.PropHostEnabled, cfg.PropStoreMB)
	}
}

func TestGroupCommands(t *testing.T) {
	log := newLogger("", false)
	defer log.Close()
	d := &Desktop{log: log, sockPath: filepath.Join(t.TempDir(), "none.sock"), RRCChannel: "#mesh"}
	d.Contacts = []Contact{
		{Alias: "Alice", DestHash: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		{Alias: "Bob", DestHash: "<BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB>"},
	}
	if normalizeChannel("Team!") != "#team" || normalizeChannel("###") != "" {
		t.Fatal("normalizeChannel")
	}
	if !d.handleRRCCommand("/group #team alice BOB alice") {
		t.Fatal("not handled")
	}
	if d.RRCChannel != "#team" || len(d.Groups["#team"]) != 2 || d.Groups["#team"][1] != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("group not created: ch=%s groups=%v", d.RRCChannel, d.Groups)
	}
	d.handleRRCCommand("/group #x carol")
	if !strings.Contains(d.RRCNote, "unknown: carol") {
		t.Fatalf("unknown member not reported: %q", d.RRCNote)
	}
	d.handleRRCCommand("/remove alice")
	if got := d.Groups["#team"]; len(got) != 1 || got[0][0] != 'b' {
		t.Fatalf("remove failed: %v", got)
	}
	d.handleRRCCommand("/add cccccccccccccccccccccccccccccccc")
	if len(d.Groups["#team"]) != 2 {
		t.Fatalf("add by address failed: %v", d.Groups["#team"])
	}
	if d.handleRRCCommand("hello everyone") {
		t.Fatal("plain text treated as a command")
	}
	if list := d.rrcChannelList(); len(list) != 2 || list[0] != "#mesh" || list[1] != "#team" {
		t.Fatalf("channel list: %v", list)
	}
	d.cycleRRCChannel()
	if d.RRCChannel != "#mesh" {
		t.Fatalf("cycle: %s", d.RRCChannel)
	}
}

func TestMercatorAndScale(t *testing.T) {
	// Tile (z=10) containing central London is x=511, y=340 (standard slippy map numbering).
	px, py := mercatorPx(51.5074, -0.1278, 10)
	if int(px)/256 != 511 || int(py)/256 != 340 {
		t.Fatalf("London tile = %d/%d", int(px)/256, int(py)/256)
	}
	// Equator, zoom 0: the whole world is one 256 px tile, centred.
	if x, y := mercatorPx(0, 0, 0); math.Abs(x-128) > 1e-6 || math.Abs(y-128) > 1e-6 {
		t.Fatalf("origin = %v,%v", x, y)
	}
	if mpp := metersPerPixel(0, 0); math.Abs(mpp-156543.03) > 0.1 {
		t.Fatalf("mpp = %v", mpp)
	}
	label, px2 := niceScale(10, 100) // 10 m/px, up to 100 px = 1000 m
	if label != "1 km" || math.Abs(px2-100) > 1e-9 {
		t.Fatalf("niceScale = %q %v", label, px2)
	}
	if label, _ := niceScale(3, 100); label != "200 m" {
		t.Fatalf("niceScale(3) = %q", label)
	}
}

func TestPlatformHelpers(t *testing.T) {
	for _, c := range []struct {
		life, state string
		pct         int
		chg, dis    bool
		ok          bool
	}{
		{"87\n", "2\n", 87, true, false, true}, // charging
		{"40", "1", 40, false, true, true},     // discharging
		{"12", "5", 12, false, true, true},     // discharging + critical
		{"100", "0", 100, false, false, true},  // full, on AC
		{"-1", "7", 0, false, false, false},    // no battery
		{"junk", "1", 0, false, false, false},
	} {
		pct, chg, dis, ok := parseFreeBSDBattery(c.life, c.state)
		if pct != c.pct || chg != c.chg || dis != c.dis || ok != c.ok {
			t.Errorf("parseFreeBSDBattery(%q,%q) = %d %v %v %v", c.life, c.state, pct, chg, dis, ok)
		}
	}
	if !processAlive(os.Getpid()) || processAlive(-1) || processAlive(1<<22+12345) {
		t.Error("processAlive")
	}
	if c := powerCommand("reboot"); len(c) == 0 {
		t.Error("powerCommand")
	}
}

func TestPythonInterpreterOverride(t *testing.T) {
	t.Setenv("RETIC_PYTHON", "/opt/py/bin/python")
	if got := pythonInterpreter(); got != "/opt/py/bin/python" {
		t.Fatalf("got %q", got)
	}
	t.Setenv("RETIC_PYTHON", "")
	if got := pythonInterpreter(); got == "" {
		t.Fatal("empty interpreter")
	}
}
