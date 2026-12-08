/*
 * Copyright (c) 2026 Noah Zeumer
 *
 * Project: xtools-mcp
 * Created: 2026-12-08
 * Updated: 2026-12-08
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
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// preBuild runs the project's pre_build command before an xtool build or
// run, and returns its output with a header line for the build log.
func (s *Server) preBuild(ctx context.Context, project, dir string, timeout time.Duration, onLine func(string), xtoolArgs []string) (string, error) {
	p := s.cfg.Projects[project]
	if p == nil || len(p.PreBuild) == 0 || len(xtoolArgs) < 2 || xtoolArgs[0] != "dev" {
		return "", nil
	}
	sdk, err := iPhoneOSSDK()
	if err != nil {
		return "pre_build: " + err.Error() + "\n", err
	}
	env := []string{"SDKROOT=" + sdk}
	clang, lookErr := exec.LookPath("clang")
	if lookErr == nil {
		env = append(env, "CC="+clang)
	}
	args := make([]string, len(p.PreBuild))
	for i, a := range p.PreBuild {
		if strings.Contains(a, "{clang}") && lookErr != nil {
			return "pre_build: no clang on the PATH\n", fmt.Errorf("pre_build: no clang on the PATH for {clang}")
		}
		args[i] = strings.NewReplacer("{sdkroot}", sdk, "{clang}", clang, "{toolset}", toolsetDir(sdk)).Replace(a)
	}
	if _, err := os.Stat("/usr/local/go/bin/go"); err == nil {
		env = append(env, "PATH="+os.Getenv("PATH")+":/usr/local/go/bin")
	}
	r := runEnv(ctx, dir, timeout, env, onLine, args[0], args[1:]...)
	out := "$ " + strings.Join(args, " ") + "\n" + r.Output
	if r.Err != nil || r.Exit != 0 {
		return out, fmt.Errorf("pre_build failed (%s)", exitText(r))
	}
	return out + "\n", nil
}

// toolsetDir is the toolset/bin (lipo, strip, ld for Apple targets) of
// the Darwin SDK that holds sdk: the nearest one above it.
func toolsetDir(sdk string) string {
	for dir := filepath.Dir(sdk); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		bin := filepath.Join(dir, "toolset", "bin")
		if fi, err := os.Stat(bin); err == nil && fi.IsDir() {
			return bin
		}
	}
	return ""
}

var errNoSDK = errors.New("no iPhoneOS SDK found in xtool's Darwin SDK (xtool sdk install)")

// iPhoneOSSDK finds the iPhoneOS SDK inside xtool's Darwin SDK
// (darwin.xtoolsdk), under the home xtool uses; it follows symlinked
// folders, as SwiftPM links installed SDKs.
func iPhoneOSSDK() (string, error) {
	for _, v := range []string{"CFFIXED_USER_HOME", "HOME"} {
		if h := os.Getenv(v); h != "" {
			if found := findSDK(h, 0, map[string]bool{}); found != "" {
				return found, nil
			}
		}
	}
	return "", errNoSDK
}

func findSDK(dir string, depth int, seen map[string]bool) string {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || seen[real] || depth > 12 {
		return ""
	}
	seen[real] = true
	name := filepath.Base(dir)
	if strings.HasPrefix(name, "iPhoneOS") && strings.HasSuffix(name, ".sdk") &&
		strings.HasSuffix(filepath.Dir(dir), filepath.Join("iPhoneOS.platform", "Developer", "SDKs")) {
		if _, err := os.Stat(filepath.Join(dir, "SDKSettings.json")); err == nil {
			return dir
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.Type().IsRegular() {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if e.Type()&fs.ModeSymlink != 0 {
			if st, err := os.Stat(p); err != nil || !st.IsDir() {
				continue
			}
		}
		if found := findSDK(p, depth+1, seen); found != "" {
			return found
		}
	}
	return ""
}
