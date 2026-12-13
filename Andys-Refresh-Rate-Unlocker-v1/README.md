# Andy's Refresh Rate Unlocker for AppSandbox

**v1 · AppSandbox 0.1.15 · Windows x64**

A standalone refresh-rate unlocker for [AppSandbox](https://github.com/jamesstringer90/appsandbox). It raises the supported dynamic refresh-rate ceiling from 120 Hz to 240 Hz, allowing supported Windows guests to match the active refresh rate of the host monitor. This is an independent modification, not an official AppSandbox release.

## Download

Download the executable from this repository's Releases page once the release is published. The executable includes the matching patched host binaries, virtual display driver, signed catalogue and public test certificate. No Python, Visual Studio, WDK, SSH configuration or extra patch downloads are required. You must already have the original AppSandbox 0.1.15 Windows x64 release.

## Before you start

1. Shut down **all** AppSandbox VMs normally. Do not suspend, hibernate or leave them in a saved state.
2. Exit AppSandbox. If `AppSandbox.exe` is still running after every VM has shut down, end it in Task Manager.
3. Run the unlocker as administrator on the **host**. Keep sufficient free disk space for the recovery copy when updating an existing VM.
4. Select your installation mode, monitor and original AppSandbox folder. For **Existing**, enter the exact VM name.
5. Press **Start** and review the confirmation. Do not open another AppSandbox instance during the operation.

## Installation modes

| Mode | What it does |
| --- | --- |
| **All Future VMs** | Creates a separate patched AppSandbox installation and stages the modified driver for normal provisioning of new Windows VMs. Create future VMs using this patched installation. It does not retrofit existing VMs or change the original installation. |
| **Existing** | Creates a separate patched host installation, preserves the selected VM's active virtual disk, installs the modified driver through the existing offline no-SSH workflow, verifies the recorded driver and reopens the guest. Only the named VM is updated per run. |

The Start button becomes **Successful** after the corresponding operation succeeds. The unlocker then closes itself, leaving AppSandbox open. For Existing mode it gives the viewer time to be placed on the selected monitor and attempts to enable **Match window size** before closing. For future VMs, move the viewer onto the desired monitor and enable Match window size in the host viewer title-bar menu if needed. The unlocker no longer stays open to monitor future windows.

The patched viewer negotiates refresh dynamically based on the monitor that actually contains the VM window, up to 240 Hz. Monitor selection does not permanently lock the VM to a fixed refresh rate. Higher refresh requires a supported accelerated display path; the original 60 Hz fallback remains. Verify the negotiated mode in Windows **Settings → System → Display → Advanced display** inside the guest. A successful installation is not a measurement of the achieved frame rate.

The native title bar matches the Start button (warm bronze-brown) and requests rounded window corners on Windows 11. Older Windows versions may retain their default system frame.

## Requirements and safety

- AppSandbox 0.1.15, Windows x64 host and supported Windows 11 guest, GPU acceleration, and the existing AppSandbox runtime files.
- Existing mode requires a stopped, unencrypted, supported VHDX layout, intact parent chain and free space for a separate disk copy plus 1 GiB. Unsupported or locked disks are rejected; do not force an update.
- The original host installation and original active disk are retained. The offline updater is unchanged from v4.5. It stages a fixed-purpose, one-time guest service, installs the bundled driver with approval, disables its own future starts before installation, attempts to remove its registration, and requests a normal guest shutdown. It verifies the recorded driver file hash on the stopped guest before the final boot. It does not enable SSH or remote access.
- The driver package is test-signed; the public certificate is trusted in the guest as part of the approved installation. The private signing key is not included. There are no host trust-store changes in the offline workflow. The normal upstream new-VM provisioning path may enable guest test-signing. Do not disable security controls to force installation.
- The installer and helper executables are unsigned. SHA-256 checks verify integrity against the included manifests, not publisher identity. Only use this software if you trust its source and payload.
- The developer reported success with the v4.5 existing-VM workflow. v1 retains that workflow byte-for-byte; the GUI, native title-bar styling and automatic exit behaviour have been cross-compiled, but not runtime-tested on Windows. Not all VM layouts are supported.

## Recovery and logs

If an operation fails, do not force-stop a VM or retry blindly. Review `%LOCALAPPDATA%\AndyRefreshInjector\Andy-launch-*.log` and the `AndyRecovery-<GUID>.json` record next to the selected active disk. Keep the original virtual disk and its parent chain. See [RECOVERY.md](RECOVERY.md) for detailed instructions.

## Source and licence

The `source/` directory contains the native Go GUI, unchanged deployment scripts and guest helper source, payload manifests, original refresh-rate patch and the supplied test-signed binaries. The AppSandbox upstream MIT licence is included as `UPSTREAM-LICENSE.txt`.

To rebuild the GUI on Windows with Go installed, use the following commands in Command Prompt:

```cmd
cd source
set GO111MODULE=off
set GOARCH=amd64
set CGO_ENABLED=0
go build -trimpath -ldflags="-H=windowsgui -s -w" -o ..\Andy.exe .
```

Build the package directory (`.`), not a list of individual `.go` files, so the `icon.syso` Windows icon resource is linked. The existing embedded guest helper does not need rebuilding for this interface-only update.
