package csm

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sivert-io/cs2-server-manager/src/internal/license"
	"github.com/sivert-io/cs2-server-manager/src/internal/readyup"
)

const testLicenseKey = "ATL1.eyJ2IjoxfQ.c2lnbmF0dXJl"

func TestWriteServerLicenseSetAndClear(t *testing.T) {
	dir := t.TempDir()
	path := readyup.ConfigPath(dir)
	// Ready Up's own settings in the file are kept.
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	orig := `{"version": 1, "settings": {"readyup_license_accepted": "commercial", "language": "de"}, "plugins": {"fleet": {"url": "https://x"}}}`
	if err := os.WriteFile(path, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := writeServerLicenseWith(dir, testLicenseKey, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	c, err := readyup.ReadConfig(path)
	if err != nil || c.Setting(ReadyUpLicenseCvar) != testLicenseKey {
		t.Fatalf("config = %+v err = %v", c, err)
	}
	if c.Setting("language") != "de" || c.Setting("readyup_license_accepted") != "commercial" || c.Plugin("fleet", "url") != "https://x" {
		t.Fatalf("other settings lost: %+v", c)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, want 600", fi.Mode().Perm())
	}

	// The lease and the license state go next to the key.
	state := &CheckinState{Status: "replaced", StopsOn: "2026-10-11"}
	if err := writeServerLicenseWith(dir, testLicenseKey, testLicenseKey, state, ""); err != nil {
		t.Fatal(err)
	}
	c, _ = readyup.ReadConfig(path)
	if c.Setting(readyUpLeaseCvar) != testLicenseKey || c.Setting(readyUpStateCvar) != "replaced 2026-10-11" {
		t.Fatalf("lease/state = %+v", c.Settings)
	}

	// Clearing takes the key, lease and state out and leaves the rest.
	if err := writeServerLicenseWith(dir, "", "", nil, ""); err != nil {
		t.Fatal(err)
	}
	c, _ = readyup.ReadConfig(path)
	if c.Setting(ReadyUpLicenseCvar) != "" || c.Setting(readyUpLeaseCvar) != "" || c.Setting(readyUpStateCvar) != "" || c.Setting("language") != "de" {
		t.Fatalf("after clear: %+v", c.Settings)
	}
}

func TestWriteServerLicenseRefusesNonKeys(t *testing.T) {
	dir := t.TempDir()
	if err := writeServerLicenseWith(dir, `x"; rcon_password "pwned`, "", nil, ""); err == nil {
		t.Fatal("a non-key was written")
	}
	if _, err := os.Stat(readyup.ConfigPath(dir)); !os.IsNotExist(err) {
		t.Fatal("file written for a non-key")
	}
}

func TestClearLicenseWithoutConfigWritesNothing(t *testing.T) {
	dir := t.TempDir()
	if err := writeServerLicenseWith(dir, "", "", nil, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(readyup.ConfigPath(dir)); !os.IsNotExist(err) {
		t.Fatal("clearing created a config.json")
	}
}

func TestLicenseSettingsRoundTrip(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CSM_ROOT", root)
	s, err := LoadLicenseSettings()
	if err != nil || s.Key != "" {
		t.Fatalf("missing file: %+v %v", s, err)
	}
	if err := saveLicenseSettings(LicenseSettings{Key: testLicenseKey}, "nobody"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(root, "license.json"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v %v", fi, err)
	}
	s, err = LoadLicenseSettings()
	if err != nil || s.Key != testLicenseKey {
		t.Fatalf("got %+v %v", s, err)
	}
}

func TestSetAndClearLicenseKey(t *testing.T) {
	t.Setenv("CSM_ROOT", t.TempDir())
	t.Setenv("CS2_USER", "csm-test-user-that-does-not-exist")
	var out bytes.Buffer
	if _, err := SetLicenseKey(&out, "not a key"); err == nil {
		t.Fatal("stored a non-key")
	}
	s, err := SetLicenseKey(&out, "  "+testLicenseKey+"\n")
	if err != nil {
		t.Fatal(err)
	}
	// Stored even though it does not verify (unknown signing key): a warning, never a refusal.
	if !s.Set || s.Result.Valid {
		t.Fatalf("summary %+v", s)
	}
	stored, _ := LoadLicenseSettings()
	if stored.Key != testLicenseKey {
		t.Fatalf("stored %q", stored.Key)
	}
	if err := ClearLicenseKey(&out); err != nil {
		t.Fatal(err)
	}
	if stored, _ := LoadLicenseSettings(); stored.Key != "" {
		t.Fatal("key still stored")
	}
}

func TestLicenseSummaryLine(t *testing.T) {
	if got := (LicenseSummary{}).Line(); got != "No commercial license key set (free for non-commercial use: https://autotournament.gg/pricing)" {
		t.Fatalf("no key: %q", got)
	}
	p := &license.Payload{ID: "L-abc", Licensee: "NTLAN", Product: "servers", Pack: "S", MaxServers: 6, Kind: "event", ValidFrom: "2026-10-16", ValidTo: "2026-10-16", UpdatesUntil: "2026-10-16"}
	s := LicenseSummary{Set: true, ID: "L-abc", Result: license.Result{Valid: true, Status: license.StatusOK, License: p}}
	if got := s.Line(); got != "Licensed to NTLAN · Servers S (6 servers) · event 2026-10-16 · valid" {
		t.Fatalf("line: %q", got)
	}
	if got := s.VerifyLink(); got != "https://autotournament.gg/verify/L-abc" {
		t.Fatalf("link: %q", got)
	}
	rep := s.Report()
	if !strings.Contains(rep, "https://autotournament.gg/verify/L-abc") || strings.Contains(rep, "ATL1") {
		t.Fatalf("report:\n%s", rep)
	}

	s.Result.Status = license.StatusWarning
	s.Result.Warnings = []license.Message{{Code: license.CodeTooManyServers, Message: "8 servers set up; license covers 6."}}
	if got := s.Line(); !strings.HasSuffix(got, "· valid, 1 warning") {
		t.Fatalf("warning line: %q", got)
	}
	if rep := s.Report(); !strings.Contains(rep, "warning: 8 servers set up; license covers 6.") {
		t.Fatalf("report:\n%s", rep)
	}

	year := &license.Payload{ID: "L-y", Product: "platform", Pack: "M", MaxServers: 15, Kind: "year", UpdatesUntil: "2027-09-28"}
	s = LicenseSummary{Set: true, ID: "L-y", Result: license.Result{Valid: true, Status: license.StatusOK, License: year}}
	if got := s.Line(); got != "Licensed to license L-y · Platform M (15 servers) · updates until 2027-09-28 · valid" {
		t.Fatalf("year line: %q", got)
	}

	bad := LicenseSummary{Set: true, Result: license.Result{Status: license.StatusInvalid, Warnings: []license.Message{{Code: license.CodeBadSignature, Message: "The license key signature does not match."}}}}
	if got := bad.Line(); got != "License key not valid: The license key signature does not match." {
		t.Fatalf("invalid line: %q", got)
	}
}
