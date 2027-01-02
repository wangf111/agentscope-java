#!/usr/bin/env bash
# bot-client-ctl.sh - idempotent start/stop/restart/status for the bot-client adapter and UI.
#
# Usage:
#   bot-client-ctl.sh <start|stop|restart|status> [all|adapter|ui]
#
# The target defaults to "all" (or BOT_CLIENT_MODE=all|adapter|ui).
#
# Environment (variables already set externally always win over ENV_FILE):
#   ENV_FILE               optional env file, default <bot-client>/.env (loaded when present)
#   BOT_ADAPTER_PORT       adapter port, default 52775 (the adapter always binds 127.0.0.1)
#   BOT_UI_PORT            UI port, default 52774
#   BOT_UI_HOST            UI bind host, default 127.0.0.1
#   BOT_UI_MODE            dev (vite dev server, default) | preview (vite preview, needs dist/)
#                          dev passes --bypass-lock so isolated instances of the same checkout can run side by side
#   BOT_UI_CMD             optional full override command for the UI (executed with bash -c)
#   BOT_DATA_DIR           adapter data dir (passed through to the adapter)
#   BOT_CLIENT_RUN_DIR     PID/log dir, default ${BOT_DATA_DIR}/run, else <bot-client>/data/run
#   BOT_ADAPTER_PID_FILE / BOT_ADAPTER_LOG_FILE / BOT_UI_PID_FILE / BOT_UI_LOG_FILE  overrides
#   BOT_CLIENT_START_TIMEOUT  seconds to wait for readiness, default 60
#   BOT_CLIENT_STOP_TIMEOUT   seconds to wait after TERM before KILL, default 15
#
# The script never prints environment values, so secrets are not echoed.
set -u -o pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CLIENT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"

# ---------- ENV_FILE (external environment wins) ----------
ENV_FILE="${ENV_FILE:-$CLIENT_DIR/.env}"
if [ -f "$ENV_FILE" ]; then
    while IFS= read -r line || [ -n "$line" ]; do
        [[ "$line" =~ ^[[:space:]]*(export[[:space:]]+)?([A-Za-z_][A-Za-z0-9_]*)=(.*)$ ]] || continue
        key="${BASH_REMATCH[2]}"
        val="${BASH_REMATCH[3]}"
        val="${val%$'\r'}"
        if [[ "$val" =~ ^\"(.*)\"[[:space:]]*$ ]] || [[ "$val" =~ ^\'(.*)\'[[:space:]]*$ ]]; then
            val="${BASH_REMATCH[1]}"
        else
            val="${val%%[[:space:]]#*}"
            while [[ "$val" == *[[:space:]] ]]; do val="${val%?}"; done
        fi
        if ! declare -p "$key" >/dev/null 2>&1; then
            export "$key=$val"
        fi
    done < "$ENV_FILE"
fi

ADAPTER_PORT="${BOT_ADAPTER_PORT:-}"
UI_PORT="${BOT_UI_PORT:-}"
UI_HOST="${BOT_UI_HOST:-127.0.0.1}"
UI_MODE="${BOT_UI_MODE:-dev}"
START_TIMEOUT="${BOT_CLIENT_START_TIMEOUT:-60}"
STOP_TIMEOUT="${BOT_CLIENT_STOP_TIMEOUT:-15}"

if [ -n "${BOT_CLIENT_RUN_DIR:-}" ]; then
    RUN_DIR="$BOT_CLIENT_RUN_DIR"
elif [ -n "${BOT_DATA_DIR:-}" ]; then
    RUN_DIR="$BOT_DATA_DIR/run"
else
    RUN_DIR="$CLIENT_DIR/data/run"
fi

ADAPTER_PID_FILE="${BOT_ADAPTER_PID_FILE:-$RUN_DIR/adapter-${ADAPTER_PORT}.pid}"
ADAPTER_LOG_FILE="${BOT_ADAPTER_LOG_FILE:-$RUN_DIR/adapter-${ADAPTER_PORT}.log}"
UI_PID_FILE="${BOT_UI_PID_FILE:-$RUN_DIR/ui-${UI_PORT}.pid}"
UI_LOG_FILE="${BOT_UI_LOG_FILE:-$RUN_DIR/ui-${UI_PORT}.log}"

log() { printf '[bot-client-ctl] %s\n' "$*"; }
err() { printf '[bot-client-ctl] ERROR: %s\n' "$*" >&2; }
usage() { echo "Usage: $(basename "$0") <start|stop|restart|status> [all|adapter|ui]"; }

pid_alive() {
    local pid="$1" state
    [[ "$pid" =~ ^[0-9]+$ ]] || return 1
    kill -0 "$pid" 2>/dev/null || return 1
    state="$(awk '{print $3}' "/proc/$pid/stat" 2>/dev/null || true)"
    [ "$state" != "Z" ]
}

proc_cmdline() { tr '\0' ' ' < "/proc/$1/cmdline" 2>/dev/null || true; }
proc_cwd() { readlink "/proc/$1/cwd" 2>/dev/null || true; }
proc_env_has() { tr '\0' '\n' < "/proc/$1/environ" 2>/dev/null | grep -Fxq -- "$2"; }

# Returns 0 only if pid is alive AND belongs to this bot-client directory and this component/port.
owns_process() {
    local comp="$1" pid="$2" cmd cwd
    pid_alive "$pid" || return 1
    cmd="$(proc_cmdline "$pid")"
    cwd="$(proc_cwd "$pid")"
    case "$comp" in
        adapter)
            [[ "$cmd" == *"adapter/server.mjs"* ]] || return 1
            if [[ "$cmd" == *"$CLIENT_DIR/adapter/server.mjs"* ]]; then
                :
            elif [ "$cwd" = "$CLIENT_DIR" ] || [ "$cwd" = "$CLIENT_DIR/adapter" ]; then
                :
            else
                return 1
            fi
            # The port recorded in the process environment at start must match this instance.
            proc_env_has "$pid" "BOT_ADAPTER_PORT=$ADAPTER_PORT" || return 1
            ;;
        ui)
            if [[ "$cmd" == *vite* ]]; then
                :
            elif [ -n "${BOT_UI_CMD:-}" ] && proc_env_has "$pid" "BOT_UI_PORT=$UI_PORT"; then
                :
            else
                return 1
            fi
            if [ "$cwd" != "$CLIENT_DIR" ] && [[ "$cmd" != *"$CLIENT_DIR/"* ]]; then
                return 1
            fi
            if [[ "$cmd" == *"--port $UI_PORT"* || "$cmd" == *"--port=$UI_PORT"* ]]; then
                :
            elif proc_env_has "$pid" "BOT_UI_PORT=$UI_PORT"; then
                :
            else
                return 1
            fi
            ;;
        *) return 1 ;;
    esac
    return 0
}

