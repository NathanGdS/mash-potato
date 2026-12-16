# mash-sync skill installers

These scripts install the **mash-sync** AI agent skill into your coding agent. With the skill
installed, you open an API project in your agent and ask it to *"sync this API into Mash Potato"*:
the agent scans the routes, shows a dry-run summary, and on confirmation creates the collection
(folders, `{{baseUrl}}` requests, tests and a `Local` environment) in the running Mash Potato app.

Supported agents: **Claude Code**, **Cursor**, **Codex**, **Antigravity**, **Gemini CLI**.

## Quick install

macOS / Linux (also Git Bash on Windows):

```sh
curl -fsSL https://raw.githubusercontent.com/NathanGdS/mash-potato/master/install/install.sh | sh -s -- --agent claude
```

Windows (PowerShell 5.1 or 7):

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/NathanGdS/mash-potato/master/install/install.ps1))) -Agent claude
```

Replace `claude` with your agent, a comma list (`claude,cursor`) or `all`. Leave the agent out to
auto-detect installed agents from their config folders (`~/.claude`, `~/.cursor`, `~/.codex` or
`~/.agents`, `~/.gemini`, `~/.gemini/antigravity`).

## Per agent

| Agent | macOS / Linux | Windows |
|---|---|---|
| Claude Code | `curl -fsSL https://raw.githubusercontent.com/NathanGdS/mash-potato/master/install/install.sh \| sh -s -- --agent claude` | `& ([scriptblock]::Create((irm https://raw.githubusercontent.com/NathanGdS/mash-potato/master/install/install.ps1))) -Agent claude` |
| Cursor | `curl -fsSL https://raw.githubusercontent.com/NathanGdS/mash-potato/master/install/install.sh \| sh -s -- --agent cursor` | `& ([scriptblock]::Create((irm https://raw.githubusercontent.com/NathanGdS/mash-potato/master/install/install.ps1))) -Agent cursor` |
| Codex | `curl -fsSL https://raw.githubusercontent.com/NathanGdS/mash-potato/master/install/install.sh \| sh -s -- --agent codex` | `& ([scriptblock]::Create((irm https://raw.githubusercontent.com/NathanGdS/mash-potato/master/install/install.ps1))) -Agent codex` |
| Antigravity | `curl -fsSL https://raw.githubusercontent.com/NathanGdS/mash-potato/master/install/install.sh \| sh -s -- --agent antigravity` | `& ([scriptblock]::Create((irm https://raw.githubusercontent.com/NathanGdS/mash-potato/master/install/install.ps1))) -Agent antigravity` |
| Gemini CLI | `curl -fsSL https://raw.githubusercontent.com/NathanGdS/mash-potato/master/install/install.sh \| sh -s -- --agent gemini` | `& ([scriptblock]::Create((irm https://raw.githubusercontent.com/NathanGdS/mash-potato/master/install/install.ps1))) -Agent gemini` |
| All of them | `... \| sh -s -- --agent all` | `... -Agent all` |

## Where the skill is installed

A `mash-sync` folder (`SKILL.md` + `references/`) is created inside each directory below.

| Agent | User scope (default) | Project scope (`--project` / `-Project`) |
|---|---|---|
| claude | `~/.claude/skills` | `.claude/skills` |
| cursor | `~/.cursor/skills` | `.cursor/skills` |
| codex | `~/.agents/skills` and `~/.codex/skills` | `.agents/skills` |
| antigravity | `~/.gemini/antigravity/skills` | `.agents/skills` |
| gemini | `~/.gemini/skills` | `.gemini/skills` |

On Windows `~` is your user profile folder (`%USERPROFILE%`). Project scope installs into the
current directory, so run it from the root of your API project. Directories shared by several
agents are written once.

## Options

| sh | PowerShell | Meaning |
|---|---|---|
| `--agent <name>` | `-Agent <names>` | `claude`, `cursor`, `codex`, `antigravity`, `gemini` or `all`. Repeatable or comma list. Default: auto-detect. |
| `--project` | `-Project` | Install into the current directory instead of your home directory. |
| `--ref <ref>` | `-Ref <ref>` | Git branch, tag or commit to download from (default `master`). |
| `--source <dir>` | `-Source <dir>` | Copy from a local `skills/mash-sync` checkout instead of downloading. |
| `--uninstall` | `-Uninstall` | Remove the `mash-sync` folder from the selected agents. |
| `--help` | `-Help` | Show usage. |
| `MASH_SYNC_HOME` env var | `-HomeDir <dir>` or `MASH_SYNC_HOME` env var | Use another home directory (testing). |

Pass options after `sh -s --` when piping from curl, and after the scriptblock when using `irm`.

## How it works

1. Downloads `SKILL.md`, `references/payload.md`, `references/tests-dsl.md` and
   `references/scanning.md` from `https://raw.githubusercontent.com/NathanGdS/mash-potato/<ref>/skills/mash-sync/`
   into a temporary folder (`curl -fsSL`, falling back to `wget`; `Invoke-WebRequest` on Windows).
2. Checks that every file is non-empty and that `SKILL.md` starts with `---` front matter.
   Any download or validation error stops the script with a non-zero exit code
   (PowerShell: a terminating error) and nothing is installed.
3. For each target directory, copies the skill next to it, removes the old `mash-sync` folder and
   moves the new one into place. Re-running the installer updates the skill.

## After installing

1. Open Mash Potato and check **Settings > AI Agents > Allow AI agents to sync collections (local API)**
   is on (it is on by default).
2. Open your API project in your agent and ask: **"sync this API into Mash Potato"**.

Restart your agent if it was already running, so it picks up the new skill.

## Uninstall

```sh
curl -fsSL https://raw.githubusercontent.com/NathanGdS/mash-potato/master/install/install.sh | sh -s -- --agent all --uninstall
```

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/NathanGdS/mash-potato/master/install/install.ps1))) -Agent all -Uninstall
```

## Installing from a local checkout

```sh
sh install/install.sh --agent claude --source skills/mash-sync
```

```powershell
.\install\install.ps1 -Agent claude -Source .\skills\mash-sync
```

If PowerShell blocks local scripts, run
`powershell -NoProfile -ExecutionPolicy Bypass -File .\install\install.ps1 -Agent claude -Source .\skills\mash-sync`.
