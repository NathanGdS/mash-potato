package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Platform applies a verified update on this machine.
type Platform interface {
	Mode() Mode
	// AssetKey is the manifest platform key this machine installs from;
	// empty in manual mode.
	AssetKey() string
	// Install applies the verified asset bytes and starts whatever brings the
	// new version up once this process exits. The caller then quits.
	Install(data []byte, version string) error
}

// ManualPlatform never installs: the user downloads the release themselves.
type ManualPlatform struct{}

func (ManualPlatform) Mode() Mode       { return ModeManual }
func (ManualPlatform) AssetKey() string { return "" }
func (ManualPlatform) Install([]byte, string) error {
	return errors.New("automatic install is not supported here")
}

// ReplacePlatform swaps a portable executable in place and relaunches it.
type ReplacePlatform struct {
	Exe string
	Key string
	// Extract turns the downloaded asset into the executable's bytes
	// (identity when nil).
	Extract func([]byte) ([]byte, error)
	// Start launches the new executable; nil uses StartDetached.
	Start func(exe string, args []string) error
}

func (p ReplacePlatform) Mode() Mode       { return ModeReplace }
func (p ReplacePlatform) AssetKey() string { return p.Key }

func (p ReplacePlatform) Install(data []byte, _ string) error {
	bin := data
	if p.Extract != nil {
		var err error
		if bin, err = p.Extract(data); err != nil {
			return err
		}
	}
	if err := ReplaceExecutable(p.Exe, bin); err != nil {
		return err
	}
	start := p.Start
	if start == nil {
		start = StartDetached
	}
	if err := start(p.Exe, []string{WaitPIDArg + "=" + strconv.Itoa(os.Getpid())}); err != nil {
		// Put the previous version back so the user is not left with a
		// binary that was never started.
		if rbErr := restoreExecutable(p.Exe); rbErr != nil {
			return fmt.Errorf("couldn't start the new version: %v (restoring the old one also failed: %v)", err, rbErr)
		}
		return fmt.Errorf("couldn't start the new version: %w", err)
	}
	return nil
}

// oldSuffix marks the previous executable kept beside a replaced one.
const oldSuffix = ".old"

// ReplaceExecutable writes data over exe. The current file is first renamed
// to exe+".old" (Windows lets a running executable be renamed but not
// overwritten) and removed on the next start by CleanupOldExecutable.
func ReplaceExecutable(exe string, data []byte) error {
	if len(data) == 0 {
		return errors.New("the update is empty")
	}
	info, err := os.Stat(exe)
	if err != nil {
		return fmt.Errorf("couldn't find the running executable: %w", err)
	}
	dir := filepath.Dir(exe)
	tmp, err := os.CreateTemp(dir, ".mash-potato-update-*")
	if err != nil {
		return fmt.Errorf("can't write to %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return fmt.Errorf("couldn't write the update: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		cleanup()
		return fmt.Errorf("couldn't write the update: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("couldn't write the update: %w", err)
	}
	if err := os.Chmod(tmpName, info.Mode().Perm()|0o755); err != nil {
		cleanup()
		return fmt.Errorf("couldn't make the update executable: %w", err)
	}

	old := exe + oldSuffix
	_ = os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		cleanup()
		return fmt.Errorf("couldn't move the current version aside: %w", err)
	}
	if err := os.Rename(tmpName, exe); err != nil {
		cleanup()
		if rbErr := os.Rename(old, exe); rbErr != nil {
			return fmt.Errorf("couldn't put the new version in place: %v (restoring the old one also failed: %v)", err, rbErr)
		}
		return fmt.Errorf("couldn't put the new version in place: %w", err)
	}
	return nil
}

// restoreExecutable undoes ReplaceExecutable.
func restoreExecutable(exe string) error {
	old := exe + oldSuffix
	if _, err := os.Stat(old); err != nil {
		return err
	}
	broken := exe + ".failed"
	_ = os.Remove(broken)
	if err := os.Rename(exe, broken); err != nil {
		return err
	}
	if err := os.Rename(old, exe); err != nil {
		_ = os.Rename(broken, exe)
		return err
	}
	_ = os.Remove(broken)
	return nil
}

// CleanupOldExecutable removes what a previous ReplaceExecutable left behind.
func CleanupOldExecutable(exe string) {
	if exe == "" {
		return
	}
	_ = os.Remove(exe + oldSuffix)
	_ = os.Remove(exe + ".failed")
}

// StartDetached launches exe with args without waiting for it.
func StartDetached(exe string, args []string) error {
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// ExtractTarGzFile returns the regular file called name at the root of a
// .tar.gz archive, reading at most max bytes of it.
func ExtractTarGzFile(data []byte, name string, max int64) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("the update archive is not valid: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("the update archive has no %s", name)
		}
		if err != nil {
			return nil, fmt.Errorf("the update archive is not valid: %w", err)
		}
		if path.Clean(strings.TrimPrefix(hdr.Name, "./")) != name || hdr.Typeflag != tar.TypeReg {
			continue
		}
		if hdr.Size > max {
			return nil, fmt.Errorf("the update archive's %s is too large", name)
		}
		out, err := io.ReadAll(io.LimitReader(tr, max+1))
		if err != nil {
			return nil, fmt.Errorf("the update archive is not valid: %w", err)
		}
		if int64(len(out)) > max {
			return nil, fmt.Errorf("the update archive's %s is too large", name)
		}
		return out, nil
	}
}

// dirWritable reports whether files can be created in dir.
func dirWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".mash-potato-write-test-*")
	if err != nil {
		return false
	}
	name := f.Name()
	f.Close()
	return os.Remove(name) == nil
}

// currentExecutable is the running executable with symlinks resolved.
func currentExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return exe, nil
}

// WaitPIDArg is passed to a relaunched executable so it waits for the
// process it replaces to exit before starting.
const WaitPIDArg = "--mash-potato-wait-pid"

// waitTimeout bounds how long a relaunched process waits for the old one.
const waitTimeout = 30 * time.Second

// HandleStartupArgs strips WaitPIDArg from args (returning the rest), waits
// for that process to exit if one was named, and removes the executable a
// previous in-place update left behind. Call it first thing in main.
func HandleStartupArgs(args []string) []string {
	out := make([]string, 0, len(args))
	pid := 0
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, WaitPIDArg+"="); ok {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				pid = n
			}
			continue
		}
		out = append(out, a)
	}
	if pid > 0 && pid != os.Getpid() {
		waitForExit(pid, waitTimeout)
	}
	if exe, err := currentExecutable(); err == nil {
		CleanupOldExecutable(exe)
	}
	return out
}