comp_pid_file() { if [ "$1" = adapter ]; then echo "$ADAPTER_PID_FILE"; else echo "$UI_PID_FILE"; fi; }
comp_log_file() { if [ "$1" = adapter ]; then echo "$ADAPTER_LOG_FILE"; else echo "$UI_LOG_FILE"; fi; }
comp_port() { if [ "$1" = adapter ]; then echo "$ADAPTER_PORT"; else echo "$UI_PORT"; fi; }

# Prints the verified running PID for a component; returns 1 if not running.
running_pid() {
    local comp="$1" pf pid
    pf="$(comp_pid_file "$comp")"
    [ -f "$pf" ] || return 1
    pid="$(tr -dc '0-9' < "$pf" 2>/dev/null || true)"
    if [ -n "$pid" ] && owns_process "$comp" "$pid"; then
        echo "$pid"
        return 0
    fi
    return 1
}

# Removes a stale PID file (dead PID, or PID reused by a foreign process) without killing anything.
clear_stale_pid_file() {
    local comp="$1" pf pid
    pf="$(comp_pid_file "$comp")"
    [ -f "$pf" ] || return 0
    if running_pid "$comp" >/dev/null; then return 0; fi
    pid="$(tr -dc '0-9' < "$pf" 2>/dev/null || true)"
    if [ -n "$pid" ] && pid_alive "$pid"; then
        log "$comp: ignoring stale PID file $pf (pid $pid is not this bot-client $comp on port $(comp_port "$comp")); not touching that process"
    fi
    rm -f "$pf"
}

http_code() { curl -s -o /dev/null -w '%{http_code}' --max-time 3 "$1" 2>/dev/null || echo 000; }
http_body() { curl -s --max-time 3 "$1" 2>/dev/null || true; }

pg_mode_requested() {
    [ "${PLAZA_USE_PG:-}" = "1" ] || [ -n "${BUILDER_INTERNAL_TOKEN:-}" ]
}

