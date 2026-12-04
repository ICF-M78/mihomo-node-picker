@echo off
set "MIHOMO_PICKER_LAUNCH_DIR=%~dp0"
powershell.exe -NoProfile -Command "$s = New-Object System.Diagnostics.ProcessStartInfo; $s.FileName = Join-Path $env:MIHOMO_PICKER_LAUNCH_DIR 'mihomo-node-picker.exe'; $s.WorkingDirectory = $env:MIHOMO_PICKER_LAUNCH_DIR; $s.Arguments = '-config ' + [char]34 + (Join-Path $env:MIHOMO_PICKER_LAUNCH_DIR 'config.yaml') + [char]34 + ' -wait-ready'; $s.UseShellExecute = $true; $s.WindowStyle = 'Hidden'; $p = [System.Diagnostics.Process]::Start($s); $p.Dispose()"
