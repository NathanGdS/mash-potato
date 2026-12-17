import { renderHook, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const handlers: Record<string, (...args: any[]) => void> = {};

vi.mock('../wailsjs/runtime/runtime', () => ({
  EventsOn: vi.fn((name: string, cb: (...args: any[]) => void) => {
    handlers[name] = cb;
  }),
  EventsOff: vi.fn((name: string) => {
    delete handlers[name];
  }),
  EventsEmit: vi.fn(),
}));

vi.mock('../wailsjs/go/main/App', () => ({
  GetAppVersion: vi.fn(() => Promise.resolve('0.2.0')),
  GetAutoUpdateEnabled: vi.fn(() => Promise.resolve(true)),
  GetUpdateStatus: vi.fn(() =>
    Promise.resolve({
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
    }),
  ),
}));

import { EventsOff, EventsOn } from '../wailsjs/runtime/runtime';
import { useUpdateEvents } from './useUpdateEvents';
import { UPDATE_STATUS_EVENT, useUpdateStore } from '../store/updateStore';

beforeEach(() => {
  vi.clearAllMocks();
  useUpdateStore.setState({ status: null, version: '', autoCheck: null });
});

describe('useUpdateEvents', () => {
  it('loads the initial state and applies pushed statuses', async () => {
    const { unmount } = renderHook(() => useUpdateEvents());
    expect(EventsOn).toHaveBeenCalledWith(UPDATE_STATUS_EVENT, expect.any(Function));
    await waitFor(() => expect(useUpdateStore.getState().version).toBe('0.2.0'));
    expect(useUpdateStore.getState().autoCheck).toBe(true);

    handlers[UPDATE_STATUS_EVENT]({ ...useUpdateStore.getState().status, state: 'available', latestVersion: '0.3.0' });
    expect(useUpdateStore.getState().status?.state).toBe('available');

    // Malformed payloads are ignored.
    handlers[UPDATE_STATUS_EVENT](undefined);
    expect(useUpdateStore.getState().status?.latestVersion).toBe('0.3.0');

    unmount();
    expect(EventsOff).toHaveBeenCalledWith(UPDATE_STATUS_EVENT);
  });
});
