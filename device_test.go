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
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/danielpaulus/go-ios/ios/hid"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakePhone records what the tools ask of the phone.
type fakePhone struct {
	calls   []string
	procs   []process
	samples []perfSample
	crashes []crashFile
	files   map[string][]byte // path -> content; a path ending in / is a folder
}

// screen is a 100×200 PNG.
var screen = func() []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 100, 200))); err != nil {
		panic(err)
	}
	return b.Bytes()
}()

func (f *fakePhone) screenshot(_ context.Context, udid string) ([]byte, error) {
	f.calls = append(f.calls, "screenshot "+udid)
	return screen, nil
}

func (f *fakePhone) touch(_ context.Context, udid string, path []hid.NormalizedPoint, d time.Duration, edge hid.Edge) error {
	first, last := path[0], path[len(path)-1]
	f.calls = append(f.calls, fmt.Sprintf("touch %s %.3f,%.3f -> %.3f,%.3f (%d points) %s edge %d", udid, first.X, first.Y, last.X, last.Y, len(path), d, edge))
	return nil
}

func (f *fakePhone) press(_ context.Context, udid string, b hid.Button) error {
	f.calls = append(f.calls, "press "+udid+" "+b.String())
	return nil
}

func (f *fakePhone) setPasteboard(_ context.Context, udid, text string) error {
	f.calls = append(f.calls, "pasteboard "+udid+" "+text)
	return nil
}

func (f *fakePhone) launch(_ context.Context, udid, id string) (int, error) {
	f.calls = append(f.calls, "launch "+udid+" "+id)
	return 4242, nil
}

func (f *fakePhone) processes(_ context.Context, udid string) ([]process, error) {
	f.calls = append(f.calls, "processes "+udid)
	return f.procs, nil
}

func (f *fakePhone) kill(_ context.Context, udid string, pid int) error {
	f.calls = append(f.calls, fmt.Sprintf("kill %s %d", udid, pid))
	return nil
}

const udid = "00008110-000A1B2C3D4E5F60"

func deviceServer(t *testing.T) (*mcp.ClientSession, *fakePhone, string) {
	t.Helper()
	cfg, log := fakeTools(t, fakeXtool)
	cfg.DeviceControl = &DeviceControl{BundleIDs: []string{"com.apple.Preferences"}}
	if err := cfg.normalize(); err != nil {
		t.Fatal(err)
	}
	s := newServer(cfg)
	if s.settle != 500*time.Millisecond {
		t.Fatalf("settle %s", s.settle)
	}
	s.settle = 0
	f := &fakePhone{procs: []process{
		{1, "file:///usr/libexec/backboardd"},
		{42, "file:///private/var/containers/Bundle/Application/AB-CD/Example.app/Example"},
		{43, "file:///private/var/containers/Bundle/Application/AB-CD/Example.app/PlugIns/ExampleWidget.appex/ExampleWidget"},
	}}
	s.phone, s.insp = f, f
	return connectServer(t, s), f, log
}

func TestDeviceControlDefaults(t *testing.T) {
	cfg, _ := fakeTools(t, fakeXtool)
	cfg.DeviceControl = &DeviceControl{}
	if err := cfg.normalize(); err != nil {
		t.Fatal(err)
	}
	dc := cfg.DeviceControl
	if dc.DDIDir != filepath.Join(cfg.StateDir, "ddi") || dc.StateDir != filepath.Join(cfg.StateDir, "go-ios") || dc.TunnelPort != 60105 {
		t.Fatalf("got %+v", dc)
	}
	cfg.DeviceControl = &DeviceControl{BundleIDs: []string{"com.apple.Preferences; rm -rf /"}}
	if err := cfg.normalize(); err == nil {
		t.Fatal("a bundle ID with spaces must be refused")
	}
}

