import { act, fireEvent, render, screen } from '@testing-library/react';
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
import UpdateSettingsSection, { describeUpdateStatus } from './UpdateSettingsSection';
import { useUpdateStore } from '../store/updateStore';
import { useTabsStore } from '../store/tabsStore';

const mocked = App as unknown as Record<string, ReturnType<typeof vi.fn>>;

function status(overrides: Partial<UpdateStatus> = {}): UpdateStatus {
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

beforeEach(() => {
  vi.clearAllMocks();
  useUpdateStore.setState({
    status: status(),
    version: '0.2.0',
    autoCheck: true,
    installRequested: false,
    confirmUnsaved: 0,
    actionError: null,
  });
  useTabsStore.setState({ dirtyTabs: new Set<string>() });
});

describe('describeUpdateStatus', () => {
  it('describes each state', () => {
    expect(describeUpdateStatus(null, null)).toBeNull();
    expect(describeUpdateStatus(status(), null)).toBeNull();
    expect(describeUpdateStatus(status({ state: 'checking' }), null)?.text).toBe('Checking for updates…');
    expect(describeUpdateStatus(status({ state: 'up-to-date', latestVersion: '0.2.0' }), null)?.text).toBe(
      "You're on the latest version.",
    );
    expect(
      describeUpdateStatus(status({ state: 'up-to-date', devBuild: true, latestVersion: '0.3.0' }), null)?.text,
    ).toBe('Development build — the latest release is 0.3.0.');
    expect(describeUpdateStatus(status({ state: 'available', latestVersion: '0.3.0' }), null)?.text).toBe(
      'Version 0.3.0 is available.',
    );
    expect(describeUpdateStatus(status({ state: 'downloading', progress: 7 }), null)?.text).toBe(
      'Downloading update — 7%',
    );
    expect(describeUpdateStatus(status({ state: 'error', error: 'offline' }), null)).toEqual({
      text: 'Error: offline',
      tone: 'error',
    });
    expect(describeUpdateStatus(status(), 'binding failed')).toEqual({ text: 'Error: binding failed', tone: 'error' });
  });
});

describe('UpdateSettingsSection', () => {
  it('shows the version and the auto-check toggle', () => {
    render(<UpdateSettingsSection />);
    expect(screen.getByTestId('app-version')).toHaveTextContent('0.2.0');
    const toggle = screen.getByRole('switch', { name: /check for updates automatically/i }) as HTMLInputElement;
    expect(toggle.checked).toBe(true);
    fireEvent.click(toggle);
    expect(mocked.SetAutoUpdateEnabled).toHaveBeenCalledWith(false);
  });

  it('labels development builds', () => {
    act(() => useUpdateStore.setState({ version: '0.0.0', status: status({ currentVersion: '0.0.0', devBuild: true }) }));
    render(<UpdateSettingsSection />);
    expect(screen.getByTestId('app-version')).toHaveTextContent('0.0.0 (development build)');
  });

  it('checks for updates on click and shows the result', async () => {
    mocked.CheckForUpdates.mockResolvedValue(status({ state: 'up-to-date', latestVersion: '0.2.0', checkedAt: '2026-12-16T12:00:00Z' }));
    render(<UpdateSettingsSection />);
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Check for updates' }));
    });
    expect(mocked.CheckForUpdates).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId('update-status')).toHaveTextContent("You're on the latest version.");
    expect(screen.getByText(/Last checked/)).toBeInTheDocument();
  });

  it('disables the check button while busy', () => {
    act(() => useUpdateStore.setState({ status: status({ state: 'checking' }) }));
    render(<UpdateSettingsSection />);
    expect(screen.getByRole('button', { name: 'Checking…' })).toBeDisabled();
  });

  it('offers Update now when an update is available', () => {
    act(() => useUpdateStore.setState({ status: status({ state: 'available', latestVersion: '0.3.0' }) }));
    render(<UpdateSettingsSection />);
    fireEvent.click(screen.getByRole('button', { name: 'Update now' }));
    expect(mocked.InstallUpdate).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole('button', { name: 'Release notes for 0.3.0' }));
    expect(mocked.OpenReleasePage).toHaveBeenCalled();
  });

  it('confirms before restarting over unsaved tabs', () => {
    useTabsStore.setState({ dirtyTabs: new Set(['a']) });
    act(() => useUpdateStore.setState({ status: status({ state: 'available', latestVersion: '0.3.0' }) }));
    render(<UpdateSettingsSection />);
    fireEvent.click(screen.getByRole('button', { name: 'Update now' }));
    expect(mocked.InstallUpdate).not.toHaveBeenCalled();
    expect(screen.getByRole('alertdialog', { name: 'Confirm update' })).toHaveTextContent('1 tab has unsaved changes');
    fireEvent.click(screen.getByRole('button', { name: 'Update anyway' }));
    expect(mocked.InstallUpdate).toHaveBeenCalledTimes(1);
  });

  it('offers a retry only after a failed install', () => {
    act(() => useUpdateStore.setState({ status: status({ state: 'error', error: 'offline' }) }));
    const { rerender } = render(<UpdateSettingsSection />);
    expect(screen.queryByRole('button', { name: 'Retry update' })).toBeNull();
    act(() =>
      useUpdateStore.setState({ status: status({ state: 'error', error: 'bad signature', latestVersion: '0.3.0' }) }),
    );
    rerender(<UpdateSettingsSection />);
    expect(screen.getByRole('button', { name: 'Retry update' })).toBeInTheDocument();
  });

  it('says Download when the copy cannot update itself', () => {
    act(() => useUpdateStore.setState({ status: status({ state: 'available', latestVersion: '0.3.0', mode: 'manual' }) }));
    render(<UpdateSettingsSection />);
    expect(screen.getByRole('button', { name: 'Download' })).toBeInTheDocument();
  });
});
