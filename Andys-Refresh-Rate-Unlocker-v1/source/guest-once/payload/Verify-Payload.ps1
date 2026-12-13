param([Parameter(Mandatory=$true)][string]$PayloadFolder,[ValidateSet('Host','Guest')][string]$Kind)
$ErrorActionPreference='Stop'
$m=Get-Content -LiteralPath (Join-Path $PayloadFolder 'manifest.json') -Raw | ConvertFrom-Json
$expected=if($Kind -eq 'Host'){@('AppSandbox.exe','appsandbox_core.dll')}else{@('AppSandboxVDD.dll','AppSandboxVDD.inf','AppSandboxVDD.cat','AppSandbox240Hz.cer')}
if($m.upstream -ne '0.1.15' -or $m.maxHz -lt 240 -or $m.maxHz -gt 600 -or $m.driverVersion -notmatch '^0\.1\.15\.[1-9][0-9]*$' -or $m.signer -notmatch '^[0-9a-fA-F]{40}$'){throw 'Invalid package metadata.'}
$names=@($m.sha256.PSObject.Properties.Name)
if(@(Compare-Object $expected $names).Count -ne 0){throw 'Unexpected manifest entries.'}
foreach($n in $expected){$h=$m.sha256.$n;if($h -notmatch '^[0-9a-fA-F]{64}$' -or (Get-FileHash -LiteralPath (Join-Path $PayloadFolder $n)).Hash -ne $h){throw "Hash mismatch: $n"};Write-Output "Verified $n"}
Write-Output "Ceiling: $($m.maxHz) Hz | Driver: $($m.driverVersion) | Signer: $($m.signer)"
Write-Output 'Hashes verify integrity, not publisher authenticity.'
