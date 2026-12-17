package updater

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakePlatform records what it was asked to install.
type fakePlatform struct {
	mode Mode
	key  string
	err  error

	mu        sync.Mutex
	installed [][]byte
	versions  []string
}

func (p *fakePlatform) Mode() Mode       { return p.mode }
func (p *fakePlatform) AssetKey() string { return p.key }
func (p *fakePlatform) Install(data []byte, version string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return p.err
	}
	p.installed = append(p.installed, data)
	p.versions = append(p.versions, version)
	return nil
}

func (p *fakePlatform) installCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.installed)
}

// releaseServer serves latest.json and one asset.
type releaseServer struct {
	*httptest.Server
	prefix string

	mu           sync.Mutex
	manifest     []byte
	manifestCode int
	asset        []byte
	manifestHits atomic.Int32
	userAgent    atomic.Value
}

func newReleaseServer(t *testing.T) *releaseServer {
	t.Helper()
	rs := &releaseServer{manifestCode: http.StatusOK}
	rs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rs.mu.Lock()
		defer rs.mu.Unlock()
		switch {
		case r.URL.Path == "/latest.json":
			rs.manifestHits.Add(1)
			rs.userAgent.Store(r.Header.Get("User-Agent"))
			w.WriteHeader(rs.manifestCode)
			w.Write(rs.manifest)
		case strings.HasPrefix(r.URL.Path, "/download/"):
			w.Write(rs.asset)
		default:
			http.NotFound(w, r)
		}
	}))
	rs.prefix = rs.URL + "/download/"
	t.Cleanup(rs.Close)
	return rs
}

// publish makes the server offer version with data as the asset for platform,
// signed with key.
func (rs *releaseServer) publish(t *testing.T, key ed25519.PrivateKey, platform, version string, data []byte) Asset {
	t.Helper()
	asset := signedAsset(t, key, rs.prefix, platform, version, "mash-potato-"+version+".bin", data)
	m := Manifest{
		Version:   version,
		Notes:     ReleasesPage + "/tag/v" + version,
		Platforms: map[string]Asset{platform: asset},
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	rs.mu.Lock()
	rs.manifest = raw
	rs.asset = data
	rs.mu.Unlock()
	return asset
}

func (rs *releaseServer) setManifest(raw []byte) {
	rs.mu.Lock()
	rs.manifest = raw
	rs.mu.Unlock()
}

func (rs *releaseServer) setCode(code int) {
	rs.mu.Lock()
	rs.manifestCode = code
	rs.mu.Unlock()
}

func (rs *releaseServer) setAsset(data []byte) {
	rs.mu.Lock()
	rs.asset = data
	rs.mu.Unlock()
}

type harness struct {
	u        *Updater
	platform *fakePlatform
	server   *releaseServer
	key      ed25519.PrivateKey

	mu       sync.Mutex
	statuses []Status
	restarts atomic.Int32
}

func newHarness(t *testing.T, current string, mode Mode) *harness {
	t.Helper()
	h := &harness{
		platform: &fakePlatform{mode: mode, key: PlatformWindowsSetup},
		server:   newReleaseServer(t),
		key:      testKey(11),
	}
	if mode == ModeManual {
		h.platform.key = ""
	}
	h.u = New(Config{
		CurrentVersion: current,
		PublicKey:      h.key.Public().(ed25519.PublicKey),
		ManifestURL:    h.server.URL + "/latest.json",
		DownloadPrefix: h.server.prefix,
		Platform:       h.platform,
		OnStatus: func(s Status) {
			h.mu.Lock()
			h.statuses = append(h.statuses, s)
			h.mu.Unlock()
		},
		Restart: func() { h.restarts.Add(1) },
		Now:     func() time.Time { return time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC) },
	})
	return h
}

func (h *harness) seen(state State) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, s := range h.statuses {
		if s.State == state {
			return true
		}
	}
	return false
}

