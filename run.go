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
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

// result is what a command left behind.
type result struct {
	Exit     int
	Duration time.Duration
	Output   string // cleaned: no colours, progress lines collapsed
	Err      error  // could not start, or killed
}

// run runs a command without a shell, with stdin closed (xtool must never
// wait for an answer), in its own process group so a cancel or timeout
// ends the compiler's children too. Each line of output goes to onLine.
func run(ctx context.Context, dir string, timeout time.Duration, onLine func(string), name string, args ...string) result {
	return runEnv(ctx, dir, timeout, nil, onLine, name, args...)
}

// runEnv is run with extra environment variables (KEY=value).
func runEnv(ctx context.Context, dir string, timeout time.Duration, env []string, onLine func(string), name string, args ...string) result {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 10 * time.Second
	cmd.Env = append(append(os.Environ(), "NO_COLOR=1", "TERM=dumb"), env...)

	var buf lockedBuffer
	lines := &lineWriter{fn: onLine}
	w := io.MultiWriter(&buf, lines)
	cmd.Stdout, cmd.Stderr = w, w

	start := time.Now()
	err := cmd.Run()
	lines.flush()
	r := result{Duration: time.Since(start).Round(time.Second), Output: clean(buf.String())}
	if cmd.ProcessState != nil {
		r.Exit = cmd.ProcessState.ExitCode()
	}
	if ctx.Err() == context.DeadlineExceeded {
		r.Err = fmt.Errorf("timed out after %s", timeout)
	} else if ctx.Err() != nil {
		r.Err = fmt.Errorf("cancelled")
	} else if err != nil && cmd.ProcessState == nil {
		r.Err = err
	}
	return r
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// lineWriter hands complete lines (split at \n or \r) to fn.
type lineWriter struct {
	mu   sync.Mutex
	fn   func(string)
	part []byte
}

func (w *lineWriter) Write(p []byte) (int, error) {
	if w.fn == nil {
		return len(p), nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, b := range p {
		if b == '\n' || b == '\r' {
			if s := strings.TrimSpace(stripANSI(string(w.part))); s != "" {
				w.fn(s)
			}
			w.part = w.part[:0]
			continue
		}
		w.part = append(w.part, b)
	}
	return len(p), nil
}

func (w *lineWriter) flush() { _, _ = w.Write([]byte{'\n'}) }

var ansi = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

func stripANSI(s string) string { return ansi.ReplaceAllString(s, "") }

// clean removes colours and keeps only the last state of each progress
// line ("\r[Signing] 40%" ... "\r[Signing] 100%").
func clean(s string) string {
	s = stripANSI(s)
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if i := strings.LastIndexByte(strings.TrimRight(line, "\r"), '\r'); i >= 0 {
			line = line[i+1:]
		}
		out = append(out, strings.TrimRight(line, "\r \t"))
	}
	return strings.Join(out, "\n")
}

// diagnostics are the compiler's error and warning lines, each with the
// lines that show the code, without repeats.
func diagnostics(out string, max int) (errs []string, warnings int) {
	lines := strings.Split(out, "\n")
	seen := map[string]bool{}
	for i, l := range lines {
		switch {
		case isError(l):
			if seen[l] {
				continue
			}
			seen[l] = true
			block := []string{l}
			for j := i + 1; j < len(lines) && j <= i+3; j++ {
				if isError(lines[j]) || isWarning(lines[j]) || strings.TrimSpace(lines[j]) == "" {
					break
				}
				block = append(block, lines[j])
			}
			if len(errs) < max {
				errs = append(errs, strings.Join(block, "\n"))
			}
		case isWarning(l):
			if !seen[l] {
				seen[l] = true
				warnings++
			}
		}
	}
	return errs, warnings
}

var (
	errorLine   = regexp.MustCompile(`(^|\s|:)(error|fatal error): `)
	warningLine = regexp.MustCompile(`(^|\s|:)warning: `)
)

func isError(l string) bool   { return errorLine.MatchString(l) }
func isWarning(l string) bool { return warningLine.MatchString(l) }

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = append([]string{fmt.Sprintf("… %d lines before", len(lines)-n)}, lines[len(lines)-n:]...)
	}
	return strings.Join(lines, "\n")
}
