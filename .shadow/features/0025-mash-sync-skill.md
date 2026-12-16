# 0025 — mash-sync AI skill + local agent API

**Status**: Complete
**Archived**: 2026-12-14
**User Stories**: 5 / 5

---

## Summary

Adds `mash-sync`, an agent-neutral AI skill (Claude Code, Cursor, Codex, Antigravity, Gemini CLI) that scans an
API codebase, builds a full Mash Potato collection (folders, `{{baseUrl}}` requests, DSL tests, environment
variables), shows a dry-run confirmation, and syncs it into the running app. The bridge is a new local agent HTTP
API (127.0.0.1, random port, bearer token in a discovery file `agent.json`) with live UI refresh, a Settings toggle,
and one-line installers per OS/agent.

---

## User Stories

| ID | Title | Status |
|----|-------|--------|
| US-1 | Sync import engine | ✅ |
| US-2 | Local agent HTTP API | ✅ |
| US-3 | Frontend live refresh + Settings toggle | ✅ |
| US-4 | mash-sync skill content | ✅ |
| US-5 | Cross-agent installers + docs | ✅ |

---

## Implementation Details

**US-1 — Sync engine (`agent_sync.go`)**
- `runSync(SyncPayload, encKey) (SyncResult, error)`; validation-first (all errors at once, no writes), dry-run with zero writes.
- Conflict handling: `""` → `*SyncConflictError` (dry-run reports `conflict:true`), `merge` (match by METHOD+URL, update in place keeping the request's scripts, add new, reuse folders by path; not rolled back on a mid-way failure), `replace` (new collection written first, old one deleted last in one transaction), `copy` (`name (copy)`, `(copy 2)`…).
- Scripts are never written: a non-empty `preScript`/`postScript` is a validation error (they could reach the network and read every variable unseen by the user).
- Environment by id/name (case-insensitive), optional create, `setActive`; variables only added when absent; secrets encrypted with the app key.
- `validateAssertionLine` is a strict subset of `httpclient.EvaluateAssertions` (cross-check test); invalid test lines dropped with warnings. Rejects `[`, `]`, `*` in body paths.

**US-2 — Local agent API (`agent_api.go`)**
- `127.0.0.1:0`, 32-byte token, `agent.json` written atomically with 0600 next to the DB, removed on stop only if the token still matches.
- Guards: `Origin` / `Sec-Fetch-*` → 403, Host must be `127.0.0.1|localhost:<port>` → 403, bearer constant-time compare → 401, 10 MiB body cap → 413.
- Endpoints: `GET /v1/health`, `GET|POST /v1/environments` (never returns values), `GET /v1/collections`, `POST /v1/sync` (400 details / 409 conflict / 500).
- Emits `agent:collections-changed` / `agent:environments-changed`; syncs serialized; key rotation holds the same write lock.
- `GetAgentAPIStatus` / `SetAgentAPIEnabled` bound methods; setting `agent_api_enabled` (default on); `OnShutdown` stops server.

**US-3 — Frontend**
- `useAgentEvents` hook at app root: reloads collections, folders/requests of the synced collection, tab labels, the active editor request (only when its tab is not dirty), prunes replaced collections; reloads environments/active env/variables.
- `requestsStore.reloadActiveRequest` + `activeRequestRevision` so the editor refreshes in place.
- Settings → "AI Agents" toggle with live status (Running on port N / Disabled / Error).

**US-4 — Skill (`skills/mash-sync/`)**
- `SKILL.md` 9-step workflow (discover → health → name → scan → tests → env → dry-run → confirm → sync) + error table; PowerShell (`curl.exe`) and POSIX sh snippets.
- References: `payload.md` (contract), `tests-dsl.md` (5 valid forms + unsupported list), `scanning.md` (per-framework discovery, grouping, ordering, naming, auth mapping).

**US-5 — Installers (`install/`)**
- `install.sh` (POSIX) and `install.ps1` (PS 5.1, scriptblock-safe) with agent selection, `--project`, `--source`, `--ref`, `--uninstall`, auto-detect; staged download, no partial installs.
- Targets: claude `~/.claude/skills`, cursor `~/.cursor/skills`, codex `~/.agents/skills` + `~/.codex/skills`, antigravity `~/.gemini/antigravity/skills`, gemini `~/.gemini/skills` (project variants too).

**Verification**
- `go vet`, `go test ./...`, `tsc --noEmit`, Vitest 351/351, `wails build`.
- E2E: built app run with isolated `%APPDATA%`; a fresh agent followed SKILL.md on `crud-app` (7 requests / 20 tests, env Local created); real sync, 409 re-sync, merge (7 updated, vars skipped), Origin 403 / no-token 401; UI refreshed live; "Create item" sent against the running crud-app → all 4 tests passed; Settings section shows "Running on port N".

---

## Files Changed

| File | Change |
|------|--------|
| `agent_sync.go`, `agent_sync_test.go` | New sync engine + tests |
| `agent_api.go`, `agent_api_test.go` | New local agent HTTP API + tests |
| `app.go` | Agent server lifecycle, status/toggle bound methods, rotation lock |
| `main.go` | Discovery dir, `OnShutdown` |
| `frontend/src/hooks/useAgentEvents.ts` (+test) | Live refresh on agent events |
| `frontend/src/App.tsx`, `App.envInit.test.tsx` | Mount hook |
| `frontend/src/store/requestsStore.ts` | `reloadActiveRequest`, `activeRequestRevision` |
| `frontend/src/components/RequestEditor.tsx` (+test) | Reset form on revision change |
| `frontend/src/components/SettingsPanel.tsx/.css` (+test) | AI Agents section |
| `frontend/src/wailsjs/go/main/App.ts`, `models.ts` | New bindings/types |
| `skills/mash-sync/**` | Skill + references |
| `install/install.sh`, `install/install.ps1`, `install/README.md` | Installers + docs |
| `.gitattributes` | LF for `install/*.sh` |
| `README.md` | "AI Agent Skill (mash-sync)" section |
