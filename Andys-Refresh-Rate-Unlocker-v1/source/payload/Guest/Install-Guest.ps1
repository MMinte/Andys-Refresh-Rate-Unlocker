[CmdletBinding()]
param([string]$PayloadFolder=$PSScriptRoot,[switch]$Confirmed)
$ErrorActionPreference='Stop'
$validator=Join-Path $PSScriptRoot '..\Verify-Payload.ps1'
if(!(Test-Path -LiteralPath $validator)){$validator=Join-Path $PSScriptRoot '..\..\Verify-Payload.ps1'}
if(!(Test-Path -LiteralPath $validator)){throw 'Missing release verification script.'}
& $validator -PayloadFolder $PayloadFolder -Kind Guest

$identity=[Security.Principal.WindowsIdentity]::GetCurrent()
$principal=New-Object Security.Principal.WindowsPrincipal($identity)
if(!$principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)){throw 'Run Install-Guest.cmd as administrator INSIDE the test VM.'}
$m=Get-Content -LiteralPath "$PayloadFolder\manifest.json" -Raw | ConvertFrom-Json
foreach($f in $m.sha256.PSObject.Properties){if((Get-FileHash -LiteralPath (Join-Path $PayloadFolder $f.Name)).Hash -ne $f.Value){throw "SHA256 mismatch: $($f.Name)"}}
$devices=@(Get-PnpDevice -PresentOnly -Class Display | Where-Object { $_.InstanceId -like 'ROOT\DISPLAY\*' -and $_.FriendlyName -like '*App*Sandbox*' })
if($devices.Count -ne 1){throw 'Expected one existing AppSandbox virtual display adapter. No changes made.'}
$id=$devices[0].InstanceId
$inf=Join-Path $PayloadFolder 'AppSandboxVDD.inf'
$cer=Join-Path $PayloadFolder 'AppSandbox240Hz.cer'
$cat=Join-Path $PayloadFolder 'AppSandboxVDD.cat'
$cert=[System.Security.Cryptography.X509Certificates.X509Certificate2]::new($cer)
$sig=Get-AuthenticodeSignature -LiteralPath $cat
if(!$sig.SignerCertificate -or $cert.Thumbprint -ne $m.signer -or $sig.SignerCertificate.Thumbprint -ne $m.signer -or $sig.Status -eq 'HashMismatch'){throw 'Catalogue and certificate do not match manifest.'}
if($cert.NotAfter -le (Get-Date)){throw 'Test certificate has expired.'}
$old=(Get-PnpDeviceProperty -InstanceId $id -KeyName DEVPKEY_Device_DriverInfPath).Data
Write-Host "Device: $id`nCurrent driver: $old`nTarget version: $($m.driverVersion)`nCertificate thumbprint: $($cert.Thumbprint)" -ForegroundColor Cyan
Write-Host 'This adds a self-signed code-signing certificate to the GUEST trusted root and publisher stores. Only trust a package you built or authenticated independently. Use a disposable VM/snapshot. Never run on host.' -ForegroundColor Yellow
if(!$Confirmed -and (Read-Host 'Type INSTALL IN VM to continue') -cne 'INSTALL IN VM'){return}
$rootPath="Cert:\LocalMachine\Root\$($cert.Thumbprint)"
$publisherPath="Cert:\LocalMachine\TrustedPublisher\$($cert.Thumbprint)"
$addedRoot=!(Test-Path -LiteralPath $rootPath); $addedPublisher=!(Test-Path -LiteralPath $publisherPath)
$state=[ordered]@{instanceId=$id; previousInf=$old; thumbprint=$cert.Thumbprint; addedRoot=$addedRoot; addedPublisher=$addedPublisher}
$stateFolder=Join-Path $env:LOCALAPPDATA 'AndyRefreshInjector'
New-Item -ItemType Directory -Path $stateFolder -Force | Out-Null
$stateFile=Join-Path $stateFolder ('guest-install-'+(Get-Date -Format 'yyyyMMdd-HHmmss-fff')+'.json')
$state | ConvertTo-Json | Set-Content -LiteralPath $stateFile -Encoding UTF8
Write-Host "Recovery record: $stateFile"
if($addedRoot){& certutil.exe -f -addstore Root $cer; if($LASTEXITCODE -ne 0){throw 'Root certificate import failed.'}}
if($addedPublisher){& certutil.exe -f -addstore TrustedPublisher $cer; if($LASTEXITCODE -ne 0){throw 'Publisher certificate import failed.'}}
$sig=Get-AuthenticodeSignature -LiteralPath $cat
if($sig.Status -ne 'Valid'){throw "Catalogue not trusted: $($sig.Status). No driver installation attempted. Restore snapshot or remove only newly imported certificate entries."}
& pnputil.exe /add-driver $inf /install
if($LASTEXITCODE -notin @(0,3010)){throw "PnPUtil failed: $LASTEXITCODE. Do not disable Secure Boot or signature enforcement."}
& pnputil.exe /enum-devices /instanceid $id /drivers
$active=(Get-PnpDeviceProperty -InstanceId $id -KeyName DEVPKEY_Device_DriverInfPath).Data
$d=Get-WindowsDriver -Online -Driver $active
$actual=(Get-FileHash -LiteralPath (Join-Path (Split-Path $d.OriginalFileName) 'AppSandboxVDD.dll')).Hash
$expected=$m.sha256.'AppSandboxVDD.dll'
Write-Host "Active driver: $active`nInstalled SHA256: $actual`nExpected SHA256: $expected"
if($actual -ne $expected){throw 'Windows has not selected the intended driver. Restart if requested, then use Verify-Guest.cmd. Do not delete the original driver.'}
Write-Host 'Driver Store hash verified. Reboot the guest, then run Verify-Guest.cmd and enable Match window size in the patched viewer.' -ForegroundColor Green
