#!/bin/bash
# Real-Mac smoke test, run by CI on a GitHub macOS runner (which has
# passwordless sudo, standing in for the sudoers rule). It checks the real
# pmset path end to end: a Claude Code hook switches lid-closed sleep off,
# and normal sleep comes back when Claude stops or the app is killed.
# It can't close a lid; that part needs a person.
set -euo pipefail
BIN="$1"
export SECONDSHIFT_HOME="$(mktemp -d)" SECONDSHIFT_TICK_MS=300
echo '{"graceSeconds":0,"watchProcesses":false}' > "$SECONDSHIFT_HOME/settings.json"
touch "$SECONDSHIFT_HOME/.first-run-done"

sleep_disabled() { pmset -g | awk '/SleepDisabled/ {print $2}'; }
wait_for() { for _ in $(seq 1 40); do [[ "$(sleep_disabled)" == "$1" ]] && return 0; sleep 0.25; done
             echo "FAIL: SleepDisabled never became $1 ($2)"; pmset -g; cat "$SECONDSHIFT_HOME/activity.log"; exit 1; }

echo "Before: SleepDisabled=$(sleep_disabled)"
"$BIN" daemon & APP=$!
sleep 1
echo '{"hook_event_name":"UserPromptSubmit","session_id":"ci"}' | "$BIN" claude-hook
wait_for 1 "hook started work"
echo "OK: lid-closed sleep switched off"
echo '{"hook_event_name":"Stop","session_id":"ci"}' | "$BIN" claude-hook
wait_for 0 "Stop hook"
echo "OK: normal sleep restored after Stop"

echo '{"hook_event_name":"UserPromptSubmit","session_id":"ci2"}' | "$BIN" claude-hook
wait_for 1 "second prompt"
kill -9 $APP
for _ in $(seq 1 60); do [[ "$(sleep_disabled)" == "0" ]] && break; sleep 0.5; done
[[ "$(sleep_disabled)" == "0" ]] || { echo "FAIL: watchdog did not restore"; cat "$SECONDSHIFT_HOME/activity.log"; exit 1; }
echo "OK: watchdog restored sleep after the app was killed"
"$BIN" status || true
cat "$SECONDSHIFT_HOME/activity.log"
