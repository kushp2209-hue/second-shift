Second Shift for Windows
========================

Keeps your laptop awake with the lid closed while AI agents work, then lets
it sleep again when they stop.

1. Move this "Second Shift" folder somewhere permanent, for example
   C:\Users\<you>\AppData\Local\Programs\Second Shift
   (the Claude Code hooks point at this location).
2. Double-click "Second Shift.exe". If Windows SmartScreen says it protected
   your PC, click "More info" then "Run anyway" (the app isn't code-signed yet).
3. Find the moon icon in the notification area (click the ^ arrow next to the
   clock if it's hidden). Right-click or click it for the menu.
4. Optional: tick "Claude Code integration" in the menu so Second Shift knows
   exactly when Claude Code is working.

From a terminal you can also run:
  secondshift run -- codex        keep awake while a command runs
  secondshift status              what it is doing and why
  secondshift restore             put the normal lid setting back now

Full guide: https://secondshift.app/guide.html
