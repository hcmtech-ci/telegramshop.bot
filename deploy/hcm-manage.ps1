# HCM Windows service management. Run protected actions in an elevated console.
param([string]$Action = '')
$ErrorActionPreference='Stop'
$service='HCMManager'
function Get-HcmVersion {
 $s=Get-CimInstance Win32_Service -Filter "Name='HCMManager'"
 if (!$s -or $s.PathName -notmatch '^"([^"]+\\hcm\.exe)" windows-service$') { throw 'HCM service path unavailable' }
 $v=& $Matches[1] --version
 if ($LASTEXITCODE -ne 0 -or $v -notmatch '^v[0-9]+\.[0-9]+\.[0-9]+_hcm$') { throw 'Version unavailable' }
 return $v.Trim()
}
function Invoke-Hcm([string]$cmd) {
 switch ($cmd) {
  'version' { Get-HcmVersion }
  'status' {
   Get-HcmVersion
   $s=Get-Service -Name $service
   Write-Host "Admin service: $($s.Status)" -ForegroundColor Cyan
   Write-Host 'Telegram polling: in-process; verify in the authorized console.' -ForegroundColor Yellow
   Write-Host 'Update worker: unavailable on Windows.' -ForegroundColor Yellow
  }
  'start' { Start-Service $service; Get-Service $service }
  'stop' { if ((Read-Host 'Type CONFIRM to stop HCM') -eq 'CONFIRM') { Stop-Service $service; Get-Service $service } }
  'restart' { if ((Read-Host 'Type CONFIRM to restart HCM') -eq 'CONFIRM') { Restart-Service $service; Get-Service $service } }
  'logs' {
   Get-WinEvent -FilterHashtable @{LogName='System'; ProviderName='Service Control Manager'} -MaxEvents 200 -ErrorAction SilentlyContinue |
    Where-Object { $_.Message -match 'HCMManager|HCM Manager' } |
    Select-Object TimeCreated,Id,LevelDisplayName
   Write-Host 'Event summaries only; inspect protected diagnostics separately.'
  }
  'info' { Get-HcmVersion; Get-Service $service; Get-CimInstance Win32_OperatingSystem | Select-Object Caption,Version,OSArchitecture }
  'uninstall' {
   if ((Read-Host 'Type UNINSTALL to remove the HCM service, keeping all data') -ne 'UNINSTALL') { return }
   Stop-Service $service -ErrorAction SilentlyContinue
   & sc.exe delete $service | Out-Null
   if ($LASTEXITCODE -ne 0) { throw 'Service removal failed' }
   Write-Host 'Service removed. Program files, configuration, databases and backups retained.' -ForegroundColor Green
  }
  'help' { Write-Host 'hcm version|status|start|stop|restart|logs|info|uninstall|help' }
  default { throw 'Unsupported on Windows. Use the authorized Web console or the Windows offline recovery guide.' }
 }
}
try {
 if (!$Action) {
  while ($true) {
   Invoke-Hcm 'status'
   Write-Host '1 Start  2 Stop  3 Restart  4 Status  5 Logs  6 Information  0 Exit'
   $choice=Read-Host 'Select an option'
   $map=@{'1'='start';'2'='stop';'3'='restart';'4'='status';'5'='logs';'6'='info'}
   if ($choice -eq '0') { break }
   if ($map.ContainsKey($choice)) { try { Invoke-Hcm $map[$choice] } catch { Write-Host 'Operation failed or requires elevation.' -ForegroundColor Red } }
  }
 } else { Invoke-Hcm $Action }
} catch { Write-Error $_.Exception.Message; exit 1 }
