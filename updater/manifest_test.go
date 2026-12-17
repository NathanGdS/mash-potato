package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testKey(seed byte) ed25519.PrivateKey {
	return ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, ed25519.SeedSize))
}

func signedAsset(t *testing.T, key ed25519.PrivateKey, prefix, platform, version, file string, data []byte) Asset {
	t.Helper()
	sum := SHA256Hex(data)
	return Asset{
		URL:       prefix + "v" + version + "/" + file,
		SHA256:    sum,
		Size:      int64(len(data)),
		Signature: SignAsset(key, platform, version, sum),
	}
}

func TestIsNewer(t *testing.T) {
	cases := []struct {
		current, candidate string
		want               bool
	}{
		{"0.1.0", "0.1.1", true},
		{"0.1.1", "0.1.1", false},
		{"0.2.0", "0.1.9", false},
		{"0.0.0", "9.9.9", false},         // dev build never updates
		{"0.1.0", "0.2.0-beta.1", false},  // pre-releases are never offered
		{"0.1.0-beta.1", "0.1.0", true},   // a pre-release moves to its release
		{"1.9.0", "1.10.0", true},         // numeric, not lexical
		{"v1.0.0", "1.0.1", true},         // leading v tolerated
		{"1.0.0+build.5", "1.0.0", false}, // build metadata ignored
		{"x", "1.0.0", false},
		{"1.0.0", "y", false},
		{"1.0", "1.0.1", false},
		{"01.0.0", "2.0.0", false},
		{"", "1.0.0", false},
	}
	for _, c := range cases {
		if got := IsNewer(c.current, c.candidate); got != c.want {
			t.Errorf("IsNewer(%q, %q) = %v, want %v", c.current, c.candidate, got, c.want)
		}
	}
}

func TestVersionPrecedence(t *testing.T) {
	// Ordering from semver.org §11.
	order := []string{"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0"}
	for i := 0; i < len(order)-1; i++ {
		a, err := parseVersion(order[i])
		if err != nil {
			t.Fatal(err)
		}
		b, err := parseVersion(order[i+1])
		if err != nil {
			t.Fatal(err)
		}
		if a.compare(b) >= 0 || b.compare(a) <= 0 {
			t.Errorf("%s should sort before %s", order[i], order[i+1])
		}
	}
}

