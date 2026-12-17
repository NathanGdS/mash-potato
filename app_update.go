package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"mash-potato/db"
	"mash-potato/updater"
)

// appVersion is the running version. The release workflow sets it with
// -ldflags "-X main.appVersion=<version>"; "0.0.0" marks a dev build, which
// never checks for updates by itself.
var appVersion = "0.0.0"

// updateManifestURL and updateDownloadPrefix override the GitHub release
// endpoints (via -ldflags) for local end-to-end testing only. Downloads are
// still verified against the release key built into updater/key.go.
var (
	updateManifestURL    string
	updateDownloadPrefix string
)

const (
	// settingAutoUpdate holds "false" when automatic update checks are off.
	settingAutoUpdate = "auto_update_check"
	// updateStatusEvent carries an updater.Status on every change.
	updateStatusEvent = "update:status"

	updateFirstCheckDelay = 5 * time.Second
	updateCheckInterval   = 6 * time.Hour
)

// updaterInstance creates the updater on first use (tests never call startup).
func (a *App) updaterInstance() *updater.Updater {
	a.updaterOnce.Do(func() {
		pub, err := updater.ParsePublicKey(updater.PublicKeyBase64)
		if err != nil {
			log.Printf("updater: %v", err)
		}
		platform := a.updatePlatform
		if platform == nil {
			platform = updater.DetectPlatform()
		}
		a.updater = updater.New(updater.Config{
			CurrentVersion: appVersion,
			PublicKey:      pub,
			ManifestURL:    updateManifestURL,
			DownloadPrefix: updateDownloadPrefix,
			Platform:       platform,
			OnStatus:       func(s updater.Status) { a.emit(updateStatusEvent, s) },
			Restart:        a.quitForUpdate,
		})
	})
	return a.updater
}

// startUpdater begins the periodic background check (release builds only).
func (a *App) startUpdater() {
	u := a.updaterInstance()
	ctx, cancel := context.WithCancel(context.Background())
	a.updateCtx, a.updateCancel = ctx, cancel
	go u.Run(ctx, autoUpdateEnabled, updateFirstCheckDelay, updateCheckInterval)
}

// stopUpdater cancels the background check and any running download.
func (a *App) stopUpdater() {
	if a.updateCancel != nil {
		a.updateCancel()
	}
}

func (a *App) quitForUpdate() {
	if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
}

// autoUpdateEnabled reads auto_update_check: only "false" disables it.
func autoUpdateEnabled() bool {
	v, err := db.GetSetting(settingAutoUpdate)
	if err != nil {
		return true
	}
	return v != "false"
}

// GetAppVersion returns the running version ("0.0.0" for dev builds).
func (a *App) GetAppVersion() string {
	return appVersion
}

// GetUpdateStatus returns the updater's current status.
func (a *App) GetUpdateStatus() updater.Status {
	return a.updaterInstance().Status()
}

// CheckForUpdates checks GitHub for a newer release now and returns the result.
func (a *App) CheckForUpdates() updater.Status {
	ctx := a.updateContext()
	return a.updaterInstance().Check(ctx, true)
}

// InstallUpdate downloads, verifies and installs the update found by the last
// check, then restarts the app. Copies that cannot update themselves open the
// release page instead.
func (a *App) InstallUpdate() error {
	u := a.updaterInstance()
	s := u.Status()
	if s.State == updater.StateAvailable && s.Mode == updater.ModeManual {
		return a.OpenReleasePage()
	}
	return u.Install(a.updateContext())
}

// DismissUpdate hides the update notice until a newer version or a manual check.
func (a *App) DismissUpdate() {
	a.updaterInstance().Dismiss()
}

// OpenReleasePage opens the notes of the latest known release (or the
// release list) in the browser. Only this repository's pages are opened.
func (a *App) OpenReleasePage() error {
	url := a.updaterInstance().Status().NotesURL
	if !updater.IsReleasePage(url) {
		url = updater.LatestReleasePage
	}
	if a.ctx == nil {
		return fmt.Errorf("OpenReleasePage: app not started")
	}
	runtime.BrowserOpenURL(a.ctx, url)
	return nil
}

// GetAutoUpdateEnabled reports whether automatic update checks are on.
func (a *App) GetAutoUpdateEnabled() bool {
	return autoUpdateEnabled()
}

// SetAutoUpdateEnabled turns automatic update checks on or off.
func (a *App) SetAutoUpdateEnabled(enabled bool) error {
	v := "true"
	if !enabled {
		v = "false"
	}
	if err := db.SetSetting(settingAutoUpdate, v); err != nil {
		return fmt.Errorf("SetAutoUpdateEnabled: %w", err)
	}
	return nil
}

// updateContext is cancelled on shutdown; Background before startup (tests).
func (a *App) updateContext() context.Context {
	if a.updateCtx != nil {
		return a.updateCtx
	}
	return context.Background()
}
