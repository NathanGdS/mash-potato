import { render, screen, waitFor, fireEvent } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('../wailsjs/go/main/App', () => ({
  GetRunnerLoopLimit: vi.fn(() => Promise.resolve(10)),
  SetRunnerLoopLimit: vi.fn(() => Promise.resolve()),
  GetAgentAPIStatus: vi.fn(),
  SetAgentAPIEnabled: vi.fn(),
  CheckForUpdates: vi.fn(),
  DismissUpdate: vi.fn(),
  GetAppVersion: vi.fn(),
  GetAutoUpdateEnabled: vi.fn(),
  GetUpdateStatus: vi.fn(),
  InstallUpdate: vi.fn(),
  OpenReleasePage: vi.fn(),
  SetAutoUpdateEnabled: vi.fn(),
}));

vi.mock('../context/ThemeContext', () => ({
  useTheme: () => ({ theme: 'dark', accentColor: 'blue', setTheme: vi.fn(), setAccentColor: vi.fn() }),
}));

import { GetAgentAPIStatus, SetAgentAPIEnabled } from '../wailsjs/go/main/App';
import SettingsPanel from './SettingsPanel';

const mockGetStatus = GetAgentAPIStatus as unknown as ReturnType<typeof vi.fn>;
const mockSetEnabled = SetAgentAPIEnabled as unknown as ReturnType<typeof vi.fn>;

const RUNNING = { enabled: true, running: true, port: 53712, error: '' };
const DISABLED = { enabled: false, running: false, port: 0, error: '' };
const ERRORED = { enabled: true, running: false, port: 0, error: 'listen tcp: address in use' };

function renderPanel(isOpen = true) {
  return render(<SettingsPanel isOpen={isOpen} onClose={vi.fn()} />);
}

function getToggle() {
  return screen.getByRole('switch', { name: /allow ai agents to sync collections/i }) as HTMLInputElement;
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe('SettingsPanel — AI Agents section', () => {
  it('renders the section with label, helper text and toggle', async () => {
    mockGetStatus.mockResolvedValue(RUNNING);
    renderPanel();

    expect(screen.getByRole('heading', { name: 'AI Agents' })).toBeInTheDocument();
    expect(
      screen.getByText('Used by the mash-sync skill. Listens on 127.0.0.1 only, protected by a token.'),
    ).toBeInTheDocument();
    await waitFor(() => expect(getToggle()).not.toBeDisabled());
  });

  it('shows "Running on port N" and a checked toggle when the API is running', async () => {
    mockGetStatus.mockResolvedValue(RUNNING);
    renderPanel();

    expect(await screen.findByText('Running on port 53712')).toBeInTheDocument();
    expect(getToggle()).toBeChecked();
  });

  it('shows "Disabled" and an unchecked toggle when the API is disabled', async () => {
    mockGetStatus.mockResolvedValue(DISABLED);
    renderPanel();

    expect(await screen.findByText('Disabled')).toBeInTheDocument();
    expect(getToggle()).not.toBeChecked();
  });

  it('shows the error message when the API failed to start', async () => {
    mockGetStatus.mockResolvedValue(ERRORED);
    renderPanel();

    expect(await screen.findByText('Error: listen tcp: address in use')).toBeInTheDocument();
    expect(getToggle()).toBeChecked();
  });

  it('does not fetch status while the panel is closed', () => {
    mockGetStatus.mockResolvedValue(RUNNING);
    renderPanel(false);
    expect(mockGetStatus).not.toHaveBeenCalled();
  });

  it('disabling calls SetAgentAPIEnabled(false) and refreshes the status', async () => {
    mockGetStatus.mockResolvedValueOnce(RUNNING).mockResolvedValueOnce(DISABLED);
    mockSetEnabled.mockResolvedValue(undefined);
    renderPanel();
    await screen.findByText('Running on port 53712');

    fireEvent.click(getToggle());

    expect(await screen.findByText('Disabled')).toBeInTheDocument();
    expect(mockSetEnabled).toHaveBeenCalledWith(false);
    expect(mockSetEnabled).toHaveBeenCalledTimes(1);
    expect(mockGetStatus).toHaveBeenCalledTimes(2);
    expect(getToggle()).not.toBeChecked();
    expect(getToggle()).not.toBeDisabled();
  });

  it('enabling calls SetAgentAPIEnabled(true) and refreshes the status', async () => {
    mockGetStatus.mockResolvedValueOnce(DISABLED).mockResolvedValueOnce(RUNNING);
    mockSetEnabled.mockResolvedValue(undefined);
    renderPanel();
    await screen.findByText('Disabled');

    fireEvent.click(getToggle());

    expect(await screen.findByText('Running on port 53712')).toBeInTheDocument();
    expect(mockSetEnabled).toHaveBeenCalledWith(true);
    expect(mockGetStatus).toHaveBeenCalledTimes(2);
    expect(getToggle()).toBeChecked();
  });

  it('shows the error when SetAgentAPIEnabled rejects and still refreshes status', async () => {
    mockGetStatus.mockResolvedValue(DISABLED);
    mockSetEnabled.mockRejectedValue('agent api: listen failed');
    renderPanel();
    await screen.findByText('Disabled');

    fireEvent.click(getToggle());

    expect(await screen.findByText('Error: agent api: listen failed')).toBeInTheDocument();
    expect(mockSetEnabled).toHaveBeenCalledWith(true);
    await waitFor(() => expect(mockGetStatus).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(getToggle()).not.toBeDisabled());
  });
});
