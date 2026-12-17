import { useEffect } from 'react';
import { EventsOff, EventsOn } from '../wailsjs/runtime/runtime';
import { UpdateStatus } from '../wailsjs/go/main/App';
import { UPDATE_STATUS_EVENT, useUpdateStore } from '../store/updateStore';

/**
 * Subscribe (once, at the app root) to the Go updater's status events and
 * load the initial version, setting and status.
 */
export function useUpdateEvents(): void {
  useEffect(() => {
    const onStatus = (status?: UpdateStatus) => {
      if (status && typeof status === 'object') useUpdateStore.getState().applyStatus(status);
    };
    EventsOn(UPDATE_STATUS_EVENT, onStatus);
    useUpdateStore.getState().load();
    return () => {
      EventsOff(UPDATE_STATUS_EVENT);
    };
  }, []);
}
