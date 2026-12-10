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
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"howett.net/plist"
)

// inspector reads from the phone without acting on it: crash reports and
// the app's container. It needs only usbmuxd, so these tools are there
// without device control too.
type inspector interface {
	crashReports(ctx context.Context, udid, pattern string) ([]crashFile, error)
	listFiles(ctx context.Context, udid, bundleID, dir string) ([]fileEntry, error)
	readFile(ctx context.Context, udid, bundleID, p string, offset, limit int64) ([]byte, int64, error)
}

const (
	maxCrashes   = 5
	maxFileBytes = 64 << 10
	maxEntries   = 300
	maxPerfSecs  = 60
)

type crashesIn struct {
	Project string `json:"project" jsonschema:"the project name"`
	Count   int    `json:"count,omitempty" jsonschema:"how many of the newest reports to show, 1 to 5 (default 1)"`
	UDID    string `json:"udid,omitempty" jsonschema:"the device; default: the configured or the only connected one"`
}

type filesIn struct {
	Project string `json:"project" jsonschema:"the project name"`
	Path    string `json:"path,omitempty" jsonschema:"a folder or file in the app's container, e.g. /Documents or /Library/Preferences/<bundle ID>.plist (default /)"`
	Offset  int64  `json:"offset,omitempty" jsonschema:"for a file: the first byte to read (default 0); 64 KiB are read at a time"`
	UDID    string `json:"udid,omitempty" jsonschema:"the device; default: the configured or the only connected one"`
}

type perfIn struct {
	Project string `json:"project" jsonschema:"the project name"`
	Seconds int    `json:"seconds,omitempty" jsonschema:"how long to sample, 2 to 60 (default 10)"`
	UDID    string `json:"udid,omitempty" jsonschema:"the device; default: the configured or the only connected one"`
}

