package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// Uses only the documented authenticated local AppSandbox 0.1.15 API.
// Never enables SSH, changes guest credentials, disables signing enforcement,
// or updates an unselected VM. Never logs discovery credentials.
type asbAPI struct {
	Endpoint, Token string
	PID             uint32
	Version         string
	client          *http.Client
}
type vmState struct {
	ID, Name, OsType, State                         string
	Running, AgentOnline, InstallComplete, Building bool
	GPUMode                                         int
}

var vmIDPattern = regexp.MustCompile(`^vm-[0-9a-f]{16}$`)

func progress(s string) {
	mu.Lock()
	pending = append(pending, s)
	mu.Unlock()
	call(u, "PostMessageW", mainWin, resultMessage, 0, 0)
}
func imagePath(pid uint32) string {
	h := call(k, "OpenProcess", 0x1000, 0, uintptr(pid))
	if h == 0 {
		return ""
	}
	defer call(k, "CloseHandle", h)
	var p [32768]uint16
	n := uint32(len(p))
	if call(k, "QueryFullProcessImageNameW", h, 0, ptr(unsafe.Pointer(&p[0])), ptr(unsafe.Pointer(&n))) == 0 {
		return ""
	}
	return syscall.UTF16ToString(p[:n])
}
func discover(expectedExe string) (*asbAPI, error) {
	path := filepath.Join(os.Getenv("ProgramData"), "AppSandbox", "host.json")
	raw, e := os.ReadFile(path)
	if e != nil {
		return nil, fmt.Errorf("host discovery file unavailable")
	}
	var a asbAPI
	if json.Unmarshal(raw, &a) != nil {
		return nil, fmt.Errorf("invalid host discovery file")
	}
	parsed, e := url.Parse(a.Endpoint)
	if e != nil || parsed.Scheme != "http" || parsed.Hostname() != "127.0.0.1" || parsed.Port() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") || a.Token == "" || a.PID == 0 {
		return nil, fmt.Errorf("invalid local AppSandbox endpoint")
	}
	if a.Version != "0.1.15" {
		return nil, fmt.Errorf("unsupported AppSandbox API version")
	}
	if !strings.EqualFold(filepath.Clean(imagePath(a.PID)), filepath.Clean(expectedExe)) {
		return nil, fmt.Errorf("discovery belongs to a different AppSandbox process")
	}
	a.Endpoint = strings.TrimRight(a.Endpoint, "/")
	a.client = &http.Client{Timeout: 35 * time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &a, nil
}
func (a *asbAPI) req(method, route string, body any, out any) error {
	var data []byte
	var e error
	if body != nil {
		data, e = json.Marshal(body)
		if e != nil {
			return e
		}
	} else if method == "POST" || method == "PUT" {
		data = []byte("{}")
	}
	req, e := http.NewRequest(method, a.Endpoint+"/v1"+route, bytes.NewReader(data))
	if e != nil {
		return fmt.Errorf("cannot build API request")
	}
	req.Header.Set("Authorization", "Bearer "+a.Token)
	req.Header.Set("Content-Type", "application/json")
	res, e := a.client.Do(req)
	if e != nil {
		return fmt.Errorf("AppSandbox API request failed (%s %s)", method, route)
	}
	defer res.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if e != nil {
		return e
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("AppSandbox API %s %s: HTTP %d", method, route, res.StatusCode)
	}
	if out != nil {
		if e = json.Unmarshal(raw, out); e != nil {
			return fmt.Errorf("invalid AppSandbox API response")
		}
	}
	return nil
}
func (a *asbAPI) state(route string) (vmState, error) {
	var s vmState
	e := a.req("GET", route, nil, &s)
	return s, e
}
func (a *asbAPI) wait(route string, limit time.Duration, check func(vmState) bool) error {
	until := time.Now().Add(limit)
	for time.Now().Before(until) {
		s, e := a.state(route)
		if e != nil {
			return e
		}
		if check(s) {
			return nil
		}
		time.Sleep(2 * time.Second)
	}
	return fmt.Errorf("VM state wait expired; no forced shutdown or retry performed")
}
