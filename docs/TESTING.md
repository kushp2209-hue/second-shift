# Second Shift: what was tested, and what still needs a real Mac and PC

## Tested here (Linux, 2026-12-07)

- `go test -race ./...`: 50+ tests, all passing. `go vet` passes for Linux, Windows and macOS (no cgo).
  - Policy: battery floor and hysteresis, heat stop and cooldown, 8-hour limit and reset, grace period, timer, Off mode.
  - Holds: expiry, renewal, release, junk files, unsafe IDs.
  - Claude Code hooks: every event type, background tasks on Stop, "stay awake while Claude waits", installing/removing in a settings file that has other people's hooks (kept intact), bad JSON refused.
  - Engine against a fake OS: engage/restore, user's own previous setting kept, stale state recovered, drift re-applied, setup-needed, engage failure, low battery, heat, display-off once per lid close.
  - Phone notifications: setup page with QR code, test message, "finished" only after 2+ minutes and only with the lid closed, no "finished" right after Claude asked a question, battery stop message, stale events dropped, nothing sent when off, exact ntfy wire format against a local HTTP server, and end to end (real binary: Claude hook -> daemon -> HTTP POST).
  - End to end with the real binary: hooks drive sleep on/off, SIGTERM restores, **SIGKILL -> watchdog restores**, restart after "power cut" restores, `run` wrapper, process watching, single instance, `status`, `hooks install/remove`.
  - Linux backend against a fake `systemd-inhibit`: apply, restore, refusal, cleanup of a leftover inhibitor from another process.
- `install.sh` run for real on Linux against a local copy of the release files: fresh install (app, desktop entry, `~/.local/bin` link, Claude Code hooks written) and update over a running copy (old app and watchdog replaced; a running `secondshift run` job left alone).
- The site build (`site/build.sh`) fills in the repo, site address and installer download address; the pages were rendered in Chromium at desktop and phone widths.
- Windows amd64/arm64 and Linux amd64/arm64 builds compile.
- Two independent reviews. The second one's findings (installer placeholder bug, phone sends blocking the menu, misleading "finished" message, CI smoke test not running, wording on the site) are fixed.

## Will be tested automatically once the code is on GitHub

- Tests on real macOS, Windows and Linux runners (`.github/workflows/ci.yml`).
- A real-pmset smoke test on a GitHub Mac: a hook switches lid-closed sleep off, Stop puts it back, and after `kill -9` the watchdog puts it back (`app/scripts/ci-mac-smoke.sh`).
- The universal Mac build with the menu bar code (cgo) compiles in the release workflow.

## Not verified (needs real hardware)

These are the claims the site makes that only a real machine can confirm. Please run through them before publishing.

### Mac (ideally one Apple Silicon on macOS 15 or 26, plus one Intel if available)
1. The one-line install works: `curl -fsSL <site>/install.sh | sh`. A moon shows in the menu bar, no Gatekeeper warning appears, and the installer says "Connected to Claude Code".
2. The installer's password prompt (or "Finish setup") shows the macOS password dialog; afterwards `sudo -n /usr/bin/pmset -a disablesleep 1` works without a password and `cat /etc/sudoers.d/second-shift` shows the rule.
3. **The key test:** on battery, no external display, start `secondshift run -- sh -c 'while true; do date >> ~/ss-test.txt; sleep 30; done'`, close the lid for 15 minutes. The file should have a line every 30 s. (Sources conflict on whether `disablesleep` alone is enough on Apple Silicon. The kernel source says yes; one blog says no.)
4. While the lid is closed, network still works (add `curl -sI https://example.com >> ~/ss-test.txt` to the loop).
5. The screen goes dark under the lid.
6. Stop the loop: about 2 minutes later `pmset -g` shows SleepDisabled 0 (or no line) and closing the lid sleeps the Mac.
7. Claude Code: tick "Claude Code integration", restart Claude Code, give it a task, close the lid; check the activity log afterwards.
8. Force-quit Second Shift in Activity Monitor while it's keeping the Mac awake: within ~10 s the log says the watchdog restored sleep.
9. Battery floor: set `batteryFloorPercent` to a value just under the current charge and unplug.
10. Opening the app from the .dmg (not Applications) shows "Move Second Shift to your Applications folder" and does not install hooks or the login item.
11. Phone notifications: tick them, scan the QR code with the ntfy app, get the test message. Close the lid during a Claude task and get "Agents finished" afterwards.
12. Stay awake while Claude waits: tick it, use Claude Code Remote Control from your phone with the lid closed, and check a reply sent 10 minutes later still reaches the Mac.

### Windows (one Intel/AMD laptop, ideally also a Modern Standby one)
1. `irm <site>/install.ps1 | iex` installs without a SmartScreen prompt and the tray icon appears. (If GitHub Pages serves the .ps1 file in a way PowerShell won't run, host the site on Cloudflare Pages, whose `_headers` file sets it to plain text.)
2. Changing the lid action works **without admin**: while awake, Control Panel › Power Options › "Choose what closing the lid does" shows "Do nothing" for both; afterwards your old values are back.
3. Lid closed on battery for 15 minutes with the same logging loop (`secondshift.exe run -- powershell -c "while(1){Get-Date >> $env:USERPROFILE\ss-test.txt; sleep 30}"`).
4. On a Modern Standby laptop (`powercfg /a` lists "Standby (S0 Low Power Idle)"), repeat 3: confirm it doesn't drop into standby after the display timeout.
5. `powercfg /requests` shows "Second Shift: AI agent working" under SYSTEM while awake.
6. Switching power plans while awake: the old plan's lid setting is restored and the new plan gets "Do nothing".
7. End the process in Task Manager: the watchdog restores the lid setting.