func TestDeviceToolsOnlyWhenOn(t *testing.T) {
	cfg, _ := fakeTools(t, fakeXtool)
	r, err := connect(t, cfg).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range r.Tools {
		if slices.Contains([]string{"screenshot", "kill", "tap", "swipe", "press_button", "set_pasteboard"}, tool.Name) {
			t.Errorf("%s without device_control", tool.Name)
		}
	}
	cs, _, _ := deviceServer(t)
	r, err = cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range r.Tools {
		names = append(names, tool.Name)
	}
	for _, want := range []string{"screenshot", "kill", "launch", "tap", "swipe", "press_button", "set_pasteboard"} {
		if !slices.Contains(names, want) {
			t.Errorf("no %s with device_control: %v", want, names)
		}
	}
}

func TestScreenshotIsAnImage(t *testing.T) {
	cs, f, _ := deviceServer(t)
	r, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "screenshot", Arguments: map[string]any{}})
	if err != nil || r.IsError {
		t.Fatalf("%v %+v", err, r)
	}
	img, ok := r.Content[0].(*mcp.ImageContent)
	if !ok || img.MIMEType != "image/png" || !bytes.Equal(img.Data, screen) {
		t.Fatalf("got %#v", r.Content[0])
	}
	if tc, ok := r.Content[1].(*mcp.TextContent); !ok || !strings.Contains(tc.Text, "100×200 pixels") {
		t.Errorf("no size: %#v", r.Content[1])
	}
	if f.calls[0] != "screenshot "+udid {
		t.Errorf("calls %v", f.calls)
	}
}

func TestLaunchThroughCoreDevice(t *testing.T) {
	cs, f, log := deviceServer(t)
	out, isErr := call(t, cs, "launch", map[string]any{"project": "app"})
	if isErr || !strings.Contains(out, "Launched XTL-ABCD1234.com.example.app (process 4242).") {
		t.Fatalf("%v %s", isErr, out)
	}
	if strings.Contains(calls(t, log), "xtool launch") {
		t.Error("xtool launch ran with device control on")
	}
	out, isErr = call(t, cs, "launch", map[string]any{"bundle_id": "com.apple.Preferences"})
	if isErr || !strings.Contains(out, "Launched com.apple.Preferences") {
		t.Fatalf("%v %s", isErr, out)
	}
	out, isErr = call(t, cs, "launch", map[string]any{"bundle_id": "com.apple.mobilesafari"})
	if !isErr || !strings.Contains(out, "not allowed") {
		t.Fatalf("an app that is not allowed: %v %s", isErr, out)
	}
	if _, isErr := call(t, cs, "launch", map[string]any{"project": "app", "bundle_id": "com.apple.Preferences"}); !isErr {
		t.Error("project and bundle_id together must be refused")
	}
	want := []string{"launch " + udid + " XTL-ABCD1234.com.example.app", "launch " + udid + " com.apple.Preferences"}
	if !slices.Equal(f.calls, want) {
		t.Errorf("calls %v, want %v", f.calls, want)
	}
}

func TestKillStopsOnlyTheApp(t *testing.T) {
	cs, f, _ := deviceServer(t)
	out, isErr := call(t, cs, "kill", map[string]any{"project": "app"})
	if isErr || !strings.Contains(out, "Stopped Example (1 process(es))") {
		t.Fatalf("%v %s", isErr, out)
	}
	if !slices.Contains(f.calls, "kill "+udid+" 42") || slices.Contains(f.calls, "kill "+udid+" 43") {
		t.Errorf("calls %v", f.calls)
	}
	f.procs = nil
	if out, _ := call(t, cs, "kill", map[string]any{"project": "app"}); !strings.Contains(out, "not running") {
		t.Errorf("out %s", out)
	}
}

func TestTapUsesScreenshotPixels(t *testing.T) {
	cs, f, _ := deviceServer(t)
	// No screenshot yet: tap takes one to learn the size.
	out, isErr := call(t, cs, "tap", map[string]any{"x": 50, "y": 100})
	if isErr || !strings.Contains(out, "Tapped 50, 100.") {
		t.Fatalf("%v %s", isErr, out)
	}
	want := []string{"screenshot " + udid, "touch " + udid + " 0.505,0.502 -> 0.505,0.502 (1 points) 60ms edge 0"}
	if !slices.Equal(f.calls, want) {
		t.Fatalf("calls %v, want %v", f.calls, want)
	}
	// The size is known now; a long press holds.
	call(t, cs, "tap", map[string]any{"x": 0, "y": 0, "hold_ms": 1500})
	if got := f.calls[len(f.calls)-1]; got != "touch "+udid+" 0.005,0.003 -> 0.005,0.003 (1 points) 1.5s edge 0" {
		t.Errorf("long press: %s", got)
	}
	if len(f.calls) != 3 {
		t.Errorf("a second screenshot: %v", f.calls)
	}
	for _, bad := range []map[string]any{{"x": 100, "y": 10}, {"x": -1, "y": 10}, {"x": 1, "y": 1, "hold_ms": 9000}} {
		if _, isErr := call(t, cs, "tap", bad); !isErr {
			t.Errorf("%v must be refused", bad)
		}
	}
}

