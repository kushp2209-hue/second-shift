# Second Shift (app source)

Keeps a laptop awake with the lid closed while AI agents work, then restores
normal sleep. One Go codebase builds the macOS menu bar app and the Windows
tray app.

## Layout

| Path | What |
|---|---|
| `cmd/secondshift/` | Entry point: menu app, `daemon`, and the CLI (`run`, `hold`, `claude-hook`, `hooks`, `setup`, `restore`, `uninstall`, `status`, internal `watchdog`). End-to-end tests live here. |
| `internal/core/` | Platform-free logic: settings, holds (self-expiring leases), the policy (battery floor, heat stop, time limit, grace), Claude Code hook handling and installer, process matching and CPU tracking. |
| `internal/engine/` | The 5-second loop, the state file (written before any OS change), restore on start/quit, drift re-apply, the watchdog process, the activity log. |
| `internal/platform/` | The only code that touches the OS. `darwin.go` (pmset + sudoers rule), `windows.go` (powrprof lid action + power request), `linux.go` (dev only), `fake.go` (tests). |
| `internal/ui/` | Menu via fyne.io/systray. |
| `assets/`, `packaging/`, `winres/` | Icons, Info.plist, Windows readme, optional exe resources. |
| `scripts/build-mac.sh` | Universal .app, zip and dmg; optional Developer ID signing and notarization. Run on a Mac. |
| `scripts/build-windows.sh` | Windows zips (amd64, arm64). Runs on Mac or Linux. |
| `scripts/build-linux.sh` | Linux tarballs (amd64, arm64, beta). Runs anywhere. |
| `scripts/ci-mac-smoke.sh` | Real-pmset smoke test run by CI on a GitHub Mac. |
| `../install.sh`, `../install.ps1` | One-line installers (download the latest GitHub release). |
| `../.github/workflows/` | Tests on all three OSes, release builds on a `v*` tag, and the website on GitHub Pages. |
| `tools/render-icons.mjs` | Re-renders PNG icons from the SVGs (needs Playwright). |

## How it keeps the laptop awake

- **macOS:** `pmset -a disablesleep 1` (the kernel's SleepDisabled switch is the
  only thing that stops lid-close sleep without an external display; `caffeinate`
  and IOPMAssertions don't). Needs root, so setup installs
  `/etc/sudoers.d/second-shift` allowing exactly `pmset -a disablesleep 1` and `0`.
- **Windows:** the active power plan's lid close action (SUB_BUTTONS/LIDACTION)
  is set to 0 (do nothing) for AC and DC, and a `PowerRequestSystemRequired`
  request blocks idle sleep. No admin needed. Group Policy overrides are detected.

Every change is recorded in `engaged.json` with the previous values **before**
it is made. It is undone when work stops, on quit/SIGTERM, by the watchdog if
the app dies or hangs, and on the next launch after a power cut.

## Develop

```sh
go test ./...                 # unit + end-to-end (uses a fake OS backend)
go test -race ./...
GOOS=windows go vet ./...
GOOS=darwin CGO_ENABLED=0 go vet ./...   # darwin cgo parts need a Mac to compile
```

Run against the fake backend on any OS:

```sh
SECONDSHIFT_HOME=/tmp/ss SECONDSHIFT_FAKE_OS=/tmp/ss/fake-os.json go run ./cmd/secondshift daemon
```

## Build

```sh
./scripts/build-mac.sh            # on a Mac; see the header for signing/notarizing
./scripts/build-windows.sh        # anywhere
```

Links (site, guide, Stripe) are in `internal/brand/brand.go`.

## Known limits

- Windows has no thermal stop (no standard API for apps); battery floor and time limit only.
- On Windows, process watching sees exe names only, so npm-installed agents
  (`node.exe`) are not told apart. Use the Claude Code hooks or `secondshift run`.
- Interrupting Claude with Esc fires no hook; the hold lapses after `hookHoldMinutes` (20).
- macOS 27 reportedly stops printing SleepDisabled in `pmset -g`; then a
  pre-existing user setting of 1 can't be detected and is restored as 0.
- The fyne systray library treats a cancelled Windows shutdown as quit; the app
  restores sleep and exits (it starts again at next login).

## Releasing

Push a tag such as `v0.2.0`. The release workflow builds every download, fills the repository into the installers and publishes a GitHub release. Optional repository variables: `SITE_URL`, `STRIPE_PAYMENT_LINK`.
