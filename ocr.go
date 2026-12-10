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
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/danielpaulus/go-ios/ios/hid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Finding things on the screen by their text: the screenshot goes through
// tesseract. The accessibility service does not help here: on a real
// device it gives no element frames and no hit-testing (go-ios'
// accessibility/ax_audit.go says why).

// textLine is a line of text tesseract found, in screenshot pixels.
type textLine struct {
	Text string
	Box  image.Rectangle
	Conf float64 // mean word confidence, 0 to 100
}

func (l textLine) center() image.Point {
	return image.Pt((l.Box.Min.X+l.Box.Max.X)/2, (l.Box.Min.Y+l.Box.Max.Y)/2)
}

// parseTSV groups tesseract's TSV words into lines. Columns: level page
// block par line word left top width height conf text; words are level 5.
func parseTSV(tsv string) []textLine {
	type key struct{ block, par, line int }
	lines := map[key]*textLine{}
	words := map[key]int{}
	var order []key
	for _, row := range strings.Split(tsv, "\n") {
		f := strings.Split(strings.TrimRight(row, "\r"), "\t")
		if len(f) < 12 || f[0] != "5" {
			continue
		}
		n := make([]int, 10)
		ok := true
		for i := 0; i < 10; i++ {
			v, err := strconv.Atoi(f[i])
			if err != nil {
				ok = false
				break
			}
			n[i] = v
		}
		conf, err := strconv.ParseFloat(f[10], 64)
		word := strings.TrimSpace(f[11])
		if !ok || err != nil || word == "" || conf < 0 {
			continue
		}
		k := key{n[2], n[3], n[4]}
		box := image.Rect(n[6], n[7], n[6]+n[8], n[7]+n[9])
		l, seen := lines[k]
		if !seen {
			l = &textLine{Box: box}
			lines[k] = l
			order = append(order, k)
		} else {
			l.Text += " "
			l.Box = l.Box.Union(box)
		}
		l.Text += word
		l.Conf += conf
		words[k]++
	}
	out := make([]textLine, 0, len(order))
	for _, k := range order {
		l := lines[k]
		l.Conf /= float64(words[k])
		out = append(out, *l)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Box.Min.Y/20 != out[j].Box.Min.Y/20 {
			return out[i].Box.Min.Y < out[j].Box.Min.Y
		}
		return out[i].Box.Min.X < out[j].Box.Min.X
	})
	return out
}

// matchLines finds lines containing text, case and spacing ignored; exact
// matches first.
func matchLines(lines []textLine, text string) []textLine {
	norm := func(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }
	want := norm(text)
	var exact, part []textLine
	for _, l := range lines {
		got := norm(l.Text)
		switch {
		case got == want:
			exact = append(exact, l)
		case strings.Contains(got, want):
			part = append(part, l)
		}
	}
	return append(exact, part...)
}

// readScreen takes a screenshot and reads its text.
func (s *Server) readScreen(ctx context.Context, udid string) ([]textLine, image.Point, error) {
	tess := lookTool(s.cfg.Tesseract)
	if tess == "" {
		return nil, image.Point{}, fmt.Errorf("tesseract not found (%s): install tesseract-ocr on the host", s.cfg.Tesseract)
	}
	png, size, err := s.capture(ctx, udid)
	if err != nil {
		return nil, image.Point{}, err
	}
	dir, err := os.MkdirTemp("", "xtools-ocr-")
	if err != nil {
		return nil, image.Point{}, err
	}
	defer os.RemoveAll(dir)
	in := filepath.Join(dir, "screen.png")
	if err := os.WriteFile(in, png, 0o600); err != nil {
		return nil, image.Point{}, err
	}
	// psm 11: sparse text, as on a phone screen, in no particular order.
	args := []string{in, "stdout", "--psm", "11"}
	if langs := s.ocrLanguages(ctx, tess); langs != "" {
		args = append(args, "-l", langs)
	}
	args = append(args, "tsv")
	r := run(ctx, "", time.Minute, nil, tess, args...)
	if r.Err != nil || r.Exit != 0 {
		return nil, image.Point{}, fmt.Errorf("tesseract failed (%s): %s", exitText(r), tail(r.Output, 5))
	}
	return parseTSV(r.Output), size, nil
}

// ocrLanguages are the configured ones, or English and German where
// tesseract has them.
func (s *Server) ocrLanguages(ctx context.Context, tess string) string {
	if s.cfg.DeviceControl.OCRLanguages != "" {
		return s.cfg.DeviceControl.OCRLanguages
	}
	r := run(ctx, "", 10*time.Second, nil, tess, "--list-langs")
	var have []string
	for _, l := range strings.Fields(r.Output) {
		if l == "eng" || l == "deu" {
			have = append(have, l)
		}
	}
	return strings.Join(have, "+")
}

