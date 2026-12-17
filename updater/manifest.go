// Package updater checks GitHub releases for a newer Mash Potato, downloads the
// asset for this platform, verifies it and installs it.
//
// The release workflow publishes latest.json (a Manifest) next to the release
// assets. Every asset carries a sha256 and an ed25519 signature made with the
// release key; the signature covers the platform key, the version and the
// sha256, so a valid asset cannot be replayed under another version (a
// downgrade) or for another platform. Downloads are accepted only from this
// repository's release of exactly the manifest's version.
package updater

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
)

// Repository is the GitHub repository releases come from.
const Repository = "NathanGdS/mash-potato"

const (
	// ManifestURL is where the newest stable release's manifest is served.
	ManifestURL = "https://github.com/" + Repository + "/releases/latest/download/latest.json"
	// DownloadPrefix is the only place assets may be downloaded from.
	DownloadPrefix = "https://github.com/" + Repository + "/releases/download/"
	// ReleasesPage is the repository's release list.
	ReleasesPage = "https://github.com/" + Repository + "/releases"
	// LatestReleasePage always points at the newest stable release.
	LatestReleasePage = ReleasesPage + "/latest"
)

// Manifest platform keys.
const (
	PlatformWindowsSetup    = "windows-amd64-setup"
	PlatformWindowsPortable = "windows-amd64"
	PlatformLinuxPortable   = "linux-amd64"
	PlatformMacOS           = "darwin-universal"
)

// signatureContext prefixes every signed message so a release signature can
// never be mistaken for a signature over anything else.
const signatureContext = "mash-potato-update-v1"

// Manifest is latest.json.
type Manifest struct {
	Version   string           `json:"version"`
	Notes     string           `json:"notes"`
	PubDate   string           `json:"pub_date"`
	Platforms map[string]Asset `json:"platforms"`
}

// Asset is one downloadable file of a release.
type Asset struct {
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	Size      int64  `json:"size"`
	Signature string `json:"signature"`
}

// Verification and manifest errors.
var (
	ErrNoAssetForPlatform = errors.New("this release has no download for your platform")
	ErrChecksumMismatch   = errors.New("the downloaded update is damaged (checksum mismatch)")
	ErrSizeMismatch       = errors.New("the downloaded update has an unexpected size")
	ErrBadSignature       = errors.New("the downloaded update is not signed by Mash Potato (bad signature)")
	ErrNoPublicKey        = errors.New("this build has no update signing key")
)

// ParseManifest decodes and sanity-checks latest.json.
func ParseManifest(data []byte) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("the update information is not valid: %w", err)
	}
	if _, err := parseVersion(m.Version); err != nil {
		return Manifest{}, fmt.Errorf("the update information is not valid: %w", err)
	}
	if strings.HasPrefix(m.Version, "v") {
		return Manifest{}, fmt.Errorf("the update information is not valid: version %q must not start with v", m.Version)
	}
	return m, nil
}

// AssetFor returns the asset for platform, refusing any URL that is not a
// download of exactly this manifest's release in downloadPrefix.
func AssetFor(m Manifest, platform, downloadPrefix string) (Asset, error) {
	asset, ok := m.Platforms[platform]
	if !ok {
		return Asset{}, ErrNoAssetForPlatform
	}
	release := downloadPrefix + "v" + m.Version + "/"
	rest, ok := strings.CutPrefix(asset.URL, release)
	if !ok || rest == "" || strings.ContainsAny(rest, "/\\?#%") || rest == "." || rest == ".." {
		return Asset{}, fmt.Errorf("the update points to an unexpected address: %s", asset.URL)
	}
	if _, err := url.Parse(asset.URL); err != nil {
		return Asset{}, fmt.Errorf("the update points to an unexpected address: %s", asset.URL)
	}
	if _, err := hex.DecodeString(asset.SHA256); err != nil || len(asset.SHA256) != sha256.Size*2 {
		return Asset{}, fmt.Errorf("the update information is not valid: bad sha256 for %s", platform)
	}
	return asset, nil
}

// AssetFileName is the file name part of the asset URL.
func AssetFileName(a Asset) string {
	return path.Base(a.URL)
}

// SignedMessage is the exact byte string the release key signs for an asset.
func SignedMessage(platform, version, sha256Hex string) []byte {
	return []byte(signatureContext + "\n" + platform + "\n" + version + "\n" + strings.ToLower(sha256Hex))
}

// SHA256Hex returns the lowercase hex sha256 of data.
func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// SignAsset returns the base64 signature of an asset (used by the release tool).
func SignAsset(key ed25519.PrivateKey, platform, version, sha256Hex string) string {
	return base64.StdEncoding.EncodeToString(ed25519.Sign(key, SignedMessage(platform, version, sha256Hex)))
}

// VerifyAsset checks data against the asset's size, sha256 and signature.
func VerifyAsset(data []byte, asset Asset, platform, version string, pub ed25519.PublicKey) error {
	if len(pub) != ed25519.PublicKeySize {
		return ErrNoPublicKey
	}
	if asset.Size > 0 && int64(len(data)) != asset.Size {
		return ErrSizeMismatch
	}
	sum := SHA256Hex(data)
	if !strings.EqualFold(sum, strings.TrimSpace(asset.SHA256)) {
		return ErrChecksumMismatch
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(asset.Signature))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return ErrBadSignature
	}
	if !ed25519.Verify(pub, SignedMessage(platform, version, sum), sig) {
		return ErrBadSignature
	}
	return nil
}

// IsReleasePage reports whether u is a page of this repository's releases,
// and therefore safe to open in the browser.
func IsReleasePage(u string) bool {
	rest, ok := strings.CutPrefix(u, ReleasesPage)
	return ok && (rest == "" || strings.HasPrefix(rest, "/"))
}

// ParsePublicKey decodes a base64 ed25519 public key; an empty string yields
// a nil key (updates disabled).
func ParsePublicKey(b64 string) (ed25519.PublicKey, error) {
	b64 = strings.TrimSpace(b64)
	if b64 == "" {
		return nil, nil
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("invalid update public key")
	}
	return ed25519.PublicKey(raw), nil
}

// ParsePrivateKey decodes a base64 ed25519 seed (32 bytes) or full private
// key (64 bytes).
func ParsePrivateKey(b64 string) (ed25519.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, fmt.Errorf("invalid signing key: %w", err)
	}
	switch len(raw) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	case ed25519.PrivateKeySize:
		key := ed25519.PrivateKey(raw)
		// Reject a 64-byte value whose public half does not match its seed.
		if !ed25519.NewKeyFromSeed(key.Seed()).Equal(key) {
			return nil, fmt.Errorf("invalid signing key: inconsistent private key")
		}
		return key, nil
	}
	return nil, fmt.Errorf("invalid signing key: want 32 or 64 bytes, got %d", len(raw))
}
