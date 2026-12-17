import { create } from 'zustand';
import {
  CheckForUpdates,
  DismissUpdate,
  GetAppVersion,
  GetAutoUpdateEnabled,
  GetUpdateStatus,
  InstallUpdate,
  OpenReleasePage,
  SetAutoUpdateEnabled,
  UpdateStatus,
} from '../wailsjs/go/main/App';
import { useTabsStore } from './tabsStore';

/** Wails event the Go updater emits on every status change. */
export const UPDATE_STATUS_EVENT = 'update:status';

interface UpdateStoreState {
  status: UpdateStatus | null;
  version: string;
  /** null until loaded from the backend. */
  autoCheck: boolean | null;
  /** Set once the user asked to install, so install errors show in the banner. */
  installRequested: boolean;
  /** Unsaved tabs that an install would lose; > 0 while waiting for confirmation. */
  confirmUnsaved: number;
  /** Error from a call that never produced a status (e.g. binding missing). */
  actionError: string | null;

  /** Load version, setting and current status from the backend. */
  load: () => Promise<void>;
  /** Apply a status pushed by the backend. */
  applyStatus: (status: UpdateStatus) => void;
  /** Check now (user initiated). */
  check: () => Promise<void>;
  /** Ask to install: asks for confirmation first when tabs have unsaved edits. */
  requestInstall: () => Promise<void>;
  /** Install without asking (after confirmation). */
  install: () => Promise<void>;
  cancelInstall: () => void;
  dismiss: () => Promise<void>;
  openReleasePage: () => Promise<void>;
  setAutoCheck: (enabled: boolean) => Promise<void>;
}

function errorText(err: unknown): string {
  if (err instanceof Error) return err.message;
  return String(err);
}

/** Whether an update action is running (no new action may start). */
export function isUpdateBusy(status: UpdateStatus | null): boolean {
  return (
    status?.state === 'checking' || status?.state === 'downloading' || status?.state === 'installing'
  );
}

export const useUpdateStore = create<UpdateStoreState>((set, get) => ({
  status: null,
  version: '',
  autoCheck: null,
  installRequested: false,
  confirmUnsaved: 0,
  actionError: null,

  load: async () => {
    try {
      const [version, autoCheck, status] = await Promise.all([
        GetAppVersion(),
        GetAutoUpdateEnabled(),
        GetUpdateStatus(),
      ]);
      set((s) => ({
        version: version ?? '',
        autoCheck: autoCheck ?? true,
        // An event may have arrived while loading; it is newer.
        status: s.status ?? status ?? null,
      }));
    } catch (err) {
      set({ actionError: errorText(err) });
    }
  },

  applyStatus: (status) => {
    if (!status) return;
    set({ status, actionError: null });
  },

  check: async () => {
    set({ actionError: null, installRequested: false, confirmUnsaved: 0 });
    try {
      const status = await CheckForUpdates();
      if (status) set({ status });
    } catch (err) {
      set({ actionError: errorText(err) });
    }
  },

  requestInstall: async () => {
    const { status } = get();
    if (!status || isUpdateBusy(status)) return;
    const restarts = status.mode !== 'manual';
    const unsaved = useTabsStore.getState().dirtyTabs.size;
    if (restarts && unsaved > 0) {
      set({ confirmUnsaved: unsaved });
      return;
    }
    await get().install();
  },

  install: async () => {
    set({ installRequested: true, confirmUnsaved: 0, actionError: null });
    try {
      await InstallUpdate();
    } catch (err) {
      // The backend already reports the failure through a status event; keep
      // the message too in case the call failed before any status changed.
      set({ actionError: errorText(err) });
    }
  },

  cancelInstall: () => set({ confirmUnsaved: 0 }),

  dismiss: async () => {
    set({ installRequested: false, confirmUnsaved: 0, actionError: null });
    try {
      await DismissUpdate();
    } catch (err) {
      set({ actionError: errorText(err) });
    }
  },

  openReleasePage: async () => {
    try {
      await OpenReleasePage();
    } catch (err) {
      set({ actionError: errorText(err) });
    }
  },

  setAutoCheck: async (enabled) => {
    const previous = get().autoCheck;
    set({ autoCheck: enabled, actionError: null });
    try {
      await SetAutoUpdateEnabled(enabled);
    } catch (err) {
      set({ autoCheck: previous, actionError: errorText(err) });
    }
  },
}));
