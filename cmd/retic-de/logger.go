package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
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
