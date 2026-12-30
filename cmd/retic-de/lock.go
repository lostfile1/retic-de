package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"
)

// Passphrase lock and backup encryption.
//
// The passphrase itself is never stored. config.toml keeps a salted
// PBKDF2-HMAC-SHA256 hash ("pbkdf2-sha256$<iterations>$<salt>$<hash>"), and
// after a successful unlock the passphrase is kept in memory only, so backups
// can be encrypted with it (AES-256-GCM, key derived per file with its own
// salt). This protects the screen and the backup files; it is not disk
// encryption, so someone with the machine and a shell can still read the
// files in your home directory.

const (
	lockKDFIterations = 600000 // OWASP 2023 guidance for PBKDF2-HMAC-SHA256
	lockMinLength     = 8
	backupMagic       = "RETICDE-ENC1\n"
)

// pbkdf2SHA256 implements PBKDF2 (RFC 8018) with HMAC-SHA256. It is written
// out here because the standard library only gained crypto/pbkdf2 in Go 1.24
// and this project builds with 1.22.
func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	prf := hmac.New(sha256.New, password)
	hLen := prf.Size()
	blocks := (keyLen + hLen - 1) / hLen
	out := make([]byte, 0, blocks*hLen)
	buf := make([]byte, 4)
	u := make([]byte, hLen)
	for block := 1; block <= blocks; block++ {
		prf.Reset()
		prf.Write(salt)
		binary.BigEndian.PutUint32(buf, uint32(block))
		prf.Write(buf)
		u = prf.Sum(u[:0])
		t := make([]byte, hLen)
		copy(t, u)
		for n := 2; n <= iter; n++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(u[:0])
			for i := range t {
				t[i] ^= u[i]
			}
		}
		out = append(out, t...)
	}
	return out[:keyLen]
}

func randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := rand.Read(b)
	return b, err
}

// hashPassphrase returns the string stored in config.toml.
func hashPassphrase(pass string) (string, error) {
	salt, err := randomBytes(16)
	if err != nil {
		return "", err
	}
	sum := pbkdf2SHA256([]byte(pass), salt, lockKDFIterations, 32)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", lockKDFIterations, enc.EncodeToString(salt), enc.EncodeToString(sum)), nil
}

// verifyPassphrase checks pass against a stored hash in constant time.
func verifyPassphrase(stored, pass string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1000 || iter > 10000000 {
		return false
	}
	enc := base64.RawStdEncoding
	salt, err1 := enc.DecodeString(parts[2])
	want, err2 := enc.DecodeString(parts[3])
	if err1 != nil || err2 != nil || len(want) == 0 {
		return false
	}
	got := pbkdf2SHA256([]byte(pass), salt, iter, len(want))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// encryptBackup seals data for a backup file:
// magic | iterations (4) | salt (16) | nonce (12) | AES-256-GCM ciphertext.
func encryptBackup(pass string, data []byte) ([]byte, error) {
	salt, err := randomBytes(16)
	if err != nil {
		return nil, err
	}
	nonce, err := randomBytes(12)
	if err != nil {
		return nil, err
	}
	gcm, err := backupCipher(pass, salt, lockKDFIterations)
	if err != nil {
		return nil, err
	}
	out := []byte(backupMagic)
	out = binary.BigEndian.AppendUint32(out, lockKDFIterations)
	out = append(out, salt...)
	out = append(out, nonce...)
	return gcm.Seal(out, nonce, data, []byte(backupMagic)), nil
}

var errBackupPassphrase = errors.New("wrong passphrase or damaged file")

func decryptBackup(pass string, blob []byte) ([]byte, error) {
	head := len(backupMagic) + 4 + 16 + 12
	if len(blob) < head+16 || string(blob[:len(backupMagic)]) != backupMagic {
		return nil, errors.New("not a retic-de encrypted backup file")
	}
	p := blob[len(backupMagic):]
	iter := int(binary.BigEndian.Uint32(p[:4]))
	if iter < 1000 || iter > 10000000 {
		return nil, errors.New("backup file has an invalid header")
	}
	salt, nonce, sealed := p[4:20], p[20:32], p[32:]
	gcm, err := backupCipher(pass, salt, iter)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, nonce, sealed, []byte(backupMagic))
	if err != nil {
		return nil, errBackupPassphrase
	}
	return plain, nil
}

