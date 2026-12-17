package updater

import (
	"crypto/ed25519"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
)

// ReleaseAssetNames maps each manifest platform key to the file the release
// workflow publishes for version.
func ReleaseAssetNames(version string) map[string]string {
	return map[string]string{
		PlatformWindowsSetup:    fmt.Sprintf("mash-potato-%s-windows-amd64-setup.exe", version),
		PlatformWindowsPortable: fmt.Sprintf("mash-potato-%s-windows-amd64.exe", version),
		PlatformLinuxPortable:   fmt.Sprintf("mash-potato-%s-linux-amd64.tar.gz", version),
		PlatformMacOS:           fmt.Sprintf("mash-potato-%s-macos-universal.zip", version),
	}
}

var repoPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// BuildManifest signs every release asset found in dir and returns
// latest.json for it. All platforms are required. Each signature is checked
// against wantPublic (when set) so a release is never published with a key
// the app does not trust.
func BuildManifest(version, repo, dir, pubDate string, key ed25519.PrivateKey, wantPublic ed25519.PublicKey) (Manifest, error) {
	if _, err := parseVersion(version); err != nil || version[0] == 'v' {
		return Manifest{}, fmt.Errorf("invalid version %q", version)
	}
	if !repoPattern.MatchString(repo) {
		return Manifest{}, fmt.Errorf("invalid repository %q", repo)
	}
	if len(key) != ed25519.PrivateKeySize {
		return Manifest{}, fmt.Errorf("missing signing key")
	}
	public := key.Public().(ed25519.PublicKey)
	if wantPublic != nil && !public.Equal(wantPublic) {
		return Manifest{}, fmt.Errorf("the signing key does not match the public key built into the app (updater/key.go)")
	}

	tag := "v" + version
	m := Manifest{
		Version:   version,
		Notes:     fmt.Sprintf("https://github.com/%s/releases/tag/%s", repo, tag),
		PubDate:   pubDate,
		Platforms: map[string]Asset{},
	}
	names := ReleaseAssetNames(version)
	platforms := make([]string, 0, len(names))
	for p := range names {
		platforms = append(platforms, p)
	}
	sort.Strings(platforms)
	for _, platform := range platforms {
		name := names[platform]
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return Manifest{}, fmt.Errorf("release asset for %s: %w", platform, err)
		}
		if len(data) == 0 {
			return Manifest{}, fmt.Errorf("release asset %s is empty", name)
		}
		sum := SHA256Hex(data)
		asset := Asset{
			URL:       fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", repo, tag, name),
			SHA256:    sum,
			Size:      int64(len(data)),
			Signature: SignAsset(key, platform, version, sum),
		}
		if err := VerifyAsset(data, asset, platform, version, public); err != nil {
			return Manifest{}, fmt.Errorf("self-check of %s failed: %w", name, err)
		}
		m.Platforms[platform] = asset
	}
	return m, nil
}
