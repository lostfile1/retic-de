package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// Operating-system differences (Linux and FreeBSD).

// serialPortGlobs are where USB serial adapters (RNodes) appear:
// Linux ttyUSB*/ttyACM*, FreeBSD cuaU* (call-out side of ttyU*), macOS cu.usb*.
var serialPortGlobs = []string{"/dev/ttyACM*", "/dev/ttyUSB*", "/dev/cuaU*", "/dev/cu.usb*"}

func findSerialPorts() []string {
	var out []string
	for _, pat := range serialPortGlobs {
		if m, err := filepath.Glob(pat); err == nil {
			out = append(out, m...)
		}
	}
	return out
}

// batteryStatus reports the charge in percent and whether the battery is
// charging or discharging. ok is false when there is no battery.
func batteryStatus() (pct int, charging, discharging bool, ok bool) {
	if runtime.GOOS == "freebsd" {
		life, err1 := exec.Command("sysctl", "-n", "hw.acpi.battery.life").Output()
		state, err2 := exec.Command("sysctl", "-n", "hw.acpi.battery.state").Output()
		if err1 != nil || err2 != nil {
			return 0, false, false, false
		}
		return parseFreeBSDBattery(string(life), string(state))
	}
	entries, err := os.ReadDir("/sys/class/power_supply")
	if err != nil {
		return 0, false, false, false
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
		val, convErr := strconv.Atoi(strings.TrimSpace(string(capBytes)))
		if convErr != nil {
			continue
		}
		stBytes, _ := os.ReadFile(filepath.Join("/sys/class/power_supply", name, "status"))
		st := strings.TrimSpace(string(stBytes))
		return val, strings.EqualFold(st, "Charging"), strings.EqualFold(st, "Discharging"), true
	}
	return 0, false, false, false
}

// parseFreeBSDBattery reads `sysctl -n hw.acpi.battery.life` (percent, -1
// without a battery) and `hw.acpi.battery.state` (bit 0 discharging, bit 1
// charging, bit 2 critical; 7 means not present).
func parseFreeBSDBattery(life, state string) (pct int, charging, discharging bool, ok bool) {
	l, err1 := strconv.Atoi(strings.TrimSpace(life))
	s, err2 := strconv.Atoi(strings.TrimSpace(state))
	if err1 != nil || err2 != nil || l < 0 || l > 100 || s == 7 {
		return 0, false, false, false
	}
	return l, s&2 != 0, s&1 != 0, true
}

// powerCommand returns the command that powers off or reboots the machine.
// On FreeBSD, shutdown(8) works for root and members of the operator group.
func powerCommand(action string) []string {
	if runtime.GOOS == "freebsd" {
		if action == "reboot" {
			return []string{"shutdown", "-r", "now"}
		}
		return []string{"shutdown", "-p", "now"}
	}
	return []string{"systemctl", action}
}

func runPowerCommand(action string) error {
	c := powerCommand(action)
	return exec.Command(c[0], c[1:]...).Start()
}

// processAlive reports whether a process with this pid exists (no /proc needed).
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

func batteryLabel() string {
	pct, charging, discharging, ok := batteryStatus()
	if !ok {
		return "AC/PWR"
	}
	flag := ""
	if charging {
		flag = "+"
	} else if discharging {
		flag = "-"
	}
	return fmt.Sprintf("BAT:%d%%%s", pct, flag)
}

// defaultAudioDevices is the fallback list when the bridge can't be asked.
func defaultAudioDevices() []string {
	if runtime.GOOS == "freebsd" {
		return []string{"oss:/dev/dsp|OSS Default"}
	}
	return []string{"pulse:default|Pulse Default", "alsa:default|ALSA Default"}
}

// pythonInterpreter picks the Python that runs the bridge: $RETIC_PYTHON,
// then python3, then a versioned python3.X (FreeBSD's python311 package
// installs only python3.11 unless the python3 meta-package is added).
func pythonInterpreter() string {
	if p := strings.TrimSpace(os.Getenv("RETIC_PYTHON")); p != "" {
		if strings.HasPrefix(p, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				p = filepath.Join(home, p[2:])
			}
		}
		return p
	}
	if p, err := exec.LookPath("python3"); err == nil {
		return p
	}
	for minor := 14; minor >= 9; minor-- {
		if p, err := exec.LookPath(fmt.Sprintf("python3.%d", minor)); err == nil {
			return p
		}
	}
	return "python3"
}