# health_summary <comp> -> prints text; returns 0 when healthy
health_summary() {
    local comp="$1" code body
    if [ "$comp" = adapter ]; then
        local url="http://127.0.0.1:${ADAPTER_PORT}/health"
        code="$(http_code "$url")"
        if [ "$code" != 200 ]; then echo "health=HTTP $code"; return 1; fi
        body="$(http_body "$url")"
        if [[ "$body" =~ \"pg_plaza\"[[:space:]]*:[[:space:]]*true ]]; then
            echo "health=HTTP 200 pg_plaza=true"
            return 0
        fi
        if pg_mode_requested; then
            echo "health=HTTP 200 pg_plaza=false (PG mode requested)"
            return 1
        fi
        echo "health=HTTP 200 pg_plaza=false"
        return 0
    fi
    code="$(http_code "http://127.0.0.1:${UI_PORT}/")"
    echo "health=HTTP $code"
    [ "$code" = 200 ]
}

port_in_use() {
    local port="$1"
    if command -v ss >/dev/null 2>&1; then
        ss -ltnH 2>/dev/null | awk '{print $4}' | grep -Eq "[:.]${port}$"
    else
        (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null
    fi
}

wait_ready() {
    local comp="$1" pid="$2" i=0 summary
    while [ "$i" -lt $((START_TIMEOUT * 2)) ]; do
        if ! pid_alive "$pid"; then
            err "$comp: process $pid exited during startup; see $(comp_log_file "$comp")"
            return 1
        fi
        if summary="$(health_summary "$comp")"; then
            log "$comp: ready (pid $pid, port $(comp_port "$comp"), $summary)"
            return 0
        fi
        sleep 0.5
        i=$((i + 1))
    done
    err "$comp: not ready after ${START_TIMEOUT}s (pid $pid); see $(comp_log_file "$comp")"
    return 1
}

start_comp() {
    local comp="$1" pid pf lf port
    pf="$(comp_pid_file "$comp")"; lf="$(comp_log_file "$comp")"; port="$(comp_port "$comp")"
    if pid="$(running_pid "$comp")"; then
        log "$comp: already running (pid $pid, port $port)"
        return 0
    fi
    clear_stale_pid_file "$comp"
    if port_in_use "$port"; then
        err "$comp: port $port is already in use by another process; refusing to start (no process was killed)"
        return 1
    fi
    mkdir -p "$(dirname "$pf")" "$(dirname "$lf")"
    cd "$CLIENT_DIR" || return 1
    if [ "$comp" = adapter ]; then
        BOT_ADAPTER_PORT="$ADAPTER_PORT" setsid nohup node adapter/server.mjs </dev/null >>"$lf" 2>&1 &
    elif [ -n "${BOT_UI_CMD:-}" ]; then
        BOT_UI_PORT="$UI_PORT" BOT_ADAPTER_URL="${BOT_ADAPTER_URL:-http://127.0.0.1:${ADAPTER_PORT}}" \
            setsid nohup bash -c "$BOT_UI_CMD" </dev/null >>"$lf" 2>&1 &
    elif [ "$UI_MODE" = preview ]; then
        if [ ! -d "$CLIENT_DIR/dist" ]; then
            err "ui: dist/ not found; run 'npm run build' first or use BOT_UI_MODE=dev"
            return 1
        fi
        BOT_UI_PORT="$UI_PORT" BOT_ADAPTER_URL="${BOT_ADAPTER_URL:-http://127.0.0.1:${ADAPTER_PORT}}" \
            setsid nohup node node_modules/vite/bin/vite.js preview --port "$UI_PORT" --strictPort --host "$UI_HOST" </dev/null >>"$lf" 2>&1 &
    else
        BOT_UI_PORT="$UI_PORT" BOT_ADAPTER_URL="${BOT_ADAPTER_URL:-http://127.0.0.1:${ADAPTER_PORT}}" \
            setsid nohup node node_modules/vite/bin/vite.js --port "$UI_PORT" --strictPort --bypass-lock --host "$UI_HOST" </dev/null >>"$lf" 2>&1 &
    fi
    pid=$!
    echo "$pid" > "$pf"
    log "$comp: started (pid $pid, port $port, log $lf)"
    if ! wait_ready "$comp" "$pid"; then
        stop_comp "$comp" >/dev/null 2>&1 || true
        return 1
    fi
    return 0
}

# Descendants of a pid, deepest first; used to stop only this instance's process tree.
descendants() {
    local parent="$1" child
    for child in $(pgrep -P "$parent" 2>/dev/null); do
        descendants "$child"
        echo "$child"
    done
}

stop_comp() {
    local comp="$1" pid pf kids p i=0 any
    pf="$(comp_pid_file "$comp")"
    if ! pid="$(running_pid "$comp")"; then
        clear_stale_pid_file "$comp"
        log "$comp: not running"
        return 0
    fi
    kids="$(descendants "$pid" | tr '\n' ' ')"
    if ! owns_process "$comp" "$pid"; then
        err "$comp: pid $pid no longer matches this instance; not signalling"
        return 1
    fi
    kill -TERM "$pid" 2>/dev/null || true
    for p in $kids; do kill -TERM "$p" 2>/dev/null || true; done
    while [ "$i" -lt $((STOP_TIMEOUT * 2)) ]; do
        any=0
        pid_alive "$pid" && any=1
        for p in $kids; do pid_alive "$p" && any=1; done
        [ "$any" = 0 ] && break
        sleep 0.5
        i=$((i + 1))
    done
    if pid_alive "$pid" && owns_process "$comp" "$pid"; then
        log "$comp: pid $pid still alive after ${STOP_TIMEOUT}s, sending KILL"
        kill -KILL "$pid" 2>/dev/null || true
    fi
    for p in $kids; do
        if pid_alive "$p"; then kill -KILL "$p" 2>/dev/null || true; fi
    done
    rm -f "$pf"
    log "$comp: stopped (pid $pid)"
    return 0
}

status_comp() {
    local comp="$1" pid summary
    if pid="$(running_pid "$comp")"; then
        if summary="$(health_summary "$comp")"; then
            log "$comp: running pid=$pid port=$(comp_port "$comp") $summary"
            return 0
        fi
        log "$comp: running pid=$pid port=$(comp_port "$comp") $summary (unhealthy)"
        return 1
    fi
    log "$comp: stopped port=$(comp_port "$comp")"
    return 1
}

ACTION="${1:-}"
TARGET="${2:-${BOT_CLIENT_MODE:-all}}"
case "$ACTION" in
    start|stop|restart|status) ;;
    -h|--help|help) usage; exit 0 ;;
    *) usage; exit 2 ;;
