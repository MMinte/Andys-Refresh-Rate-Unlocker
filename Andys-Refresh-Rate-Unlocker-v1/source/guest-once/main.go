// Fixed-purpose, one-time AppSandbox guest provisioning service. No network access.
package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

//go:embed payload
var assets embed.FS
var adv = syscall.NewLazyDLL("advapi32.dll")
var svcName, _ = syscall.UTF16PtrFromString("AndyRefreshOnce")
var serviceStatus uintptr
var serviceMain = syscall.NewCallback(func(argc, argv uintptr) uintptr {
	serviceStatus, _, _ = adv.NewProc("RegisterServiceCtrlHandlerW").Call(uintptr(unsafe.Pointer(svcName)), handler)
	if serviceStatus == 0 {
		return 0
	}
	report(4, 0)
	code := run()
	report(1, uintptr(code))
	return 0
})
var handler = syscall.NewCallback(func(control uintptr) uintptr { return 0 })

type status struct{ Type, State, Accepted, Exit, Specific, Checkpoint, WaitHint uint32 }

func report(state uint32, code uintptr) {
	s := status{Type: 16, State: state, Exit: uint32(code)}
	adv.NewProc("SetServiceStatus").Call(serviceStatus, uintptr(unsafe.Pointer(&s)))
}

type tableEntry struct {
	Name *uint16
	Proc uintptr
}

func main() {
	t := [2]tableEntry{{svcName, serviceMain}, {nil, 0}}
	adv.NewProc("StartServiceCtrlDispatcherW").Call(uintptr(unsafe.Pointer(&t[0])))
}
func command(name string, args ...string) (string, error) {
	c := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", name), args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	b, e := c.CombinedOutput()
	return string(b), e
}
func run() (code int) {
	root := os.Getenv("SystemRoot")
	exe, e := os.Executable()
	if e != nil || root == "" {
		return 1
	}
	dir := filepath.Dir(exe)
	if !strings.EqualFold(filepath.Dir(dir), filepath.Join(root, "AppSandbox")) || !strings.HasPrefix(filepath.Base(dir), "AndyRefreshOnce-") {
		return 1
	}
	if _, e = os.Stat(filepath.Join(root, "AppSandbox", "appsandbox-agent.exe")); e != nil {
		return 1
	}
	// Disable future starts BEFORE touching the guest. Never create or retain remote access.
	out, e := command("sc.exe", "config", "AndyRefreshOnce", "start=", "disabled")
	if e != nil {
		_ = os.WriteFile(filepath.Join(dir, "service-error.txt"), []byte(out), 0600)
		_, _ = command("sc.exe", "delete", "AndyRefreshOnce")
		return 1
	}
	token := strings.TrimPrefix(filepath.Base(dir), "AndyRefreshOnce-")
	var log strings.Builder
	ok := false
	reason := "installation not completed"
	defer func() {
		if r := recover(); r != nil {
			reason = fmt.Sprint(r)
			ok = false
			code = 1
		}
		log.WriteString("\n" + reason + "\n")
		_ = os.WriteFile(filepath.Join(dir, "install.log"), []byte(log.String()), 0600)
		b, _ := json.Marshal(map[string]any{"token": token, "installed": ok, "message": reason})
		if err := os.WriteFile(filepath.Join(dir, "result.tmp"), b, 0600); err == nil {
			_ = os.Rename(filepath.Join(dir, "result.tmp"), filepath.Join(dir, "result.json"))
		}
		// Delete the disabled registration before shutting down; no recurring service.
		_, _ = command("sc.exe", "delete", "AndyRefreshOnce")
		// Guest-only, non-forced shutdown, expressly approved on host.
		_, _ = command("shutdown.exe", "/s", "/t", "0", "/c", "Andy guest driver provisioning finished")
	}()
	if _, e = os.Stat(filepath.Join(dir, "result.json")); e == nil {
		reason = "existing result; refusing a repeat"
		return 1
	}
	e = fs.WalkDir(assets, "payload", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(path, "payload"), "/")
		if rel == "" {
			return nil
		}
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(dst, 0700)
		}
		v, err := assets.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, v, 0600)
	})
	if e != nil {
		reason = e.Error()
		return 1
	}
	ps := filepath.Join("WindowsPowerShell", "v1.0", "powershell.exe")
	// Wait for the already installed AppSandbox display adapter to enumerate.
	ready := false
	for until := time.Now().Add(2 * time.Minute); time.Now().Before(until); {
		v, err := command(ps, "-NoProfile", "-NonInteractive", "-Command", `$d=@(Get-PnpDevice -PresentOnly -Class Display -ErrorAction SilentlyContinue | Where-Object {$_.InstanceId -like 'ROOT\DISPLAY\*' -and $_.FriendlyName -like '*App*Sandbox*'}); if($d.Count -ne 1){exit 1}`)
		if err == nil {
			ready = true
			break
		}
		log.WriteString(v)
		time.Sleep(3 * time.Second)
	}
	if !ready {
		reason = "AppSandbox virtual display adapter not ready"
		return 1
	}
	for _, step := range []string{"Install-Guest.ps1", "Verify-Guest.ps1"} {
		a := []string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-File", filepath.Join(dir, "Guest", step), "-PayloadFolder", filepath.Join(dir, "Guest")}
		if step == "Install-Guest.ps1" {
			a = append(a, "-Confirmed")
		}
		v, err := command(ps, a...)
		log.WriteString(v)
		if err != nil {
			reason = step + ": " + err.Error()
			return 1
		}
	}
	ok = true
	reason = "Expected driver package selected and hash verified before restart"
	return 0
}
