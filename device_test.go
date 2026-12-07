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
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakePhone records what the tools ask of the phone.
type fakePhone struct {
	calls []string
	procs []process
}

func (f *fakePhone) screenshot(_ context.Context, udid string) ([]byte, error) {
	f.calls = append(f.calls, "screenshot "+udid)
	return []byte("\x89PNG fake"), nil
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
	f := &fakePhone{procs: []process{
		{1, "file:///usr/libexec/backboardd"},
		{42, "file:///private/var/containers/Bundle/Application/AB-CD/Example.app/Example"},
		{43, "file:///private/var/containers/Bundle/Application/AB-CD/Example.app/PlugIns/ExampleWidget.appex/ExampleWidget"},
	}}
	s.phone = f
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
		if tool.Name == "screenshot" || tool.Name == "kill" {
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
	for _, want := range []string{"screenshot", "kill", "launch"} {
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
	if !ok || img.MIMEType != "image/png" || string(img.Data) != "\x89PNG fake" {
		t.Fatalf("got %#v", r.Content[0])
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