esac
case "$TARGET" in
    all) COMPS="adapter ui" ;;
    adapter|ui) COMPS="$TARGET" ;;
    *) err "unknown target '$TARGET' (expected all|adapter|ui)"; exit 2 ;;
esac

# Validate required explicit ports and upstream URLs before any process action.
for c in $COMPS; do
    if [ "$c" = "adapter" ]; then
        if [ -z "$ADAPTER_PORT" ] || ! [[ "$ADAPTER_PORT" =~ ^[0-9]+$ ]]; then
            err "BOT_ADAPTER_PORT must be set explicitly (via env or ENV_FILE); refusing to fall back to default live port."
            usage
            exit 2
        fi
        if [ "$ACTION" = "start" ] || [ "$ACTION" = "restart" ]; then
            if [ -z "${JAVA_BASE:-}" ] || ! [[ "${JAVA_BASE}" =~ ^https?:// ]]; then
                err "JAVA_BASE must be set explicitly to an http(s) URL before starting adapter."
                exit 2
            fi
        fi
    fi
    if [ "$c" = "ui" ]; then
        if [ -z "$UI_PORT" ] || ! [[ "$UI_PORT" =~ ^[0-9]+$ ]]; then
            err "BOT_UI_PORT must be set explicitly (via env or ENV_FILE); refusing to fall back to default live port."
            usage
            exit 2
        fi
        if { [ "$ACTION" = "start" ] || [ "$ACTION" = "restart" ]; } && [ "$UI_MODE" = "dev" ]; then
            if [ -z "${JAVA_BASE:-}" ] || ! [[ "${JAVA_BASE}" =~ ^https?:// ]]; then
                err "JAVA_BASE must be set explicitly to an http(s) URL before starting UI dev server."
                exit 2
            fi
        fi
    fi
done

rc=0
case "$ACTION" in
    start)
        for c in $COMPS; do start_comp "$c" || rc=1; done
        ;;
    stop)
        for c in $(echo "$COMPS" | tr ' ' '\n' | sort -r); do stop_comp "$c" || rc=1; done
        ;;
    restart)
        for c in $(echo "$COMPS" | tr ' ' '\n' | sort -r); do stop_comp "$c" || rc=1; done
        for c in $COMPS; do start_comp "$c" || rc=1; done
        ;;
    status)
        for c in $COMPS; do status_comp "$c" || rc=1; done
        ;;
esac
exit "$rc"
