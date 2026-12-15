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
  ListCollections: vi.fn(),
  ListFolders: vi.fn(),
  ListRequests: vi.fn(),
  GetRequest: vi.fn(),
  ListEnvironments: vi.fn(),
  GetGlobalEnvironmentID: vi.fn(),
  GetActiveEnvironment: vi.fn(),
  GetVariables: vi.fn(),
  GetSetting: vi.fn(),
  SetSetting: vi.fn(() => Promise.resolve()),
}));

import * as App from '../wailsjs/go/main/App';
import { EventsOff, EventsOn } from '../wailsjs/runtime/runtime';
import { useAgentEvents, AGENT_COLLECTIONS_CHANGED, AGENT_ENVIRONMENTS_CHANGED } from './useAgentEvents';
import { useCollectionsStore } from '../store/collectionsStore';
import { useFoldersStore } from '../store/foldersStore';
import { useRequestsStore } from '../store/requestsStore';
import { useTabsStore } from '../store/tabsStore';
import { useEnvironmentsStore } from '../store/environmentsStore';
import { Request } from '../types/request';

const mocked = App as unknown as Record<string, ReturnType<typeof vi.fn>>;

function makeRequest(overrides: Partial<Request> = {}): Request {
  return {
    id: 'req-1',
    collection_id: 'col-1',
    folder_id: null,
    name: 'List users',
    method: 'GET',
    url: '{{baseUrl}}/users',
    headers: '[]',
    params: '[]',
    body_type: 'none',
    body: '',
    auth_type: 'none',
    auth_config: '{}',
    timeout_seconds: 30,
    tests: '',
    pre_script: '',
    post_script: '',
    sort_order: 0,
    created_at: '',
    ...overrides,
  };
}

beforeEach(() => {
  vi.clearAllMocks();
  for (const k of Object.keys(handlers)) delete handlers[k];

  useCollectionsStore.setState({ collections: [], loading: false, error: null });
  useFoldersStore.setState({ foldersByCollection: {} });
  useRequestsStore.setState({
    requestsByCollection: {},
    loadingFor: {},
    errorFor: {},
    activeRequest: null,
    activeRequestRevision: 0,
  });
  useTabsStore.setState({ openTabs: [], activeTabId: null, dirtyTabs: new Set() });
  useEnvironmentsStore.setState({
    environments: [],
    activeEnvironmentId: '',
    globalEnvironmentId: '',
    variables: {},
    loading: false,
    error: null,
  });

  mocked.ListCollections.mockResolvedValue([{ id: 'col-1', name: 'my-api', created_at: '' }]);
  mocked.ListFolders.mockResolvedValue([
    { id: 'f-1', collection_id: 'col-1', parent_folder_id: null, name: 'users', created_at: '' },
  ]);
  mocked.ListRequests.mockResolvedValue([makeRequest({ name: 'List all users', method: 'POST' })]);
  mocked.GetRequest.mockResolvedValue(makeRequest({ name: 'List all users', method: 'POST', url: '{{baseUrl}}/v2/users' }));
  mocked.ListEnvironments.mockResolvedValue([{ id: 'env-local', name: 'Local', is_global: false }]);
  mocked.GetGlobalEnvironmentID.mockResolvedValue('__global__');
  mocked.GetActiveEnvironment.mockResolvedValue('env-local');
  mocked.GetVariables.mockResolvedValue([{ id: 1, environment_id: 'env-local', key: 'baseUrl', value: 'http://localhost:3000', is_secret: false }]);
});

describe('useAgentEvents — subscription lifecycle', () => {
  it('subscribes to both agent events on mount and unsubscribes on unmount', () => {
    const { unmount } = renderHook(() => useAgentEvents());

    expect(EventsOn).toHaveBeenCalledWith(AGENT_COLLECTIONS_CHANGED, expect.any(Function));
    expect(EventsOn).toHaveBeenCalledWith(AGENT_ENVIRONMENTS_CHANGED, expect.any(Function));
    expect(EventsOn).toHaveBeenCalledTimes(2);

    unmount();

    expect(EventsOff).toHaveBeenCalledWith(AGENT_COLLECTIONS_CHANGED);
    expect(EventsOff).toHaveBeenCalledWith(AGENT_ENVIRONMENTS_CHANGED);
    expect(handlers[AGENT_COLLECTIONS_CHANGED]).toBeUndefined();
    expect(handlers[AGENT_ENVIRONMENTS_CHANGED]).toBeUndefined();
  });

  it('does not resubscribe on re-render', () => {
    const { rerender } = renderHook(() => useAgentEvents());
    rerender();
    rerender();
    expect(EventsOn).toHaveBeenCalledTimes(2);
  });
});

