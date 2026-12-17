//go:build windows

package updater

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"golang.org/x/sys/windows"
)

// DetectPlatform picks how this copy updates: through the installer when it
// was installed (the NSIS uninstaller sits beside the executable), by
// swapping the executable when it is a portable copy in a writable folder,
// and manually otherwise.
func DetectPlatform() Platform {
	if runtime.GOARCH != "amd64" {
		return ManualPlatform{}
	}
	exe, err := currentExecutable()
	if err != nil {
		return ManualPlatform{}
	}
	dir := filepath.Dir(exe)
	if isInstalledCopy(dir) {
		return InstallerPlatform{InstallDir: dir}
	}
	if dirWritable(dir) {
		return ReplacePlatform{Exe: exe, Key: PlatformWindowsPortable}
	}
	return ManualPlatform{}
}

func isInstalledCopy(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, "uninstall.exe"))
	return err == nil && info.Mode().IsRegular()
}

// InstallerPlatform runs the NSIS setup silently over the current install.
type InstallerPlatform struct {
	InstallDir string
	// Launch starts the installer; nil uses ShellExecute (which shows the UAC
	// prompt the installer's manifest asks for).
	Launch func(installer, args string) error
}

func (p InstallerPlatform) Mode() Mode       { return ModeInstaller }
func (p InstallerPlatform) AssetKey() string { return PlatformWindowsSetup }

// InstallerArgs are the NSIS arguments: silent, wait for this process, start
// the app again, and install over the current folder (/D must come last and
// must not be quoted).
func InstallerArgs(pid int, installDir string) string {
	return fmt.Sprintf("/S /WAITPID=%d /RELAUNCH /D=%s", pid, installDir)
}

func (p InstallerPlatform) Install(data []byte, version string) error {
	dir := filepath.Join(os.TempDir(), "mash-potato-update")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("couldn't create a temporary folder: %w", err)
	}
	setup := filepath.Join(dir, fmt.Sprintf("mash-potato-%s-setup.exe", version))
	if err := writeFileAtomic(setup, data); err != nil {
		return fmt.Errorf("couldn't save the installer: %w", err)
	}
	launch := p.Launch
	if launch == nil {
		launch = shellExecute
	}
	if err := launch(setup, InstallerArgs(os.Getpid(), p.InstallDir)); err != nil {
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return errors.New("the update was cancelled (administrator permission is needed to install it)")
		}
		return fmt.Errorf("couldn't start the installer: %w", err)
	}
	return nil
}

func shellExecute(file, args string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	f, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return err
	}
	a, err := windows.UTF16PtrFromString(args)
	if err != nil {
		return err
	}
	cwd, err := windows.UTF16PtrFromString(filepath.Dir(file))
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, f, a, cwd, windows.SW_SHOWNORMAL)
}

func writeFileAtomic(name string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(name), filepath.Base(name)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	_ = os.Remove(name)
	if err := os.Rename(tmpName, name); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}

func waitForExit(pid int, timeout time.Duration) {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return // already gone (or not ours to wait for)
	}
	defer windows.CloseHandle(h)
	_, _ = windows.WaitForSingleObject(h, uint32(timeout/time.Millisecond))
}
