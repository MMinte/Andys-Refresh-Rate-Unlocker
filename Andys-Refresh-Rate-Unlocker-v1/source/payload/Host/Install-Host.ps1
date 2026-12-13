[CmdletBinding()]
param([string]$OriginalFolder,[string]$Destination,[string]$PayloadFolder=$PSScriptRoot,[switch]$Confirmed)
$ErrorActionPreference='Stop'
$validator=Join-Path $PSScriptRoot '..\Verify-Payload.ps1'
if(!(Test-Path -LiteralPath $validator)){$validator=Join-Path $PSScriptRoot '..\..\Verify-Payload.ps1'}
if(!(Test-Path -LiteralPath $validator)){throw 'Missing release verification script.'}
& $validator -PayloadFolder $PayloadFolder -Kind Host
$guest=Join-Path (Split-Path $PayloadFolder -Parent) Guest
& $validator -PayloadFolder $guest -Kind Guest
$gm=Get-Content -LiteralPath (Join-Path $guest manifest.json) -Raw | ConvertFrom-Json
if(!(Test-Path -LiteralPath (Join-Path $OriginalFolder "resources\drivers\devcon.exe")) -and !(Test-Path -LiteralPath (Join-Path $OriginalFolder "drivers\devcon.exe"))){throw "Original AppSandbox driver provisioning helper devcon.exe was not found."}

$m=Get-Content -LiteralPath "$PayloadFolder\manifest.json" -Raw | ConvertFrom-Json
function Assert-Payload {foreach($f in $m.sha256.PSObject.Properties){if((Get-FileHash -LiteralPath (Join-Path $PayloadFolder $f.Name)).Hash -ne $f.Value){throw "SHA256 mismatch: $($f.Name)"}}}
Assert-Payload
if(Get-Process AppSandbox -ErrorAction SilentlyContinue){throw 'Gracefully shut down all VMs and exit AppSandbox before continuing.'}
if(!$OriginalFolder){
 Add-Type -AssemblyName System.Windows.Forms
 $picker=New-Object System.Windows.Forms.FolderBrowserDialog
 $picker.Description='Select the original AppSandbox 0.1.15 Windows x64 release folder'
 if($picker.ShowDialog() -ne [System.Windows.Forms.DialogResult]::OK){return}
 $OriginalFolder=$picker.SelectedPath
}
$OriginalFolder=(Resolve-Path -LiteralPath $OriginalFolder).Path
foreach($f in @('AppSandbox.exe','appsandbox_core.dll','drivers','resources','web')){if(!(Test-Path -LiteralPath (Join-Path $OriginalFolder $f))){throw "Not a complete AppSandbox installation: missing $f"}}
$v=(Get-Item -LiteralPath (Join-Path $OriginalFolder 'AppSandbox.exe')).VersionInfo
if($v.FileMajorPart -ne 0 -or $v.FileMinorPart -ne 1 -or $v.FileBuildPart -ne 15){throw "Unsupported version: $($v.FileVersion)"}
if(!$Destination){$Destination=Join-Path (Split-Path $OriginalFolder -Parent) ('AppSandbox-Andy-'+$m.maxHz+'Hz')}
$Destination=[IO.Path]::GetFullPath($Destination)
if(Test-Path -LiteralPath $Destination){throw 'Destination exists; choose a new folder, or move the previous clone first.'}
if($Destination.StartsWith($OriginalFolder.TrimEnd('\')+'\',[StringComparison]::OrdinalIgnoreCase)){throw 'Destination must not be inside the original installation.'}
Write-Host "Copy original: $OriginalFolder`nCreate patched copy: $Destination`nCeiling: $($m.maxHz) Hz" -ForegroundColor Cyan
if(!$Confirmed -and (Read-Host 'Type YES to create the patched copy') -cne 'YES'){return}
Copy-Item -LiteralPath $OriginalFolder -Destination $Destination -Recurse
foreach($f in $m.sha256.PSObject.Properties){Copy-Item -LiteralPath (Join-Path $PayloadFolder $f.Name) -Destination (Join-Path $Destination $f.Name) -Force; if((Get-FileHash -LiteralPath (Join-Path $Destination $f.Name)).Hash -ne $f.Value){throw "Deployment hash mismatch: $($f.Name)"}}
# AppSandbox's disk_util.c searches resources\drivers first, then drivers.
# Keep all other driver packages intact, including SHM, VAD and devcon.
$driverDirs=@('resources\drivers','drivers')
$devcon=@($driverDirs | ForEach-Object {Join-Path $Destination ($_+'\devcon.exe')} | Where-Object {Test-Path -LiteralPath $_}) | Select-Object -First 1
if(!$devcon){throw 'Missing devcon in cloned installation.'}
foreach($rel in $driverDirs){
 $dd=Join-Path $Destination $rel
 New-Item -ItemType Directory -Force -Path $dd | Out-Null
 if(!(Test-Path -LiteralPath (Join-Path $dd devcon.exe))){Copy-Item -LiteralPath $devcon -Destination (Join-Path $dd devcon.exe)}
 foreach($f in $gm.sha256.PSObject.Properties){
  $name=if($f.Name -eq 'AppSandbox240Hz.cer'){'AppSandboxVDD.cer'}else{$f.Name}
  $target=Join-Path $dd $name
  Copy-Item -LiteralPath (Join-Path $guest $f.Name) -Destination $target -Force
  if((Get-FileHash -LiteralPath $target).Hash -ne $f.Value){throw "Provisioning payload mismatch: $name"}
 }
}
Write-Host 'Host ready. Patched VDD staged for new Windows VM provisioning. Existing VMs still need the guest driver update.'
Write-Host "Launch: $Destination\AppSandbox.exe"
