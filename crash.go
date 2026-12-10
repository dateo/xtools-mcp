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
	"debug/macho"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// A crash report as iOS 15 and newer write it (.ips): a JSON header line,
// then a JSON body.
type ipsHeader struct {
	AppName    string `json:"app_name"`
	AppVersion string `json:"app_version"`
	BuildVer   string `json:"build_version"`
	BundleID   string `json:"bundleID"`
	BugType    string `json:"bug_type"`
	Timestamp  string `json:"timestamp"`
	OSVersion  string `json:"os_version"`
}

type ipsFrame struct {
	ImageOffset    uint64 `json:"imageOffset"`
	ImageIndex     int    `json:"imageIndex"`
	Symbol         string `json:"symbol"`
	SymbolLocation uint64 `json:"symbolLocation"`
	SourceFile     string `json:"sourceFile"`
	SourceLine     int    `json:"sourceLine"`
}

type ipsThread struct {
	Name      string     `json:"name"`
	Queue     string     `json:"queue"`
	Triggered bool       `json:"triggered"`
	Frames    []ipsFrame `json:"frames"`
}

type ipsImage struct {
	Base uint64 `json:"base"`
	UUID string `json:"uuid"`
	Name string `json:"name"`
	Path string `json:"path"`
}

type ipsBody struct {
	ProcName  string `json:"procName"`
	Exception struct {
		Type    string `json:"type"`
		Signal  string `json:"signal"`
		Subtype string `json:"subtype"`
	} `json:"exception"`
	Termination struct {
		Namespace string   `json:"namespace"`
		Indicator string   `json:"indicator"`
		Reasons   []string `json:"reasons"`
	} `json:"termination"`
	ASI                    map[string][]string `json:"asi"`
	FaultingThread         int                 `json:"faultingThread"`
	Threads                []ipsThread         `json:"threads"`
	UsedImages             []ipsImage          `json:"usedImages"`
	LastExceptionBacktrace []ipsFrame          `json:"lastExceptionBacktrace"`
}

const (
	maxCrashFrames = 40
	maxRawCrash    = 16 << 10
)

// crashSummary turns a report into what the model needs: what happened,
// the messages the runtime left (a Swift fatalError's text), and the
// crashed thread with the app's own frames symbolicated. Reports that are
// not .ips JSON come back as text, cut.
func crashSummary(name string, data []byte, sym *symbolizer) string {
	var b strings.Builder
	fmt.Fprintf(&b, "== %s\n", name)
	head, body, ok := bytes.Cut(data, []byte("\n"))
	var h ipsHeader
	var c ipsBody
	if !ok || json.Unmarshal(head, &h) != nil || json.Unmarshal(body, &c) != nil || len(c.Threads) == 0 {
		if len(data) > maxRawCrash {
			data = append(data[:maxRawCrash:maxRawCrash], "\n… (cut)"...)
		}
		b.Write(data)
		b.WriteString("\n")
		return b.String()
	}
	fmt.Fprintf(&b, "%s %s (%s), %s, iOS %s\n", orDash(h.AppName), h.AppVersion, h.BundleID, h.Timestamp, h.OSVersion)
	if c.Exception.Type != "" {
		fmt.Fprintf(&b, "Exception: %s (%s) %s\n", c.Exception.Type, c.Exception.Signal, c.Exception.Subtype)
	}
	if c.Termination.Indicator != "" || len(c.Termination.Reasons) > 0 {
		fmt.Fprintf(&b, "Termination: %s %s %s\n", c.Termination.Namespace, c.Termination.Indicator, strings.Join(c.Termination.Reasons, "; "))
	}
	keys := make([]string, 0, len(c.ASI))
	for k := range c.ASI {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, m := range c.ASI[k] {
			fmt.Fprintf(&b, "Message (%s): %s\n", k, strings.TrimSpace(m))
		}
	}
	if len(c.LastExceptionBacktrace) > 0 {
		b.WriteString("\nLast exception backtrace:\n")
		writeFrames(&b, c.LastExceptionBacktrace, c.UsedImages, sym)
	}
	t := c.FaultingThread
	if t < 0 || t >= len(c.Threads) {
		t = 0
		for i, th := range c.Threads {
			if th.Triggered {
				t = i
			}
		}
	}
	th := c.Threads[t]
	fmt.Fprintf(&b, "\nCrashed thread %d %s %s:\n", t, th.Name, th.Queue)
	writeFrames(&b, th.Frames, c.UsedImages, sym)
	return b.String()
}