func backupCipher(pass string, salt []byte, iter int) (cipher.AEAD, error) {
	key := pbkdf2SHA256([]byte(pass), salt, iter, 32)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// lockDelay is how long to wait after the given number of failed attempts:
// none for the first three, then 2s, 4s, 8s ... capped at 60s.
func lockDelay(fails int) time.Duration {
	if fails < 3 {
		return 0
	}
	d := time.Duration(1<<uint(minInt(fails-2, 6))) * time.Second
	if d > time.Minute {
		d = time.Minute
	}
	return d
}

// ---------------------------------------------------------------------------
// Screens. Each one replaces the whole desktop while it is up, so the panels
// underneath never run and cannot receive the keys typed here.
// ---------------------------------------------------------------------------

type passDialogMode int

const (
	passDialogSet    passDialogMode = iota // set or change the lock passphrase
	passDialogBackup                       // passphrase for an encrypted backup to restore
	passDialogRemove                       // confirm removing the lock
)

type passDialogState struct {
	Open   bool
	Mode   passDialogMode
	Fields [3]string // current, new, confirm (Backup/Remove use [0] only)
	Focus  int
	Note   string
	Busy   bool
	// OnDone, when set, runs after a passphrase is successfully set
	// (the setup wizard uses it to move on).
	OnDone func(d *Desktop)
}

// modalScreen draws the lock or passphrase screen if one is up and reports
// whether it did; the caller then skips the rest of the frame.
func (d *Desktop) modalScreen(screenW, screenH int) bool {
	if d.Locked {
		d.drawWallpaper(screenW, screenH)
		d.drawLockScreen(screenW, screenH)
		return true
	}
	if d.PassDialog.Open {
		d.drawWallpaper(screenW, screenH)
		d.drawPassDialog(screenW, screenH)
		return true
	}
	if d.Wizard.Open {
		d.drawWallpaper(screenW, screenH)
		d.drawWizard(screenW, screenH)
		return true
	}
	return false
}

func maskedText(s string) string { return strings.Repeat("*", len(s)) }

func (d *Desktop) lockScreenNow() {
	d.mu.Lock()
	d.Locked = true
	d.LockInput = ""
	d.lockNote = ""
	d.mu.Unlock()
}

func (d *Desktop) drawLockScreen(screenW, screenH int) {
	d.mu.Lock()
	hash := d.LockHash
	callsign := strings.TrimSpace(d.UserName)
	checking := d.lockChecking
	note := d.lockNote
	until := d.lockUntil
	d.mu.Unlock()
	if callsign == "" {
		callsign = "OPERATOR"
	}
	rl.DrawRectangle(0, 0, int32(screenW), int32(screenH), rl.NewColor(8, 12, 11, 236))
	box := rl.NewRectangle(float32(screenW)/2-220, float32(screenH)/2-92, 440, 184)
	drawBevelBox(box, ColPanel, ColAmber, ColBorderLo)
	bx, by := int32(box.X)+18, int32(box.Y)
	rl.DrawText(time.Now().Format("15:04"), bx, by+16, 28, ColPhosphor)
	rl.DrawText(time.Now().Format("Mon 2 Jan 2006"), bx+92, by+28, 12, ColDim)
	rl.DrawText("Operator: "+callsign, bx, by+56, 13, ColPhosphor)

	if hash == "" {
		// No passphrase: F12 is only a privacy cover.
		rl.DrawText("SCREEN COVERED", bx, by+88, 14, ColAmber)
		rl.DrawText("Press Enter or F12 to return.", bx, by+114, 12, ColPhosphor)
		rl.DrawText("No passphrase is set, so this is not a lock. Set one in PWR.", bx, by+150, 10, ColDim)
		if rl.IsKeyPressed(rl.KeyEnter) || rl.IsKeyPressed(rl.KeyF12) || rl.IsKeyPressed(rl.KeyEscape) {
			d.mu.Lock()
			d.Locked = false
			d.mu.Unlock()
			d.playChirp()
		}
		return
	}

	rl.DrawText("LOCKED", bx, by+88, 14, ColAmber)
	field := rl.NewRectangle(float32(bx), float32(by+110), box.Width-36, 24)
	drawBevelBox(field, ColBg, ColAmber, ColBorderLo)
	cursor := "_"
	if (time.Now().UnixMilli()/500)%2 == 0 {
		cursor = " "
	}
	rl.DrawText("PASSPHRASE: "+maskedText(d.LockInput)+cursor, int32(field.X)+8, int32(field.Y)+6, 12, ColPhosphor)

	wait := time.Until(until)
	status := "Type your passphrase and press Enter."
	statusCol := ColDim
	switch {
	case checking:
		status = "Checking..."
	case wait > 0:
		status = fmt.Sprintf("Too many attempts. Try again in %ds.", int(wait.Seconds())+1)
		statusCol = ColAlert
	case note != "":
		status = note
		statusCol = ColAlert
	}
	rl.DrawText(fitTextToWidth(status, 11, box.Width-36), bx, by+146, 11, statusCol)
	if checking || wait > 0 {
		for rl.GetCharPressed() > 0 { // drop keys typed while waiting
		}
		return
	}
	readLineInputMasked(&d.LockInput, 128)
	if rl.IsKeyPressed(rl.KeyEnter) && d.LockInput != "" {
		attempt := d.LockInput
		d.mu.Lock()
		d.lockChecking = true
		d.mu.Unlock()
		go func() {
			ok := verifyPassphrase(hash, attempt) // ~0.5s on purpose
			d.mu.Lock()
			defer d.mu.Unlock()
			d.lockChecking = false
			if ok {
				d.Locked = false
				d.LockInput = ""
				d.lockNote = ""
				d.lockFails = 0
				d.lockSecret = attempt
				d.log.Logf("INFO", "screen unlocked")
				return
			}
			d.lockFails++
			d.LockInput = ""
			d.lockNote = "Wrong passphrase."
			d.lockUntil = time.Now().Add(lockDelay(d.lockFails))
			d.log.Logf("WARN", "failed unlock attempt %d", d.lockFails)
		}()
	}
}

// readLineInputMasked is readLineInput for passphrases: it also accepts
// '~' and keeps everything else the same.
func readLineInputMasked(buf *string, maxLen int) {
	for key := rl.GetCharPressed(); key > 0; key = rl.GetCharPressed() {
		if key >= 32 && key <= 126 && len(*buf) < maxLen {
			*buf += string(rune(key))
		}
	}
	if rl.IsKeyPressed(rl.KeyBackspace) && len(*buf) > 0 {
		*buf = (*buf)[:len(*buf)-1]
	}
}

func (d *Desktop) openPassDialog(mode passDialogMode, onDone func(d *Desktop)) {
	d.PassDialog = passDialogState{Open: true, Mode: mode, OnDone: onDone}
	d.mu.Lock()
	if mode == passDialogSet && d.LockHash == "" {
		d.PassDialog.Focus = 1 // nothing to confirm yet
	}
	d.mu.Unlock()
}

func (d *Desktop) drawPassDialog(screenW, screenH int) {
	pd := &d.PassDialog
	d.mu.Lock()
	hasLock := d.LockHash != ""
	busy, note := pd.Busy, pd.Note // written by the checking goroutine
	d.mu.Unlock()

	type fieldDef struct {
		idx   int
		label string
	}
	var title, help string
	var fields []fieldDef
	switch pd.Mode {
	case passDialogSet:
		title = "SET LOCK PASSPHRASE"
		if hasLock {
			title = "CHANGE LOCK PASSPHRASE"
			fields = append(fields, fieldDef{0, "CURRENT"})
		}
		fields = append(fields, fieldDef{1, "NEW"}, fieldDef{2, "AGAIN"})
		help = fmt.Sprintf("At least %d characters. Asked for at start-up and after F12; also encrypts USB backups. There is no recovery if you forget it.", lockMinLength)
	case passDialogBackup:
		title = "BACKUP PASSPHRASE"
		fields = []fieldDef{{0, "PASSPHRASE"}}
		help = "This backup is encrypted with a different passphrase. Enter the one that was set when it was made."
	case passDialogRemove:
		title = "REMOVE LOCK"
		fields = []fieldDef{{0, "CURRENT"}}
		help = "F12 becomes a plain screen cover and start-up no longer asks. New backups will not be encrypted."
	}

	rl.DrawRectangle(0, 0, int32(screenW), int32(screenH), rl.NewColor(8, 12, 11, 220))
	boxH := float32(96 + len(fields)*32 + 58)
	box := rl.NewRectangle(float32(screenW)/2-230, float32(screenH)/2-boxH/2, 460, boxH)
	drawBevelBox(box, ColPanel, ColAmber, ColBorderLo)
	bx, by := int32(box.X)+18, int32(box.Y)
	rl.DrawText(title, bx, by+14, 14, ColAmber)
	helpLines := wrapTextToWidth(help, 10, box.Width-36)
	for i, ln := range helpLines {
		if i >= 3 {
			break
		}
		rl.DrawText(ln, bx, by+38+int32(i*13), 10, ColDim)
	}

	mouse := rl.GetMousePosition()
	fy := by + 86
	for _, f := range fields {
		r := rl.NewRectangle(float32(bx)+96, float32(fy), box.Width-36-96, 24)
		col := ColDim
		if pd.Focus == f.idx {
			col = ColAmber
		}
		drawBevelBox(r, ColBg, col, ColBorderLo)
		rl.DrawText(f.label, bx, fy+6, 12, col)
		txt := maskedText(pd.Fields[f.idx])
		if pd.Focus == f.idx && !busy {
			txt += "_"
		}
		rl.DrawText(fitTextToWidth(txt, 12, r.Width-12), int32(r.X)+8, fy+6, 12, ColPhosphor)
		if rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, r) {
			pd.Focus = f.idx
		}
		fy += 32
	}

	okR := rl.NewRectangle(box.X+box.Width-18-196, float32(fy+6), 96, 22)
	cancelR := rl.NewRectangle(box.X+box.Width-18-96, float32(fy+6), 96, 22)
	okLbl := "SAVE"
	if pd.Mode == passDialogBackup {
		okLbl = "RESTORE"
	} else if pd.Mode == passDialogRemove {
		okLbl = "REMOVE"
	}
	drawBevelBox(okR, ColTitleAct, ColAmber, ColBorderLo)
	drawBevelBox(cancelR, ColBg, ColDim, ColBorderLo)
	drawCenteredLabel(okR, okLbl, int32(okR.Y)+5, 11, ColAmber)
	drawCenteredLabel(cancelR, "CANCEL", int32(cancelR.Y)+5, 11, ColPhosphor)
	noteCol := ColAlert
	if busy {
		noteCol = ColDim
	}
	rl.DrawText(fitTextToWidth(note, 11, okR.X-float32(bx)-8), bx, int32(okR.Y)+5, 11, noteCol)

	if busy {
		for rl.GetCharPressed() > 0 {
		}
		return
	}
	if rl.IsKeyPressed(rl.KeyEscape) || (rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, cancelR)) {
		*pd = passDialogState{}
		d.playChirp()
		return
	}
	if rl.IsKeyPressed(rl.KeyTab) && len(fields) > 1 {
		for i, f := range fields {
			if f.idx == pd.Focus {
				pd.Focus = fields[(i+1)%len(fields)].idx
				break
			}
		}
	}
	readLineInputMasked(&pd.Fields[pd.Focus], 128)
	submit := rl.IsKeyPressed(rl.KeyEnter) || (rl.IsMouseButtonPressed(rl.MouseLeftButton) && rl.CheckCollisionPointRec(mouse, okR))
	if !submit {
		return
	}
	// Enter on a field that is not the last one moves on instead of submitting.
	if rl.IsKeyPressed(rl.KeyEnter) && pd.Focus != fields[len(fields)-1].idx {
		for i, f := range fields {
			if f.idx == pd.Focus {
				pd.Focus = fields[i+1].idx
				break
			}
		}
		return
	}
	d.submitPassDialog(hasLock)
}

