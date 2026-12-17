import React from 'react';
import { UpdateStatus } from '../wailsjs/go/main/App';
import { useUpdateStore } from '../store/updateStore';
import './UpdateBanner.css';

type BannerView =
  | { kind: 'hidden' }
  | { kind: 'confirm'; unsaved: number }
  | { kind: 'available'; status: UpdateStatus }
  | { kind: 'downloading'; progress: number }
  | { kind: 'installing'; mode: UpdateStatus['mode'] }
  | { kind: 'error'; message: string };

/** Decides what the banner shows. Exported for tests. */
export function bannerView(
  status: UpdateStatus | null,
  installRequested: boolean,
  confirmUnsaved: number,
  actionError: string | null,
): BannerView {
  if (confirmUnsaved > 0) return { kind: 'confirm', unsaved: confirmUnsaved };
  if (!status) return { kind: 'hidden' };
  switch (status.state) {
    case 'available':
      if (installRequested && actionError) return { kind: 'error', message: actionError };
      return status.dismissed ? { kind: 'hidden' } : { kind: 'available', status };
    case 'downloading':
      return { kind: 'downloading', progress: status.progress };
    case 'installing':
      return { kind: 'installing', mode: status.mode };
    case 'error':
      // Check failures are shown where the check was started (Settings);
      // the banner only reports failed installs.
      return installRequested ? { kind: 'error', message: status.error || actionError || 'Unknown error' } : { kind: 'hidden' };
    default:
      return { kind: 'hidden' };
  }
}

function DownloadIcon() {
  return (
    <svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="1.6"
      strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M8 2v8" />
      <polyline points="4.5 6.5 8 10 11.5 6.5" />
      <path d="M2.5 11.5v1.5a1 1 0 0 0 1 1h9a1 1 0 0 0 1-1v-1.5" />
    </svg>
  );
}

const UpdateBanner: React.FC = () => {
  const status = useUpdateStore((s) => s.status);
  const installRequested = useUpdateStore((s) => s.installRequested);
  const confirmUnsaved = useUpdateStore((s) => s.confirmUnsaved);
  const actionError = useUpdateStore((s) => s.actionError);
  const requestInstall = useUpdateStore((s) => s.requestInstall);
  const install = useUpdateStore((s) => s.install);
  const cancelInstall = useUpdateStore((s) => s.cancelInstall);
  const dismiss = useUpdateStore((s) => s.dismiss);
  const openReleasePage = useUpdateStore((s) => s.openReleasePage);

  const view = bannerView(status, installRequested, confirmUnsaved, actionError);
  if (view.kind === 'hidden') return null;

  let tone = 'info';
  let content: React.ReactNode;
  switch (view.kind) {
    case 'confirm':
      tone = 'warning';
      content = (
        <>
          <span className="update-banner-text">
            {view.unsaved === 1 ? '1 tab has' : `${view.unsaved} tabs have`} unsaved changes that will be
            lost when Mash Potato restarts to update.
          </span>
          <div className="update-banner-actions">
            <button className="update-banner-btn update-banner-btn--primary" onClick={() => install()}>
              Update anyway
            </button>
            <button className="update-banner-btn" onClick={cancelInstall}>
              Cancel
            </button>
          </div>
        </>
      );
      break;
    case 'available': {
      const manual = view.status.mode === 'manual';
      content = (
        <>
          <span className="update-banner-icon" aria-hidden="true"><DownloadIcon /></span>
          <span className="update-banner-text">
            <strong>Mash Potato {view.status.latestVersion}</strong> is available
            {view.status.currentVersion ? ` — you have ${view.status.currentVersion}` : ''}.
          </span>
          <div className="update-banner-actions">
            <button className="update-banner-btn update-banner-btn--primary" onClick={() => requestInstall()}>
              {manual ? 'Download' : 'Update now'}
            </button>
            <button className="update-banner-btn update-banner-btn--link" onClick={() => openReleasePage()}>
              Release notes
            </button>
            <button className="update-banner-btn" onClick={() => dismiss()}>
              Later
            </button>
          </div>
        </>
      );
      break;
    }
    case 'downloading': {
      const known = view.progress >= 0;
      content = (
        <>
          <span className="update-banner-text">
            Downloading update{known ? ` — ${view.progress}%` : '…'}
          </span>
          <div
            className={`update-banner-progress${known ? '' : ' update-banner-progress--indeterminate'}`}
            role="progressbar"
            aria-label="Update download progress"
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={known ? view.progress : undefined}
          >
            <span className="update-banner-progress-fill" style={known ? { width: `${view.progress}%` } : undefined} />
          </div>
        </>
      );
      break;
    }
    case 'installing':
      content = (
        <span className="update-banner-text">
          {view.mode === 'installer'
            ? 'Installing update — Mash Potato will close and reopen. Approve the Windows prompt if asked.'
            : 'Installing update — Mash Potato will restart.'}
        </span>
      );
      break;
    case 'error':
      tone = 'error';
      content = (
        <>
          <span className="update-banner-text">Update failed: {view.message}</span>
          <div className="update-banner-actions">
            {status?.latestVersion && (
              <button className="update-banner-btn update-banner-btn--primary" onClick={() => requestInstall()}>
                Retry
              </button>
            )}
            <button className="update-banner-btn update-banner-btn--link" onClick={() => openReleasePage()}>
              Download manually
            </button>
            <button className="update-banner-btn" onClick={() => dismiss()}>
              Later
            </button>
          </div>
        </>
      );
      break;
  }

  return (
    <div className={`update-banner update-banner--${tone}`} role="status" aria-live="polite">
      {content}
    </div>
  );
};

export default UpdateBanner;
