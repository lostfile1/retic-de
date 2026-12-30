package main

import (
	"fmt"
	"strings"
	"time"
)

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
