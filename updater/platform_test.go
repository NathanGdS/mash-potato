package updater

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func writeExe(t *testing.T, content string) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "mash-potato.exe")
	if err := os.WriteFile(exe, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
}

func readFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestReplaceExecutable(t *testing.T) {
	exe := writeExe(t, "old version")
	if err := ReplaceExecutable(exe, []byte("new version")); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, exe); got != "new version" {
		t.Fatalf("exe = %q", got)
	}
	if got := readFile(t, exe+".old"); got != "old version" {
		t.Fatalf("old = %q", got)
	}
	entries, _ := os.ReadDir(filepath.Dir(exe))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".mash-potato-update-") {
			t.Fatalf("temporary file left behind: %s", e.Name())
		}
	}
	CleanupOldExecutable(exe)
	if _, err := os.Stat(exe + ".old"); !os.IsNotExist(err) {
		t.Fatal("old executable not cleaned up")
	}
}

func TestReplaceExecutableReplacesStaleOld(t *testing.T) {
	exe := writeExe(t, "v2")
	os.WriteFile(exe+".old", []byte("v1"), 0o644)
	if err := ReplaceExecutable(exe, []byte("v3")); err != nil {
		t.Fatal(err)
	}
	if readFile(t, exe) != "v3" || readFile(t, exe+".old") != "v2" {
		t.Fatal("unexpected files after replacing over a stale .old")
	}
}

func TestReplaceExecutableErrors(t *testing.T) {
	if err := ReplaceExecutable(filepath.Join(t.TempDir(), "missing.exe"), []byte("x")); err == nil {
		t.Error("missing exe accepted")
	}
	exe := writeExe(t, "v1")
	if err := ReplaceExecutable(exe, nil); err == nil {
		t.Error("empty update accepted")
	}
	if readFile(t, exe) != "v1" {
		t.Error("exe changed after a refused update")
	}
}

func TestReplacePlatformInstall(t *testing.T) {
	exe := writeExe(t, "v1")
	var started []string
	p := ReplacePlatform{
		Exe: exe,
		Key: PlatformLinuxPortable,
		Extract: func(b []byte) ([]byte, error) {
			return []byte(strings.TrimPrefix(string(b), "archive:")), nil
		},
		Start: func(e string, args []string) error {
			started = append([]string{e}, args...)
			return nil
		},
	}
	if p.Mode() != ModeReplace || p.AssetKey() != PlatformLinuxPortable {
		t.Fatal("wrong mode/key")
	}
	if err := p.Install([]byte("archive:v2"), "2.0.0"); err != nil {
		t.Fatal(err)
	}
	if readFile(t, exe) != "v2" {
		t.Fatal("exe not replaced")
	}
	want := []string{exe, WaitPIDArg + "=" + strconv.Itoa(os.Getpid())}
	if strings.Join(started, "|") != strings.Join(want, "|") {
		t.Fatalf("started %v, want %v", started, want)
	}
}

func TestReplacePlatformRollsBackWhenStartFails(t *testing.T) {
	exe := writeExe(t, "v1")
	p := ReplacePlatform{Exe: exe, Key: PlatformWindowsPortable, Start: func(string, []string) error {
		return errors.New("exec format error")
	}}
	if err := p.Install([]byte("v2"), "2.0.0"); err == nil {
		t.Fatal("expected error")
	}
	if readFile(t, exe) != "v1" {
		t.Fatal("old version not restored")
	}
}

func TestReplacePlatformExtractError(t *testing.T) {
	exe := writeExe(t, "v1")
	p := ReplacePlatform{Exe: exe, Extract: func([]byte) ([]byte, error) { return nil, errors.New("bad archive") }}
	if err := p.Install([]byte("x"), "2.0.0"); err == nil {
		t.Fatal("expected error")
	}
	if readFile(t, exe) != "v1" {
		t.Fatal("exe changed after a bad archive")
	}
}

func TestHandleStartupArgs(t *testing.T) {
	// The pid of this test process is skipped (never waits on itself), so the
	// call returns at once; the flag must still be stripped.
	args := []string{"mash-potato", WaitPIDArg + "=" + strconv.Itoa(os.Getpid()), "--other"}
	got := HandleStartupArgs(args)
	if strings.Join(got, " ") != "mash-potato --other" {
		t.Fatalf("args = %v", got)
	}
	if got := HandleStartupArgs([]string{"mash-potato", WaitPIDArg + "=nope"}); len(got) != 1 {
		t.Fatalf("args = %v", got)
	}
}

func TestDirWritable(t *testing.T) {
	if !dirWritable(t.TempDir()) {
		t.Fatal("temp dir reported read-only")
	}
	if dirWritable(filepath.Join(t.TempDir(), "missing")) {
		t.Fatal("missing dir reported writable")
	}
}

func TestManualPlatform(t *testing.T) {
	var p ManualPlatform
	if p.Mode() != ModeManual || p.AssetKey() != "" || p.Install(nil, "1.0.0") == nil {
		t.Fatal("manual platform misbehaves")
	}
}
