package main

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