describe('useAgentEvents — agent:collections-changed', () => {
  it('reloads the collections list and the folders/requests of the synced collection', async () => {
    const fetchCollections = vi.spyOn(useCollectionsStore.getState(), 'fetchCollections');
    const fetchFolders = vi.spyOn(useFoldersStore.getState(), 'fetchFolders');
    const fetchRequests = vi.spyOn(useRequestsStore.getState(), 'fetchRequests');

    renderHook(() => useAgentEvents());
    handlers[AGENT_COLLECTIONS_CHANGED]({ collectionId: 'col-1' });

    await waitFor(() => {
      expect(useRequestsStore.getState().requestsByCollection['col-1']).toHaveLength(1);
    });
    expect(fetchCollections).toHaveBeenCalledTimes(1);
    expect(fetchFolders).toHaveBeenCalledWith('col-1');
    expect(fetchRequests).toHaveBeenCalledWith('col-1');
    expect(mocked.ListFolders).toHaveBeenCalledWith('col-1');
    expect(mocked.ListRequests).toHaveBeenCalledWith('col-1');
    expect(useCollectionsStore.getState().collections.map((c) => c.id)).toEqual(['col-1']);
    expect(useFoldersStore.getState().foldersByCollection['col-1']).toHaveLength(1);
  });

  it('only reloads the collections list when no collectionId is given', async () => {
    renderHook(() => useAgentEvents());
    handlers[AGENT_COLLECTIONS_CHANGED]({});

    await waitFor(() => expect(mocked.ListCollections).toHaveBeenCalledTimes(1));
    expect(mocked.ListFolders).not.toHaveBeenCalled();
    expect(mocked.ListRequests).not.toHaveBeenCalled();
  });

  it('updates open tab labels and reloads the active request when it is not dirty', async () => {
    useRequestsStore.setState({ activeRequest: makeRequest() });
    useTabsStore.setState({
      openTabs: [{ requestId: 'req-1', requestName: 'List users', method: 'GET' }],
      activeTabId: 'req-1',
      dirtyTabs: new Set(),
    });

    renderHook(() => useAgentEvents());
    handlers[AGENT_COLLECTIONS_CHANGED]({ collectionId: 'col-1' });

    await waitFor(() => expect(useRequestsStore.getState().activeRequestRevision).toBe(1));
    expect(mocked.GetRequest).toHaveBeenCalledWith('req-1');
    expect(useRequestsStore.getState().activeRequest?.url).toBe('{{baseUrl}}/v2/users');
    expect(useTabsStore.getState().openTabs[0]).toEqual({
      requestId: 'req-1',
      requestName: 'List all users',
      method: 'POST',
    });
  });

  it('does not overwrite the active request when its tab has unsaved edits', async () => {
    const original = makeRequest();
    useRequestsStore.setState({ activeRequest: original });
    useTabsStore.setState({
      openTabs: [{ requestId: 'req-1', requestName: 'List users', method: 'GET' }],
      activeTabId: 'req-1',
      dirtyTabs: new Set(['req-1']),
    });

    renderHook(() => useAgentEvents());
    handlers[AGENT_COLLECTIONS_CHANGED]({ collectionId: 'col-1' });

    await waitFor(() => expect(mocked.ListRequests).toHaveBeenCalledWith('col-1'));
    await waitFor(() => expect(useRequestsStore.getState().requestsByCollection['col-1']).toBeDefined());
    expect(mocked.GetRequest).not.toHaveBeenCalled();
    expect(useRequestsStore.getState().activeRequest).toBe(original);
    expect(useRequestsStore.getState().activeRequestRevision).toBe(0);
  });

  it('does not reload an active request that belongs to another collection', async () => {
    const other = makeRequest({ id: 'req-x', collection_id: 'col-other' });
    useCollectionsStore.setState({ collections: [] });
    useRequestsStore.setState({ activeRequest: other });

    renderHook(() => useAgentEvents());
    handlers[AGENT_COLLECTIONS_CHANGED]({ collectionId: 'col-1' });

    await waitFor(() => expect(useRequestsStore.getState().requestsByCollection['col-1']).toBeDefined());
    expect(mocked.GetRequest).not.toHaveBeenCalled();
    expect(useRequestsStore.getState().activeRequest).toBe(other);
  });

  it('prunes a collection removed by a replace sync and closes its stale tabs', async () => {
    // Before: old collection col-old with an open, active request.
    useCollectionsStore.setState({ collections: [{ id: 'col-old', name: 'my-api', created_at: '' }] });
    useRequestsStore.setState({
      requestsByCollection: { 'col-old': [makeRequest({ id: 'old-req', collection_id: 'col-old' })] },
      activeRequest: makeRequest({ id: 'old-req', collection_id: 'col-old' }),
    });
    useFoldersStore.setState({ foldersByCollection: { 'col-old': [] } });
    useTabsStore.setState({
      openTabs: [{ requestId: 'old-req', requestName: 'List users', method: 'GET' }],
      activeTabId: 'old-req',
      dirtyTabs: new Set(),
    });
    // After replace: only the new collection exists; old request is gone.
    mocked.ListCollections.mockResolvedValue([{ id: 'col-new', name: 'my-api', created_at: '' }]);
    mocked.GetRequest.mockRejectedValue(new Error('not found'));

    renderHook(() => useAgentEvents());
    handlers[AGENT_COLLECTIONS_CHANGED]({ collectionId: 'col-new' });

    await waitFor(() => expect(useTabsStore.getState().openTabs).toHaveLength(0));
    expect(mocked.ListFolders).toHaveBeenCalledWith('col-new');
    expect(mocked.ListRequests).toHaveBeenCalledWith('col-new');
    expect(useRequestsStore.getState().requestsByCollection['col-old']).toBeUndefined();
    expect(useFoldersStore.getState().foldersByCollection['col-old']).toBeUndefined();
    expect(useRequestsStore.getState().activeRequest).toBeNull();
    expect(useTabsStore.getState().activeTabId).toBeNull();
  });
});