func writeFrames(b *strings.Builder, frames []ipsFrame, images []ipsImage, sym *symbolizer) {
	n := min(len(frames), maxCrashFrames)
	var resolved []string
	if sym != nil {
		resolved = sym.resolve(frames[:n], images)
	}
	for i, f := range frames[:n] {
		img := "?"
		if f.ImageIndex >= 0 && f.ImageIndex < len(images) {
			img = images[f.ImageIndex].Name
		}
		where := f.Symbol
		if f.SymbolLocation > 0 && where != "" {
			where = fmt.Sprintf("%s + %d", where, f.SymbolLocation)
		}
		if f.SourceFile != "" {
			where += fmt.Sprintf(" (%s:%d)", f.SourceFile, f.SourceLine)
		}
		if resolved != nil && resolved[i] != "" {
			where = resolved[i]
		}
		if where == "" {
			where = fmt.Sprintf("+0x%x", f.ImageOffset)
		}
		fmt.Fprintf(b, "%3d  %-24s %s\n", i, img, where)
	}
	if len(frames) > n {
		fmt.Fprintf(b, "     … %d more frames\n", len(frames)-n)
	}
}

// symbolizer names the frames of the app's own binaries: the unstripped
// ones in the project's .build, matched to the crash by UUID.
type symbolizer struct {
	ctx      context.Context
	bins     map[string]string // UUID (upper case, no dashes) -> binary
	demangle string            // swift-demangle, or ""
	llvmSym  string            // llvm-symbolizer, or ""
	dsymutil string            // dsymutil, or ""
	dsymDir  string            // where dSYMs go
}

// newSymbolizer looks for the binaries in the project's .build folder,
// up to a few levels down.
func newSymbolizer(ctx context.Context, project, stateDir string) *symbolizer {
	s := &symbolizer{ctx: ctx, bins: map[string]string{}, dsymDir: filepath.Join(stateDir, "dsym")}
	s.demangle = lookTool("swift-demangle")
	s.llvmSym = lookTool("llvm-symbolizer", "/usr/lib/llvm-18/bin/llvm-symbolizer")
	s.dsymutil = lookTool("dsymutil", "/usr/lib/llvm-18/bin/dsymutil")
	root := filepath.Join(project, ".build")
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			if strings.Count(rel, string(filepath.Separator)) >= 4 || strings.HasSuffix(p, ".dSYM") || strings.HasSuffix(p, ".build") && rel != "." {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || strings.Contains(d.Name(), ".") {
			return nil
		}
		if id := machoUUID(p); id != "" {
			s.bins[id] = p
		}
		return nil
	})
	return s
}

func lookTool(names ...string) string {
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}

// machoUUID is the LC_UUID of a thin arm64 Mach-O file, or "".
func machoUUID(path string) string {
	f, err := macho.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	for _, l := range f.Loads {
		raw := l.Raw()
		if len(raw) >= 24 && f.ByteOrder.Uint32(raw) == 0x1b { // LC_UUID
			return fmt.Sprintf("%X", raw[8:24])
		}
	}
	return ""
}

func normUUID(u string) string {
	return strings.ToUpper(strings.ReplaceAll(u, "-", ""))
}

// resolve returns, per frame, "function (file:line)" for frames in the
// app's binaries, and "" for the others.
func (s *symbolizer) resolve(frames []ipsFrame, images []ipsImage) []string {
	out := make([]string, len(frames))
	byBin := map[string][]int{}
	for i, f := range frames {
		if f.ImageIndex < 0 || f.ImageIndex >= len(images) {
			continue
		}
		if bin := s.bins[normUUID(images[f.ImageIndex].UUID)]; bin != "" {
			byBin[bin] = append(byBin[bin], i)
		}
	}
	for bin, idx := range byBin {
		text, syms := textAndSymbols(bin)
		if text == 0 {
			continue
		}
		addrs := make([]uint64, len(idx))
		for j, i := range idx {
			addrs[j] = text + frames[i].ImageOffset
		}
		lines := s.withLines(bin, addrs)
		for j, i := range idx {
			if lines != nil && lines[j] != "" {
				out[i] = lines[j]
				continue
			}
			if name, off, ok := nearest(syms, addrs[j]); ok {
				out[i] = fmt.Sprintf("%s + %d", s.demangled(name), off)
			}
		}
	}
	return out
}

