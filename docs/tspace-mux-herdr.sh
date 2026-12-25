#!/bin/sh
# tspace-mux-herdr: a tspace multiplexer adapter for herdr (https://herdr.dev).
#
# Checked with tspace's conformance suite against herdr 0.9.5 on Linux. See
# docs/MULTIPLEXERS.md.
#
#   cp docs/tspace-mux-herdr.sh ~/.local/bin/tspace-mux-herdr
#   chmod +x ~/.local/bin/tspace-mux-herdr
#   tspace config multiplexer herdr
#
# Mapping. A tspace session is a herdr *session*, a server of its own (why:
# docs/MULTIPLEXERS.md), named after it with TSPACE_HERDR_PREFIX before it:
# tspace's ~ escape made . and anything else herdr does not allow in a name
# made _ (tspace@PAY-1 is tspace_PAY-1, tspace@a.b is tspace_a.2eb). A name
# over herdr's 64 bytes is cut short and ends in a checksum of the whole.
# Its *workspace* is labelled with the session name, and a tspace window is
# a *tab* labelled with the window name.
#
# Liveness. A herdr pane always starts the user's shell, so the command is
# typed into that shell and runs through a wrapper that records its pid. The
# window is dead once that pid is gone: the shell is back at its prompt with
# the output above it, which is what `keep` asks for. A `close` window execs
# the wrapper instead, so the pane ends with its command. A pid reused by an
# unrelated process would keep a window looking alive; with Linux's pid range
# that takes a very long time.
#
# Needs: herdr, jq, ps.
set -eu

op=${1:?usage: tspace-mux-herdr OPERATION ARGS...}
shift

die() { echo "tspace-mux-herdr: $*" >&2; exit 1; }

# Whether tspace runs in a pane of this task's own herdr, checked before the
# variables are pointed at the task's server.
caller_session=${HERDR_SESSION:-}
[ "${HERDR_ENV:-}" = 1 ] && in_herdr=1 || in_herdr=

