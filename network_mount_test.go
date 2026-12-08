package kvm

import (
	"errors"
	"testing"
)

func netSettings() NetMountSettings {
	return NetMountSettings{Protocol: "cifs", Server: "nas", Share: "isos", Path: `linux\a.iso`, Username: "bob", Password: "pw"}
}

func TestCheckNetworkSettings(t *testing.T) {
	s := netSettings()
	if err := checkNetworkSettings(&s); err != nil || s.Path != "linux/a.iso" {
		t.Fatalf("valid settings: %v, path %q", err, s.Path)
	}
	for name, change := range map[string]func(*NetMountSettings){
		"comma in share (ip= injection)": func(s *NetMountSettings) { s.Share = "isos,ip=203.0.113.9" },
		"comma in domain":                func(s *NetMountSettings) { s.Domain = "X,vers=1.0" },
		"comma in username":              func(s *NetMountSettings) { s.Username = "bob,sec=none" },
		"newline in password":            func(s *NetMountSettings) { s.Password = "a\ndomain=x" },
		"server option":                  func(s *NetMountSettings) { s.Server = "-o" },
		"path traversal":                 func(s *NetMountSettings) { s.Path = "../etc/a.iso" },
		"smbclient command in path":      func(s *NetMountSettings) { s.Path = `a.iso"; rm x; "` },
		"not an image":                   func(s *NetMountSettings) { s.Path = "notes.txt" },
		"unknown protocol":               func(s *NetMountSettings) { s.Protocol = "nfs" },
	} {
		s := netSettings()
		change(&s)
		if checkNetworkSettings(&s) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestPasswordMaskOnlyForSavedShare(t *testing.T) {
	ensureConfigLoaded()
	saved := netSettings()
	config.NetworkMount = &saved
	defer func() { config.NetworkMount = nil }()

	s := netSettings()
	s.Password = netPassMask
	if err := checkNetworkSettings(&s); err != nil || s.Password != "pw" {
		t.Fatalf("mask for the saved share: %v, %q", err, s.Password)
	}
	for _, change := range []func(*NetMountSettings){
		func(s *NetMountSettings) { s.Server = "evil" },
		func(s *NetMountSettings) { s.Share = "C$" },
		func(s *NetMountSettings) { s.Domain = "OTHER" },
	} {
		s := netSettings()
		s.Password = netPassMask
		change(&s)
		if checkNetworkSettings(&s) == nil {
			t.Errorf("mask resolved for %+v", s)
		}
	}
}

func TestToolMessageAndLs(t *testing.T) {
	out := "mount error(13): Permission denied\nRefer to the mount.cifs(8) manual page (e.g. man mount.cifs)"
	if got := toolMessage(out, errors.New("exit 32")); got != "wrong username or password" {
		t.Errorf("toolMessage = %q", got)
	}
	m := smbLsLine.FindStringSubmatch("  Windows 11 x64.ISO                  A 6812706816  Mon Nov  3 09:01:02 2025")
	if m == nil || m[1] != "Windows 11 x64.ISO" || m[2] != "6812706816" {
		t.Errorf("ls line: %q", m)
	}
}

func TestRedactRPCParams(t *testing.T) {
	params := map[string]any{"settings": map[string]any{"password": "pw"}, "mode": "CDROM"}
	got := redactRPCParams(params).(map[string]any)
	if got["settings"].(map[string]any)["password"] != "[redacted]" || params["settings"].(map[string]any)["password"] != "pw" {
		t.Errorf("redact: %v, original %v", got, params)
	}
}
