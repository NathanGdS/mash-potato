# Mash Potato

A lightweight, native desktop API client — your Postman alternative without the bloat.

Built with [Wails v2](https://wails.io/), combining a Go backend with a React/TypeScript frontend into a single self-contained binary.

[![Latest Release](https://img.shields.io/github/v/release/NathanGdS/mash-potato?style=flat-square&label=download&color=orange)](https://github.com/NathanGdS/mash-potato/releases/latest)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue?style=flat-square)](LICENSE)

![Mash Potato](docs/app.png)

---

## Download

Pre-built binaries for Windows, macOS, and Linux are on the [latest release](https://github.com/NathanGdS/mash-potato/releases/latest) (`<version>` is the release number, e.g. `0.2.1`).

| Platform | File | Notes |
|---|---|---|
| Windows (64-bit) | `mash-potato-<version>-windows-amd64-setup.exe` | Installer (recommended): Start menu entry, one-click updates |
| Windows (64-bit) | `mash-potato-<version>-windows-amd64.exe` | Portable: run it from any folder you can write to |
| macOS (Apple Silicon + Intel) | `mash-potato-<version>-macos-universal.dmg` | Also as a `.zip` of the `.app` |
| Linux (64-bit) | `mash-potato-<version>-linux-amd64.tar.gz` | Portable binary; updates itself |
| Linux (64-bit) | `mash-potato-<version>-linux-amd64.deb` | Debian/Ubuntu package |

> The builds are not code-signed yet: Windows SmartScreen and macOS Gatekeeper may warn on first launch.

### Updates

Mash Potato checks GitHub releases at startup and every 6 hours (turn it off in **Settings → Updates**, which also has a **Check for updates** button). When a new version is out, a banner offers to update:

| Copy | What "Update now" does |
|---|---|
| Windows, installed with the setup | Downloads the new setup, verifies it and runs it silently; the app closes and reopens (Windows may ask for administrator permission). |
| Windows portable `.exe`, Linux `.tar.gz` | Downloads the new binary, verifies it, swaps it in place and restarts. |
| macOS, Linux `.deb`, read-only folders | Opens the release page to download it. |

Every download is checked against a sha256 and an ed25519 signature made with the release key before anything is installed.

---

## Features

### Collections & Organization
- **Collections & Folders** — organize requests into collections with nested folder trees
- **Request CRUD** — create, duplicate, delete, and move requests between folders
- **Rename** — inline rename via double-click or right-click context menu; persisted immediately
- **Drag & Drop** — reorder requests within a folder or move them across folders and collections
- **Collection Export/Import** — save and load collections as JSON files

### Request Execution
- **HTTP Methods** — GET, POST, PUT, PATCH, DELETE, HEAD, OPTIONS, and more
- **Headers & Query Params** — key-value editor with enable/disable toggles
- **Request Body** — JSON, Raw, Form Data, and Form URL-encoded body types with JSON beautify
- **Authentication** — Bearer Token, Basic Auth, and API Key auth types
- **Timeout Configuration** — per-request configurable timeout (default 30s)
- **Cancel in Flight** — abort an in-progress request at any time

### Environments & Variables
- **Environments** — create, rename, delete, and switch active environments
- **Global Environment** — always-active baseline variables available across all environments
- **`{{variable}}` Interpolation** — token substitution across URLs, headers, params, body, and auth fields
- **Variable Autocomplete** — popover suggestions when typing `{{` anywhere in the editor
- **Variable Hover Tooltip** — hover over any `{{variable}}` token to see its resolved value
- **Secret Variables** — AES-256-GCM encrypted at rest, masked in UI with 5-second reveal timeout; never logged in plaintext
- **Save Response as Variable** — select text from a response body and save it directly as an environment variable

### Scripting
- **Pre/Post-Request Scripts** — JavaScript execution via `goja` engine before and after each request
- **Environment Mutations** — scripts can read and write environment variables via `env.get` / `env.set`
- **`doRequest(path)`** — call another request by collection path from within a script (supports chaining and recursion up to depth 3)
- **`stopRunner()`** — halt a running collection runner from within a post-request script
- **JS Syntax Highlighting** — Prism.js-powered token coloring in the script editor (keywords, strings, numbers, comments)
- **JavaScript Formatter** — one-click `js-beautify` formatting in the script editor; syntax errors shown inline
- **Autocomplete Popover** — `doRequest` path suggestions while typing in the script editor
- **Console Panel** — view `console.log` output and script errors in a dedicated panel

### Response & Analysis
- **Response Viewer** — syntax-highlighted JSON body, status badge, headers, duration, and size metrics
- **Timing Waterfall** — DNS, TCP, TLS, TTFB, and download breakdown per request
- **Test Assertions** — write JavaScript assertions against responses with pass/fail results display
- **Response Diffing** — side-by-side comparison of two responses including a headers diff table
- **Request History** — last 100 requests with full response snapshots; diff any two history entries

### Tooling
- **Code Generation** — export requests as cURL, Python, JavaScript (Fetch/Axios), TypeScript, Go, or Java; syntax-highlighted via Prism.js
- **cURL Import** — paste a cURL command to auto-populate a request
- **OpenAPI / Swagger Import** — import an OpenAPI 3.x YAML or JSON spec to scaffold a full collection with requests
- **OpenAPI Export** — export any collection as an OpenAPI 3.1 YAML spec from the sidebar context menu
- **Collection Runner** — execute all requests in a collection sequentially with aggregated pass/fail results
- **Global Search** — keyboard-driven palette (Ctrl+K) to find requests across all collections instantly

### UI & Persistence
- **Tab System** — multi-request editing with unsaved-change (dirty-state) tracking
- **Tab Context Menu** — right-click any tab to close it, close others, close to the left/right, or close all
- **Resizable Panes** — drag to adjust the editor/response split and the sidebar width
- **Theme** — Dark, Light, or System theme with 8 accent color presets
- **Persistent Storage** — SQLite database in the OS user config directory
- **Settings** — configurable timeout, theme, accent color, and other app preferences
- **Auto Update** — background update checks, a "Check for updates" button and one-click signed updates

---

## AI Agent Skill (mash-sync)

`mash-sync` is a skill for AI coding agents (**Claude Code**, **Cursor**, **Codex**, **Antigravity**, **Gemini CLI**) that turns the API in your current project into a Mash Potato collection. The agent scans your routes, methods, params, bodies and auth, builds folders and `{{baseUrl}}` requests with tests, shows a dry-run summary, and after you confirm, syncs it into the running app through its local agent API (127.0.0.1 only, token protected). The sidebar refreshes live.

Install it with one command (replace `claude` with `cursor`, `codex`, `antigravity`, `gemini`, a comma list, or `all`):

```sh
# macOS / Linux
curl -fsSL https://raw.githubusercontent.com/NathanGdS/mash-potato/master/install/install.sh | sh -s -- --agent claude
```

```powershell
# Windows (PowerShell)
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/NathanGdS/mash-potato/master/install/install.ps1))) -Agent claude
```

| Agent | Installed into (user scope) | With `--project` / `-Project` |
|---|---|---|
| Claude Code | `~/.claude/skills/mash-sync` | `.claude/skills/mash-sync` |
| Cursor | `~/.cursor/skills/mash-sync` | `.cursor/skills/mash-sync` |
| Codex | `~/.agents/skills/mash-sync` and `~/.codex/skills/mash-sync` | `.agents/skills/mash-sync` |
| Antigravity | `~/.gemini/antigravity/skills/mash-sync` | `.agents/skills/mash-sync` |
| Gemini CLI | `~/.gemini/skills/mash-sync` | `.gemini/skills/mash-sync` |

Then open Mash Potato (keep **Settings > AI Agents > Allow AI agents to sync collections (local API)** on) and ask your agent: **"sync this API into Mash Potato"**.

Uninstall with `--uninstall` / `-Uninstall`. All options (`--project`, `--ref`, `--source`, auto-detection) are documented in [install/README.md](install/README.md). The skill itself lives in [skills/mash-sync](skills/mash-sync).

---

## Stack

| Layer | Technology |
|---|---|
| Backend | Go 1.21, Wails v2 |
| Database | SQLite (`modernc.org/sqlite` — pure Go, no CGO) |
| Scripting | `goja` (JavaScript engine in Go) |
| Encryption | AES-256 (OS keychain-backed) |
| Frontend | React 18, TypeScript 5 |
| State | Zustand |
| Build | Vite |
| Testing | Vitest (frontend), Go testing (backend) |

---

## Prerequisites

- [Go 1.21+](https://go.dev/dl/)
- [Node.js 18+](https://nodejs.org/)
- [Wails v2 CLI](https://wails.io/docs/gettingstarted/installation)

Install Wails:

```bash
go install github.com/wailsapp/wails/v2/cmd/wails@latest
```

Check all dependencies are met:

```bash
wails doctor
```

---

## Development

```bash
# Clone the repo
git clone https://github.com/your-username/mash-potato.git
cd mash-potato

# Start in dev mode (hot-reload for Go + React)
wails dev
```

Or via Makefile:

```bash
make dev
```

---

## Building

```bash
# Production binary
wails build

# Or via Makefile
make build
```

The compiled binary is output to `build/bin/`.

### Releasing

Pushing a `vX.Y.Z` tag runs `.github/workflows/release.yml`, which stamps the version into the binary (`-ldflags "-X main.appVersion=X.Y.Z"`), builds every platform and publishes the release with a signed `latest.json` for the in-app updater.

The signing key's private half must be in the repository secret `MASH_POTATO_UPDATE_KEY`; its public half is `updater/key.go`. To rotate it:

```bash
go run ./tools/releasetool keygen -out update-signing-key.txt   # prints the new public key
gh secret set MASH_POTATO_UPDATE_KEY < update-signing-key.txt
# put the printed public key in updater/key.go, then delete update-signing-key.txt
```

Copies built with the old key will not accept updates signed with the new one.

---

## Testing

```bash
# Run all tests (Go + frontend)
make test

# Go tests only
go test ./...

# Frontend tests only
cd frontend && npm run test
```

---

## Project Structure

```
mash-potato/
├── main.go                     # Entry point — initializes DB and Wails app
├── app.go                      # Wails-exposed Go methods (the backend API)
├── interpolator.go             # {{variable}} template interpolation
├── curl.go                     # cURL export and import
├── openapi_import.go           # OpenAPI 3.x spec parser and collection scaffolder
├── openapi_export.go           # Collection → OpenAPI 3.1 YAML exporter
├── runner.go                   # Collection runner with event emission
├── app_update.go               # Updater bindings (check, install, auto-check setting)
├── updater/                    # Signed self-update: manifest, verification, install per platform
├── tools/releasetool/          # Release signing key + latest.json generation (CI)
├── db/                         # SQLite layer
│   ├── db.go                   # Init, WAL mode, schema migrations
│   ├── collections.go          # Collection CRUD
│   ├── requests.go             # Request CRUD
│   ├── folders.go              # Folder CRUD (nested)
│   ├── environments.go         # Environment CRUD
│   ├── history.go              # Request history CRUD
│   └── settings.go             # App settings persistence
├── httpclient/
│   ├── client.go               # HTTP request execution with timing/size metrics
│   └── assertions.go           # Test assertion evaluation
├── scripter/
│   └── scripter.go             # JS pre/post-request script execution via goja
├── encryption/
│   └── vars.go                 # AES-256 encryption/decryption for secrets
└── frontend/src/
    ├── App.tsx                  # Root layout
    ├── components/              # UI components (60+)
    ├── store/                   # Zustand stores (12)
    ├── types/                   # TypeScript interfaces
    ├── hooks/                   # Custom React hooks (5)
    ├── utils/                   # Shared utilities
    └── wailsjs/                 # Auto-generated Wails bindings
```

---

## How It Works

The frontend calls Go methods through Wails' auto-generated JS bindings (in `frontend/src/wailsjs/`). All state and async actions live in Zustand stores — components never call the backend directly.

**Request flow:**

1. User clicks Send
2. Frontend calls `SendRequest(id)` via Wails binding
3. Go fetches the request from SQLite
4. Active environment variables are loaded
5. `{{variable}}` tokens are interpolated across all fields
6. Pre-request script runs (can mutate vars/headers)
7. HTTP request executes (configurable timeout, default 30s)
8. Post-request script runs with access to response snapshot
9. Test assertions evaluated against response
10. Response (status, body, headers, duration, size, assertion results) returned to frontend
11. Execution logged to `request_history`

---

## Database

SQLite file is stored in the OS user config directory (resolved at runtime). Schema:

```sql
collections(id, name, created_at)
folders(id, collection_id, parent_folder_id, name, created_at)
requests(id, collection_id, folder_id, name, method, url, headers, params, body_type, body, auth_type, auth_config, timeout_seconds, tests, pre_script, post_script, sort_order, created_at)
environments(id, name, is_global, created_at)
environment_variables(id, environment_id, key, value, is_secret)
settings(key, value)
request_history(id, method, url, headers, params, body_type, body, response_status, response_body, response_headers, response_duration_ms, response_size_bytes, timing_json, executed_at)
```

`headers` and `params` are JSON-encoded arrays of `{key, value, enabled}` objects. The built-in "Global" environment (`id = '__global__'`, `is_global = 1`) is seeded at startup.

---

## Stores

| Store | Purpose |
|---|---|
| `collectionsStore` | Collections list and CRUD actions |
| `foldersStore` | Folder tree state |
| `requestsStore` | Open/active request state |
| `tabsStore` | Open request tabs |
| `environmentsStore` | Environments and variables |
| `responseStore` | Last HTTP response + assertion results |
| `runnerStore` | Collection runner state and results |
| `historyStore` | Request history list |
| `settingsStore` | App settings (theme, timeout, etc.) |
| `updateStore` | In-app updater status and actions |

## Hooks

| Hook | Purpose |
|---|---|
| `useVarAutocomplete` | `{{variable}}` autocomplete suggestions |
| `useVarHoverTooltip` | Variable hover tooltip |
| `useCodeGen` | Code generation (curl, Python, etc.) from a request |
| `useDiff` | Diff computation between two responses |

---

## Makefile Reference

| Command | Description |
|---|---|
| `make dev` | Start Wails dev mode |
| `make build` | Build production binary |
| `make test` | Run Go + frontend tests |
| `make lint` | Run `go vet` |
| `make generate` | Regenerate Wails JS bindings |
| `make clean` | Remove build artifacts |

---

## License

MIT
