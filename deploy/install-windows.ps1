#Requires -RunAsAdministrator
param(
 [Parameter(Mandatory=$true)][string]$Package,
 [Parameter(Mandatory=$true)][ValidatePattern('^[A-Fa-f0-9]{64}$')][string]$TrustedKeySha256
)
$ErrorActionPreference = 'Stop'
$packagePath = (Resolve-Path -LiteralPath $Package).Path
function Get-VerifiedPackageFile([string]$Name) {
 $item = Get-Item -LiteralPath (Join-Path $packagePath $Name)
 if ($item.PSIsContainer -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'Invalid package file' }
 return $item.FullName
}
$key = Get-VerifiedPackageFile 'release-public.pem'
if ((Get-FileHash -Algorithm SHA256 -LiteralPath $key).Hash -ne $TrustedKeySha256) { throw 'Key fingerprint mismatch' }
& openssl pkeyutl -verify -pubin -inkey $key -rawin -in (Get-VerifiedPackageFile 'manifest.json') -sigfile (Get-VerifiedPackageFile 'manifest.sig')
if ($LASTEXITCODE -ne 0) { throw 'Manifest signature failed' }
$manifest = Get-Content -Raw -Encoding UTF8 -LiteralPath (Get-VerifiedPackageFile 'manifest.json') | ConvertFrom-Json
if ($manifest.platform -ne 'windows') { throw 'Windows distribution required' }
if ($manifest.version -notmatch '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)_hcm$') { throw 'Invalid version' }
$arch = [Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant()
if ($arch -eq 'x64') { $arch = 'amd64' }
if ($manifest.arch -ne $arch) { throw 'Architecture mismatch' }
$binary = Get-VerifiedPackageFile 'hcm'
if ((Get-FileHash -Algorithm SHA256 -LiteralPath $binary).Hash -ne $manifest.files.hcm) { throw 'Binary checksum mismatch' }
foreach ($name in @('hcm-manage.ps1','hcm.cmd','CLI.md')) {
 $asset=Get-VerifiedPackageFile $name
 if ((Get-FileHash -Algorithm SHA256 -LiteralPath $asset).Hash -ne $manifest.files.$name) { throw 'CLI asset checksum mismatch' }
}
if (Get-Command hcm -ErrorAction SilentlyContinue) { throw 'An hcm command already exists; inspect it before installing' }
$install = Join-Path $env:ProgramFiles 'HCM Manager'
$data = Join-Path $env:ProgramData 'HCMManager'
if ((Get-Service -Name HCMManager -ErrorAction SilentlyContinue) -or (Test-Path -LiteralPath $install) -or (Test-Path -LiteralPath $data)) {
 throw 'Existing installation detected; use the reviewed update procedure'
}
New-Item -ItemType Directory -Path $install,$data | Out-Null
& icacls $data /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' | Out-Null
if ($LASTEXITCODE -ne 0) { throw 'Unable to protect data directory' }
$versionDir = Join-Path $install $manifest.version
New-Item -ItemType Directory -Path $versionDir | Out-Null
$exe = Join-Path $versionDir 'hcm.exe'
Copy-Item -LiteralPath $binary -Destination $exe
if ((Get-FileHash -Algorithm SHA256 -LiteralPath $exe).Hash -ne $manifest.files.hcm) { throw 'Copied binary checksum mismatch' }
if ((& $exe --version).Trim() -ne $manifest.version -or $LASTEXITCODE -ne 0) { throw 'Binary identity mismatch' }
$bin=Join-Path $install 'bin'
New-Item -ItemType Directory -Path $bin | Out-Null
foreach ($name in @('hcm-manage.ps1','hcm.cmd','CLI.md')) {
 Copy-Item -LiteralPath (Get-VerifiedPackageFile $name) -Destination (Join-Path $bin $name)
}
New-Service -Name HCMManager -DisplayName 'HCM Manager' -BinaryPathName ('"' + $exe + '" windows-service') -StartupType Manual | Out-Null
& sc.exe config HCMManager obj= 'NT SERVICE\HCMManager' password= '' | Out-Null
if ($LASTEXITCODE -ne 0) { throw 'Service identity configuration failed; service remains stopped' }
& icacls $data /grant 'NT SERVICE\HCMManager:(OI)(CI)RX' | Out-Null
if ($LASTEXITCODE -ne 0) { throw 'Data permissions failed; service remains stopped' }
 $database = Join-Path $data 'database'
 New-Item -ItemType Directory -Path $database | Out-Null
 & icacls $database /grant 'NT SERVICE\HCMManager:(OI)(CI)M' | Out-Null
 if ($LASTEXITCODE -ne 0) { throw 'Database permissions failed; service remains stopped' }
$machinePath=[Environment]::GetEnvironmentVariable('Path','Machine')
if (($machinePath -split ';') -notcontains $bin) {
 [Environment]::SetEnvironmentVariable('Path',($machinePath.TrimEnd(';')+';'+$bin),'Machine')
}
Write-Output 'Open a new terminal to use hcm.'
Write-Output 'Service installed and stopped. Prepare protected service.env and initialize the database before starting.'
