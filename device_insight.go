/*
 * Copyright (c) 2026 Noah Zeumer
 *
 * Project: xtools-mcp
 * Created: 2026-12-10
 * Updated: 2026-12-10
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
	"errors"
	"fmt"
	"howett.net/plist"
	"io"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielpaulus/go-ios/ios"
	"github.com/danielpaulus/go-ios/ios/afc"
	"github.com/danielpaulus/go-ios/ios/crashreport"
	dtx "github.com/danielpaulus/go-ios/ios/dtx_codec"
	"github.com/danielpaulus/go-ios/ios/house_arrest"
	"github.com/danielpaulus/go-ios/ios/nskeyedarchiver"
)

// What goIOS reads from the phone beyond the screen: crash reports and
// app containers through lockdown services (usbmuxd, no tunnel, no disk
// image), and process samples through instruments (tunnel).

type crashFile struct {
	Name string
	Data []byte
}

type fileEntry struct {
	Name  string
	Dir   bool
	Size  int64
	Link  string
	Error string
}

type perfSample struct {
	At        time.Duration // since the start
	CPU       float64       // percent of one core
	Footprint uint64        // bytes
	Resident  uint64        // bytes
	Threads   int
}

// lockdown is the device as usbmuxd sees it: enough for lockdown services.
func (g *goIOS) lockdown(udid string) (ios.DeviceEntry, error) {
	d, err := ios.GetDevice(udid)
	if err != nil {
		return ios.DeviceEntry{}, fmt.Errorf("device %s through usbmuxd: %w", udid, err)
	}
	return d, nil
}

// crashReports moves the phone's pending reports into place and fetches
// those whose name matches pattern ("Testudo*").
func (g *goIOS) crashReports(ctx context.Context, udid, pattern string) ([]crashFile, error) {
	d, err := g.lockdown(udid)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "xtools-crash-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if err := crashreport.DownloadReports(d, pattern, dir); err != nil {
		return nil, fmt.Errorf("crash reports: %w", err)
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []crashFile
	for _, e := range ents {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err == nil {
			out = append(out, crashFile{e.Name(), data})
		}
	}
	return out, nil
}

// container opens the app's container (house_arrest): the whole one for a
// development-signed app, else only Documents.
func (g *goIOS) container(udid, bundleID string) (*afc.Client, error) {
	d, err := g.lockdown(udid)
	if err != nil {
		return nil, err
	}
	c, err := house_arrest.New(d, bundleID)
	if err != nil {
		return nil, fmt.Errorf("app container of %s: %w", bundleID, err)
	}
	return c, nil
}

func (g *goIOS) listFiles(_ context.Context, udid, bundleID, dir string) ([]fileEntry, error) {
	c, err := g.container(udid, bundleID)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	names, err := c.List(dir)
	if err != nil {
		return nil, err
	}
	var out []fileEntry
	for _, n := range names {
		if n == "." || n == ".." {
			continue
		}
		e := fileEntry{Name: n}
		if info, err := c.Stat(path.Join(dir, n)); err != nil {
			e.Error = err.Error()
		} else {
			e.Dir, e.Size, e.Link = info.IsDir(), info.Size, info.LinkTarget
		}
		out = append(out, e)
	}
	return out, nil
}

// readFile reads up to limit bytes from offset of a file in the container,
// and returns them with the file's size; a folder is an error.
func (g *goIOS) readFile(_ context.Context, udid, bundleID, p string, offset, limit int64) ([]byte, int64, error) {
	c, err := g.container(udid, bundleID)
	if err != nil {
		return nil, 0, err
	}
	defer c.Close()
	info, err := c.Stat(p)
	if err != nil {
		return nil, 0, err
	}
	if info.IsDir() {
		return nil, 0, errIsDir
	}
	f, err := c.Open(p, afc.READ_ONLY)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	// AFC has a seek, but go-ios does not offer it: read past the offset.
	if offset > 0 {
		if _, err := io.CopyN(io.Discard, f, offset); err != nil {
			return nil, info.Size, err
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, limit))
	return data, info.Size, err
}

var errIsDir = errors.New("is a folder")

const (
	instrumentsService = "com.apple.instruments.dtservicehub"
	deviceInfoChannel  = "com.apple.instruments.server.services.deviceinfo"
	sysmontapChannel   = "com.apple.instruments.server.services.sysmontap"
)

type sampleDispatcher struct {
	conn *dtx.Connection
	ch   chan dtx.Message
}

func (d sampleDispatcher) Dispatch(m dtx.Message) {
	dtx.SendAckIfNeeded(d.conn, m)
	select {
	case d.ch <- m:
	default: // a slow reader loses a sample, never blocks the connection
	}
}

// sample reads a process' CPU and memory once a second for d.
func (g *goIOS) sample(ctx context.Context, udid string, pid int, d time.Duration) ([]perfSample, error) {
	dev, err := g.device(ctx, udid)
	if err != nil {
		return nil, err
	}
	conn, err := dtx.NewTunnelConnection(dev, instrumentsService)
	if err != nil {
		return nil, fmt.Errorf("instruments: %w", err)
	}
	defer conn.Close()
	disp := sampleDispatcher{conn: conn, ch: make(chan dtx.Message, 64)}
	conn.MessageDispatcher = disp

	info := conn.RequestChannelIdentifier(deviceInfoChannel, sampleDispatcher{conn: conn, ch: make(chan dtx.Message, 1)})
	// The device's own attribute lists, as Xcode and go-ios send them: the
	// values of a process come in the order of procAttrs.
	procAttrs, err := attributeList(info, "sysmonProcessAttributes")
	if err != nil {
		return nil, err
	}
	sysAttrs, err := attributeList(info, "sysmonSystemAttributes")
	if err != nil {
		return nil, err
	}
	names := make([]string, len(procAttrs))
	for i, a := range procAttrs {
		names[i], _ = a.(string)
	}
	if !slices.Contains(names, "pid") {
		return nil, fmt.Errorf("instruments: the device offers no pid attribute")
	}
	tap := conn.RequestChannelIdentifier(sysmontapChannel, disp)
	if _, err := tap.MethodCall("setConfig:", map[string]interface{}{
		"ur": 1000, "bm": 0, "cpuUsage": true, "physFootprint": true,
		"sampleInterval": 1000000000, "procAttrs": procAttrs, "sysAttrs": sysAttrs,
	}); err != nil {
		return nil, fmt.Errorf("instruments: sysmontap config: %w", err)
	}
	if err := tap.MethodCallAsync("start"); err != nil {
		return nil, fmt.Errorf("instruments: sysmontap start: %w", err)
	}
	defer func() { _ = tap.MethodCallAsync("stop") }()

	start := time.Now()
	timer := time.NewTimer(d)
	defer timer.Stop()
	var out []perfSample
	var seen []string // what came, for an error without samples
	for {
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		case <-timer.C:
			if len(out) == 0 {
				return nil, fmt.Errorf("instruments: no sample of process %d in %d message(s): %s", pid, len(seen), strings.Join(seen, "; "))
			}
			return out, nil
		case m := <-disp.ch:
			if s, ok := processSample(m.Payload, names, pid); ok {
				s.At = time.Since(start).Round(100 * time.Millisecond)
				out = append(out, s)
			} else if len(seen) < 4 {
				seen = append(seen, describePayload(m.Payload))
			}
		}
	}
}

func describeMap(m map[string]interface{}) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for i, k := range keys {
		switch v := m[k].(type) {
		case string, bool, int, int64, uint64, float64, uint32, int32:
			keys[i] = fmt.Sprintf("%s=%v", k, v)
		}
	}
	desc := "map{" + strings.Join(keys, ",") + "}"
	if pr := reflect.ValueOf(m["Processes"]); pr.Kind() == reflect.Map && pr.Len() > 0 {
		k := pr.MapKeys()[0]
		desc += fmt.Sprintf(" Processes[%v]=%T", k.Interface(), pr.MapIndex(k).Interface())
	}
	return desc
}

func attributeList(c *dtx.Channel, selector string) ([]interface{}, error) {
	resp, err := c.MethodCall(selector)
	if err != nil {
		return nil, fmt.Errorf("instruments: %s: %w", selector, err)
	}
	if len(resp.Payload) == 0 {
		return nil, fmt.Errorf("instruments: %s: empty answer", selector)
	}
	l, ok := resp.Payload[0].([]interface{})
	if !ok {
		return nil, fmt.Errorf("instruments: %s: got %T", selector, resp.Payload[0])
	}
	return l, nil
}

// describePayload says what a message holds, in a line: types, map keys,
// and the type of a Processes key.
func describePayload(payload []interface{}) string {
	var parts []string
	for _, p := range payload {
		switch v := p.(type) {
		case []interface{}:
			var inner []string
			for _, e := range v {
				m, ok := e.(map[string]interface{})
				if !ok {
					inner = append(inner, fmt.Sprintf("%T", e))
					continue
				}
				inner = append(inner, describeMap(m))
			}
			parts = append(parts, "["+strings.Join(inner, " ")+"]")
		case nskeyedarchiver.DTActivityTraceTapMessage:
			parts = append(parts, "tap"+describeMap(v.DTTapMessagePlist))
		case []byte:
			head := v[:min(len(v), 24)]
			d, err := decodeBlob(v)
			switch {
			case err != nil:
				parts = append(parts, fmt.Sprintf("%d bytes %x (%v)", len(v), head, err))
			default:
				parts = append(parts, fmt.Sprintf("%d bytes -> %s", len(v), describePayload([]interface{}{d})))
			}
		case string:
			parts = append(parts, fmt.Sprintf("%q", v))
		default:
			parts = append(parts, fmt.Sprintf("%T", p))
		}
	}
	if len(parts) == 0 {
		return "empty"
	}
	return strings.Join(parts, " ")
}

// processSample finds pid's row in a sysmontap message: payload[0] is a
// list of maps; one has "Processes", pid -> values in the order of names.
// go-ios decodes the pid keys as strings like "uint64{5912}".
func processSample(payload []interface{}, names []string, pid int) (perfSample, bool) {
	if len(payload) == 0 {
		return perfSample{}, false
	}
	for _, m := range sampleMaps(payload[0]) {
		procs := reflect.ValueOf(m["Processes"])
		if procs.Kind() != reflect.Map {
			continue
		}
		for _, k := range procs.MapKeys() {
			if key, ok := number(k.Interface()); !ok || int(key) != pid {
				continue
			}
			vals, _ := procs.MapIndex(k).Interface().([]interface{})
			var s perfSample
			for i, n := range names {
				if i >= len(vals) {
					break
				}
				v, _ := number(vals[i])
				switch n {
				case "cpuUsage":
					s.CPU = v
				case "physFootprint":
					s.Footprint = uint64(v)
				case "memResidentSize":
					s.Resident = uint64(v)
				case "threadCount":
					s.Threads = int(v)
				}
			}
			return s, true
		}
	}
	return perfSample{}, false
}

// sampleMaps are the maps a sysmontap message carries: a list of maps,
// or, on recent iOS, a DTSysmonTapMessage (go-ios decodes it as a
// DTActivityTraceTapMessage) with the map in DTTapMessagePlist.
func sampleMaps(p interface{}) []map[string]interface{} {
	switch v := p.(type) {
	case nskeyedarchiver.DTActivityTraceTapMessage:
		return []map[string]interface{}{v.DTTapMessagePlist}
	case map[string]interface{}:
		return []map[string]interface{}{v}
	case []byte:
		if d, err := decodeBlob(v); err == nil {
			return sampleMaps(d)
		}
	case []interface{}:
		var out []map[string]interface{}
		for _, e := range v {
			out = append(out, sampleMaps(e)...)
		}
		return out
	}
	return nil
}

// decodeBlob decodes data a message carries as bytes: an NSKeyedArchiver
// archive or a plain property list.
func decodeBlob(b []byte) (interface{}, error) {
	l, err := nskeyedarchiver.Unarchive(b)
	if err == nil {
		return l, nil
	}
	if !bytes.HasPrefix(b, []byte("bplist")) && !bytes.HasPrefix(b, []byte("<?xml")) {
		return nil, fmt.Errorf("archive: %v", firstLine(err.Error()))
	}
	var v interface{}
	if _, perr := plist.Unmarshal(b, &v); perr != nil {
		return nil, fmt.Errorf("archive: %v; plist: %v", firstLine(err.Error()), perr)
	}
	return v, nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func number(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case string:
		// go-ios turns non-string dictionary keys into "uint64{5912}".
		x = strings.TrimSuffix(strings.TrimPrefix(x, "uint64{"), "}")
		f, err := strconv.ParseFloat(x, 64)
		return f, err == nil
	case nil:
		return 0, false
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(rv.Uint()), true
	case reflect.Float32, reflect.Float64:
		return rv.Float(), true
	}
	return 0, false
}