type findIn struct {
	Text string `json:"text,omitempty" jsonschema:"the text to look for (case ignored); empty: all text on the screen"`
	UDID string `json:"udid,omitempty" jsonschema:"the device; default: the configured or the only connected one"`
}

type tapTextIn struct {
	Text   string `json:"text" jsonschema:"the text to tap, as the screen shows it (case ignored)"`
	Index  int    `json:"index,omitempty" jsonschema:"which match, from 1, when several lines match (find lists them)"`
	HoldMS int    `json:"hold_ms,omitempty" jsonschema:"how long to hold, 0 to 5000 ms (default: a tap)"`
	UDID   string `json:"udid,omitempty" jsonschema:"the device; default: the configured or the only connected one"`
}

func (s *Server) addOCRTools(srv *mcp.Server) {
	no := false
	mcp.AddTool(srv, &mcp.Tool{Name: "find", Description: "Read the text on the device's screen (OCR of a screenshot): each line with its center in screenshot pixels, for tap. With text, only the lines that contain it.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &no}}, s.find)
	mcp.AddTool(srv, &mcp.Tool{Name: "tap_text", Description: "Tap the line of text on the screen that shows text (OCR of a fresh screenshot). Several matches need index; none lists what the screen shows.",
		Annotations: &mcp.ToolAnnotations{OpenWorldHint: &no}}, s.tapText)
}

func describeLines(ls []textLine, limit int) string {
	var b strings.Builder
	for i, l := range ls {
		if i == limit {
			fmt.Fprintf(&b, "… %d more\n", len(ls)-limit)
			break
		}
		c := l.center()
		fmt.Fprintf(&b, "%2d. %q at %d, %d (box %d,%d–%d,%d)\n", i+1, l.Text, c.X, c.Y, l.Box.Min.X, l.Box.Min.Y, l.Box.Max.X, l.Box.Max.Y)
	}
	return b.String()
}

func (s *Server) find(ctx context.Context, req *mcp.CallToolRequest, in findIn) (*mcp.CallToolResult, any, error) {
	udid, err := s.device(ctx, in.UDID)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, deviceTimeout)
	defer cancel()
	lines, size, err := s.readScreen(ctx, udid)
	if err != nil {
		return nil, nil, err
	}
	if in.Text != "" {
		m := matchLines(lines, in.Text)
		if len(m) == 0 {
			return text(fmt.Sprintf("No line contains %q. The screen (%d×%d) shows:\n%s", in.Text, size.X, size.Y, describeLines(lines, 40))), nil, nil
		}
		lines = m
	}
	return text(fmt.Sprintf("%d line(s) on the %d×%d screen; tap takes these pixels:\n%s", len(lines), size.X, size.Y, describeLines(lines, 100))), nil, nil
}

func (s *Server) tapText(ctx context.Context, req *mcp.CallToolRequest, in tapTextIn) (*mcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.Text) == "" {
		return nil, nil, fmt.Errorf("text must not be empty")
	}
	if in.HoldMS < 0 || in.HoldMS > 5000 {
		return nil, nil, fmt.Errorf("hold_ms must be 0 to 5000")
	}
	udid, err := s.actOn(ctx, req, in.UDID)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, deviceTimeout)
	defer cancel()
	lines, _, err := s.readScreen(ctx, udid)
	if err != nil {
		return nil, nil, err
	}
	m := matchLines(lines, in.Text)
	switch {
	case len(m) == 0:
		return nil, nil, fmt.Errorf("no line contains %q; the screen shows:\n%s", in.Text, describeLines(lines, 40))
	case in.Index < 0 || in.Index > len(m):
		return nil, nil, fmt.Errorf("index %d, but %d line(s) match:\n%s", in.Index, len(m), describeLines(m, 20))
	case in.Index == 0 && len(m) > 1 && !strings.EqualFold(strings.TrimSpace(m[0].Text), strings.TrimSpace(in.Text)):
		return nil, nil, fmt.Errorf("%d lines match %q; pass index:\n%s", len(m), in.Text, describeLines(m, 20))
	}
	l := m[max(in.Index, 1)-1]
	c := l.center()
	pt, err := s.point(ctx, udid, c.X, c.Y)
	if err != nil {
		return nil, nil, err
	}
	hold := time.Duration(max(in.HoldMS, 60)) * time.Millisecond
	if err := s.phone.touch(ctx, udid, []hid.NormalizedPoint{pt}, hold, hid.EdgeNone); err != nil {
		return nil, nil, err
	}
	time.Sleep(s.settle)
	return text(fmt.Sprintf("Tapped %q at %d, %d.", l.Text, c.X, c.Y)), nil, nil
}
