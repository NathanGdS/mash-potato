---
name: mash-sync
description: >-
  Scan the current API codebase (routes, methods, params, bodies, auth, base URL) and sync it into the
  Mash Potato desktop API client as a ready-to-run collection with folders, {{baseUrl}} requests,
  tests and an environment. Use when the user asks to sync, import, push, export or scan "this API",
  "these endpoints" or "this project" into Mash Potato (or Mash), or to create/update a Mash Potato
  collection from code.
---

# mash-sync

Turn the API in the current project into a Mash Potato collection through the app's local agent API.
Nothing is written to Mash Potato until the user confirms the dry-run summary (step 8).

Reference files (read them when you reach the step that needs them):

- `references/scanning.md` - how to find routes per framework, folder grouping, naming, auth mapping.
- `references/tests-dsl.md` - the ONLY test assertion forms Mash Potato accepts.
- `references/payload.md` - exact JSON payload and result schema for `POST /v1/sync`.

## Shell rules (read once)

- Every snippet below is self-contained: it re-reads `agent.json`, because each shell command you run
  may start in a fresh shell. Do not rely on variables from a previous command.
- Windows PowerShell: always call `curl.exe` (plain `curl` is an alias for `Invoke-WebRequest` in
  PowerShell 5.1). POSIX sh (macOS, Linux, Git Bash): call `curl`.
- Never put JSON inline on the command line. Write it to a temp file with your file-writing
  capability, as UTF-8 **without BOM**, and send it with `--data-binary "@<file>"`. Temp file paths:
  PowerShell `$env:TEMP\mash-sync-payload.json`, sh `${TMPDIR:-/tmp}/mash-sync-payload.json`
  (resolve the real absolute path first, e.g. `echo $env:TEMP` / `echo "${TMPDIR:-/tmp}"`).
  Do not write it with PowerShell 5.1 `Set-Content`/`Out-File -Encoding utf8` (they add a BOM).
- Never print, log or paste the token into the chat.

## 1. Find the running app

The app writes a discovery file while its agent API is running:

| OS | Path |
|---|---|
| Windows | `%APPDATA%\mash-potato\agent.json` |
| macOS | `~/Library/Application Support/mash-potato/agent.json` |
| Linux | `${XDG_CONFIG_HOME:-~/.config}/mash-potato/agent.json` |

Content: `{"apiVersion":1,"baseUrl":"http://127.0.0.1:<port>","port":<port>,"token":"<64 hex>","pid":<pid>}`

Check it exists:

```powershell
Test-Path "$env:APPDATA\mash-potato\agent.json"
```

```sh
case "$(uname -s)" in Darwin) F="$HOME/Library/Application Support/mash-potato/agent.json" ;; MINGW*|MSYS*|CYGWIN*) F="$APPDATA/mash-potato/agent.json" ;; *) F="${XDG_CONFIG_HOME:-$HOME/.config}/mash-potato/agent.json" ;; esac; ls -l "$F"
```

If the file is missing: tell the user to open Mash Potato and make sure **Settings > AI Agents >
Allow AI agents to sync collections (local API)** is enabled, then stop. Do not continue.

## 2. Check the API is reachable

```powershell
$a = Get-Content -Raw "$env:APPDATA\mash-potato\agent.json" | ConvertFrom-Json; curl.exe -sS --noproxy "*" -w "\nHTTP %{http_code}\n" -H "Authorization: Bearer $($a.token)" "$($a.baseUrl)/v1/health"
```

```sh
case "$(uname -s)" in Darwin) F="$HOME/Library/Application Support/mash-potato/agent.json" ;; MINGW*|MSYS*|CYGWIN*) F="$APPDATA/mash-potato/agent.json" ;; *) F="${XDG_CONFIG_HOME:-$HOME/.config}/mash-potato/agent.json" ;; esac
TOKEN=$(sed -n 's/.*"token"[[:space:]]*:[[:space:]]*"\([0-9a-fA-F]*\)".*/\1/p' "$F"); BASE=$(sed -n 's/.*"baseUrl"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$F")
curl -sS --noproxy '*' -w '\nHTTP %{http_code}\n' -H "Authorization: Bearer $TOKEN" "$BASE/v1/health"
```

Expected: HTTP 200 with `"app":"mash-potato"` and `"apiVersion":1` (key order may vary). Any other result: see **Errors**.

All other calls use the same prefix; only the method, path and body change:

| Call | PowerShell (after the `$a = ...;` prefix) | sh (after the `F`/`TOKEN`/`BASE` lines) |
|---|---|---|
| GET | `curl.exe -sS --noproxy "*" -w "\nHTTP %{http_code}\n" -H "Authorization: Bearer $($a.token)" "$($a.baseUrl)/v1/environments"` | `curl -sS --noproxy '*' -w '\nHTTP %{http_code}\n' -H "Authorization: Bearer $TOKEN" "$BASE/v1/environments"` |
| POST | `curl.exe -sS --noproxy "*" -w "\nHTTP %{http_code}\n" -X POST -H "Authorization: Bearer $($a.token)" -H "Content-Type: application/json" --data-binary "@$env:TEMP\mash-sync-payload.json" "$($a.baseUrl)/v1/sync"` | `curl -sS --noproxy '*' -w '\nHTTP %{http_code}\n' -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" --data-binary "@${TMPDIR:-/tmp}/mash-sync-payload.json" "$BASE/v1/sync"` |

## 3. Name the collection

