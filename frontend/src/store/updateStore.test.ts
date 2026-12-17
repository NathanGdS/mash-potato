import { beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('../wailsjs/go/main/App', () => ({
  CheckForUpdates: vi.fn(),
  DismissUpdate: vi.fn(() => Promise.resolve()),
  GetAppVersion: vi.fn(),
  GetAutoUpdateEnabled: vi.fn(),
  GetUpdateStatus: vi.fn(),
  InstallUpdate: vi.fn(() => Promise.resolve()),
  OpenReleasePage: vi.fn(() => Promise.resolve()),
  SetAutoUpdateEnabled: vi.fn(() => Promise.resolve()),
}));

import * as App from '../wailsjs/go/main/App';
import type { UpdateStatus } from '../wailsjs/go/main/App';
import { isUpdateBusy, useUpdateStore } from './updateStore';
import { useTabsStore } from './tabsStore';

const mocked = App as unknown as Record<string, ReturnType<typeof vi.fn>>;

function makeStatus(overrides: Partial<UpdateStatus> = {}): UpdateStatus {
  return {
    state: 'idle',
    currentVersion: '0.2.0',
    latestVersion: '',
    notesUrl: '',
    progress: 0,
    error: '',
    mode: 'installer',
    devBuild: false,
    dismissed: false,
    checkedAt: '',
    ...overrides,
  };
}

const AVAILABLE = makeStatus({ state: 'available', latestVersion: '0.3.0' });

beforeEach(() => {
  vi.clearAllMocks();
  useUpdateStore.setState({
    status: null,
    version: '',
    autoCheck: null,
    installRequested: false,
    confirmUnsaved: 0,
    actionError: null,
  });
  useTabsStore.setState({ dirtyTabs: new Set<string>() });
});

describe('updateStore', () => {
  it('load fetches version, setting and status', async () => {
    mocked.GetAppVersion.mockResolvedValue('0.2.0');
    mocked.GetAutoUpdateEnabled.mockResolvedValue(false);
    mocked.GetUpdateStatus.mockResolvedValue(AVAILABLE);
    await useUpdateStore.getState().load();
    const s = useUpdateStore.getState();
    expect(s.version).toBe('0.2.0');
    expect(s.autoCheck).toBe(false);
    expect(s.status).toEqual(AVAILABLE);
  });

  it('load keeps a status event that arrived while loading', async () => {
    const pushed = makeStatus({ state: 'downloading', progress: 10 });
    mocked.GetAppVersion.mockResolvedValue('0.2.0');
    mocked.GetAutoUpdateEnabled.mockResolvedValue(true);
    mocked.GetUpdateStatus.mockImplementation(async () => {
      useUpdateStore.getState().applyStatus(pushed);
      return makeStatus();
    });
    await useUpdateStore.getState().load();
    expect(useUpdateStore.getState().status).toEqual(pushed);
  });

  it('load reports a failure', async () => {
    mocked.GetAppVersion.mockRejectedValue(new Error('boom'));
    mocked.GetAutoUpdateEnabled.mockResolvedValue(true);
    mocked.GetUpdateStatus.mockResolvedValue(makeStatus());
    await useUpdateStore.getState().load();
    expect(useUpdateStore.getState().actionError).toBe('boom');
  });

  it('check stores the returned status and resets install state', async () => {
    useUpdateStore.setState({ installRequested: true, confirmUnsaved: 2, actionError: 'old' });
    mocked.CheckForUpdates.mockResolvedValue(AVAILABLE);
    await useUpdateStore.getState().check();
    const s = useUpdateStore.getState();
    expect(s.status).toEqual(AVAILABLE);
    expect(s.installRequested).toBe(false);
    expect(s.confirmUnsaved).toBe(0);
    expect(s.actionError).toBeNull();
  });

  it('requestInstall installs right away when nothing is unsaved', async () => {
    useUpdateStore.setState({ status: AVAILABLE });
    await useUpdateStore.getState().requestInstall();
    expect(mocked.InstallUpdate).toHaveBeenCalledTimes(1);
    expect(useUpdateStore.getState().installRequested).toBe(true);
  });

  it('requestInstall asks first when tabs have unsaved edits', async () => {
    useTabsStore.setState({ dirtyTabs: new Set(['a', 'b']) });
    useUpdateStore.setState({ status: AVAILABLE });
    await useUpdateStore.getState().requestInstall();
    expect(mocked.InstallUpdate).not.toHaveBeenCalled();
    expect(useUpdateStore.getState().confirmUnsaved).toBe(2);

    useUpdateStore.getState().cancelInstall();
    expect(useUpdateStore.getState().confirmUnsaved).toBe(0);

    await useUpdateStore.getState().requestInstall();
    await useUpdateStore.getState().install();
    expect(mocked.InstallUpdate).toHaveBeenCalledTimes(1);
    expect(useUpdateStore.getState().confirmUnsaved).toBe(0);
  });

  it('requestInstall does not ask for manual updates (nothing restarts)', async () => {
    useTabsStore.setState({ dirtyTabs: new Set(['a']) });
    useUpdateStore.setState({ status: { ...AVAILABLE, mode: 'manual' } });
    await useUpdateStore.getState().requestInstall();
    expect(mocked.InstallUpdate).toHaveBeenCalledTimes(1);
  });

  it('requestInstall does nothing while busy', async () => {
    useUpdateStore.setState({ status: makeStatus({ state: 'downloading', latestVersion: '0.3.0' }) });
    await useUpdateStore.getState().requestInstall();
    expect(mocked.InstallUpdate).not.toHaveBeenCalled();
  });

  it('install keeps the error message when the call fails', async () => {
    mocked.InstallUpdate.mockRejectedValueOnce('bad signature');
    useUpdateStore.setState({ status: AVAILABLE });
    await useUpdateStore.getState().install();
    expect(useUpdateStore.getState().actionError).toBe('bad signature');
  });

  it('setAutoCheck persists and rolls back on failure', async () => {
    useUpdateStore.setState({ autoCheck: true });
    await useUpdateStore.getState().setAutoCheck(false);
    expect(mocked.SetAutoUpdateEnabled).toHaveBeenCalledWith(false);
    expect(useUpdateStore.getState().autoCheck).toBe(false);

    mocked.SetAutoUpdateEnabled.mockRejectedValueOnce(new Error('db locked'));
    await useUpdateStore.getState().setAutoCheck(true);
    expect(useUpdateStore.getState().autoCheck).toBe(false);
    expect(useUpdateStore.getState().actionError).toBe('db locked');
  });

  it('dismiss clears install state and calls the backend', async () => {
    useUpdateStore.setState({ installRequested: true, actionError: 'x' });
    await useUpdateStore.getState().dismiss();
    expect(mocked.DismissUpdate).toHaveBeenCalled();
    expect(useUpdateStore.getState().installRequested).toBe(false);
  });

  it('isUpdateBusy', () => {
    expect(isUpdateBusy(null)).toBe(false);
    for (const state of ['checking', 'downloading', 'installing'] as const) {
      expect(isUpdateBusy(makeStatus({ state }))).toBe(true);
    }
    for (const state of ['idle', 'up-to-date', 'available', 'error'] as const) {
      expect(isUpdateBusy(makeStatus({ state }))).toBe(false);
    }
  });
});
