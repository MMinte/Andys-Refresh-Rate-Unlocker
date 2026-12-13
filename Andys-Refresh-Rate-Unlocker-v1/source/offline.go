package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Offline provisioning is explicit, local and scoped to the selected VM only.
// The current disk is preserved, rather than taking an upstream snapshot of the base disk.
func offlineGuest(dst, name string) (string, error) {
	progress("Offline preparation: copying the selected active disk. This can take a while. Do not open AppSandbox.")
	out, e := runScript("Offline", "Offline-Guest.ps1", "-VmName", name, "-Phase", "Stage", "-Confirmed")
	progress(out)
	if e != nil || !strings.Contains(out, "ANDY_OFFLINE_STAGED") {
		return "", fmt.Errorf("offline staging not confirmed: %v. Review recovery paths in the log.", e)
	}
	raw, e := os.ReadFile(filepath.Join(tmpRoot, "Offline", "transaction.json"))
	if e != nil {
		return "", e
	}
	var txn struct{ ID, Name, Disk, Backup string }
	if e = json.Unmarshal(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}), &txn); e != nil || !vmIDPattern.MatchString(txn.ID) || !strings.EqualFold(txn.Name, name) {
		return "", fmt.Errorf("offline transaction identity invalid")
	}
	exe := filepath.Join(dst, "AppSandbox.exe")
	c := exec.Command(exe)
	c.Dir = dst
	if e = c.Start(); e != nil {
		return "", fmt.Errorf("staged disk retained; patched host could not start: %w", e)
	}
	go c.Wait()
	var a *asbAPI
	for until := time.Now().Add(60 * time.Second); time.Now().Before(until); {
		a, e = discover(exe)
		if e == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if e != nil || a == nil {
		return "", fmt.Errorf("patched host API unavailable; recovery disk retained")
	}
	var listing struct{ VMs []vmState }
	if e = a.req("GET", "/vms", nil, &listing); e != nil {
		return "", e
	}
	var matches []vmState
	for _, s := range listing.VMs {
		if strings.EqualFold(s.Name, name) {
			matches = append(matches, s)
		}
	}
	if len(matches) != 1 {
		return "", fmt.Errorf("selected VM not uniquely identified after staging")
	}
	s := matches[0]
	if s.ID != txn.ID || !vmIDPattern.MatchString(s.ID) || !strings.EqualFold(s.OsType, "windows11") || !s.InstallComplete || s.Building || s.Running || s.State != "stopped" || s.GPUMode != 1 {
		return "", fmt.Errorf("selected VM not in expected stopped GPU Windows state")
	}
	route := "/vm-ids/" + s.ID
	progress("Starting guest for the approved one-time local driver installation. No SSH or guest login needed.")
	if e = a.req("POST", route+"/start", map[string]any{"openDisplay": false}, nil); e != nil {
		return "", e
	}
	if e = a.wait(route, 2*time.Minute, func(v vmState) bool { return v.Running || v.State == "booting" }); e != nil {
		return "", e
	}
	progress("Waiting for guest installer to finish and shut down normally. Do not interact with the guest during this cycle.")
	if e = a.wait(route, 10*time.Minute, func(v vmState) bool { return !v.Running && v.State == "stopped" }); e != nil {
		return "", fmt.Errorf("guest did not complete its shutdown; no forced stop or automatic retry. %w", e)
	}
	progress("Checking installation result and installed driver file hash from the stopped guest disk (read-only).")
	out, e = runScript("Offline", "Offline-Guest.ps1", "-VmName", name, "-Phase", "Verify", "-Confirmed")
	progress(out)
	if e != nil || !strings.Contains(out, "ANDY_OFFLINE_VERIFIED") {
		return "", fmt.Errorf("guest verification failed: %v. Original recovery disk retained; do not repeat blindly.", e)
	}
	if e = a.req("POST", route+"/start", map[string]any{"openDisplay": false}, nil); e != nil {
		return "", e
	}
	if e = a.wait(route, 5*time.Minute, func(v vmState) bool { return v.Running && v.AgentOnline && v.InstallComplete }); e != nil {
		return "", e
	}
	if e = a.req("POST", route+"/display", nil, nil); e != nil {
		return "", e
	}
	return "Driver package and installed DLL hash verified before final boot. Guest agent online and viewer opened. No SSH used. Actual refresh rate and post-boot driver selection not measured; check Advanced display.", nil
}
