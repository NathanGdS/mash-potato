package updater

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"time"
)

// State is where the updater is in its check → download → install cycle.
type State string

const (
	StateIdle        State = "idle"
	StateChecking    State = "checking"
	StateUpToDate    State = "up-to-date"
	StateAvailable   State = "available"
	StateDownloading State = "downloading"
	StateInstalling  State = "installing"
	StateError       State = "error"
)

// Mode is how an update is applied on this machine.
type Mode string

const (
	// ModeInstaller runs the signed installer silently (Windows, installed copy).
	ModeInstaller Mode = "installer"
	// ModeReplace swaps the running executable in place (portable copies).
	ModeReplace Mode = "replace"
	// ModeManual opens the release page; the user installs it themselves.
	ModeManual Mode = "manual"
)

// Status is what the UI shows. It is sent with every change.
type Status struct {
	State          State  `json:"state"`
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	NotesURL       string `json:"notesUrl"`
	// Progress is the download progress, 0–100, or -1 when the size is unknown.
	Progress int    `json:"progress"`
	Error    string `json:"error"`
	Mode     Mode   `json:"mode"`
	DevBuild bool   `json:"devBuild"`
	// Dismissed hides the update notice for LatestVersion until a manual check.
	Dismissed bool   `json:"dismissed"`
	CheckedAt string `json:"checkedAt"`
}

// ErrBusy is returned when an install is requested while one is running.
var ErrBusy = errors.New("an update is already in progress")

// ErrNothingToInstall is returned when no verified update is pending.
var ErrNothingToInstall = errors.New("there is no update to install; check for updates first")

const (
	defaultMaxManifest = 1 << 20   // 1 MiB
	defaultMaxDownload = 300 << 20 // 300 MiB
)

// Config wires the updater. Zero values get production defaults.
type Config struct {
	CurrentVersion string
	PublicKey      ed25519.PublicKey
	ManifestURL    string
	DownloadPrefix string
	Platform       Platform
	Client         *http.Client
	MaxDownload    int64
	// OnStatus is called (synchronously, with the updater locked) on every
	// status change. It must not call back into the Updater.
	OnStatus func(Status)
	// Restart is called after the update was handed off successfully; it
	// should quit the application.
	Restart func()
	Now     func() time.Time
}

type pendingUpdate struct {
	manifest Manifest
	asset    Asset
}

// Updater is safe for concurrent use.
type Updater struct {
	cfg Config

	mu               sync.Mutex
	status           Status
	pending          *pendingUpdate
	dismissedVersion string
}

// New creates an Updater in the idle state.
func New(cfg Config) *Updater {
	if cfg.ManifestURL == "" {
		cfg.ManifestURL = ManifestURL
	}
	if cfg.DownloadPrefix == "" {
		cfg.DownloadPrefix = DownloadPrefix
	}
	if cfg.Platform == nil {
		cfg.Platform = ManualPlatform{}
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: 10 * time.Minute}
	}
	if cfg.MaxDownload <= 0 {
		cfg.MaxDownload = defaultMaxDownload
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Updater{
		cfg: cfg,
		status: Status{
			State:          StateIdle,
			CurrentVersion: cfg.CurrentVersion,
			Mode:           cfg.Platform.Mode(),
			DevBuild:       IsDevVersion(cfg.CurrentVersion),
		},
	}
}

// Status returns the current status.
func (u *Updater) Status() Status {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.status
}

// setLocked replaces the status and notifies. Callers hold u.mu.
func (u *Updater) setLocked(s Status) {
	u.status = s
	if u.cfg.OnStatus != nil {
		u.cfg.OnStatus(s)
	}
}

func (u *Updater) busyLocked() bool {
	switch u.status.State {
	case StateChecking, StateDownloading, StateInstalling:
		return true
	}
	return false
}

