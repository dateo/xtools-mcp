/*
 * Copyright (c) 2026 Noah Zeumer
 *
 * Project: xtools-mcp
 * Created: 2026-12-07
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
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestDocs keeps docs/ a clean Open Knowledge Format v0.2 bundle with the
// dateo conventions: the required frontmatter, a one-sentence description,
// a # Citations section naming every source, footnotes keyed to sources,
// and relative links that resolve. The reserved files index.md and log.md
// are checked by TestDocsIndex and TestDocsLog.
func TestDocs(t *testing.T) {
	types := map[string]bool{"Overview": true, "Architecture": true, "How-to": true, "Reference": true, "Runbook": true, "Tutorial": true, "Explanation": true}
	status := map[string]bool{"draft": true, "stable": true, "deprecated": true}
	var files []string
	_ = filepath.WalkDir("docs", func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".md") {
			files = append(files, p)
		}
		return nil
	})
	if len(files) == 0 {
		t.Fatal("no docs")
	}
	field := func(fm, key string) string {
		m := regexp.MustCompile(`(?m)^` + key + `:\s*(.*)$`).FindStringSubmatch(fm)
		if m == nil {
			return ""
		}
		return strings.Trim(strings.TrimSpace(m[1]), `"`)
	}
	sentence := regexp.MustCompile(`[.!?]\s+["'0-9A-Z]`)
	link := regexp.MustCompile(`\]\(([^)#\s]+)(#[^)]*)?\)`)
	for _, f := range append(files, "README.md", "CONTRIBUTING.md", "SECURITY.md") {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		s := string(data)
		for _, m := range link.FindAllStringSubmatch(s, -1) {
			target := m[1]
			if strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") {
				continue
			}
			if strings.HasPrefix(target, "/") {
				t.Errorf("%s: link %s is not relative", f, target)
				continue
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(f), target)); err != nil {
				t.Errorf("%s: link %s does not resolve", f, target)
			}
		}
		if !strings.HasPrefix(f, "docs") || reserved(f) {
			continue
		}
		parts := strings.SplitN(s, "\n---\n", 2)
		if !strings.HasPrefix(s, "---\n") || len(parts) != 2 {
			t.Errorf("%s: no frontmatter", f)
			continue
		}
		fm := parts[0]
		if !types[field(fm, "type")] {
			t.Errorf("%s: type %q", f, field(fm, "type"))
		}
		if !status[field(fm, "status")] {
			t.Errorf("%s: status %q", f, field(fm, "status"))
		}
		for _, k := range []string{"title", "description", "tags", "timestamp", "generated"} {
			if field(fm, k) == "" {
				t.Errorf("%s: no %s", f, k)
			}
		}
		if d := field(fm, "description"); sentence.MatchString(d) || !strings.HasSuffix(d, ".") {
			t.Errorf("%s: description must be one sentence ending in a full stop: %q", f, d)
		}
		if !strings.HasPrefix(field(fm, "tags"), "[") {
			t.Errorf("%s: tags must be a list", f)
		}
		if ts, gen := field(fm, "timestamp"), field(fm, "generated"); !strings.Contains(gen, "at: "+ts) {
			t.Errorf("%s: timestamp %s differs from generated.at in %s", f, ts, gen)
		}
		ids := regexp.MustCompile(`(?m)^\s+- id: (\S+)$`).FindAllStringSubmatch(fm, -1)
		if len(ids) > 0 && !strings.Contains(parts[1], "\n# Citations\n") {
			t.Errorf("%s: sources but no # Citations", f)
		}
		known := map[string]bool{}
		for _, id := range ids {
			known[id[1]] = true
		}
		for _, m := range regexp.MustCompile(`\[\^([^\]]+)\]`).FindAllStringSubmatch(parts[1], -1) {
			if !known[m[1]] {
				t.Errorf("%s: footnote [^%s] names no source", f, m[1])
			}
		}
		for _, id := range ids {
			if !strings.Contains(parts[1], "- `"+id[1]+"`: [") {
				t.Errorf("%s: # Citations does not link source %s", f, id[1])
			}
			if !strings.Contains(parts[1], "[^"+id[1]+"]:") {
				t.Errorf("%s: no footnote for source %s", f, id[1])
			}
		}
	}
}

// reserved are the file names OKF v0.2 §3.1 keeps from concepts.
func reserved(p string) bool {
	b := filepath.Base(p)
	return b == "index.md" || b == "log.md"
}

// concepts maps each concept under docs/ (path relative to docs/) to its
// frontmatter description.
func concepts(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	desc := regexp.MustCompile(`(?m)^description:\s*"?(.*?)"?$`)
	_ = filepath.WalkDir("docs", func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") || reserved(p) {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel("docs", p)
		if m := desc.FindStringSubmatch(string(data)); m != nil {
			out[filepath.ToSlash(rel)] = m[1]
		}
		return nil
	})
	return out
}

// TestDocsIndex holds docs/index.md to OKF v0.2 §8 and §12: only
// okf_version as frontmatter, "# " sections of "* [Title](path) -
// description" entries, and every concept listed once with the
// description from its frontmatter.
func TestDocsIndex(t *testing.T) {
	data, err := os.ReadFile("docs/index.md")
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	const fm = "---\nokf_version: \"0.2\"\n---\n"
	if !strings.HasPrefix(s, fm) {
		t.Fatalf("index.md must start with %q", fm)
	}
	entry := regexp.MustCompile(`^\* \[([^\]]+)\]\(([^)]+)\) - (.+)$`)
	want := concepts(t)
	seen := map[string]bool{}
	for i, line := range strings.Split(strings.TrimPrefix(s, fm), "\n") {
		switch {
		case line == "", strings.HasPrefix(line, "# "):
		case entry.MatchString(line):
			m := entry.FindStringSubmatch(line)
			if m[2] == "log.md" {
				continue
			}
			d, ok := want[m[2]]
			switch {
			case !ok:
				t.Errorf("index.md: %s is not a concept", m[2])
			case seen[m[2]]:
				t.Errorf("index.md: %s listed twice", m[2])
			case m[3] != d:
				t.Errorf("index.md: %s: description %q, frontmatter has %q", m[2], m[3], d)
			}
			seen[m[2]] = true
		default:
			t.Errorf("index.md line %d is neither a heading nor an entry: %q", i+1, line)
		}
	}
	for p := range want {
		if !seen[p] {
			t.Errorf("index.md does not list %s", p)
		}
	}
}

// TestDocsLog holds docs/log.md to OKF v0.2 §9: no frontmatter, one "# "
// title, "## YYYY-MM-DD" headings newest first, and "* " entries under
// them (continued on lines indented by two spaces).
func TestDocsLog(t *testing.T) {
	data, err := os.ReadFile("docs/log.md")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if !strings.HasPrefix(lines[0], "# ") {
		t.Fatalf("log.md must start with a # title, not %q", lines[0])
	}
	date := regexp.MustCompile(`^## (\d{4}-\d{2}-\d{2})$`)
	last, entries := "", 0
	for i, line := range lines[1:] {
		switch {
		case line == "":
		case date.MatchString(line):
			d := date.FindStringSubmatch(line)[1]
			if last != "" && d >= last {
				t.Errorf("log.md line %d: %s is not older than %s", i+2, d, last)
			}
			if last != "" && entries == 0 {
				t.Errorf("log.md: %s has no entries", last)
			}
			last, entries = d, 0
		case strings.HasPrefix(line, "* ") && last != "":
			entries++
		case strings.HasPrefix(line, "  ") && entries > 0:
		default:
			t.Errorf("log.md line %d is not a date heading or an entry: %q", i+2, line)
		}
	}
	if last == "" || entries == 0 {
		t.Error("log.md has no dated entries")
	}
}