func TestIsDevVersion(t *testing.T) {
	for v, want := range map[string]bool{"0.0.0": true, "": true, "dev": true, "0.0.1": false, "1.2.3": false, "0.0.0-rc.1": false} {
		if got := IsDevVersion(v); got != want {
			t.Errorf("IsDevVersion(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestParseManifest(t *testing.T) {
	m, err := ParseManifest([]byte(`{"version":"1.2.0","notes":"n","pub_date":"d","platforms":{"linux-amd64":{"url":"u","sha256":"s","size":3,"signature":"g"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if m.Version != "1.2.0" || m.Platforms[PlatformLinuxPortable].Size != 3 {
		t.Fatalf("unexpected manifest %+v", m)
	}
	for _, bad := range []string{`{`, `{"version":"nope"}`, `{"version":"v1.2.0"}`, `[]`} {
		if _, err := ParseManifest([]byte(bad)); err == nil {
			t.Errorf("ParseManifest(%s) should fail", bad)
		}
	}
}

func TestAssetFor(t *testing.T) {
	sha := strings.Repeat("ab", 32)
	mk := func(url string) Manifest {
		return Manifest{Version: "1.2.0", Platforms: map[string]Asset{PlatformWindowsSetup: {URL: url, SHA256: sha}}}
	}
	good := DownloadPrefix + "v1.2.0/mash-potato-1.2.0-windows-amd64-setup.exe"
	if a, err := AssetFor(mk(good), PlatformWindowsSetup, DownloadPrefix); err != nil || a.URL != good {
		t.Fatalf("good URL rejected: %v", err)
	}
	if _, err := AssetFor(mk(good), PlatformLinuxPortable, DownloadPrefix); !errors.Is(err, ErrNoAssetForPlatform) {
		t.Fatalf("missing platform: got %v", err)
	}
	for _, url := range []string{
		"https://evil.example/x.exe",
		"http://github.com/NathanGdS/mash-potato/releases/download/v1.2.0/x.exe",
		"https://github.com/NathanGdS/mash-potato-evil/releases/download/v1.2.0/x.exe",
		DownloadPrefix + "v0.1.0/mash-potato-0.1.0-windows-amd64-setup.exe", // older release (downgrade)
		DownloadPrefix + "v1.2.0/../v0.1.0/x.exe",
		DownloadPrefix + "v1.2.0/",
		DownloadPrefix + "v1.2.0/x.exe?y=1",
		DownloadPrefix + "v1.2.0/%2e%2e/x.exe",
		DownloadPrefix + "v1.2.0/sub/x.exe",
	} {
		if _, err := AssetFor(mk(url), PlatformWindowsSetup, DownloadPrefix); err == nil {
			t.Errorf("AssetFor accepted %q", url)
		}
	}
	bad := mk(good)
	a := bad.Platforms[PlatformWindowsSetup]
	a.SHA256 = "nothex"
	bad.Platforms[PlatformWindowsSetup] = a
	if _, err := AssetFor(bad, PlatformWindowsSetup, DownloadPrefix); err == nil {
		t.Error("AssetFor accepted a bad sha256")
	}
}

func TestVerifyAsset(t *testing.T) {
	key := testKey(7)
	pub := key.Public().(ed25519.PublicKey)
	data := []byte("installer bytes")
	asset := signedAsset(t, key, DownloadPrefix, PlatformWindowsSetup, "1.2.0", "setup.exe", data)

	if err := VerifyAsset(data, asset, PlatformWindowsSetup, "1.2.0", pub); err != nil {
		t.Fatalf("valid asset rejected: %v", err)
	}
	upper := asset
	upper.SHA256 = strings.ToUpper(asset.SHA256)
	if err := VerifyAsset(data, upper, PlatformWindowsSetup, "1.2.0", pub); err != nil {
		t.Fatalf("uppercase sha rejected: %v", err)
	}

	cases := []struct {
		name     string
		data     []byte
		asset    func(Asset) Asset
		platform string
		version  string
		pub      ed25519.PublicKey
		want     error
	}{
		{"tampered bytes", []byte("installer bytez"), nil, PlatformWindowsSetup, "1.2.0", pub, ErrChecksumMismatch},
		{"wrong size", []byte("short"), nil, PlatformWindowsSetup, "1.2.0", pub, ErrSizeMismatch},
		{"wrong key", data, nil, PlatformWindowsSetup, "1.2.0", testKey(9).Public().(ed25519.PublicKey), ErrBadSignature},
		{"replayed as another version", data, nil, PlatformWindowsSetup, "1.3.0", pub, ErrBadSignature},
		{"replayed for another platform", data, nil, PlatformWindowsPortable, "1.2.0", pub, ErrBadSignature},
		{"garbage signature", data, func(a Asset) Asset { a.Signature = "!!"; return a }, PlatformWindowsSetup, "1.2.0", pub, ErrBadSignature},
		{"short signature", data, func(a Asset) Asset { a.Signature = "AAAA"; return a }, PlatformWindowsSetup, "1.2.0", pub, ErrBadSignature},
		{"no key", data, nil, PlatformWindowsSetup, "1.2.0", nil, ErrNoPublicKey},
	}
	for _, c := range cases {
		a := asset
		if c.asset != nil {
			a = c.asset(a)
		}
		if err := VerifyAsset(c.data, a, c.platform, c.version, c.pub); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
}

func TestIsReleasePage(t *testing.T) {
	for _, u := range []string{ReleasesPage, ReleasesPage + "/tag/v1.2.0", LatestReleasePage} {
		if !IsReleasePage(u) {
			t.Errorf("IsReleasePage(%q) = false", u)
		}
	}
	for _, u := range []string{"", "https://example.com", "file:///C:/Windows/System32/calc.exe",
		"https://github.com/NathanGdS/mash-potato-evil/releases", "http://github.com/NathanGdS/mash-potato/releases",
		ReleasesPage + "evil"} {
		if IsReleasePage(u) {
			t.Errorf("IsReleasePage(%q) = true", u)
		}
	}
}

func TestEmbeddedPublicKeyIsValid(t *testing.T) {
	pub, err := ParsePublicKey(PublicKeyBase64)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		t.Fatalf("PublicKeyBase64 is not a valid ed25519 key: %v", err)
	}
}

func TestParseKeys(t *testing.T) {
	key := testKey(3)
	seed := base64.StdEncoding.EncodeToString(key.Seed())
	full := base64.StdEncoding.EncodeToString(key)
	for _, s := range []string{seed, full, " " + seed + "\n"} {
		got, err := ParsePrivateKey(s)
		if err != nil || !got.Equal(key) {
			t.Errorf("ParsePrivateKey(%q) = %v", s, err)
		}
	}
	inconsistent := append(append([]byte{}, key.Seed()...), testKey(4).Public().(ed25519.PublicKey)...)
	for _, s := range []string{"", "!!", base64.StdEncoding.EncodeToString([]byte("short")), base64.StdEncoding.EncodeToString(inconsistent)} {
		if _, err := ParsePrivateKey(s); err == nil {
			t.Errorf("ParsePrivateKey(%q) should fail", s)
		}
	}
	if k, err := ParsePublicKey(""); err != nil || k != nil {
		t.Errorf("empty public key: %v %v", k, err)
	}
	if _, err := ParsePublicKey("AAAA"); err == nil {
		t.Error("short public key accepted")
	}
}

func writeReleaseAssets(t *testing.T, dir, version string) map[string][]byte {
	t.Helper()
	contents := map[string][]byte{}
	for platform, name := range ReleaseAssetNames(version) {
		data := []byte("asset for " + platform)
		contents[platform] = data
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return contents
}

func TestBuildManifestRoundTrip(t *testing.T) {
	dir := t.TempDir()
	key := testKey(5)
	pub := key.Public().(ed25519.PublicKey)
	contents := writeReleaseAssets(t, dir, "1.4.0")

	m, err := BuildManifest("1.4.0", Repository, dir, "2026-12-16T00:00:00Z", key, pub)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseManifest(raw)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Notes != ReleasesPage+"/tag/v1.4.0" || !IsReleasePage(parsed.Notes) {
		t.Errorf("notes = %q", parsed.Notes)
	}
	if len(parsed.Platforms) != 4 {
		t.Fatalf("want 4 platforms, got %d", len(parsed.Platforms))
	}
	for platform, data := range contents {
		asset, err := AssetFor(parsed, platform, DownloadPrefix)
		if err != nil {
			t.Fatalf("%s: %v", platform, err)
		}
		if err := VerifyAsset(data, asset, platform, "1.4.0", pub); err != nil {
			t.Fatalf("%s: %v", platform, err)
		}
	}
}

func TestBuildManifestErrors(t *testing.T) {
	key := testKey(5)
	pub := key.Public().(ed25519.PublicKey)

	dir := t.TempDir()
	writeReleaseAssets(t, dir, "1.4.0")
	if _, err := BuildManifest("1.4.0", Repository, dir, "", key, testKey(6).Public().(ed25519.PublicKey)); err == nil {
		t.Error("key mismatch accepted")
	}
	if _, err := BuildManifest("v1.4.0", Repository, dir, "", key, pub); err == nil {
		t.Error("version with v accepted")
	}
	if _, err := BuildManifest("1.4.0", "not a repo", dir, "", key, pub); err == nil {
		t.Error("bad repo accepted")
	}
	if _, err := BuildManifest("1.4.0", Repository, dir, "", nil, pub); err == nil {
		t.Error("missing key accepted")
	}
	os.Remove(filepath.Join(dir, ReleaseAssetNames("1.4.0")[PlatformMacOS]))
	if _, err := BuildManifest("1.4.0", Repository, dir, "", key, pub); err == nil {
		t.Error("missing asset accepted")
	}
	empty := t.TempDir()
	writeReleaseAssets(t, empty, "1.4.0")
	os.WriteFile(filepath.Join(empty, ReleaseAssetNames("1.4.0")[PlatformLinuxPortable]), nil, 0o644)
	if _, err := BuildManifest("1.4.0", Repository, empty, "", key, pub); err == nil {
		t.Error("empty asset accepted")
	}
}

func tarGz(t *testing.T, entries []tar.Header, bodies [][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for i, h := range entries {
		h := h
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if len(bodies[i]) > 0 {
			if _, err := tw.Write(bodies[i]); err != nil {
				t.Fatal(err)
			}
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func TestExtractTarGzFile(t *testing.T) {
	bin := []byte("\x7fELF binary")
	archive := tarGz(t,
		[]tar.Header{
			{Name: "README", Mode: 0o644, Size: 2, Typeflag: tar.TypeReg},
			{Name: "mash-potato", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"},
			{Name: "./mash-potato", Mode: 0o755, Size: int64(len(bin)), Typeflag: tar.TypeReg},
		},
		[][]byte{[]byte("hi"), nil, bin},
	)
	got, err := ExtractTarGzFile(archive, "mash-potato", 1<<20)
	if err != nil || !bytes.Equal(got, bin) {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := ExtractTarGzFile(archive, "mash-potato", 3); err == nil {
		t.Error("oversized entry accepted")
	}
	if _, err := ExtractTarGzFile(archive, "other", 1<<20); err == nil {
		t.Error("missing entry accepted")
	}
	nested := tarGz(t, []tar.Header{{Name: "dir/mash-potato", Mode: 0o755, Size: 1, Typeflag: tar.TypeReg}}, [][]byte{{1}})
	if _, err := ExtractTarGzFile(nested, "mash-potato", 1<<20); err == nil {
		t.Error("nested entry accepted")
	}
	if _, err := ExtractTarGzFile([]byte("not gzip"), "mash-potato", 1<<20); err == nil {
		t.Error("garbage accepted")
	}
}
