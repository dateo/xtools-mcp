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

// Command xtools-mcp lets an agent build and run xtool (SwiftPM) iOS
// projects on the iPhone attached to this machine: a few fixed tools over
// MCP, for the projects named in its config, and nothing else. The Apple
// ID, the signing certificates and the USB connection stay on this host.
package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var version = "dev"

func main() {
	home, _ := os.UserHomeDir()
	defaultConfig := os.Getenv("XTOOLS_MCP_CONFIG")
	if defaultConfig == "" {
		defaultConfig = filepath.Join(home, ".config", "xtools-mcp", "config.json")
	}
	configPath := flag.String("config", defaultConfig, "the config file (or XTOOLS_MCP_CONFIG)")
	listen := flag.String("listen", os.Getenv("XTOOLS_MCP_LISTEN"), "serve MCP over HTTP at this address (path /mcp) instead of stdio, e.g. 127.0.0.1:8766 (or XTOOLS_MCP_LISTEN)")
	tokenFile := flag.String("token-file", "", "file with the bearer token HTTP clients must send (or set XTOOLS_MCP_TOKEN)")
	showVersion := flag.Bool("version", false, "print the version")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	log.SetFlags(0)
	log.SetPrefix("xtools-mcp: ")
	log.SetOutput(os.Stderr) // stdout is the MCP channel in stdio mode

	cfg, err := loadConfig(*configPath)
	if err != nil {
		log.Fatal(err)
	}
	s := newServer(cfg)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *listen == "" {
		if err := s.mcp(version).Run(ctx, &mcp.StdioTransport{}); err != nil && !errors.Is(err, context.Canceled) {
			log.Fatal(err)
		}
		return
	}

	token, err := readToken(*tokenFile)
	if err != nil {
		log.Fatal(err)
	}
	loopback := isLoopback(*listen)
	if token == "" && !loopback {
		log.Fatal("listening beyond loopback needs a token: --token-file or XTOOLS_MCP_TOKEN")
	}
	srv := s.mcp(version)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{
		// The token guards a non-loopback address; the SDK's own check
		// would refuse every client that is not on this machine.
		DisableLocalhostProtection: !loopback,
	})
	mux := http.NewServeMux()
	mux.Handle("/mcp", requireToken(token, handler))
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	hs := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = hs.Shutdown(sctx)
	}()
	log.Printf("serving %d project(s) at http://%s/mcp", len(cfg.Projects), *listen)
	if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func readToken(file string) (string, error) {
	if file != "" {
		b, err := os.ReadFile(file)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(b)), nil
	}
	return strings.TrimSpace(os.Getenv("XTOOLS_MCP_TOKEN")), nil
}

func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func requireToken(token string, next http.Handler) http.Handler {
	if token == "" {
		return next
	}
	want := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