func TestCheckFindsNewerVersion(t *testing.T) {
	h := newHarness(t, "0.2.0", ModeInstaller)
	h.server.publish(t, h.key, PlatformWindowsSetup, "0.3.0", []byte("setup"))

	s := h.u.Check(context.Background(), false)
	if s.State != StateAvailable || s.LatestVersion != "0.3.0" || s.CurrentVersion != "0.2.0" {
		t.Fatalf("status = %+v", s)
	}
	if s.NotesURL != ReleasesPage+"/tag/v0.3.0" || s.Mode != ModeInstaller || s.CheckedAt == "" {
		t.Fatalf("status = %+v", s)
	}
	if ua, _ := h.server.userAgent.Load().(string); ua != "MashPotato/0.2.0" {
		t.Errorf("User-Agent = %q", ua)
	}
	if !h.seen(StateChecking) {
		t.Error("checking state was not emitted")
	}
}

func TestCheckUpToDate(t *testing.T) {
	h := newHarness(t, "0.3.0", ModeInstaller)
	h.server.publish(t, h.key, PlatformWindowsSetup, "0.3.0", []byte("setup"))
	if s := h.u.Check(context.Background(), true); s.State != StateUpToDate || s.LatestVersion != "0.3.0" {
		t.Fatalf("status = %+v", s)
	}
}

func TestDevBuildSkipsAutoCheckButAllowsManual(t *testing.T) {
	h := newHarness(t, "0.0.0", ModeInstaller)
	h.server.publish(t, h.key, PlatformWindowsSetup, "0.3.0", []byte("setup"))

	if s := h.u.Check(context.Background(), false); s.State != StateIdle {
		t.Fatalf("auto check on dev build: %+v", s)
	}
	if hits := h.server.manifestHits.Load(); hits != 0 {
		t.Fatalf("dev build fetched the manifest %d times", hits)
	}
	s := h.u.Check(context.Background(), true)
	if s.State != StateUpToDate || !s.DevBuild || s.LatestVersion != "0.3.0" {
		t.Fatalf("manual check on dev build: %+v", s)
	}
}

func TestAutoCheckFailureIsSilent(t *testing.T) {
	h := newHarness(t, "0.2.0", ModeInstaller)
	h.server.setCode(http.StatusInternalServerError)
	if s := h.u.Check(context.Background(), false); s.State != StateIdle || s.Error != "" {
		t.Fatalf("status = %+v", s)
	}
}

func TestAutoCheckFailureKeepsKnownUpdate(t *testing.T) {
	h := newHarness(t, "0.2.0", ModeInstaller)
	h.server.publish(t, h.key, PlatformWindowsSetup, "0.3.0", []byte("setup"))
	h.u.Check(context.Background(), false)
	h.server.setCode(http.StatusBadGateway)
	if s := h.u.Check(context.Background(), false); s.State != StateAvailable || s.LatestVersion != "0.3.0" {
		t.Fatalf("status = %+v", s)
	}
}

func TestManualCheckFailureIsReported(t *testing.T) {
	h := newHarness(t, "0.2.0", ModeInstaller)
	h.server.setCode(http.StatusNotFound)
	s := h.u.Check(context.Background(), true)
	if s.State != StateError || !strings.Contains(s.Error, "404") || s.LatestVersion != "" {
		t.Fatalf("status = %+v", s)
	}
}

func TestManualCheckFailureForgetsKnownUpdate(t *testing.T) {
	h := newHarness(t, "0.2.0", ModeInstaller)
	h.server.publish(t, h.key, PlatformWindowsSetup, "0.3.0", []byte("setup"))
	h.u.Check(context.Background(), false)
	h.server.setCode(http.StatusServiceUnavailable)
	if s := h.u.Check(context.Background(), true); s.State != StateError || s.LatestVersion != "" {
		t.Fatalf("status = %+v", s)
	}
	if err := h.u.Install(context.Background()); !errors.Is(err, ErrNothingToInstall) {
		t.Fatalf("Install = %v", err)
	}
}