# Every operation but check names the session first: talk to its server. A
# socket path, set inside a herdr pane, would win over HERDR_SESSION.
if [ "$op" != check ]; then
	# tspace escapes everything but [A-Za-z0-9_-] as ~XX, and . is not among
	# them, so ~ -> . keeps two tasks from sharing a name.
	HERDR_SESSION=$(printf '%s%s' "${TSPACE_HERDR_PREFIX:-}" "${1:?usage: tspace-mux-herdr $op SESSION ...}" |
		LC_ALL=C tr '~' . | LC_ALL=C tr -c 'A-Za-z0-9._-' _)
	# herdr takes 64 bytes, and its socket CONFIG/herdr/sessions/NAME/
	# herdr-client.sock must fit a Unix socket path (103 bytes on macOS).
	cfg=${XDG_CONFIG_HOME:-${HOME:-}/.config}
	max=$((103 - ${#cfg} - 34))
	[ $max -le 64 ] || max=64
	[ $max -ge 24 ] || die "herdr's socket path under $cfg would be too long"
	if [ ${#HERDR_SESSION} -gt $max ]; then
		sum=$(printf '%s' "$HERDR_SESSION" | cksum | cut -d' ' -f1)
		HERDR_SESSION=$(printf '%s' "$HERDR_SESSION" | LC_ALL=C cut -c1-$((max - 1 - ${#sum})))-$sum
	fi
	export HERDR_SESSION
	unset HERDR_SOCKET_PATH
	[ "$caller_session" = "$HERDR_SESSION" ] && own=$in_herdr || own=
	# Per-window bookkeeping: NAME.pid holds "starting TIME" until the
	# wrapper writes its pid; NAME.pane holds the pane the command runs in;
	# NAME.run is the wrapper.
	base=${XDG_RUNTIME_DIR:-${TMPDIR:-/tmp}}
	sd=${base%/}/tspace-herdr-$(id -u)/$HERDR_SESSION
elif [ -z "$caller_session" ]; then
	# herdr refuses an empty session name.
	unset HERDR_SESSION
fi

# Single-quote a word for the pane's shell. POSIX sh, bash, zsh and fish all
# read 'it'\''s' as it's.
q() { printf "'%s'" "$(printf '%s' "$1" | sed "s/'/'\\\\''/g")"; }

# The herdr CLI prints {"id":..,"result":{..}} on success; the result field
# names follow herdr's API schema (checked against 0.9.5).
h() { herdr "$@"; }

# The task's workspace, the one labelled with the session name (the user may
# add others to its server); nothing when the server is not running.
ws_id() { # SESSION
	h workspace list 2>/dev/null | jq -r --arg l "$1" \
		'[.result.workspaces[] | select(.label == $l)][0].workspace_id // empty'
}

need_ws() {
	w=$(ws_id "$1")
	if [ -z "$w" ]; then
		# Show herdr's own error, if it has one, before ours.
		h workspace list >/dev/null || :
		die "no session $1"
	fi
	printf '%s' "$w"
}

tab_id() {
	h tab list --workspace "$1" | jq -r --arg l "$2" \
		'[.result.tabs[] | select(.label == $l)][0].tab_id // empty'
}

need_tab() {
	t=$(tab_id "$1" "$2")
	[ -n "$t" ] || die "no window $2"
	printf '%s' "$t"
}

# Panes of a workspace, optionally only those of one tab.
panes() {
	h pane list --workspace "$1" | jq -r --arg t "${2:-}" \
		'.result.panes[] | select($t == "" or .tab_id == $t) | .pane_id'
}

# The pid a window's command runs as, "starting TIME", or nothing.
cmd_pid() {
	f=$sd/$1.pid
	[ -r "$f" ] && cat "$f" || :
}

# A window is starting until its wrapper writes a pid. One that never does,
# because the shell dropped the typed line, counts as dead after a while, so
# it can be restarted.
STARTING_FOR=15

alive() { # NAME
	p=$(cmd_pid "$1")
	case $p in
	'') return 1 ;;
	starting*) [ $(($(date +%s) - ${p#starting })) -lt $STARTING_FOR ] ;;
	*) kill -0 "$p" 2>/dev/null ;;
	esac
}

# Make sure the task's server is up: herdr 0.9.5's CLI does not start one, it
# fails with server_not_running. Sets started when it had to start one.
started=
ensure_server() {
	h workspace list >/dev/null 2>&1 && return
	started=1
	# Its own session where possible, so a Ctrl-C meant for tspace can't reach
	# it. Started from tspace, its panes inherit tspace's cleaned environment.
	if command -v setsid >/dev/null; then
		(setsid herdr server </dev/null >/dev/null 2>&1 &)
	else
		(nohup herdr server </dev/null >/dev/null 2>&1 &)
	fi
	i=0
	until h workspace list >/dev/null 2>&1; do
		i=$((i + 1))
		[ $i -lt 50 ] || die "herdr server did not start"
		sleep 0.1
	done
}

# How many workspaces the task's server holds; nothing when it is not running.
ws_count() {
	h workspace list 2>/dev/null | jq -r '.result.workspaces | length' 2>/dev/null || :
}

# Whether a file holds a time less than STARTING_FOR seconds ago.
recent() {
	n=$(cat "$1" 2>/dev/null || :)
	case $n in '' | *[!0-9]*) return 1 ;; esac
	[ $(($(date +%s) - n)) -lt $STARTING_FOR ]
}

# End the task: close its workspace W, and the whole server unless the user
# keeps workspaces of their own in it.
end_task() { # W
	if [ "$(ws_count)" -gt 1 ] 2>/dev/null; then
		h workspace close "$1" >/dev/null 2>&1 || :
		rm -rf "$sd"
	else
		end_server
	fi
}

# End the task's server and forget it: its session has nothing left.
end_server() {
	herdr session stop "$HERDR_SESSION" >/dev/null 2>&1 || :
	herdr session delete "$HERDR_SESSION" >/dev/null 2>&1 || :
	rm -rf "$sd"
}

# Type the wrapped command into PANE's shell.
launch() { # PANE NAME DIR keep|close COMMAND...
	pane=$1 name=$2 dir=${3:-.} keep=$4
	shift 4
	mkdir -p "$sd"
	echo "starting $(date +%s)" >"$sd/$name.pid"
	printf '%s' "$pane" >"$sd/$name.pane"
	# The wrapper goes in a file, so the pane is typed one short line.
	{
		printf 'echo $$ >%s\n' "$(q "$sd/$name.pid")"
		printf 'cd %s || exit\n' "$(q "$dir")"
		printf 'exec'
		for a; do printf ' %s' "$(q "$a")"; done
		printf '\n'
	} >"$sd/$name.run"
	line="sh $(q "$sd/$name.run")"
	[ "$keep" = keep ] || line="exec $line"
	# clear: the typed line is echoed, once more if it arrives before the
	# first prompt. The leading space keeps it out of history in shells that
	# ignore such lines (bash's ignorespace, zsh's hist_ignore_space).
	# Input typed before the first prompt is kept (checked with bash); a shell
	# whose rc file flushes input drops it, and the window ends up dead.
	h pane run "$pane" " clear; $line" >/dev/null
}

# Interrupt every pane, give the processes a moment, as the protocol asks.
interrupt() {
	for p; do h pane send-keys "$p" ctrl+c >/dev/null 2>&1 || :; done
	[ $# -eq 0 ] || sleep "${TSPACE_HERDR_GRACE:-2}"
}

case $op in
check)
	[ "${1:-}" = 1 ] || die "speaks protocol 1, not ${1:-none}"
	command -v herdr >/dev/null || die "herdr not on PATH"
	command -v jq >/dev/null || die "jq not on PATH"
	herdr --version >/dev/null
	;;

state)
	w=$(ws_id "$1") || w=
	if [ -z "$w" ]; then
		# A server left with no workspace (its last tab exited, or the user
		# closed it) would never be stopped: tspace stops only a session that
		# exists. Leave one new-session is starting, and one that holds
		# workspaces of the user's.
		if [ "$(ws_count)" = 0 ] && ! recent "$sd/.new"; then
			end_server
		fi
		echo missing
		exit 0
	fi
	echo exists
	# One line per tab. herdr's agent status stands in for the bell: blocked
	# or done means it wants a look, as a bell would.
	h tab list --workspace "$w" |
		jq -r '.result.tabs[] | [.label, (.agent_status // "")] | @tsv' |
		while IFS='	' read -r name status; do
			if alive "$name"; then
				live=live
				p=$(cmd_pid "$name")
				case $p in
				starting*) cmd= ;;
				*) cmd=$(ps -o comm= -p "$p" 2>/dev/null || :) ;;
				esac
			else
				live=dead cmd=
			fi
			case $status in blocked | done) bell=bell ;; *) bell= ;; esac
			printf '%s\t%s\t%s\t%s\t\n' "$name" "$live" "$cmd" "$bell"
		done
	;;

new-session)
	session=$1 name=$2 dir=$3
	mkdir -p "$sd"
	date +%s >"$sd/.new"
	ensure_server
	w=$(ws_id "$session")
	if [ -n "$w" ] && [ -n "$started" ]; then
		# A server that stopped (a reboot, a crash) comes back with its old
		# workspaces but none of their commands: state called the session
		# missing while the server was down, and attach refused it. A
		# workspace there as soon as this call started the server is that
		# leftover, and its pid files are not to be trusted: replace it.
		h workspace close "$w" >/dev/null
		rm -f "$sd"/*.pid "$sd"/*.pane "$sd"/*.run
	elif [ -n "$w" ]; then
		die "session $session exists"
	fi
	# .new stays until it is stale: a state call may have looked for the
	# workspace just before it was created.
	out=$(h workspace create --label "$session" --cwd "${dir:-$PWD}" --no-focus)
	tab=$(printf '%s' "$out" | jq -r .result.tab.tab_id)
	pane=$(printf '%s' "$out" | jq -r .result.root_pane.pane_id)
	h tab rename "$tab" "$name" >/dev/null
	keep=$4
	shift 5
	launch "$pane" "$name" "$dir" "$keep" "$@"
	;;

new-window)
	session=$1 name=$2 dir=$3 keep=$4
	shift 5
	w=$(need_ws "$session")
	[ -z "$(tab_id "$w" "$name")" ] || die "window $name exists"
	out=$(h tab create --workspace "$w" --label "$name" --cwd "${dir:-$PWD}" --no-focus)
	pane=$(printf '%s' "$out" | jq -r .result.root_pane.pane_id)
	launch "$pane" "$name" "$dir" "$keep" "$@"
	;;

respawn)
	session=$1 name=$2 dir=$3 keep=$4
	shift 5
	w=$(need_ws "$session")
	t=$(need_tab "$w" "$name")
	! alive "$name" || die "window $name is still running"
	# The pane the command ran in, if it is still in that tab; else the tab's
	# first pane.
	pane=$(cat "$sd/$name.pane" 2>/dev/null || :)
	if [ -z "$pane" ] || ! panes "$w" "$t" | grep -qxF "$pane"; then
		pane=$(panes "$w" "$t" | head -n 1)
	fi
	[ -n "$pane" ] || die "window $name has no pane"
	launch "$pane" "$name" "$dir" "$keep" "$@"
	;;

stop)
	w=$(ws_id "$1")
	# shellcheck disable=SC2046 # pane ids have no spaces
	if [ -n "$w" ]; then
		interrupt $(panes "$w")
		end_task "$w"
	else
		end_server
	fi
	;;

close)
	w=$(ws_id "$1")
	[ -n "$w" ] || exit 0
	# The window's tab, and how many tabs there are.
	tabs=$(h tab list --workspace "$w" | jq -r --arg l "$2" \
		'([.result.tabs[] | select(.label == $l)][0].tab_id // ""), (.result.tabs | length)')
	# shellcheck disable=SC2086 # two words, neither with spaces
	set -- "$1" "$2" $tabs
	[ $# -eq 4 ] || exit 0
	t=$3
	# shellcheck disable=SC2046
	interrupt $(panes "$w" "$t")
	if [ "$4" -le 1 ]; then
		# The last window: the session ends with it.
		end_task "$w"
		exit 0
	fi
	h tab close "$t" >/dev/null 2>&1 || :
	rm -f "$sd/$2.pid" "$sd/$2.pane" "$sd/$2.run"
	;;

attach)
	need_ws "$1" >/dev/null
	# Already in this task's herdr: nothing to switch.
	[ -z "$own" ] || exit 0
	# A client can't move to another server, and herdr refuses to nest.
	[ -z "$in_herdr" ] || die "this terminal is in another herdr session than $1: attach from a terminal outside herdr"
	exec herdr --session "$HERDR_SESSION"
	;;

focus)
	# Only a client of this task's own server can show its window.
	[ -n "$own" ] || exit 0
	w=$(need_ws "$1")
	t=$(need_tab "$w" "$2")
	h workspace focus "$w" >/dev/null
	h tab focus "$t" >/dev/null
	echo yes
	;;

select)
	w=$(need_ws "$1")
	t=$(need_tab "$w" "$2")
	h tab focus "$t" >/dev/null
	;;

rename)
	w=$(need_ws "$1")
	t=$(need_tab "$w" "$2")
	[ -z "$(tab_id "$w" "$3")" ] || die "window $3 exists"
	h tab rename "$t" "$3" >/dev/null
	for ext in pid pane run; do
		[ ! -e "$sd/$2.$ext" ] || mv "$sd/$2.$ext" "$sd/$3.$ext"
	done
	;;

label)
	# A workspace token, shown where a sidebar row names $title. The label
	# itself stays the session name.
	w=$(need_ws "$1")
	h workspace report-metadata "$w" --source tspace --token "title=$2" >/dev/null
	;;

*)
	die "unknown operation $op"
	;;
esac
