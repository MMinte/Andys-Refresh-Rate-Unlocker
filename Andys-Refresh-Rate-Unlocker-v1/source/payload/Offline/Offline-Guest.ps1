[CmdletBinding()]
param([Parameter(Mandatory=$true)][string]$VmName,[ValidateSet('Stage','Verify')][string]$Phase='Stage',[string]$PayloadFolder=$PSScriptRoot,[switch]$Confirmed)
$ErrorActionPreference='Stop'
if(!$Confirmed){throw 'Explicit host approval required.'}
$principal=New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
if(!$principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)){throw 'Run Andy elevated on the host.'}
if(Test-Path -LiteralPath (Join-Path $env:SystemRoot 'AppSandbox\appsandbox-agent.exe')){throw 'Offline deployment must be run on the host, not in a guest.'}
$cfg=Join-Path $env:ProgramData 'AppSandbox\vms.cfg'
$transaction=Join-Path $PayloadFolder 'transaction.json'
$parent=Split-Path $PayloadFolder -Parent
$guest=Join-Path $parent 'Guest'
& (Join-Path $parent 'Verify-Payload.ps1') -PayloadFolder $guest -Kind Guest
$m=Get-Content -LiteralPath (Join-Path $guest 'manifest.json') -Raw | ConvertFrom-Json
function Read-VMs {
 $records=@();$current=$null
 foreach($line in (Get-Content -LiteralPath $cfg -Encoding UTF8)){
  if($line -match '^\s*\[([^]]+)\]\s*$'){if($null -ne $current){$records+=,$current};$current=$null;if($Matches[1] -eq 'VM'){$current=@{}};continue}
  if($null -ne $current -and $line -match '^([^=]+)=(.*)$'){$key=$Matches[1].Trim();if($current.ContainsKey($key)){throw 'Duplicate VM configuration key.'};$current[$key]=$Matches[2]}
 }
 if($null -ne $current){$records+=,$current};return $records
}
function Select-VM {
 $all=@(Read-VMs);$found=@($all | Where-Object {$_['Name'] -eq $VmName})
 if($found.Count -ne 1){throw 'Expected exactly one VM with the selected name.'}
 $v=$found[0]
 if($v['Id'] -notmatch '^vm-[0-9a-f]{16}$' -or $v['OsType'] -notin @('Windows','windows11') -or $v['InstallComplete'] -ne '1' -or $v['GpuMode'] -ne '1' -or $v['IsTemplate'] -eq '1'){throw 'Select an installed, GPU-accelerated Windows AppSandbox VM (not a template).'}
 if(!$v['VhdxPath'] -or $v['VhdxPath'] -notmatch '^[A-Za-z]:\\[^\r\n]+\.vhdx$'){throw 'Unsupported VM disk path.'}
 $disk=(Get-Item -LiteralPath $v['VhdxPath']).FullName
 if(@($all | Where-Object {$_['VhdxPath'] -eq $v['VhdxPath']}).Count -ne 1){throw 'The disk is shared by multiple VM configurations.'}
 $v['ResolvedDisk']=$disk;return $v
}
function Assert-Ordinary([string]$Path){$i=Get-Item -LiteralPath $Path -Force;if($i.Attributes -band [IO.FileAttributes]::ReparsePoint){throw "Refusing reparse point: $Path"}}
function Assert-Closed {if(Get-Process AppSandbox -ErrorAction SilentlyContinue){throw 'Shut down all VMs normally and exit AppSandbox before offline staging.'}}
function Assert-Leaf([string]$Path){
 Assert-Ordinary $Path;Assert-Ordinary (Split-Path $Path -Parent)
 $base=[IO.Path]::GetFileName($Path);$dir=Split-Path $Path -Parent
 if($base -match '^branch_[0-9a-f-]{36}\.vhdx$' -and (Split-Path $dir -Leaf) -eq 'snapshots'){return}
 if($base -eq 'disk.vhdx'){
  $snaps=Join-Path $dir 'snapshots';if((Test-Path -LiteralPath $snaps) -and @(Get-ChildItem -LiteralPath $snaps -Filter '*.vhdx' -File).Count -gt 0){throw 'Base disk has snapshot children; select its active branch instead.'};return
 }
 throw 'Unrecognised active disk layout; refusing to modify a possibly shared or parent disk.'
}
# Only volumes belonging to the newly attached image are examined. Never run guest code on the host.
function With-Image([string]$Path,[string]$Access,[scriptblock]$Action){
 $attached=$false
 try {
  $pre=Get-DiskImage -ImagePath $Path -ErrorAction SilentlyContinue
  if($pre -and $pre.Attached){throw 'VHDX is already mounted.'}
  $image=Mount-DiskImage -ImagePath $Path -Access $Access -PassThru -ErrorAction Stop;$attached=$true
  $disks=@($image | Get-Disk);if($disks.Count -ne 1 -or $disks[0].IsBoot -or $disks[0].IsSystem){throw 'Mounted image disk could not be uniquely identified.'}
  $roots=@()
  for($i=0;$i -lt 15 -and $roots.Count -eq 0;$i++){
   $roots=@(Get-Partition -DiskNumber $disks[0].Number | Where-Object {$_.DriveLetter -match '^[A-Za-z]$'} | ForEach-Object { $r="$($_.DriveLetter):\";if((Test-Path -LiteralPath (Join-Path $r 'Windows\System32\config\SYSTEM')) -and (Test-Path -LiteralPath (Join-Path $r 'Windows\AppSandbox\appsandbox-agent.exe'))){$r} })
   if(!$roots.Count){Start-Sleep -Seconds 1}
  }
  if($roots.Count -ne 1){throw 'Expected one unlocked Windows volume with an AppSandbox guest agent. No disk changes committed.'}
  $root=$roots[0];if($root.TrimEnd('\') -eq $env:SystemDrive){throw 'Refusing host OS volume.'}
  foreach($part in @('Windows','Windows\System32','Windows\System32\config','Windows\System32\config\SYSTEM','Windows\AppSandbox','Windows\AppSandbox\appsandbox-agent.exe')){Assert-Ordinary (Join-Path $root $part)}
  & $Action $root
 } finally {if($attached){Dismount-DiskImage -ImagePath $Path -ErrorAction Stop | Out-Null}}
}
function Register-Offline([string]$Root,[string]$Token){
 $dir=Join-Path $Root "Windows\AppSandbox\AndyRefreshOnce-$Token"
 if(Test-Path -LiteralPath $dir){throw 'Provisioning directory already exists.'}
 New-Item -ItemType Directory -Path $dir | Out-Null
 & icacls.exe $dir /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' | Out-Host
 if($LASTEXITCODE -ne 0){throw 'Could not restrict the guest staging directory to SYSTEM and Administrators.'}
 $helper=Join-Path $parent 'AndyGuestOnce.exe';$dest=Join-Path $dir 'AndyGuestOnce.exe'
 Copy-Item -LiteralPath $helper -Destination $dest
 if((Get-FileHash -LiteralPath $helper).Hash -ne (Get-FileHash -LiteralPath $dest).Hash){throw 'Staged helper hash mismatch.'}
 $hive='AndyOffline_'+$Token.Replace('-','');$loaded=$false;$reg=$null;$sel=$null;$services=$null;$svc=$null
 try {
  & reg.exe load "HKLM\$hive" (Join-Path $Root 'Windows\System32\config\SYSTEM') | Out-Host
  if($LASTEXITCODE -ne 0){throw 'Could not load the candidate guest SYSTEM hive.'};$loaded=$true
  $reg=[Microsoft.Win32.Registry]::LocalMachine.OpenSubKey($hive,$true)
  $sel=$reg.OpenSubKey('Select');$default=[int]$sel.GetValue('Default',0)
  if($default -lt 1 -or $default -gt 999){throw 'Invalid guest boot control set.'}
  $services=$reg.OpenSubKey(('ControlSet{0:000}\Services' -f $default),$true)
  if(!$services){throw 'Guest Services registry key missing.'}
  # No overwrite of a previously installed service. One fixed local helper, no remote access.
  if($services.GetSubKeyNames() -contains 'AndyRefreshOnce'){throw 'An earlier one-time Andy service is still registered; refusing to overwrite.'}
  $svc=$services.CreateSubKey('AndyRefreshOnce')
  $dword=[Microsoft.Win32.RegistryValueKind]::DWord;$str=[Microsoft.Win32.RegistryValueKind]::String;$expand=[Microsoft.Win32.RegistryValueKind]::ExpandString
  $svc.SetValue('Type',16,$dword);$svc.SetValue('Start',2,$dword);$svc.SetValue('ErrorControl',1,$dword)
  $svc.SetValue('ObjectName','LocalSystem',$str)
  $svc.SetValue('DisplayName','Andy one-time AppSandbox display driver update',$str)
  $svc.SetValue('Description','One approved local driver installation; disables and removes its service registration after use.',$str)
  $svc.SetValue('ImagePath',('%SystemRoot%\AppSandbox\AndyRefreshOnce-'+$Token+'\AndyGuestOnce.exe'),$expand)
  $svc.Flush()
 } finally {
  foreach($key in @($svc,$services,$sel,$reg)){if($null -ne $key){$key.Dispose()}}
  if($loaded){& reg.exe unload "HKLM\$hive" | Out-Host;if($LASTEXITCODE -ne 0){throw 'Guest hive unload failed. Do not boot or swap the candidate disk.'}}
 }
}
$v=Select-VM;$disk=$v['ResolvedDisk'];Assert-Leaf $disk
if($Phase -eq 'Verify'){
 if(!(Test-Path -LiteralPath $transaction)){throw 'No local offline transaction.'}
 $t=Get-Content -LiteralPath $transaction -Raw | ConvertFrom-Json
 if($t.id -ne $v['Id'] -or $t.disk -ne $disk -or $t.token -notmatch '^[0-9a-f-]{36}$'){throw 'VM changed since staging; no verification attempted.'}
 if(!(Test-Path -LiteralPath $t.backup)){throw 'Original recovery disk missing.'}
 With-Image $disk 'ReadOnly' {
  param($r)
  $folder=Join-Path $r "Windows\AppSandbox\AndyRefreshOnce-$($t.token)";Assert-Ordinary $folder
  $result=Join-Path $folder 'result.json';Assert-Ordinary $result
  $log=Join-Path $folder 'install.log';if(Test-Path -LiteralPath $log){Assert-Ordinary $log;Get-Content -LiteralPath $log -Tail 100 | Out-Host}
  $j=Get-Content -LiteralPath $result -Raw | ConvertFrom-Json
  if($j.token -ne $t.token -or $j.installed -ne $true){throw "Guest update not verified: $($j.message)"}
  $dll=Join-Path $r 'Windows\System32\drivers\UMDF\AppSandboxVDD.dll';Assert-Ordinary (Split-Path $dll -Parent);Assert-Ordinary $dll
  if((Get-FileHash -LiteralPath $dll).Hash -ne $m.sha256.'AppSandboxVDD.dll'){throw 'Installed guest DLL does not match the expected hash; no success reported.'}
 }
 Write-Output 'ANDY_OFFLINE_VERIFIED';Write-Output "Recovery original disk: $($t.backup)";return
}
Assert-Closed
$cert=[System.Security.Cryptography.X509Certificates.X509Certificate2]::new((Join-Path $guest 'AppSandbox240Hz.cer'))
if($cert.Thumbprint -ne $m.signer -or $cert.NotAfter -le (Get-Date)){throw 'Test certificate mismatch or expired.'}
$token=[guid]::NewGuid().ToString('D');$dir=Split-Path $disk -Parent
$candidate=Join-Path $dir "AndyCandidate-$token.vhdx";$backup=Join-Path $dir "AndyOriginal-$token.vhdx"
$fi=Get-Item -LiteralPath $disk;$length=$fi.Length;$stamp=$fi.LastWriteTimeUtc
$drive=[IO.DriveInfo]::new([IO.Path]::GetPathRoot($disk))
if($drive.AvailableFreeSpace -lt ($length+1GB)){throw 'Not enough free space for a verified recovery copy and guest changes.'}
Write-Output "Selected VM disk: $disk`nCreating a separate candidate disk. Original remains intact."
$in=$null;$out=$null
try {
 $in=[IO.File]::Open($disk,[IO.FileMode]::Open,[IO.FileAccess]::Read,[IO.FileShare]::None)
 $out=[IO.File]::Open($candidate,[IO.FileMode]::CreateNew,[IO.FileAccess]::Write,[IO.FileShare]::None)
 $in.CopyTo($out,4MB);$out.Flush($true)
} finally {if($out){$out.Dispose()};if($in){$in.Dispose()}}
if((Get-Item -LiteralPath $candidate).Length -ne $length){throw 'Candidate size mismatch; original untouched.'}
With-Image $candidate 'ReadWrite' {param($r);Register-Offline $r $token}
Assert-Closed;$v2=Select-VM;$fi=Get-Item -LiteralPath $disk
if($v2['Id'] -ne $v['Id'] -or $v2['ResolvedDisk'] -ne $disk -or $fi.Length -ne $length -or $fi.LastWriteTimeUtc -ne $stamp){throw 'Original VM changed during staging; original untouched.'}
$t=[ordered]@{id=$v['Id'];name=$VmName;disk=$disk;backup=$backup;candidate=$candidate;token=$token}
# Persist recovery details before the atomic replacement. Original leaf becomes the backup.
$t | ConvertTo-Json | Set-Content -LiteralPath $transaction -Encoding UTF8
$recovery=Join-Path $dir "AndyRecovery-$token.json"
$t | ConvertTo-Json | Set-Content -LiteralPath $recovery -Encoding UTF8
[IO.File]::Replace($candidate,$disk,$backup,$false)
if(!(Test-Path -LiteralPath $backup)){throw 'Original backup missing after replacement; do not boot.'}
Write-Output "Original recovery disk: $backup`nRecovery record: $recovery`nANDY_OFFLINE_STAGED"
