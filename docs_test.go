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
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestDocs keeps docs/ a clean Open Knowledge Format v0.2 bundle with the
// dateo conventions: the required frontmatter, a one-sentence description,
// a # Citations section naming every source, and relative links that
// resolve.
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
		if !strings.HasPrefix(f, "docs") {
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
