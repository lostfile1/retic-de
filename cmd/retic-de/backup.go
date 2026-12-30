package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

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
