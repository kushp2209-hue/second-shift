# Second Shift

Close the lid. Your AI agents keep working.

Second Shift keeps your laptop awake with the lid shut while Claude Code, Codex and other AI agents are busy, then lets it sleep again when they finish. It's free, with no account. It runs on macOS 13+, Windows 10/11 and Linux (beta).

**Install**

Mac or Linux (Terminal):

```sh
curl -fsSL https://kushp2209-hue.github.io/second-shift/install.sh | sh
```

Windows (PowerShell):

```powershell
irm https://kushp2209-hue.github.io/second-shift/install.ps1 | iex
```

Website and guide: https://kushp2209-hue.github.io/second-shift/

## What it does

- Stays awake only while an agent works. It knows through Claude Code hooks, by watching for busy agent programs, or when you start a command with `secondshift run --`.
- Has safety limits: on battery it lets the laptop sleep at 25%, it stops when a Mac runs hot, a session lasts at most 8 hours, and a watchdog puts your sleep settings back if the app crashes.
- Can send optional phone notifications (via ntfy) when agents finish or Claude needs you.
- Can optionally stay awake while Claude waits for your answer, so you can reply from your phone.

## Repository layout

| Path | What |
|---|---|
| `app/` | The Go app (menu bar / tray, CLI, engine). See `app/README.md`. |
| `site/` | The website (static HTML). `site/build.sh` fills in links when it's published. |
| `install.sh`, `install.ps1` | One-line installers. They download the latest release. |
| `.github/workflows/` | Tests on macOS/Windows/Linux, release builds on `v*` tags, and the website on GitHub Pages. |
| `docs/` | Test plan and release notes. |

## License

MIT
