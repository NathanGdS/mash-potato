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
import UpdateBanner, { bannerView } from './UpdateBanner';
import { useUpdateStore } from '../store/updateStore';
import { useTabsStore } from '../store/tabsStore';

const mocked = App as unknown as Record<string, ReturnType<typeof vi.fn>>;

function status(overrides: Partial<UpdateStatus> = {}): UpdateStatus {
  return {
    state: 'available',
    currentVersion: '0.2.0',
    latestVersion: '0.3.0',
    notesUrl: 'https://github.com/NathanGdS/mash-potato/releases/tag/v0.3.0',
    progress: 0,
    error: '',
    mode: 'installer',
    devBuild: false,
    dismissed: false,
    checkedAt: '',
    ...overrides,
  };
}

function setStore(partial: Partial<ReturnType<typeof useUpdateStore.getState>>) {
  act(() => {
    useUpdateStore.setState(partial);
  });
}

beforeEach(() => {
  vi.clearAllMocks();
  useUpdateStore.setState({
    status: null,
    version: '0.2.0',
    autoCheck: true,
    installRequested: false,
    confirmUnsaved: 0,
    actionError: null,
  });
  useTabsStore.setState({ dirtyTabs: new Set<string>() });
});

describe('bannerView', () => {
  it('is hidden for quiet states', () => {
    expect(bannerView(null, false, 0, null).kind).toBe('hidden');
    for (const state of ['idle', 'checking', 'up-to-date'] as const) {
      expect(bannerView(status({ state }), false, 0, null).kind).toBe('hidden');
    }
    expect(bannerView(status({ dismissed: true }), false, 0, null).kind).toBe('hidden');
  });

  it('hides check errors but shows install errors', () => {
    const err = status({ state: 'error', error: 'offline' });
    expect(bannerView(err, false, 0, null).kind).toBe('hidden');
    expect(bannerView(err, true, 0, null)).toEqual({ kind: 'error', message: 'offline' });
  });

  it('shows an install call failure that never changed the status', () => {
    expect(bannerView(status(), true, 0, 'there is no update to install')).toEqual({
      kind: 'error',
      message: 'there is no update to install',
    });
  });

  it('confirmation wins over everything', () => {
    expect(bannerView(status({ dismissed: true }), false, 3, null)).toEqual({ kind: 'confirm', unsaved: 3 });
  });
});

describe('UpdateBanner', () => {
  it('renders nothing without an update', () => {
    const { container } = render(<UpdateBanner />);
    expect(container).toBeEmptyDOMElement();
  });

  it('offers the update and installs on click', () => {
    setStore({ status: status() });
    render(<UpdateBanner />);
    expect(screen.getByRole('status')).toHaveTextContent('Mash Potato 0.3.0 is available — you have 0.2.0.');
    fireEvent.click(screen.getByRole('button', { name: 'Update now' }));
    expect(mocked.InstallUpdate).toHaveBeenCalledTimes(1);
  });

  it('says Download for copies that update manually', () => {
    setStore({ status: status({ mode: 'manual' }) });
    render(<UpdateBanner />);
    fireEvent.click(screen.getByRole('button', { name: 'Download' }));
    expect(mocked.InstallUpdate).toHaveBeenCalledTimes(1);
  });

  it('opens release notes and dismisses', () => {
    setStore({ status: status() });
    render(<UpdateBanner />);
    fireEvent.click(screen.getByRole('button', { name: 'Release notes' }));
    expect(mocked.OpenReleasePage).toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Later' }));
    expect(mocked.DismissUpdate).toHaveBeenCalled();
  });

  it('asks before restarting over unsaved tabs', () => {
    useTabsStore.setState({ dirtyTabs: new Set(['r1']) });
    setStore({ status: status() });
    render(<UpdateBanner />);
    fireEvent.click(screen.getByRole('button', { name: 'Update now' }));
    expect(mocked.InstallUpdate).not.toHaveBeenCalled();
    expect(screen.getByRole('status')).toHaveTextContent('1 tab has unsaved changes');
    fireEvent.click(screen.getByRole('button', { name: 'Update anyway' }));
    expect(mocked.InstallUpdate).toHaveBeenCalledTimes(1);
  });

  it('cancel keeps the update offered', () => {
    useTabsStore.setState({ dirtyTabs: new Set(['r1', 'r2']) });
    setStore({ status: status() });
    render(<UpdateBanner />);
    fireEvent.click(screen.getByRole('button', { name: 'Update now' }));
    expect(screen.getByRole('status')).toHaveTextContent('2 tabs have unsaved changes');
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(screen.getByRole('button', { name: 'Update now' })).toBeInTheDocument();
  });

  it('shows download progress', () => {
    setStore({ status: status({ state: 'downloading', progress: 42 }) });
    render(<UpdateBanner />);
    expect(screen.getByRole('status')).toHaveTextContent('Downloading update — 42%');
    expect(screen.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '42');
  });

  it('shows an indeterminate bar when the size is unknown', () => {
    setStore({ status: status({ state: 'downloading', progress: -1 }) });
    render(<UpdateBanner />);
    expect(screen.getByRole('progressbar')).not.toHaveAttribute('aria-valuenow');
  });

  it('explains the restart while installing', () => {
    setStore({ status: status({ state: 'installing' }) });
    render(<UpdateBanner />);
    expect(screen.getByRole('status')).toHaveTextContent('Mash Potato will close and reopen');
  });

  it('offers retry after a failed install', () => {
    setStore({ status: status({ state: 'error', error: 'bad signature' }), installRequested: true });
    render(<UpdateBanner />);
    expect(screen.getByRole('status')).toHaveTextContent('Update failed: bad signature');
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(mocked.InstallUpdate).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole('button', { name: 'Download manually' }));
    expect(mocked.OpenReleasePage).toHaveBeenCalled();
  });
});
