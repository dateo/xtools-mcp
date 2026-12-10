/*
 * Copyright (c) 2026 Noah Zeumer
 *
 * Project: xtools-mcp
 * Created: 2026-12-07
 * Updated: 2026-12-07
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 *
 * SPDX-License-Identifier: Apache-2.0
 */

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeTools writes stand-ins for xtool, idevicesyslog and ideviceinstaller
// that record their arguments in calls.log.
func fakeTools(t *testing.T, xtool string) (*Config, string) {
	t.Helper()
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls.log")
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\necho \""+name+" $*\" >> "+calls+"\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	proj := filepath.Join(dir, "app")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "xtool.yml"), []byte("version: 1\nbundleID: com.example.app # the app\nproduct: Example\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{
		Xtool:     write("xtool", xtool),
		Syslog:    write("idevicesyslog", "echo '[connected:00008110-000A]'\necho 'Dec  7 10:00:01 iPhone Example[42] <Notice>: paired'\necho 'Dec  7 10:00:02 iPhone Example[42] <Error>: token refused'\nsleep 30\n"),
		Installer: write("ideviceinstaller", "echo 'CFBundleIdentifier, CFBundleVersion, CFBundleDisplayName'\necho 'com.apple.Pages, \"1\", \"Pages\"'\necho 'XTL-ABCD1234.com.example.app, \"1\", \"Example\"'\n"),
		StateDir:  filepath.Join(dir, "state"),
		Projects:  map[string]*Project{"app": {Path: proj}},
	}
	if err := cfg.normalize(); err != nil {
		t.Fatal(err)
	}
	return cfg, calls
}

const fakeXtool = `
case "$1 $2" in
"devices --no-wait") echo "Test iPhone [usb]: 00008110-000A1B2C3D4E5F60" ;;
"dev build"|"dev run")
  printf 'Building for debugging...\n'
  printf '\033[1m/src/App/View.swift:12:5: error: cannot find '"'"'foo'"'"' in scope\033[0m\n'
  printf '    foo()\n    ^~~\n'
  printf '/src/App/View.swift:12:5: error: cannot find '"'"'foo'"'"' in scope\n'
  printf '/src/App/Model.swift:3:1: warning: unused variable\n'
  printf '\r[Signing] 10%%\r[Signing] 100%%\n'
  if [ "$FAKE_OK" = 1 ]; then
    rm -rf xtool/Example.app && mkdir -p xtool/Example.app
    [ -n "$FAKE_CATALOG" ] && cp -R "$FAKE_CATALOG" xtool/Example.app/
    exit 0
  fi
  exit 1 ;;
"install --udid") ls -R "$4" | grep -q xcassets && { echo "a raw catalog was installed"; exit 9; }; echo "Successfully installed!" ;;
"auth status") echo "Logged in."; echo "someone@example.com (team ABC)" ;;
"sdk status") echo "Installed at /home/x/.xtool/sdk (Xcode 26.1)" ;;
"launch --udid") echo "Launching Example..." ;;
"uninstall --udid") echo "Uninstalled" ;;
esac
`

func connect(t *testing.T, cfg *Config) *mcp.ClientSession {
	t.Helper()
	return connectServer(t, newServer(cfg))
}

func connectServer(t *testing.T, s *Server) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.mcp("test").Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	r, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var b strings.Builder
	for _, c := range r.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text + "\n")
		}
	}
	return b.String(), r.IsError
}