func (d *Desktop) submitPassDialog(hasLock bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	pd := &d.PassDialog
	cur, nw, again := pd.Fields[0], pd.Fields[1], pd.Fields[2]
	switch pd.Mode {
	case passDialogSet:
		if len(nw) < lockMinLength {
			pd.Note = fmt.Sprintf("Use at least %d characters.", lockMinLength)
			return
		}
		if nw != again {
			pd.Note = "The two new passphrases differ."
			pd.Fields[2] = ""
			pd.Focus = 2
			return
		}
	case passDialogRemove, passDialogBackup:
		if cur == "" {
			pd.Note = "Enter the passphrase."
			return
		}
	}
	pd.Busy = true
	pd.Note = "Working..."
	mode := pd.Mode
	onDone := pd.OnDone
	stored := d.LockHash
	go func() {
		fail := func(msg string) {
			d.mu.Lock()
			d.PassDialog.Busy = false
			d.PassDialog.Note = msg
			d.mu.Unlock()
		}
		switch mode {
		case passDialogSet:
			if hasLock && !verifyPassphrase(stored, cur) {
				fail("Current passphrase is wrong.")
				return
			}
			h, err := hashPassphrase(nw)
			if err != nil {
				fail("ERR: " + err.Error())
				return
			}
			d.mu.Lock()
			d.LockHash = h
			d.lockSecret = nw
			d.PassDialog = passDialogState{}
			d.PowerNote = "LOCK PASSPHRASE SAVED (F12 now locks)"
			d.mu.Unlock()
			d.saveConfig()
			d.log.Logf("INFO", "lock passphrase set")
			if onDone != nil {
				onDone(d)
			}
		case passDialogRemove:
			if !verifyPassphrase(stored, cur) {
				fail("Passphrase is wrong.")
				return
			}
			d.mu.Lock()
			d.LockHash = ""
			d.lockSecret = ""
			d.PassDialog = passDialogState{}
			d.PowerNote = "LOCK REMOVED (F12 is a screen cover again)"
			d.mu.Unlock()
			d.saveConfig()
			d.log.Logf("INFO", "lock passphrase removed")
		case passDialogBackup:
			d.mu.Lock()
			d.PassDialog = passDialogState{}
			d.mu.Unlock()
			d.restoreBackupBundleWith(cur)
		}
	}()
}
