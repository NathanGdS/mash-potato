import { useEffect } from 'react';
import { EventsOn, EventsOff } from '../wailsjs/runtime/runtime';
import { GetRequest } from '../wailsjs/go/main/App';
import { useCollectionsStore } from '../store/collectionsStore';
import { useFoldersStore } from '../store/foldersStore';
import { useRequestsStore } from '../store/requestsStore';
import { useTabsStore } from '../store/tabsStore';
import { useEnvironmentsStore } from '../store/environmentsStore';

/** Emitted by the Go agent API after a successful (non-dry-run) sync wrote a collection. */
export const AGENT_COLLECTIONS_CHANGED = 'agent:collections-changed';
/** Emitted by the Go agent API after a sync created an environment or set variables. */
export const AGENT_ENVIRONMENTS_CHANGED = 'agent:environments-changed';

interface CollectionsChangedPayload {
  collectionId?: string;
}

/**
 * Refresh every store that may display data of a collection written by an
 * AI agent (mash-sync skill) through the local agent API.
 *
 * - collections list (new collection, or a replaced one with a new id)
 * - folders + requests of the synced collection (sidebar tree, even if expanded)
 * - open tab labels (name/method) for requests of that collection
 * - the active request in the editor, unless the user has unsaved edits (dirty tab)
 * - tabs whose request no longer exists (collection removed by a "replace" sync)
 */
export async function refreshAfterCollectionSync(collectionId: string): Promise<void> {
  const prevCollectionIds = new Set(useCollectionsStore.getState().collections.map((c) => c.id));

  await useCollectionsStore.getState().fetchCollections();

  if (collectionId) {
    await Promise.all([
      useFoldersStore.getState().fetchFolders(collectionId).catch(() => {}),
      useRequestsStore.getState().fetchRequests(collectionId),
    ]);

    // Keep tab labels of the synced collection's requests up to date.
    const fresh = useRequestsStore.getState().requestsByCollection[collectionId] ?? [];
    const tabsState = useTabsStore.getState();
    for (const tab of tabsState.openTabs) {
      const req = fresh.find((r) => r.id === tab.requestId);
      if (req && (req.name !== tab.requestName || req.method !== tab.method)) {
        tabsState.updateTab(tab.requestId, { requestName: req.name, method: req.method });
      }
    }

    // Re-load the request shown in the editor if it belongs to the synced
    // collection, but never clobber unsaved local edits.
    const active = useRequestsStore.getState().activeRequest;
    if (
      active &&
      active.collection_id === collectionId &&
      !useTabsStore.getState().dirtyTabs.has(active.id)
    ) {
      await useRequestsStore.getState().reloadActiveRequest();
    }
  }

  // A "replace" sync deletes the previous collection: drop its cached tree
  // and close tabs that point at requests that no longer exist.
  const nextCollectionIds = new Set(useCollectionsStore.getState().collections.map((c) => c.id));
  const removed = [...prevCollectionIds].filter((id) => !nextCollectionIds.has(id));
  if (removed.length > 0) {
    await pruneRemovedCollections(removed);
  }
}

async function pruneRemovedCollections(removed: string[]): Promise<void> {
  const removedSet = new Set(removed);

  useRequestsStore.setState((state) => {
    const requestsByCollection = { ...state.requestsByCollection };
    for (const id of removed) delete requestsByCollection[id];
    const activeGone = state.activeRequest && removedSet.has(state.activeRequest.collection_id);
    return {
      requestsByCollection,
      activeRequest: activeGone ? null : state.activeRequest,
    };
  });
  useFoldersStore.setState((state) => {
    const foldersByCollection = { ...state.foldersByCollection };
    for (const id of removed) delete foldersByCollection[id];
    return { foldersByCollection };
  });

  // Tabs do not record their collection, so verify each against the backend.
  const tabs = useTabsStore.getState().openTabs;
  const missing: string[] = [];
  await Promise.all(
    tabs.map(async (tab) => {
      try {
        await GetRequest(tab.requestId);
      } catch {
        missing.push(tab.requestId);
      }
    }),
  );
  if (missing.length === 0) return;

  const tabsStore = useTabsStore.getState();
  const wasActiveClosed = missing.includes(tabsStore.activeTabId ?? '');
  for (const id of missing) useTabsStore.getState().closeTab(id);

  if (wasActiveClosed) {
    const nextActive = useTabsStore.getState().activeTabId;
    if (nextActive) {
      useTabsStore.getState().setActiveTab(nextActive);
      await useRequestsStore.getState().openRequest(nextActive).catch(() => {});
    } else {
      useRequestsStore.setState({ activeRequest: null });
    }
  }
}

/**
 * Reload environments, the active environment and the variables of every
 * environment whose variables are already loaded in the store.
 */
export async function refreshAfterEnvironmentSync(): Promise<void> {
  const envStore = useEnvironmentsStore.getState();
  await Promise.all([envStore.fetchEnvironments(), envStore.fetchActiveEnvironment()]);
  const loadedIds = Object.keys(useEnvironmentsStore.getState().variables);
  await Promise.all(
    loadedIds.map((id) => useEnvironmentsStore.getState().fetchVariables(id).catch(() => {})),
  );
}

/**
 * Subscribe (once, at the app root) to the Wails events emitted by the local
 * agent API and refresh the affected stores so the UI updates live.
 */
export function useAgentEvents(): void {
  useEffect(() => {
    const onCollectionsChanged = (payload?: CollectionsChangedPayload) => {
      const collectionId = typeof payload?.collectionId === 'string' ? payload.collectionId : '';
      refreshAfterCollectionSync(collectionId).catch((err) =>
        console.error('Failed to refresh after agent sync:', err),
      );
    };
    const onEnvironmentsChanged = () => {
      refreshAfterEnvironmentSync().catch((err) =>
        console.error('Failed to refresh environments after agent sync:', err),
      );
    };

    EventsOn(AGENT_COLLECTIONS_CHANGED, onCollectionsChanged);
    EventsOn(AGENT_ENVIRONMENTS_CHANGED, onEnvironmentsChanged);
    return () => {
      EventsOff(AGENT_COLLECTIONS_CHANGED);
      EventsOff(AGENT_ENVIRONMENTS_CHANGED);
    };
  }, []);
}