describe('useAgentEvents — agent:environments-changed', () => {
  it('reloads environments, active environment and loaded variables', async () => {
    useEnvironmentsStore.setState({
      variables: { 'env-local': [], __global__: [] },
    });
    const fetchEnvironments = vi.spyOn(useEnvironmentsStore.getState(), 'fetchEnvironments');
    const fetchActiveEnvironment = vi.spyOn(useEnvironmentsStore.getState(), 'fetchActiveEnvironment');
    const fetchVariables = vi.spyOn(useEnvironmentsStore.getState(), 'fetchVariables');

    renderHook(() => useAgentEvents());
    handlers[AGENT_ENVIRONMENTS_CHANGED]({});

    await waitFor(() => expect(useEnvironmentsStore.getState().variables['env-local']).toHaveLength(1));
    expect(fetchEnvironments).toHaveBeenCalledTimes(1);
    expect(fetchActiveEnvironment).toHaveBeenCalledTimes(1);
    expect(fetchVariables).toHaveBeenCalledWith('env-local');
    expect(fetchVariables).toHaveBeenCalledWith('__global__');
    expect(fetchVariables).toHaveBeenCalledTimes(2);
    expect(useEnvironmentsStore.getState().environments).toEqual([
      { id: 'env-local', name: 'Local', is_global: false },
    ]);
    expect(useEnvironmentsStore.getState().activeEnvironmentId).toBe('env-local');
  });

  it('does not touch collection stores', async () => {
    renderHook(() => useAgentEvents());
    handlers[AGENT_ENVIRONMENTS_CHANGED]({});
    await waitFor(() => expect(mocked.ListEnvironments).toHaveBeenCalled());
    expect(mocked.ListCollections).not.toHaveBeenCalled();
  });
});