func (s *Server) addInsightTools(srv *mcp.Server) {
	no := false
	mcp.AddTool(srv, &mcp.Tool{Name: "crashes", Description: "The newest crash reports of a project's app from the device: the exception, the runtime's message (a Swift fatalError's text) and the crashed thread, the app's own frames named from the last build.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &no}}, s.crashes)
	mcp.AddTool(srv, &mcp.Tool{Name: "app_files", Description: "Read the app's container on the device: list a folder, or read a file (text, JSON, plists as XML; other files as a hex preview). Read only; 64 KiB at a time.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &no}}, s.appFiles)
}

func (s *Server) crashes(ctx context.Context, req *mcp.CallToolRequest, in crashesIn) (*mcp.CallToolResult, any, error) {
	p, err := s.cfg.project(in.Project)
	if err != nil {
		return nil, nil, err
	}
	if p.Process == "" {
		return nil, nil, fmt.Errorf("project %q has no process name; set process in the config", in.Project)
	}
	if in.Count == 0 {
		in.Count = 1
	}
	if in.Count < 1 || in.Count > maxCrashes {
		return nil, nil, fmt.Errorf("count must be 1 to %d", maxCrashes)
	}
	udid, err := s.device(ctx, in.UDID)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, deviceTimeout)
	defer cancel()
	files, err := s.insp.crashReports(ctx, udid, p.Process+"*")
	if err != nil {
		return nil, nil, err
	}
	if len(files) == 0 {
		return text("No crash reports of " + p.Process + " on the device."), nil, nil
	}
	names := make([]string, len(files))
	byName := map[string][]byte{}
	for i, f := range files {
		names[i] = f.Name
		byName[f.Name] = f.Data
	}
	crashNewestFirst(names)
	sym := newSymbolizer(ctx, p.Path, s.cfg.StateDir)
	var b strings.Builder
	fmt.Fprintf(&b, "%d crash report(s) of %s on the device", len(names), p.Process)
	if len(sym.bins) == 0 {
		b.WriteString("; no build of it in .build to name the app's frames (build or run it first)")
	} else if sym.llvmSym == "" || sym.dsymutil == "" {
		b.WriteString("; the app's frames are named without file and line (llvm-symbolizer and dsymutil not found)")
	}
	b.WriteString(".\n\n")
	n := min(in.Count, len(names))
	for _, name := range names[:n] {
		b.WriteString(crashSummary(name, byName[name], sym))
		b.WriteString("\n")
	}
	if len(names) > n {
		fmt.Fprintf(&b, "Older: %s\n", strings.Join(names[n:], ", "))
	}
	return text(b.String()), nil, nil
}

// containerPath makes a path in the container: always absolute, cleaned,
// so ".." cannot climb above its root.
func containerPath(p string) (string, error) {
	if strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("path must not contain NUL")
	}
	return path.Clean("/" + p), nil
}

func (s *Server) appFiles(ctx context.Context, req *mcp.CallToolRequest, in filesIn) (*mcp.CallToolResult, any, error) {
	p, err := s.cfg.project(in.Project)
	if err != nil {
		return nil, nil, err
	}
	at, err := containerPath(in.Path)
	if err != nil {
		return nil, nil, err
	}
	if in.Offset < 0 {
		return nil, nil, fmt.Errorf("offset must not be negative")
	}
	udid, err := s.device(ctx, in.UDID)
	if err != nil {
		return nil, nil, err
	}
	id, err := s.installedID(ctx, p, udid)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, deviceTimeout)
	defer cancel()
	data, size, err := s.insp.readFile(ctx, udid, id, at, in.Offset, maxFileBytes)
	if errors.Is(err, errIsDir) {
		ents, err := s.insp.listFiles(ctx, udid, id, at)
		if err != nil {
			return nil, nil, err
		}
		return text(listing(at, ents)), nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", at, err)
	}
	return text(fileView(at, data, size, in.Offset)), nil, nil
}

func listing(dir string, ents []fileEntry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %d entries\n", dir, len(ents))
	for i, e := range ents {
		if i == maxEntries {
			fmt.Fprintf(&b, "… %d more\n", len(ents)-maxEntries)
			break
		}
		switch {
		case e.Error != "":
			fmt.Fprintf(&b, "  %s (%s)\n", e.Name, e.Error)
		case e.Dir:
			fmt.Fprintf(&b, "  %s/\n", e.Name)
		case e.Link != "":
			fmt.Fprintf(&b, "  %s -> %s\n", e.Name, e.Link)
		default:
			fmt.Fprintf(&b, "  %s  %d bytes\n", e.Name, e.Size)
		}
	}
	return b.String()
}

// fileView shows a file the way a model can read it.
func fileView(name string, data []byte, size, offset int64) string {
	var b strings.Builder
	end := offset + int64(len(data))
	fmt.Fprintf(&b, "%s: %d bytes", name, size)
	if offset > 0 || end < size {
		fmt.Fprintf(&b, ", showing bytes %d to %d (offset reads on)", offset, end)
	}
	b.WriteString("\n")
	switch {
	case offset == 0 && bytes.HasPrefix(data, []byte("bplist00")) && end == size:
		var v any
		if _, err := plist.Unmarshal(data, &v); err == nil {
			if x, err := plist.MarshalIndent(v, plist.XMLFormat, "  "); err == nil {
				b.WriteString("(binary plist, as XML)\n")
				b.Write(x)
				return b.String()
			}
		}
	case offset == 0 && bytes.HasPrefix(data, []byte("SQLite format 3\x00")):
		b.WriteString("(an SQLite database: copy it off the device to query it)\n")
		return b.String()
	}
	if utf8.Valid(trimPartialRune(data)) {
		b.Write(data)
		return b.String()
	}
	b.WriteString("(binary; the first 512 bytes)\n")
	b.WriteString(hex.Dump(data[:min(len(data), 512)]))
	return b.String()
}

// trimPartialRune drops a rune the 64 KiB cut split.
func trimPartialRune(b []byte) []byte {
	for i := 0; i < 3 && len(b) > 0 && !utf8.Valid(b); i++ {
		b = b[:len(b)-1]
	}
	return b
}

func (s *Server) perf(ctx context.Context, req *mcp.CallToolRequest, in perfIn) (*mcp.CallToolResult, any, error) {
	p, err := s.cfg.project(in.Project)
	if err != nil {
		return nil, nil, err
	}
	if p.Process == "" {
		return nil, nil, fmt.Errorf("project %q has no process name; set process in the config", in.Project)
	}
	if in.Seconds == 0 {
		in.Seconds = 10
	}
	if in.Seconds < 2 || in.Seconds > maxPerfSecs {
		return nil, nil, fmt.Errorf("seconds must be 2 to %d", maxPerfSecs)
	}
	udid, err := s.device(ctx, in.UDID)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, deviceTimeout)
	defer cancel()
	ps, err := s.phone.processes(ctx, udid)
	if err != nil {
		return nil, nil, err
	}
	mine := appProcesses(ps, p.Process)
	if len(mine) == 0 {
		return nil, nil, fmt.Errorf("%s is not running: launch it first", p.Process)
	}
	samples, err := s.phone.sample(ctx, udid, mine[0].PID, time.Duration(in.Seconds)*time.Second)
	if err != nil && len(samples) == 0 {
		return nil, nil, err
	}
	return text(perfReport(p.Process, mine[0].PID, samples)), nil, nil
}

func perfReport(name string, pid int, ss []perfSample) string {
	if len(ss) == 0 {
		return fmt.Sprintf("No samples of %s (process %d): it may have ended.", name, pid)
	}
	var b strings.Builder
	var sum, peak float64
	maxMem := uint64(0)
	for _, x := range ss {
		sum += x.CPU
		peak = max(peak, x.CPU)
		maxMem = max(maxMem, x.Footprint)
	}
	first, last := ss[0], ss[len(ss)-1]
	fmt.Fprintf(&b, "%s (process %d), %d samples over %s:\n", name, pid, len(ss), last.At)
	fmt.Fprintf(&b, "CPU: %.1f%% on average, %.1f%% at most (100%% is one core)\n", sum/float64(len(ss)), peak)
	fmt.Fprintf(&b, "Memory footprint: %s at first, %s at the end (%+.1f MB), %s at most\n",
		mb(first.Footprint), mb(last.Footprint), (float64(last.Footprint)-float64(first.Footprint))/1e6, mb(maxMem))
	b.WriteString("\n  time    CPU %   footprint   resident  threads\n")
	for _, x := range ss {
		fmt.Fprintf(&b, "%6s  %6.1f  %10s %10s  %7d\n", x.At, x.CPU, mb(x.Footprint), mb(x.Resident), x.Threads)
	}
	return b.String()
}

func mb(n uint64) string {
	return fmt.Sprintf("%.1f MB", float64(n)/1e6)
}
