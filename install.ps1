# Second Shift installer for Windows.
#   irm https://<site>/install.ps1 | iex
# Downloads the latest release from GitHub, installs it for this user (no
# admin needed), connects Claude Code if you use it, and starts the app.
# Runs in its own scope so nothing leaks into your PowerShell session.
& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'

    $Repo = if ($env:SECONDSHIFT_REPO) { $env:SECONDSHIFT_REPO } else { '__REPO__' }
    if ($Repo -eq ('__' + 'REPO__')) { throw 'This copy of install.ps1 has no download address. Use the command on the website.' }
    $Base = "https://github.com/$Repo/releases/latest/download"

    $Arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64' -or $env:PROCESSOR_ARCHITEW6432 -eq 'ARM64') { 'arm64' } else { 'amd64' }
    $Dest = Join-Path $env:LOCALAPPDATA 'Programs\Second Shift'
    $Cli = Join-Path $Dest 'secondshift.exe'
    $Gui = Join-Path $Dest 'Second Shift.exe'

    # Runs a console command hidden and returns its exit code. (Redirecting a
    # native command's stderr can throw in Windows PowerShell 5.1.)
    function Invoke-Quiet([string]$Exe, [string[]]$Arguments) {
        try { (Start-Process -FilePath $Exe -ArgumentList $Arguments -Wait -PassThru -WindowStyle Hidden).ExitCode } catch { 1 }
    }

    $Tmp = Join-Path ([IO.Path]::GetTempPath()) ("secondshift-" + [guid]::NewGuid())
    New-Item -ItemType Directory -Path $Tmp | Out-Null
    try {
        Write-Host "Downloading Second Shift for Windows ($Arch)..."
        [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
        $Zip = Join-Path $Tmp 'app.zip'
        Invoke-WebRequest -UseBasicParsing -Uri "$Base/second-shift-windows-$Arch.zip" -OutFile $Zip
        Expand-Archive -Path $Zip -DestinationPath $Tmp -Force
        $Src = Join-Path $Tmp 'Second Shift'
        if (-not (Test-Path (Join-Path $Src 'secondshift.exe'))) { throw 'The download looks damaged.' }

        # Stop a running copy first and let it put the lid setting back.
        # The tray app, plus its watchdog; leave `secondshift run` jobs alone.
        Get-Process -Name 'Second Shift' -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
        Get-CimInstance Win32_Process -Filter "Name = 'secondshift.exe'" -ErrorAction SilentlyContinue |
            Where-Object { $_.CommandLine -match '\swatchdog(\s|$)' } |
            ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }
        Start-Sleep -Seconds 1
        if (Test-Path $Cli) { [void](Invoke-Quiet $Cli @('restore')) }

        New-Item -ItemType Directory -Path $Dest -Force | Out-Null
        Copy-Item -Path (Join-Path $Src '*') -Destination $Dest -Recurse -Force
        Get-ChildItem -Path $Dest -Recurse | Unblock-File -ErrorAction SilentlyContinue

        # Start Menu shortcut.
        $Programs = [Environment]::GetFolderPath('Programs')
        $Shell = New-Object -ComObject WScript.Shell
        $Link = $Shell.CreateShortcut((Join-Path $Programs 'Second Shift.lnk'))
        $Link.TargetPath = $Gui
        $Link.WorkingDirectory = $Dest
        $Link.Description = 'Keeps your laptop working with the lid closed while AI agents run'
        $Link.Save()

        # Connect Claude Code if it is set up on this computer.
        $ClaudeDir = if ($env:CLAUDE_CONFIG_DIR) { $env:CLAUDE_CONFIG_DIR } else { Join-Path $env:USERPROFILE '.claude' }
        if (Test-Path $ClaudeDir) {
            if ((Invoke-Quiet $Cli @('hooks', 'install')) -eq 0) { Write-Host 'Connected to Claude Code.' }
            else { Write-Host 'Could not connect to Claude Code automatically. You can do it from the tray menu later.' }
        }

        Start-Process -FilePath $Gui -WorkingDirectory $Dest
        Write-Host ''
        Write-Host 'Done. Second Shift is in your system tray (you may need to click the ^ arrow to see it).'
    }
    finally {
        Remove-Item -Recurse -Force $Tmp -ErrorAction SilentlyContinue
    }
}