func TestCheckRejectsForeignDownload(t *testing.T) {
	h := newHarness(t, "0.2.0", ModeInstaller)
	m := Manifest{Version: "0.3.0", Platforms: map[string]Asset{
		PlatformWindowsSetup: {URL: "https://evil.example/setup.exe", SHA256: strings.Repeat("0", 64)},
	}}
	raw, _ := json.Marshal(m)
	h.server.setManifest(raw)
	s := h.u.Check(context.Background(), true)
	if s.State != StateError || !strings.Contains(s.Error, "unexpected address") {
		t.Fatalf("status = %+v", s)
	}
	if err := h.u.Install(context.Background()); !errors.Is(err, ErrNothingToInstall) {
		t.Fatalf("Install after rejected manifest: %v", err)
	}
}

func TestCheckWithoutPlatformAssetFallsBackToManual(t *testing.T) {
	h := newHarness(t, "0.2.0", ModeInstaller)
	h.server.publish(t, h.key, PlatformLinuxPortable, "0.3.0", []byte("linux"))
	s := h.u.Check(context.Background(), false)
	if s.State != StateAvailable || s.Mode != ModeManual {
		t.Fatalf("status = %+v", s)
	}
	if err := h.u.Install(context.Background()); err == nil {
		t.Fatal("manual update installed")
	}
}

func TestUntrustedNotesLinkIsReplaced(t *testing.T) {
	h := newHarness(t, "0.2.0", ModeManual)
	raw, _ := json.Marshal(Manifest{Version: "0.3.0", Notes: "file:///C:/Windows/System32/calc.exe"})
	h.server.setManifest(raw)
	s := h.u.Check(context.Background(), true)
	if s.NotesURL != ReleasesPage+"/tag/v0.3.0" {
		t.Fatalf("notes = %q", s.NotesURL)
	}
}

func TestInstallVerifiesAndRestarts(t *testing.T) {
	h := newHarness(t, "0.2.0", ModeInstaller)
	payload := []byte(strings.Repeat("installer-", 20000))
	h.server.publish(t, h.key, PlatformWindowsSetup, "0.3.0", payload)
	h.u.Check(context.Background(), false)

	if err := h.u.Install(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.platform.installCount() != 1 || string(h.platform.installed[0]) != string(payload) || h.platform.versions[0] != "0.3.0" {
		t.Fatal("platform did not receive the verified payload")
	}
	if h.restarts.Load() != 1 {
		t.Fatal("app was not restarted")
	}
	if !h.seen(StateDownloading) || !h.seen(StateInstalling) {
		t.Fatal("download/install states were not emitted")
	}
	var maxPct int
	h.mu.Lock()
	for _, s := range h.statuses {
		if s.State == StateDownloading && s.Progress > maxPct {
			maxPct = s.Progress
		}
	}
	h.mu.Unlock()
	if maxPct != 100 {
		t.Errorf("progress peaked at %d", maxPct)
	}
}

func TestInstallRefusesTamperedDownloadAndAllowsRetry(t *testing.T) {
	h := newHarness(t, "0.2.0", ModeInstaller)
	payload := []byte("genuine installer")
	h.server.publish(t, h.key, PlatformWindowsSetup, "0.3.0", payload)
	h.u.Check(context.Background(), false)

	h.server.setAsset([]byte("tampered installe")) // same size, other bytes
	err := h.u.Install(context.Background())
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("Install = %v", err)
	}
	if s := h.u.Status(); s.State != StateError || !strings.Contains(s.Error, "checksum") || s.LatestVersion != "0.3.0" {
		t.Fatalf("status = %+v", s)
	}
	if h.platform.installCount() != 0 || h.restarts.Load() != 0 {
		t.Fatal("tampered installer was installed")
	}

	h.server.setAsset(payload)
	if err := h.u.Install(context.Background()); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if h.platform.installCount() != 1 {
		t.Fatal("retry did not install")
	}
}

func TestInstallRefusesForeignSignature(t *testing.T) {
	h := newHarness(t, "0.2.0", ModeInstaller)
	h.server.publish(t, testKey(99), PlatformWindowsSetup, "0.3.0", []byte("evil"))
	h.u.Check(context.Background(), false)
	if err := h.u.Install(context.Background()); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("Install = %v", err)
	}
	if h.platform.installCount() != 0 {
		t.Fatal("unsigned installer was installed")
	}
}