// AutoCheckEnabled reports whether this build checks by itself: release
// builds with a signing key only.
func (u *Updater) AutoCheckEnabled() bool {
	return !IsDevVersion(u.cfg.CurrentVersion) && len(u.cfg.PublicKey) == ed25519.PublicKeySize
}

// Check fetches the manifest. A manual check reports failures and clears a
// dismissal; an automatic one fails silently and is skipped on dev builds.
func (u *Updater) Check(ctx context.Context, manual bool) Status {
	u.mu.Lock()
	if u.busyLocked() || (!manual && !u.AutoCheckEnabled()) {
		s := u.status
		u.mu.Unlock()
		return s
	}
	previous := u.status
	checking := previous
	checking.State = StateChecking
	checking.Error = ""
	if manual {
		u.dismissedVersion = ""
		checking.Dismissed = false
	}
	u.setLocked(checking)
	u.mu.Unlock()

	manifest, err := u.fetchManifest(ctx)

	u.mu.Lock()
	defer u.mu.Unlock()
	now := u.cfg.Now().UTC().Format(time.RFC3339)
	fail := func(err error) Status {
		log.Printf("updater: check failed: %v", err)
		if manual {
			// Nothing is pending after a failed check: LatestVersion stays
			// set only for failed installs, which can be retried.
			s := checking
			s.State = StateError
			s.Error = err.Error()
			s.Progress = 0
			s.LatestVersion = ""
			s.NotesURL = ""
			u.pending = nil
			u.setLocked(s)
		} else {
			u.setLocked(previous)
		}
		return u.status
	}
	if err != nil {
		return fail(err)
	}

	s := Status{
		CurrentVersion: u.cfg.CurrentVersion,
		LatestVersion:  manifest.Version,
		NotesURL:       notesURL(manifest),
		Mode:           u.cfg.Platform.Mode(),
		DevBuild:       IsDevVersion(u.cfg.CurrentVersion),
		CheckedAt:      now,
	}
	if !IsNewer(u.cfg.CurrentVersion, manifest.Version) {
		u.pending = nil
		s.State = StateUpToDate
		u.setLocked(s)
		return s
	}
	if len(u.cfg.PublicKey) != ed25519.PublicKeySize {
		return fail(ErrNoPublicKey)
	}

	pending := &pendingUpdate{manifest: manifest}
	if s.Mode != ModeManual {
		asset, err := AssetFor(manifest, u.cfg.Platform.AssetKey(), u.cfg.DownloadPrefix)
		switch {
		case errors.Is(err, ErrNoAssetForPlatform):
			// Nothing to install automatically: point the user at the release.
			s.Mode = ModeManual
		case err != nil:
			return fail(err)
		default:
			pending.asset = asset
		}
	}
	u.pending = pending
	s.State = StateAvailable
	s.Dismissed = u.dismissedVersion == manifest.Version
	u.setLocked(s)
	return s
}

func notesURL(m Manifest) string {
	if IsReleasePage(m.Notes) {
		return m.Notes
	}
	return ReleasesPage + "/tag/v" + m.Version
}

func (u *Updater) fetchManifest(ctx context.Context) (Manifest, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	body, err := u.get(ctx, u.cfg.ManifestURL, defaultMaxManifest, nil)
	if err != nil {
		return Manifest{}, fmt.Errorf("couldn't check for updates: %w", err)
	}
	return ParseManifest(body)
}

