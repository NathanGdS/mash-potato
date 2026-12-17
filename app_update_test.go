package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"mash-potato/updater"
)

// recordingPlatform stands in for the OS installer in binding tests.
type recordingPlatform struct{ installs int }

func (p *recordingPlatform) Mode() updater.Mode { return updater.ModeInstaller }
func (p *recordingPlatform) AssetKey() string   { return updater.PlatformWindowsSetup }
func (p *recordingPlatform) Install([]byte, string) error {
	p.installs++
	return nil
}

// withUpdateEndpoints points the updater at srv for one test.
func withUpdateEndpoints(t *testing.T, version, manifestURL, prefix string) {
	t.Helper()
	oldV, oldM, oldP := appVersion, updateManifestURL, updateDownloadPrefix
	appVersion, updateManifestURL, updateDownloadPrefix = version, manifestURL, prefix
	t.Cleanup(func() { appVersion, updateManifestURL, updateDownloadPrefix = oldV, oldM, oldP })
}

func TestAutoUpdateSettingDefaultsOnAndPersists(t *testing.T) {
	app, _ := newAgentTestApp(t)
	if !app.GetAutoUpdateEnabled() {
		t.Fatal("auto update should default to on")
	}
	if err := app.SetAutoUpdateEnabled(false); err != nil {
		t.Fatal(err)
	}
	if app.GetAutoUpdateEnabled() || autoUpdateEnabled() {
		t.Fatal("auto update still on after disabling")
	}
	if err := app.SetAutoUpdateEnabled(true); err != nil {
		t.Fatal(err)
	}
	if !app.GetAutoUpdateEnabled() {
		t.Fatal("auto update off after enabling")
	}
}

func TestGetAppVersion(t *testing.T) {
	withUpdateEndpoints(t, "1.2.3", "", "")
	if v := newApp().GetAppVersion(); v != "1.2.3" {
		t.Fatalf("GetAppVersion = %q", v)
	}
}

func TestUpdateBindingsReportAvailableUpdateAndEmit(t *testing.T) {
	// A manifest that is signed with a throwaway key: the check only reads
	// versions, so it reports the update; installing would refuse it.
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	data := []byte("setup")
	sum := updater.SHA256Hex(data)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m := updater.Manifest{Version: "9.0.0", Platforms: map[string]updater.Asset{
			updater.PlatformWindowsSetup: {
				URL:       srv.URL + "/download/v9.0.0/setup.exe",
				SHA256:    sum,
				Size:      int64(len(data)),
				Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(key, updater.SignedMessage(updater.PlatformWindowsSetup, "9.0.0", sum))),
			},
		}}
		if r.URL.Path == "/latest.json" {
			json.NewEncoder(w).Encode(m)
			return
		}
		w.Write(data)
	}))
	defer srv.Close()
	withUpdateEndpoints(t, "1.0.0", srv.URL+"/latest.json", srv.URL+"/download/")

	app, rec := newAgentTestApp(t)
	platform := &recordingPlatform{}
	app.updatePlatform = platform

	if s := app.GetUpdateStatus(); s.State != updater.StateIdle || s.CurrentVersion != "1.0.0" {
		t.Fatalf("initial status = %+v", s)
	}
	s := app.CheckForUpdates()
	if s.State != updater.StateAvailable || s.LatestVersion != "9.0.0" || s.Mode != updater.ModeInstaller {
		t.Fatalf("status = %+v", s)
	}
	var sawStatusEvent bool
	for _, e := range rec.list() {
		if e.name == updateStatusEvent {
			if st, ok := e.data.(updater.Status); ok && st.State == updater.StateAvailable {
				sawStatusEvent = true
			}
		}
	}
	if !sawStatusEvent {
		t.Fatal("no update:status event with the available update")
	}

	// The throwaway key is not the release key: the download is refused.
	if err := app.InstallUpdate(); err == nil {
		t.Fatal("update signed with an unknown key was installed")
	}
	if st := app.GetUpdateStatus(); st.State != updater.StateError {
		t.Fatalf("status after refused install = %+v", st)
	}
	if platform.installs != 0 {
		t.Fatal("platform asked to install an unverified update")
	}

	app.DismissUpdate()
	if st := app.GetUpdateStatus(); !st.Dismissed || st.State != updater.StateAvailable {
		t.Fatalf("status after dismiss = %+v", st)
	}
}