func TestSwipe(t *testing.T) {
	cs, f, _ := deviceServer(t)
	out, isErr := call(t, cs, "swipe", map[string]any{"from_x": 50, "from_y": 199, "to_x": 50, "to_y": 100, "edge": "bottom"})
	if isErr || !strings.Contains(out, "Swiped") {
		t.Fatalf("%v %s", isErr, out)
	}
	if got := f.calls[len(f.calls)-1]; got != "touch "+udid+" 0.505,0.998 -> 0.505,0.502 (14 points) 300ms edge 3" {
		t.Errorf("got %s", got)
	}
	if _, isErr := call(t, cs, "swipe", map[string]any{"from_x": 1, "from_y": 1, "to_x": 2, "to_y": 2, "edge": "middle"}); !isErr {
		t.Error("an unknown edge must be refused")
	}
}

func TestPressButtonAndPasteboard(t *testing.T) {
	cs, f, _ := deviceServer(t)
	if out, isErr := call(t, cs, "press_button", map[string]any{"button": "Home"}); isErr || !strings.Contains(out, "Pressed home.") {
		t.Fatalf("%v %s", isErr, out)
	}
	if _, isErr := call(t, cs, "press_button", map[string]any{"button": "power"}); !isErr {
		t.Error("an unknown button must be refused")
	}
	if out, isErr := call(t, cs, "set_pasteboard", map[string]any{"text": "grüß"}); isErr || !strings.Contains(out, "4 characters") {
		t.Fatalf("%v %s", isErr, out)
	}
	if _, isErr := call(t, cs, "set_pasteboard", map[string]any{"text": ""}); !isErr {
		t.Error("empty text must be refused")
	}
	want := []string{"press " + udid + " home", "pasteboard " + udid + " grüß"}
	if !slices.Equal(f.calls, want) {
		t.Errorf("calls %v, want %v", f.calls, want)
	}
}

func TestPersonalizedDDI(t *testing.T) {
	dir := t.TempDir()
	if _, ok := personalizedDDI(dir); ok {
		t.Fatal("found an image in an empty folder")
	}
	for _, d := range []string{"ddi-17E5179g/Restore", "ios27/Restore", "ios26/Restore", "notes"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(d, "Restore") {
			if err := os.WriteFile(filepath.Join(dir, d, "BuildManifest.plist"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	// go-ios' own download is skipped; of the others the last by name.
	if got, ok := personalizedDDI(dir); !ok || got != filepath.Join(dir, "ios27", "Restore") {
		t.Fatalf("got %q %v", got, ok)
	}
}

// iOS finishes an update of a running app only when it quits, so run
// stops the app before `xtool install`.
func TestRunStopsTheAppBeforeInstalling(t *testing.T) {
	t.Setenv("FAKE_OK", "1")
	cs, f, log := deviceServer(t)
	out, isErr := call(t, cs, "run", map[string]any{"project": "app"})
	if isErr || !strings.Contains(out, "Stopped Example before installing") {
		t.Fatalf("%v %s", isErr, out)
	}
	k := slices.Index(f.calls, "kill "+udid+" 42")
	l := slices.IndexFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, "launch ") })
	if k < 0 || l < k || slices.Contains(f.calls, "kill "+udid+" 43") {
		t.Errorf("calls %v", f.calls)
	}
	if !strings.Contains(calls(t, log), "xtool install --udid "+udid) {
		t.Error("no install")
	}
}