func calls(t *testing.T, path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

func TestConfigFromXtoolYml(t *testing.T) {
	cfg, _ := fakeTools(t, fakeXtool)
	p := cfg.Projects["app"]
	if p.BundleID != "com.example.app" || p.Process != "Example" {
		t.Fatalf("got %+v", p)
	}
	bad := &Config{Projects: map[string]*Project{"../x": {Path: "/tmp"}}}
	if err := bad.normalize(); err == nil {
		t.Fatal("a name with a slash must be refused")
	}
	rel := &Config{Projects: map[string]*Project{"x": {Path: "app"}}}
	if err := rel.normalize(); err == nil {
		t.Fatal("a relative path must be refused")
	}
}

func TestBuildReportsErrors(t *testing.T) {
	cfg, log := fakeTools(t, fakeXtool)
	cs := connect(t, cfg)
	out, isErr := call(t, cs, "build", map[string]any{"project": "app"})
	if !isErr {
		t.Fatal("a failed build must be an error result")
	}
	for _, want := range []string{"build of app FAILED (exit 1)", "1 error(s)", "View.swift:12:5: error: cannot find 'foo' in scope\n    foo()\n    ^~~", "1 warning(s)", "[Signing] 100%"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b") || strings.Contains(out, "[Signing] 10%") {
		t.Errorf("colours or stale progress left:\n%s", out)
	}
	if !strings.Contains(calls(t, log), "xtool dev build --configuration debug") {
		t.Errorf("calls: %s", calls(t, log))
	}
	// The whole output stays for build_log.
	out, _ = call(t, cs, "build_log", map[string]any{"project": "app", "match": "warning:"})
	if !strings.Contains(out, "1 selected") || !strings.Contains(out, "Model.swift:3:1: warning") {
		t.Errorf("build_log:\n%s", out)
	}
}

func TestRunInstallsAndLaunches(t *testing.T) {
	t.Setenv("FAKE_OK", "1")
	cfg, log := fakeTools(t, fakeXtool)
	cs := connect(t, cfg)
	out, isErr := call(t, cs, "run", map[string]any{"project": "app", "configuration": "release"})
	if isErr {
		t.Fatalf("run failed:\n%s", out)
	}
	if !strings.Contains(out, "Launched XTL-ABCD1234.com.example.app.") {
		t.Errorf("out:\n%s", out)
	}
	c := calls(t, log)
	for _, want := range []string{
		"xtool devices --no-wait",
		"xtool dev build --configuration release",
		"xtool install --udid 00008110-000A1B2C3D4E5F60 " + filepath.Join(cfg.Projects["app"].Path, "xtool", "Example.app"),
		"ideviceinstaller -u 00008110-000A1B2C3D4E5F60 list",
		"xtool launch --udid 00008110-000A1B2C3D4E5F60 XTL-ABCD1234.com.example.app",
	} {
		if !strings.Contains(c, want) {
			t.Errorf("missing call %q in:\n%s", want, c)
		}
	}
}

func TestStatusHidesTheAppleID(t *testing.T) {
	cfg, _ := fakeTools(t, fakeXtool)
	out, _ := call(t, connect(t, cfg), "status", nil)
	for _, want := range []string{"- app: ", "bundle ID com.example.app", "Signed in to Apple Developer Services: true", "Test iPhone [usb]: 00008110-000A1B2C3D4E5F60", "Xcode 26.1"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "someone@example.com") {
		t.Errorf("the Apple ID leaked:\n%s", out)
	}
}

func TestLogs(t *testing.T) {
	cfg, log := fakeTools(t, fakeXtool)
	cs := connect(t, cfg)
	start := time.Now()
	out, isErr := call(t, cs, "logs", map[string]any{"project": "app", "seconds": 2, "match": "token"})
	if isErr {
		t.Fatalf("logs failed:\n%s", out)
	}
	if time.Since(start) > 10*time.Second {
		t.Error("idevicesyslog was not stopped")
	}
	if !strings.Contains(out, "2 log lines in 2s") || !strings.Contains(out, "token refused") || strings.Contains(out, "[connected") {
		t.Errorf("out:\n%s", out)
	}
	if !strings.Contains(calls(t, log), "idevicesyslog -u 00008110-000A1B2C3D4E5F60 --no-colors -p Example -m token") {
		t.Errorf("calls: %s", calls(t, log))
	}
	if _, isErr := call(t, cs, "logs", map[string]any{"project": "app", "all_processes": true}); !isErr {
		t.Error("the whole device log without match must be refused")
	}
	if _, isErr := call(t, cs, "logs", map[string]any{"project": "app", "seconds": 500}); !isErr {
		t.Error("too long must be refused")
	}
}

func TestRefusals(t *testing.T) {
	cfg, log := fakeTools(t, fakeXtool)
	cs := connect(t, cfg)
	if out, isErr := call(t, cs, "build", map[string]any{"project": "/etc"}); !isErr || !strings.Contains(out, `no project "/etc"`) {
		t.Errorf("unknown project: %v %s", isErr, out)
	}
	if out, isErr := call(t, cs, "uninstall", map[string]any{"project": "app", "confirm": "yes"}); !isErr || !strings.Contains(out, `set confirm to "app"`) {
		t.Errorf("uninstall without confirm: %v %s", isErr, out)
	}
	if strings.Contains(calls(t, log), "uninstall") {
		t.Error("uninstall ran without confirm")
	}
	if _, isErr := call(t, cs, "launch", map[string]any{"project": "app", "udid": "-rf /"}); !isErr {
		t.Error("a bad udid must be refused")
	}
	out, isErr := call(t, cs, "uninstall", map[string]any{"project": "app", "confirm": "app"})
	if isErr || !strings.Contains(out, "Removed XTL-ABCD1234.com.example.app") {
		t.Errorf("uninstall: %v %s", isErr, out)
	}
}

func TestOneJobAtATime(t *testing.T) {
	s := newServer(&Config{})
	unlock, err := s.lock("build app")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.lock("run app"); err == nil || !strings.Contains(err.Error(), "busy: build app") {
		t.Fatalf("got %v", err)
	}
	unlock()
	if u, err := s.lock("run app"); err != nil {
		t.Fatal(err)
	} else {
		u()
	}
}

func TestFindInstalled(t *testing.T) {
	list := "CFBundleIdentifier, CFBundleVersion\nXTL-ABCD.com.example.app.widget, \"1\"\nXTL-ABCD.com.example.app, \"1\"\n"
	if got := findInstalled(list, "com.example.app"); got != "XTL-ABCD.com.example.app" {
		t.Fatalf("got %q", got)
	}
	if got := findInstalled("com.example.app, \"1\"\n"+list, "com.example.app"); got != "com.example.app" {
		t.Fatalf("exact first, got %q", got)
	}
	old := "Total: 2 apps\ncom.apple.Pages - Pages 14.0\nXTL-ABCD.com.example.app - Example 0.1.0\n"
	if got := findInstalled(old, "com.example.app"); got != "XTL-ABCD.com.example.app" {
		t.Fatalf("1.1 format, got %q", got)
	}
	if got := findInstalled(list, "com.other"); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestToken(t *testing.T) {
	if !isLoopback("127.0.0.1:1") || !isLoopback("localhost:1") || !isLoopback("[::1]:1") || isLoopback("0.0.0.0:1") || isLoopback(":8766") {
		t.Fatal("isLoopback")
	}
}

func TestPreBuildRunsBeforeXtoolWithSDK(t *testing.T) {
	cfg, calls := fakeTools(t, "")
	home := t.TempDir()
	// The SDK sits behind a symlink, as SwiftPM installs it.
	real := filepath.Join(home, "sdks", "darwin.xtoolsdk", "Xcode.app", "Contents", "Developer", "Platforms", "iPhoneOS.platform", "Developer", "SDKs", "iPhoneOS27.1.sdk")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(real, "SDKSettings.json"), []byte("{}"), 0o644)
	os.MkdirAll(filepath.Join(home, "sdks", "darwin.xtoolsdk", "toolset", "bin"), 0o755)
	os.MkdirAll(filepath.Join(home, ".swiftpm", "swift-sdks"), 0o755)
	os.Symlink(filepath.Join(home, "sdks", "darwin.xtoolsdk"), filepath.Join(home, ".swiftpm", "swift-sdks", "darwin.artifactbundle"))
	t.Setenv("CFFIXED_USER_HOME", home)

	script := filepath.Join(t.TempDir(), "pre.sh")
	os.WriteFile(script, []byte("#!/bin/sh\necho \"pre $* SDKROOT=$SDKROOT\" >> "+calls+"\n"), 0o755)
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "clang"), []byte("#!/bin/sh\n"), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	cfg.Projects["app"].PreBuild = []string{script, "SDK={sdkroot}", "CC={clang}", "T={toolset}"}
	s := newServer(cfg)
	first, _, err := s.build(context.Background(), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{}}, buildIn{Project: "app"})
	if err != nil {
		t.Fatal(err)
	}
	log, _ := os.ReadFile(calls)
	if len(log) == 0 {
		t.Fatalf("nothing ran: %s", first.Content[0].(*mcp.TextContent).Text)
	}
	lines := strings.Split(strings.TrimSpace(string(log)), "\n")
	if len(lines) < 2 || !strings.HasPrefix(lines[0], "pre SDK=") || !strings.HasPrefix(lines[1], "xtool dev build") {
		t.Fatalf("calls: %q", lines)
	}
	wantT := " T=" + filepath.Join(home, ".swiftpm", "swift-sdks", "darwin.artifactbundle", "toolset", "bin")
	if !strings.Contains(lines[0], "iPhoneOS27.1.sdk CC="+filepath.Join(bin, "clang")+wantT+" SDKROOT=") || !strings.HasSuffix(lines[0], "iPhoneOS27.1.sdk") {
		t.Errorf("placeholder or SDKROOT not set: %q", lines[0])
	}

	// A failing pre_build stops the build before xtool.
	os.WriteFile(script, []byte("#!/bin/sh\necho broken\nexit 3\n"), 0o755)
	os.Remove(calls)
	res, _, _ := s.build(context.Background(), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{}}, buildIn{Project: "app"})
	if log, _ := os.ReadFile(calls); strings.Contains(string(log), "xtool dev build") {
		t.Error("xtool ran after a failed pre_build")
	}
	if out := res.Content[0].(*mcp.TextContent).Text; !strings.Contains(out, "pre_build failed") {
		t.Errorf("result: %s", out)
	}
}
