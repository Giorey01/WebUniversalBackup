// Package android talks to Android phones through adb: it lists them, reads
// their model, system, battery and storage, and pairs them over Wi-Fi.
package android

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Transport is a phone as adb lists it.
type Transport struct {
	ID    string // what -s takes: a USB serial, ip:port or an mDNS name
	State string // device, unauthorized, offline, ...
	USB   bool
	Model string
}

// Bridge is what the detector and the agent need from adb.
type Bridge interface {
	Devices(ctx context.Context) ([]Transport, error)
	Shell(ctx context.Context, transport, command string) (string, error)
	Connect(ctx context.Context, addr string) error
	Disconnect(ctx context.Context, addr string) error
	Pair(ctx context.Context, addr, code string) (serial string, err error)
}

// ADB runs the adb command line tool.
type ADB struct {
	Bin     string
	Env     []string // extra environment, e.g. ANDROID_USER_HOME for the keys
	Timeout time.Duration
}

// ErrNoADB means the adb program is not installed.
var ErrNoADB = errors.New("adb is not installed")

// Available reports whether the adb program can be found.
func (a ADB) Available() bool {
	_, err := exec.LookPath(a.Bin)
	return err == nil
}

func (a ADB) run(ctx context.Context, args ...string) (string, error) {
	timeout := a.Timeout
	if timeout == 0 {
		timeout = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, a.Bin, args...)
	cmd.Env = append(cmd.Environ(), a.Env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if errors.Is(err, exec.ErrNotFound) {
		return "", ErrNoADB
	}
	text := out.String()
	if len(text) > 1<<20 {
		text = text[:1<<20]
	}
	if err != nil {
		return text, fmt.Errorf("adb %s: %w: %s", args[0], err, firstLine(text))
	}
	return text, nil
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

func (a ADB) Devices(ctx context.Context) ([]Transport, error) {
	out, err := a.run(ctx, "devices", "-l")
	if err != nil {
		return nil, err
	}
	return ParseDevices(out), nil
}

// ParseDevices reads the output of `adb devices -l`.
func ParseDevices(out string) []Transport {
	var list []Transport
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || strings.HasPrefix(line, "List of") || strings.HasPrefix(line, "*") {
			continue
		}
		t := Transport{ID: f[0], State: f[1]}
		for _, kv := range f[2:] {
			k, v, _ := strings.Cut(kv, ":")
			switch k {
			case "usb":
				t.USB = true
			case "model":
				t.Model = strings.ReplaceAll(v, "_", " ")
			}
		}
		list = append(list, t)
	}
	return list
}

func (a ADB) Shell(ctx context.Context, transport, command string) (string, error) {
	return a.run(ctx, "-s", transport, "shell", command)
}

func (a ADB) Connect(ctx context.Context, addr string) error {
	out, err := a.run(ctx, "connect", addr)
	if err != nil {
		return err
	}
	if !strings.Contains(out, "connected to") {
		return fmt.Errorf("adb connect: %s", firstLine(out))
	}
	return nil
}

func (a ADB) Disconnect(ctx context.Context, addr string) error {
	_, err := a.run(ctx, "disconnect", addr)
	return err
}

var pairedRe = regexp.MustCompile(`Successfully paired to \S+ \[guid=([^\]]+)\]`)

func (a ADB) Pair(ctx context.Context, addr, code string) (string, error) {
	out, err := a.run(ctx, "pair", addr, code)
	if err != nil {
		return "", err
	}
	m := pairedRe.FindStringSubmatch(out)
	if m == nil {
		return "", fmt.Errorf("adb pair: %s", firstLine(out))
	}
	return SerialFromServiceName(m[1]), nil
}

// SerialFromServiceName extracts the serial from an adb mDNS name or pairing
// guid, "adb-<serial>-<random>"; "" when the name has another shape.
func SerialFromServiceName(name string) string {
	rest, ok := strings.CutPrefix(name, "adb-")
	if !ok {
		return ""
	}
	i := strings.LastIndexByte(rest, '-')
	if i <= 0 {
		return ""
	}
	return rest[:i]
}