// withLines asks llvm-symbolizer for function, file and line, through a
// dSYM that dsymutil makes from the debug map (the .o files in .build).
// nil when the tools are missing or fail.
func (s *symbolizer) withLines(bin string, addrs []uint64) []string {
	if s.llvmSym == "" || s.dsymutil == "" {
		return nil
	}
	if err := os.MkdirAll(s.dsymDir, 0o700); err != nil {
		return nil
	}
	dsym := filepath.Join(s.dsymDir, filepath.Base(bin)+".dSYM")
	if r := run(s.ctx, "", 2*time.Minute, nil, s.dsymutil, "-o", dsym, bin); r.Err != nil || r.Exit != 0 {
		return nil
	}
	args := []string{"--obj=" + bin, "--dsym-hint=" + dsym, "--no-inlines", "--functions=linkage"}
	for _, a := range addrs {
		args = append(args, fmt.Sprintf("0x%x", a))
	}
	r := run(s.ctx, "", time.Minute, nil, s.llvmSym, args...)
	if r.Err != nil || r.Exit != 0 {
		return nil
	}
	return s.parseSymbolizer(r.Output, len(addrs))
}

// parseSymbolizer reads llvm-symbolizer's default output: per address a
// function line, a file:line:column line and a blank line.
func (s *symbolizer) parseSymbolizer(out string, n int) []string {
	blocks := strings.Split(strings.TrimSpace(out), "\n\n")
	if len(blocks) != n {
		return nil
	}
	res := make([]string, n)
	for i, bl := range blocks {
		ls := strings.Split(strings.TrimSpace(bl), "\n")
		if len(ls) < 2 || ls[0] == "??" {
			continue
		}
		loc := ls[1]
		if strings.HasPrefix(loc, "??") {
			res[i] = s.demangled(ls[0])
			continue
		}
		if k := strings.LastIndex(loc, ":"); k > 0 && strings.Count(loc, ":") >= 2 {
			loc = loc[:k] // drop the column
		}
		res[i] = fmt.Sprintf("%s (%s)", s.demangled(ls[0]), loc)
	}
	return res
}

func (s *symbolizer) demangled(name string) string {
	if s.demangle == "" || !(strings.HasPrefix(name, "$s") || strings.HasPrefix(name, "_$s") || strings.HasPrefix(name, "$S")) {
		return name
	}
	r := run(s.ctx, "", 10*time.Second, nil, s.demangle, "--simplified", "--compact", name)
	if r.Err != nil || r.Exit != 0 || strings.TrimSpace(r.Output) == "" {
		return name
	}
	return strings.TrimSpace(r.Output)
}

type symbol struct {
	addr uint64
	name string
}

// textAndSymbols returns the __TEXT segment's address and the binary's
// function symbols, sorted by address.
func textAndSymbols(path string) (uint64, []symbol) {
	f, err := macho.Open(path)
	if err != nil {
		return 0, nil
	}
	defer f.Close()
	seg := f.Segment("__TEXT")
	if seg == nil || f.Symtab == nil {
		return 0, nil
	}
	text := 0
	for i, sec := range f.Sections {
		if sec.Seg == "__TEXT" && sec.Name == "__text" {
			text = i + 1
		}
	}
	var syms []symbol
	for _, sy := range f.Symtab.Syms {
		// No stabs (debug map entries); defined in a section; that section is __text.
		if sy.Type&0xe0 != 0 || sy.Type&0x0e != 0x0e || int(sy.Sect) != text {
			continue
		}
		syms = append(syms, symbol{sy.Value, strings.TrimPrefix(sy.Name, "_")})
	}
	sort.Slice(syms, func(i, j int) bool { return syms[i].addr < syms[j].addr })
	return seg.Addr, syms
}

func nearest(syms []symbol, addr uint64) (string, uint64, bool) {
	i := sort.Search(len(syms), func(i int) bool { return syms[i].addr > addr }) - 1
	if i < 0 {
		return "", 0, false
	}
	return syms[i].name, addr - syms[i].addr, true
}

// crashNewestFirst sorts report names newest first: iOS names them
// <process>-<yyyy-mm-dd-hhmmss>.ips, so the date sorts as text.
func crashNewestFirst(names []string) {
	key := func(n string) string {
		base := strings.TrimSuffix(filepath.Base(n), filepath.Ext(n))
		if len(base) >= 17 {
			return base[len(base)-17:]
		}
		return base
	}
	sort.SliceStable(names, func(i, j int) bool { return key(names[i]) > key(names[j]) })
}