Collection name = project name, from the first source that exists in the project root:
`package.json` `name` (drop an `@scope/` prefix) > `go.mod` module path, last segment >
`pyproject.toml` `[project].name` or `[tool.poetry].name` > `pom.xml` `<artifactId>` >
`build.gradle(.kts)` / `settings.gradle` `rootProject.name` > `Cargo.toml` `[package].name` >
`composer.json` `name` (part after `/`) > `*.csproj` file name > the folder name.

## 4. Scan the codebase

Follow `references/scanning.md`. Cover the WHOLE project, not only the open file. For every endpoint
collect: method, full path (with global prefixes), path params, query params, request body shape,
auth requirement, group (resource/tag/router), and documented success status + response fields.

- URLs always start with `{{baseUrl}}`; path params become variables: `/users/:id` ->
  `{{baseUrl}}/users/{{id}}`.
- JSON bodies: realistic example values that match the schema/validators (not `"string"`).
- Base URL: from config, `.env.example`, launch settings, Docker/compose port mappings or framework
  defaults (see scanning.md). Include any global prefix such as `/api` only if every route shares it;
  otherwise keep it in each request path.
- **Secrets:** never read real secret values from `.env` (or similar) into the payload. You may read
  variable *names*. Credentials become environment variables with `"secret": true` and the placeholder
  value `"CHANGE_ME"`; tell the user to set the real value in Mash Potato's environment panel.

## 5. Write tests

Follow `references/tests-dsl.md`. For each request, add `status == <code>` for its documented success
code, plus `body.<field> exists` for documented top-level/nested object response fields (2-4 per
request; skip them when the response is a top-level array or not JSON, and add a `header["Content-Type"]`
assertion instead). Use only the five valid forms; anything else is dropped by the app with a warning.

## 6. Choose the environment

`GET /v1/environments`. Show the user the environment names (Global is always applied by the app;
others are switchable). Propose `Local` (it will be created if it does not exist) and ask which one to
use, unless the user already named one. Variables to send: `baseUrl` plus every variable you used
in URLs/headers/auth/bodies (path params like `id` with a sample value, `token`, etc.).

The app only adds variables that do not already exist in that environment; it never overwrites user
values. If the user picks Global, send `"setActive": false`.

## 7. Dry run

Build the payload exactly as in `references/payload.md`, with `"dryRun": true` and `"resolution": ""`.
Write it to the temp file and `POST /v1/sync`. Read `counts`, `environment` and `warnings`.

If the result has `"conflict": true` (a collection with that name already exists), send the dry run
again with `"resolution": "merge"` so the counts show what merge would create/update.

If you get HTTP 400, fix every item in `details` and retry; do not ask the user about schema errors.

## 8. Confirm with the user

Send this message, filled from the dry-run result (`F` = `counts.folders`, `R` = `counts.requests`,
`T` = `counts.tests`; use singular words when a count is 1):

> Scanned <project>. I will import 1 collection [<name>] with <F> folders and <R> requests (<T> tests) into Mash Potato, using environment [<env>] (baseUrl = <url>). Confirm, or adjust name, environment or anything else?

Then, only if they apply:

- Conflict: `Collection [<name>] already exists. Merge (default: updates <updated> requests matched by method + URL, replacing their headers, params, body, auth and tests but keeping their scripts; adds <created>; keeps the rest), replace (deletes the existing collection and all its requests, including your edits) or copy (creates "<name> (copy)")?`
- `environment.created: true`: say the environment will be created.
- `environment.variablesSkipped` contains `baseUrl`: replace `<url>` with `existing value, unchanged`.
- `warnings`: list them verbatim.
- Secret placeholders: list the `CHANGE_ME` variables the user must fill in.

**Do not write anything until the user confirms.** If they adjust something, rebuild the payload,
dry-run again and re-confirm.

## 9. Sync

Send the same payload with `"dryRun": false` and the chosen `resolution` (`"merge"` when there was a
conflict and the user did not choose otherwise; `""` when there was none). On HTTP 200, report:
collection name, folders, requests, tests, `created`/`updated`/`deleted`, environment and variables
set/skipped, and warnings. Tell the user the collection is already live in Mash Potato (no restart or
manual import needed). Delete the temp payload file.

## Errors

| Symptom | Meaning | Action |
|---|---|---|
| `agent.json` missing | App closed or agent API disabled | Ask the user to open Mash Potato and enable Settings > AI Agents; stop. |
| Connection refused / timeout | App was closed or restarted on a new port; `agent.json` is stale | Re-read `agent.json` and retry once; if it still fails, ask the user to (re)open Mash Potato. |
| HTTP 401 | Token is stale (app restarted, new token) | Re-read `agent.json` (snippets already do) and retry once; never guess a token. |
| HTTP 403 | Request carried an `Origin` header or a non-local `Host` | Call `127.0.0.1`/`localhost` exactly as in `baseUrl`; do not add `Origin`. |
| HTTP 409 on `/v1/sync` | Collection exists and `resolution` was `""` | Ask merge (default) / replace / copy, then resend with that `resolution`. |
| HTTP 409 on `POST /v1/environments` | Environment name already exists | Use the existing one by `name`. |
| HTTP 400 | Validation failed: `{"error":"...","details":[...]}` | Fix every detail (method, bodyType, authType, empty names, empty collection, non-empty scripts) and retry. |
| Body too large error | Payload over 10 MiB | Split by folder into several syncs; every sync after the first uses `"resolution": "merge"`. |
| HTTP 500 | Write failed mid-way (a new collection is removed; a merge may be partly applied) | Report the `error` to the user; do not retry blindly. |
