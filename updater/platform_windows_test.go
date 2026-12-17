//go:build windows

package updater

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestInstallerArgs(t *testing.T) {
	got := InstallerArgs(4242, `C:\Program Files\mash-potato\Mash Potato`)
	want := `/S /WAITPID=4242 /RELAUNCH /D=C:\Program Files\mash-potato\Mash Potato`
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestInstallerPlatformInstall(t *testing.T) {
	var gotFile, gotArgs string
	p := InstallerPlatform{InstallDir: `C:\Apps\Mash Potato`, Launch: func(f, a string) error {
		gotFile, gotArgs = f, a
		return nil
	}}
	if p.Mode() != ModeInstaller || p.AssetKey() != PlatformWindowsSetup {
		t.Fatal("wrong mode/key")
	}
	if err := p.Install([]byte("setup bytes"), "9.9.9-test"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(gotFile) })
	if filepath.Base(gotFile) != "mash-potato-9.9.9-test-setup.exe" {
		t.Fatalf("installer path %q", gotFile)
	}
	if b, _ := os.ReadFile(gotFile); string(b) != "setup bytes" {
		t.Fatalf("installer content %q", b)
	}
	if want := InstallerArgs(os.Getpid(), `C:\Apps\Mash Potato`); gotArgs != want {
		t.Fatalf("args %q, want %q", gotArgs, want)
	}
}

func TestInstallerPlatformUACCancelled(t *testing.T) {
	p := InstallerPlatform{InstallDir: `C:\x`, Launch: func(string, string) error { return windows.ERROR_CANCELLED }}
	err := p.Install([]byte("setup"), "9.9.8-test")
	if err == nil || err.Error() != "the update was cancelled (administrator permission is needed to install it)" {
		t.Fatalf("err = %v", err)
	}
	os.Remove(filepath.Join(os.TempDir(), "mash-potato-update", "mash-potato-9.9.8-test-setup.exe"))
}

func TestIsInstalledCopy(t *testing.T) {
	dir := t.TempDir()
	if isInstalledCopy(dir) {
		t.Fatal("empty dir reported as installed")
	}
	os.WriteFile(filepath.Join(dir, "uninstall.exe"), []byte("x"), 0o644)
	if !isInstalledCopy(dir) {
		t.Fatal("dir with uninstall.exe not reported as installed")
	}
}

func TestWaitForExit(t *testing.T) {
	cmd := exec.Command("cmd", "/c", "ping -n 2 127.0.0.1 >NUL")
	if err := cmd.Start(); err != nil {
		t.Skip("cannot start helper process:", err)
	}
	start := time.Now()
	waitForExit(cmd.Process.Pid, 20*time.Second)
	if time.Since(start) > 15*time.Second {
		t.Fatal("waitForExit did not return when the process exited")
	}
	_ = cmd.Wait()
	// A pid that does not exist returns at once.
	start = time.Now()
	waitForExit(0x7ffffff0, 5*time.Second)
	if time.Since(start) > time.Second {
		t.Fatal(fmt.Sprint("waited on a missing pid for ", time.Since(start)))
	}
}
