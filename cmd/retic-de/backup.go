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
	if dir := strings.TrimSpace(os.Getenv("RETIC_BACKUP_DIR")); dir != "" {
		return dir, false
	}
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
	secret := d.lockSecret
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
		manifest.WriteString(fmt.Sprintf("RETIC-DE BACKUP // %s // OPERATOR=%s\n", ts, callsign))
		if secret != "" {
			manifest.WriteString("ENCRYPTED: every file is AES-256-GCM (*.enc), key from the lock passphrase\n\n")
		} else {
			manifest.WriteString("NOT ENCRYPTED: no lock passphrase was set when this was made\n\n")
		}
		for _, f := range files {
			if _, statErr := os.Stat(f.src); statErr != nil {
				continue
			}
			if secret != "" {
				if err := writeEncryptedBackupFile(secret, f.src, f.dst+".enc"); err == nil {
					copied++
					manifest.WriteString(fmt.Sprintf("OK: %s -> %s.enc\n", f.src, filepath.Base(f.dst)))
				} else {
					manifest.WriteString(fmt.Sprintf("FAILED: %s (%v)\n", f.src, err))
				}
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
		note := fmt.Sprintf("%s BACKUP (%d files, encrypted) -> %s", destKind, copied, bundleDir)
		if secret == "" {
			note = fmt.Sprintf("%s BACKUP (%d files, NOT encrypted - set a passphrase in PWR) -> %s", destKind, copied, bundleDir)
		}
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
	override := strings.TrimSpace(os.Getenv("RETIC_BACKUP_DIR"))
	if user != "" && override == "" {
		roots = append(roots,
			filepath.Join("/media", user),
			filepath.Join("/run/media", user),
		)
	}
	home, err := os.UserHomeDir()
	switch {
	case override != "":
		roots = []string{override} // RETIC_BACKUP_DIR: look only there
	default:
		roots = append(roots, "/media", "/mnt")
		if err == nil && home != "" {
			roots = append(roots, filepath.Join(home, "retic-de-backups"))
		}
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
		isUSB := !strings.HasSuffix(base, "retic-de-backups") && base != override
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

// restoreBackupBundleAsync restores the newest bundle, decrypting it with the
// passphrase this session was unlocked with.
func (d *Desktop) restoreBackupBundleAsync() {
	d.mu.Lock()
	secret := d.lockSecret
	d.mu.Unlock()
	d.restoreBackupBundleWith(secret)
}

// writeEncryptedBackupFile encrypts src into dst (creating its directory).
func writeEncryptedBackupFile(pass, src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	blob, err := encryptBackup(pass, data)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	return os.WriteFile(dst, blob, 0o600)
}

// restoreBackupBundleWith restores the newest bundle. Encrypted files are all
// decrypted in memory before anything is written, so a wrong passphrase
// changes nothing; it opens the passphrase prompt instead.
func (d *Desktop) restoreBackupBundleWith(pass string) {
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

		type plan struct {
			dst  string
			data []byte
		}
		var plans []plan
		for _, f := range files {
			if blob, err := os.ReadFile(f.src + ".enc"); err == nil {
				if pass == "" {
					d.askBackupPassphrase("This backup is encrypted. Enter its passphrase.")
					return
				}
				plain, derr := decryptBackup(pass, blob)
				if derr != nil {
					d.askBackupPassphrase("Wrong passphrase for this backup. Nothing was changed.")
					return
				}
				plans = append(plans, plan{f.dst, plain})
				continue
			}
			if data, err := os.ReadFile(f.src); err == nil {
				plans = append(plans, plan{f.dst, data})
			}
		}
		restored := 0
		for _, pl := range plans {
			if _, dstErr := os.Stat(pl.dst); dstErr == nil {
				_ = copySingleFile(pl.dst, pl.dst+".bak")
			}
			_ = os.MkdirAll(filepath.Dir(pl.dst), 0o700)
			if err := writeFileAtomic(pl.dst, pl.data, 0o600); err == nil {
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

func (d *Desktop) askBackupPassphrase(note string) {
	d.mu.Lock()
	d.PassDialog = passDialogState{Open: true, Mode: passDialogBackup, Note: note}
	d.PowerNote = "RESTORE: waiting for the backup passphrase"
	d.ContactNote = d.PowerNote
	d.mu.Unlock()
}
