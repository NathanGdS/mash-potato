#!/bin/sh
# install.sh - install the "mash-sync" AI agent skill for Mash Potato.
#
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/NathanGdS/mash-potato/master/install/install.sh | sh -s -- --agent claude
#   sh install.sh --agent claude,cursor [--project] [--ref <git ref>] [--source <dir>] [--uninstall]
#
# POSIX sh (macOS, Linux, Git Bash on Windows). No bashisms.

set -eu

REPO="NathanGdS/mash-potato"
SKILL_NAME="mash-sync"
SKILL_FILES="SKILL.md references/payload.md references/tests-dsl.md references/scanning.md"
VALID_AGENTS="claude cursor codex antigravity gemini"

AGENTS=""
PROJECT=0
SOURCE=""
REF="master"
UNINSTALL=0
TMP_DIR=""

usage() {
	cat <<'EOF'
Install the mash-sync skill (sync an API codebase into Mash Potato) for your AI coding agent.

Usage:
  install.sh [--agent <name>]... [--project] [--ref <git ref>] [--source <dir>] [--uninstall]

Options:
  --agent <name>    claude | cursor | codex | antigravity | gemini | all
                    Repeatable, or a comma list (--agent claude,cursor).
                    Default: auto-detect agents from existing config dirs
                    (~/.claude, ~/.cursor, ~/.codex or ~/.agents, ~/.gemini, ~/.gemini/antigravity).
  --project         Install into the current directory (project scope) instead of your home dir.
  --ref <ref>       Git branch/tag/commit to download the skill from (default: master).
  --source <dir>    Copy the skill from a local skills/mash-sync checkout instead of downloading.
  --uninstall       Remove the mash-sync skill from the selected agents' skill dirs.
  -h, --help        Show this help.

Install locations (a "mash-sync" folder is created inside each):
  agent        user (default)                         project (--project)
  claude       ~/.claude/skills                       .claude/skills
  cursor       ~/.cursor/skills                       .cursor/skills
  codex        ~/.agents/skills and ~/.codex/skills   .agents/skills
  antigravity  ~/.gemini/antigravity/skills           .agents/skills
  gemini       ~/.gemini/skills                       .gemini/skills

Example:
  curl -fsSL https://raw.githubusercontent.com/NathanGdS/mash-potato/master/install/install.sh | sh -s -- --agent claude
EOF
}

say() { printf '%s\n' "$*"; }
die() {
	printf 'mash-sync install: error: %s\n' "$*" >&2
	exit 1
}

cleanup() {
	if [ -n "$TMP_DIR" ] && [ -d "$TMP_DIR" ]; then
		rm -rf "$TMP_DIR"
	fi
}
trap cleanup EXIT
trap 'cleanup; exit 130' INT
trap 'cleanup; exit 143' TERM

add_agents() {
	# $1: a single name or a comma separated list
	_list=$(printf '%s' "$1" | tr ',' ' ')
	for _a in $_list; do
		_a=$(printf '%s' "$_a" | tr '[:upper:]' '[:lower:]')
		if [ "$_a" = "all" ]; then
			for _v in $VALID_AGENTS; do add_one_agent "$_v"; done
			continue
		fi
		_ok=0
		for _v in $VALID_AGENTS; do
			if [ "$_a" = "$_v" ]; then _ok=1; fi
		done
		[ "$_ok" -eq 1 ] || die "unknown agent '$_a' (expected: $VALID_AGENTS all)"
		add_one_agent "$_a"
	done
}

add_one_agent() {
	case " $AGENTS " in
	*" $1 "*) ;;
	*) AGENTS="${AGENTS:+$AGENTS }$1" ;;
	esac
}

# ---- parse arguments -------------------------------------------------------
while [ $# -gt 0 ]; do
	case "$1" in
	--agent | -a)
		[ $# -ge 2 ] || die "--agent requires a value"
		add_agents "$2"
		shift 2
		;;
	--agent=*)
		add_agents "${1#*=}"
		shift
		;;
	--project)
		PROJECT=1
		shift
		;;
	--source)
		[ $# -ge 2 ] || die "--source requires a directory"
		SOURCE="$2"
		shift 2
		;;
	--source=*)
		SOURCE="${1#*=}"
		shift
		;;
	--ref)
		[ $# -ge 2 ] || die "--ref requires a value"
		REF="$2"
		shift 2
		;;
	--ref=*)
		REF="${1#*=}"
		shift
		;;
	--uninstall)
		UNINSTALL=1
		shift
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		usage >&2
		die "unknown option: $1"
		;;
	esac
done

[ -n "$REF" ] || die "--ref must not be empty"

# Home directory. MASH_SYNC_HOME overrides $HOME (used by tests).
HOME_DIR="${MASH_SYNC_HOME:-${HOME:-}}"
if [ "$PROJECT" -eq 0 ] && [ -z "$HOME_DIR" ]; then
	die "cannot determine home directory (\$HOME is not set)"
fi

