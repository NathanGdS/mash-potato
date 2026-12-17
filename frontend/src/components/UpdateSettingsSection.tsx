import React from 'react';
import { UpdateStatus } from '../wailsjs/go/main/App';
import { isUpdateBusy, useUpdateStore } from '../store/updateStore';

type Tone = 'running' | 'pending' | 'error' | 'disabled';

/** Status line under the "Check for updates" button. Exported for tests. */
export function describeUpdateStatus(
  status: UpdateStatus | null,
  actionError: string | null,
): { text: string; tone: Tone } | null {
  if (actionError && status?.state !== 'downloading' && status?.state !== 'installing') {
    return { text: `Error: ${actionError}`, tone: 'error' };
  }
  if (!status) return null;
  switch (status.state) {
    case 'checking':
      return { text: 'Checking for updates…', tone: 'pending' };
    case 'up-to-date':
      if (status.devBuild) {
        return {
          text: `Development build — the latest release is ${status.latestVersion}.`,
          tone: 'disabled',
        };
      }
      return { text: `You're on the latest version.`, tone: 'running' };
    case 'available':
      return { text: `Version ${status.latestVersion} is available.`, tone: 'running' };
    case 'downloading':
      return {
        text: status.progress >= 0 ? `Downloading update — ${status.progress}%` : 'Downloading update…',
        tone: 'pending',
      };
    case 'installing':
      return { text: 'Installing update — Mash Potato will restart.', tone: 'pending' };
    case 'error':
      return { text: `Error: ${status.error}`, tone: 'error' };
    default:
      return null;
  }
}

function formatChecked(iso: string): string {
  const d = new Date(iso);
  if (!iso || isNaN(d.getTime())) return '';
  return d.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
}

const UpdateSettingsSection: React.FC = () => {
  const status = useUpdateStore((s) => s.status);
  const version = useUpdateStore((s) => s.version);
  const autoCheck = useUpdateStore((s) => s.autoCheck);
  const actionError = useUpdateStore((s) => s.actionError);
  const confirmUnsaved = useUpdateStore((s) => s.confirmUnsaved);
  const check = useUpdateStore((s) => s.check);
  const requestInstall = useUpdateStore((s) => s.requestInstall);
  const install = useUpdateStore((s) => s.install);
  const cancelInstall = useUpdateStore((s) => s.cancelInstall);
  const openReleasePage = useUpdateStore((s) => s.openReleasePage);
  const setAutoCheck = useUpdateStore((s) => s.setAutoCheck);

  const current = version || status?.currentVersion || '';
  const devBuild = status?.devBuild ?? current === '0.0.0';
  const busy = isUpdateBusy(status);
  const line = describeUpdateStatus(status, actionError);
  const checked = status?.checkedAt ? formatChecked(status.checkedAt) : '';
  // A failed install keeps latestVersion (and can be retried); a failed check clears it.
  const available = status?.state === 'available' || (status?.state === 'error' && !!status.latestVersion);
  const manual = status?.mode === 'manual';

  return (
    <section className="settings-section" aria-labelledby="settings-updates-label">
      <h3 className="settings-section-label" id="settings-updates-label">Updates</h3>

      <div className="settings-field-row">
        <span className="settings-field-label">Version</span>
        <span className="settings-version-value" data-testid="app-version">
          {current ? (devBuild ? `${current} (development build)` : current) : '…'}
        </span>
      </div>

      <label className="settings-toggle-row" htmlFor="auto-update-toggle">
        <span className="settings-toggle-text">Check for updates automatically</span>
        <input
          id="auto-update-toggle"
          type="checkbox"
          role="switch"
          className="settings-toggle-input"
          checked={autoCheck ?? true}
          disabled={autoCheck === null}
          onChange={(e) => setAutoCheck(e.target.checked)}
          aria-describedby="auto-update-help"
        />
        <span className="settings-toggle-track" aria-hidden="true">
          <span className="settings-toggle-thumb" />
        </span>
      </label>
      <p className="settings-help-text" id="auto-update-help">
        {devBuild
          ? 'Development builds never check by themselves; you can still check manually.'
          : 'Checks GitHub releases at startup and every few hours. Updates are verified before they are installed.'}
      </p>

      <div className="settings-update-actions">
        <button
          type="button"
          className="settings-btn"
          onClick={() => check()}
          disabled={busy}
        >
          {status?.state === 'checking' ? 'Checking…' : 'Check for updates'}
        </button>
        {available && !busy && (
          <button
            type="button"
            className="settings-btn settings-btn--primary"
            onClick={() => requestInstall()}
          >
            {manual ? 'Download' : status?.state === 'error' ? 'Retry update' : 'Update now'}
          </button>
        )}
      </div>

      {confirmUnsaved > 0 && (
        <div className="settings-update-confirm" role="alertdialog" aria-label="Confirm update">
          <p className="settings-help-text">
            {confirmUnsaved === 1 ? '1 tab has' : `${confirmUnsaved} tabs have`} unsaved changes that will be
            lost when Mash Potato restarts.
          </p>
          <div className="settings-update-actions">
            <button type="button" className="settings-btn settings-btn--primary" onClick={() => install()}>
              Update anyway
            </button>
            <button type="button" className="settings-btn" onClick={cancelInstall}>
              Cancel
            </button>
          </div>
        </div>
      )}

      {line && (
        <p
          className={`settings-agent-status settings-agent-status--${line.tone}`}
          role="status"
          aria-live="polite"
          data-testid="update-status"
        >
          <span className="settings-agent-status-dot" aria-hidden="true" />
          {line.text}
        </p>
      )}
      {status?.latestVersion && status.state !== 'checking' && (
        <button type="button" className="settings-link-btn" onClick={() => openReleasePage()}>
          Release notes for {status.latestVersion}
        </button>
      )}
      {checked && status?.state !== 'checking' && (
        <p className="settings-help-text">Last checked {checked}</p>
      )}
    </section>
  );
};

export default UpdateSettingsSection;