func TestInstallPlatformErrorIsReported(t *testing.T) {
	h := newHarness(t, "0.2.0", ModeInstaller)
	h.platform.err = errors.New("the update was cancelled")
	h.server.publish(t, h.key, PlatformWindowsSetup, "0.3.0", []byte("setup"))
	h.u.Check(context.Background(), false)
	if err := h.u.Install(context.Background()); err == nil {
		t.Fatal("expected error")
	}
	if s := h.u.Status(); s.State != StateError || s.Error != "the update was cancelled" {
		t.Fatalf("status = %+v", s)
	}
	if h.restarts.Load() != 0 {
		t.Fatal("restarted after a failed install")
	}
}

func TestInstallWithoutUpdate(t *testing.T) {
	h := newHarness(t, "0.2.0", ModeInstaller)
	if err := h.u.Install(context.Background()); !errors.Is(err, ErrNothingToInstall) {
		t.Fatalf("Install = %v", err)
	}
}

func TestDismiss(t *testing.T) {
	h := newHarness(t, "0.2.0", ModeInstaller)
	h.server.publish(t, h.key, PlatformWindowsSetup, "0.3.0", []byte("setup"))
	h.u.Check(context.Background(), false)
	h.u.Dismiss()
	if s := h.u.Status(); !s.Dismissed || s.State != StateAvailable {
		t.Fatalf("status = %+v", s)
	}
	// A periodic check of the same version keeps it dismissed...
	if s := h.u.Check(context.Background(), false); !s.Dismissed {
		t.Fatalf("auto re-check undismissed: %+v", s)
	}
	// ...a newer one is shown again...
	h.server.publish(t, h.key, PlatformWindowsSetup, "0.4.0", []byte("setup2"))
	if s := h.u.Check(context.Background(), false); s.Dismissed {
		t.Fatalf("newer version stayed dismissed: %+v", s)
	}
	// ...and a manual check always shows it.
	h.u.Dismiss()
	if s := h.u.Check(context.Background(), true); s.Dismissed {
		t.Fatalf("manual check stayed dismissed: %+v", s)
	}

	h2 := newHarness(t, "0.3.0", ModeInstaller)
	h2.server.publish(t, h2.key, PlatformWindowsSetup, "0.3.0", []byte("setup"))
	h2.u.Check(context.Background(), true)
	h2.u.Dismiss()
	if s := h2.u.Status(); s.State != StateIdle {
		t.Fatalf("up-to-date dismissed: %+v", s)
	}
}

func TestRunChecksPeriodicallyWhenEnabled(t *testing.T) {
	h := newHarness(t, "0.2.0", ModeInstaller)
	h.server.publish(t, h.key, PlatformWindowsSetup, "0.2.0", []byte("setup"))
	var enabled atomic.Bool
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		h.u.Run(ctx, enabled.Load, time.Millisecond, 5*time.Millisecond)
		close(done)
	}()
	time.Sleep(60 * time.Millisecond)
	if hits := h.server.manifestHits.Load(); hits != 0 {
		t.Fatalf("disabled auto-check fetched %d times", hits)
	}
	enabled.Store(true)
	deadline := time.Now().Add(5 * time.Second)
	for h.server.manifestHits.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	if hits := h.server.manifestHits.Load(); hits < 2 {
		t.Fatalf("expected periodic checks, got %d", hits)
	}
}

func TestRunReturnsOnDevBuild(t *testing.T) {
	h := newHarness(t, "0.0.0", ModeInstaller)
	done := make(chan struct{})
	go func() {
		h.u.Run(context.Background(), nil, time.Millisecond, time.Millisecond)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run kept going on a dev build")
	}
}

func TestDownloadSizeLimit(t *testing.T) {
	h := newHarness(t, "0.2.0", ModeInstaller)
	h.u.cfg.MaxDownload = 10
	h.server.publish(t, h.key, PlatformWindowsSetup, "0.3.0", []byte(strings.Repeat("x", 100)))
	h.u.Check(context.Background(), false)
	if err := h.u.Install(context.Background()); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("Install = %v", err)
	}
}
