[CmdletBinding()]
param([string]$PayloadFolder=$PSScriptRoot)
$ErrorActionPreference='Stop'
$validator=Join-Path $PSScriptRoot '..\Verify-Payload.ps1'
if(!(Test-Path -LiteralPath $validator)){$validator=Join-Path $PSScriptRoot '..\..\Verify-Payload.ps1'}
if(!(Test-Path -LiteralPath $validator)){throw 'Missing release verification script.'}
& $validator -PayloadFolder $PayloadFolder -Kind Guest

$m=Get-Content -LiteralPath "$PayloadFolder\manifest.json" -Raw | ConvertFrom-Json
$d=@(Get-PnpDevice -PresentOnly -Class Display | Where-Object {$_.InstanceId -like 'ROOT\DISPLAY\*' -and $_.FriendlyName -like '*App*Sandbox*'})
if($d.Count -ne 1){throw 'Cannot identify exactly one AppSandbox display adapter.'}
$id=$d[0].InstanceId
$active=(Get-PnpDeviceProperty -InstanceId $id -KeyName DEVPKEY_Device_DriverInfPath).Data
$driver=Get-WindowsDriver -Online -Driver $active
$hash=(Get-FileHash -LiteralPath (Join-Path (Split-Path $driver.OriginalFileName) 'AppSandboxVDD.dll')).Hash
& pnputil.exe /enum-devices /instanceid $id /drivers
Write-Host "Expected: $($m.sha256.'AppSandboxVDD.dll')`nActual:   $hash"
if($hash -ne $m.sha256.'AppSandboxVDD.dll'){throw 'Active driver package hash mismatch.'}
Write-Host 'PASS: intended driver package selected. Check Advanced display for actual negotiated refresh rate.' -ForegroundColor Green
