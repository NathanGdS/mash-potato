//go:build !windows

package updater

import (
	"errors"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

// linuxBinaryName is the executable inside the Linux release tarball.
const linuxBinaryName = "mash-potato"

// DetectPlatform: a portable Linux copy in a writable folder swaps its own
// binary; everything else (macOS app bundles, the .deb install under
// /usr/local/bin) updates manually from the release page.
func DetectPlatform() Platform {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return ManualPlatform{}
	}
	exe, err := currentExecutable()
	if err != nil || !dirWritable(filepath.Dir(exe)) {
		return ManualPlatform{}
	}
	return ReplacePlatform{
		Exe: exe,
		Key: PlatformLinuxPortable,
		Extract: func(data []byte) ([]byte, error) {
			return ExtractTarGzFile(data, linuxBinaryName, defaultMaxDownload)
		},
	}
}

func waitForExit(pid int, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}