# ---- auto-detect agents ----------------------------------------------------
if [ -z "$AGENTS" ]; then
	[ -d "$HOME_DIR/.claude" ] && add_one_agent claude
	[ -d "$HOME_DIR/.cursor" ] && add_one_agent cursor
	if [ -d "$HOME_DIR/.codex" ] || [ -d "$HOME_DIR/.agents" ]; then add_one_agent codex; fi
	[ -d "$HOME_DIR/.gemini/antigravity" ] && add_one_agent antigravity
	[ -d "$HOME_DIR/.gemini" ] && add_one_agent gemini
	if [ -z "$AGENTS" ]; then
		usage >&2
		die "no supported agent found in $HOME_DIR; pass --agent <name>"
	fi
	say "Detected agents: $AGENTS"
fi

# ---- compute target skill dirs (deduped) -----------------------------------
TARGETS=""
add_target() {
	case "
$TARGETS
" in
	*"
$1
"*) ;;
	*) TARGETS="${TARGETS:+$TARGETS
}$1" ;;
	esac
}

if [ "$PROJECT" -eq 1 ]; then
	BASE=$(pwd)
else
	BASE="$HOME_DIR"
fi

for agent in $AGENTS; do
	if [ "$PROJECT" -eq 1 ]; then
		case "$agent" in
		claude) add_target "$BASE/.claude/skills" ;;
		cursor) add_target "$BASE/.cursor/skills" ;;
		codex) add_target "$BASE/.agents/skills" ;;
		antigravity) add_target "$BASE/.agents/skills" ;;
		gemini) add_target "$BASE/.gemini/skills" ;;
		esac
	else
		case "$agent" in
		claude) add_target "$BASE/.claude/skills" ;;
		cursor) add_target "$BASE/.cursor/skills" ;;
		codex)
			add_target "$BASE/.agents/skills"
			add_target "$BASE/.codex/skills"
			;;
		antigravity) add_target "$BASE/.gemini/antigravity/skills" ;;
		gemini) add_target "$BASE/.gemini/skills" ;;
		esac
	fi
done

# ---- uninstall -------------------------------------------------------------
if [ "$UNINSTALL" -eq 1 ]; then
	removed=0
	old_ifs=$IFS
	IFS='
'
	for t in $TARGETS; do
		IFS=$old_ifs
		dest="$t/$SKILL_NAME"
		if [ -e "$dest" ]; then
			rm -rf "$dest" || die "failed to remove $dest"
			say "Removed $dest"
			removed=$((removed + 1))
		else
			say "Not installed: $dest"
		fi
	done
	IFS=$old_ifs
	say "Uninstall complete ($removed removed)."
	exit 0
fi

# ---- stage the skill files in a temp dir ------------------------------------
TMP_DIR=$(mktemp -d 2>/dev/null || mktemp -d -t mash-sync) || die "cannot create temp dir"
STAGE="$TMP_DIR/$SKILL_NAME"
mkdir -p "$STAGE/references" || die "cannot create $STAGE"

download() {
	# $1 url, $2 output file
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --retry 2 -o "$2" "$1"
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$2" "$1"
	else
		die "neither curl nor wget is available"
	fi
}

if [ -n "$SOURCE" ]; then
	[ -d "$SOURCE" ] || die "--source directory not found: $SOURCE"
	say "Copying skill from $SOURCE"
	for f in $SKILL_FILES; do
		[ -f "$SOURCE/$f" ] || die "missing file in source: $SOURCE/$f"
		cp "$SOURCE/$f" "$STAGE/$f" || die "failed to copy $SOURCE/$f"
	done
else
	RAW_BASE="https://raw.githubusercontent.com/$REPO/$REF/skills/$SKILL_NAME"
	say "Downloading skill from $RAW_BASE"
	for f in $SKILL_FILES; do
		if ! download "$RAW_BASE/$f" "$STAGE/$f"; then
			die "download failed: $RAW_BASE/$f (nothing was installed)"
		fi
	done
fi

# ---- verify ----------------------------------------------------------------
for f in $SKILL_FILES; do
	[ -s "$STAGE/$f" ] || die "skill file is missing or empty: $f (nothing was installed)"
done
first=$(head -n 1 "$STAGE/SKILL.md" | tr -d '\r')
[ "$first" = "---" ] || die "SKILL.md does not start with '---' front matter (nothing was installed)"

# ---- install into each target ----------------------------------------------
old_ifs=$IFS
IFS='
'
for t in $TARGETS; do
	IFS=$old_ifs
	dest="$t/$SKILL_NAME"
	mkdir -p "$t" || die "cannot create $t"
	tmp_dest="$t/.$SKILL_NAME.tmp.$$"
	rm -rf "$tmp_dest"
	cp -R "$STAGE" "$tmp_dest" || {
		rm -rf "$tmp_dest"
		die "failed to copy skill into $t"
	}
	rm -rf "$dest" || die "failed to remove old $dest"
	mv "$tmp_dest" "$dest" || die "failed to move skill into $dest"
	say "Installed $dest"
done
IFS=$old_ifs

say ""
say "mash-sync installed for: $AGENTS"
say "Next step: open Mash Potato, then ask your agent: \"sync this API into Mash Potato\""