// get downloads url (at most max bytes), reporting progress as bytes read and
// the expected total (-1 when unknown).
func (u *Updater) get(ctx context.Context, url string, max int64, progress func(read, total int64)) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "MashPotato/"+u.cfg.CurrentVersion)
	resp, err := u.cfg.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("server answered %s", resp.Status)
	}
	if resp.ContentLength > max {
		return nil, fmt.Errorf("response too large (%d bytes)", resp.ContentLength)
	}
	r := io.LimitReader(resp.Body, max+1)
	var buf []byte
	if resp.ContentLength > 0 {
		buf = make([]byte, 0, resp.ContentLength)
	}
	chunk := make([]byte, 64*1024)
	for {
		n, err := r.Read(chunk)
		buf = append(buf, chunk[:n]...)
		if int64(len(buf)) > max {
			return nil, fmt.Errorf("response too large")
		}
		if n > 0 && progress != nil {
			progress(int64(len(buf)), resp.ContentLength)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	return buf, nil
}

// Install downloads, verifies and applies the pending update, then calls
// Restart. In manual mode there is nothing to install: the caller opens the
// release page instead.
func (u *Updater) Install(ctx context.Context) error {
	u.mu.Lock()
	if u.busyLocked() {
		u.mu.Unlock()
		return ErrBusy
	}
	p := u.pending
	if p == nil || (u.status.State != StateAvailable && u.status.State != StateError) {
		u.mu.Unlock()
		return ErrNothingToInstall
	}
	if u.status.Mode == ModeManual || p.asset.URL == "" {
		u.mu.Unlock()
		return fmt.Errorf("this copy of Mash Potato can't update itself; download the new version from the release page")
	}
	base := u.status
	base.Error = ""
	base.Dismissed = false
	downloading := base
	downloading.State = StateDownloading
	downloading.Progress = 0
	u.setLocked(downloading)
	u.mu.Unlock()

	version := p.manifest.Version
	platformKey := u.cfg.Platform.AssetKey()
	lastPct := 0
	data, err := u.get(ctx, p.asset.URL, u.cfg.MaxDownload, func(read, total int64) {
		if total <= 0 && p.asset.Size > 0 {
			total = p.asset.Size
		}
		pct := -1
		if total > 0 {
			pct = int(read * 100 / total)
			if pct > 100 {
				pct = 100
			}
		}
		if pct == lastPct {
			return
		}
		lastPct = pct
		u.mu.Lock()
		s := u.status
		s.Progress = pct
		u.setLocked(s)
		u.mu.Unlock()
	})
	if err == nil {
		err = VerifyAsset(data, p.asset, platformKey, version, u.cfg.PublicKey)
	} else {
		err = fmt.Errorf("couldn't download the update: %w", err)
	}
	if err != nil {
		return u.installFailed(base, err)
	}

	u.mu.Lock()
	installing := base
	installing.State = StateInstalling
	installing.Progress = 100
	u.setLocked(installing)
	u.mu.Unlock()

	if err := u.cfg.Platform.Install(data, version); err != nil {
		return u.installFailed(base, err)
	}
	if u.cfg.Restart != nil {
		u.cfg.Restart()
	}
	return nil
}

func (u *Updater) installFailed(base Status, err error) error {
	log.Printf("updater: install failed: %v", err)
	u.mu.Lock()
	defer u.mu.Unlock()
	s := base
	s.State = StateError
	s.Error = err.Error()
	s.Progress = 0
	u.setLocked(s) // pending is kept so the user can retry
	return err
}

// Dismiss hides the notice for the current latest version.
func (u *Updater) Dismiss() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.busyLocked() {
		return
	}
	s := u.status
	switch {
	case s.State == StateAvailable:
		u.dismissedVersion = s.LatestVersion
		s.Dismissed = true
	case s.State == StateError && u.pending != nil:
		u.dismissedVersion = s.LatestVersion
		s.State = StateAvailable
		s.Error = ""
		s.Dismissed = true
	case s.State == StateUpToDate || s.State == StateError:
		s.State = StateIdle
		s.Error = ""
	default:
		return
	}
	u.setLocked(s)
}

// Run checks after initialDelay and then every interval while enabled()
// returns true, until ctx is cancelled. It returns at once on builds that
// cannot auto-check.
func (u *Updater) Run(ctx context.Context, enabled func() bool, initialDelay, interval time.Duration) {
	if !u.AutoCheckEnabled() {
		return
	}
	timer := time.NewTimer(initialDelay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if enabled == nil || enabled() {
				u.Check(ctx, false)
			}
			timer.Reset(interval)
		}
	}
}
