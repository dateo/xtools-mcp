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
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// leases keep one MCP session at a time acting on a device: several agents
// share one phone, and one agent's taps would land in another's test. The
// first session that acts on a device holds it until it has been idle for
// the lease time or releases it; reading (screenshot, logs, find, crashes)
// needs no lease.
type leases struct {
	mu   sync.Mutex
	idle time.Duration
	now  func() time.Time
	held map[string]lease // udid -> holder
	// alive says whether a session is still connected; a closed one's
	// lease ends at once. nil: every session counts as connected.
	alive func(session string) bool
}

type lease struct {
	session string
	client  string
	last    time.Time
	what    string
}

func newLeases(idle time.Duration) *leases {
	return &leases{idle: idle, now: time.Now, held: map[string]lease{}}
}

// take gives the device to the session, or says who holds it.
func (l *leases) take(udid, session, client, what string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if h, ok := l.held[udid]; ok && h.session != session && now.Sub(h.last) < l.idle && (l.alive == nil || l.alive(h.session)) {
		free := h.last.Add(l.idle)
		return fmt.Errorf("the device is in use by another session (%s, last %s at %s); it is free at %s, or when that session calls release_device. Read-only tools (screenshot, find, logs, crashes) work meanwhile",
			orDash(h.client), h.what, h.last.Format("15:04:05"), free.Format("15:04:05"))
	}
	l.held[udid] = lease{session: session, client: client, last: now, what: what}
	return nil
}

// release frees the devices the session holds; it returns how many.
func (l *leases) release(session string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for udid, h := range l.held {
		if h.session == session {
			delete(l.held, udid)
			n++
		}
	}
	return n
}

// status lists the leases that still hold.
func (l *leases) status() map[string]lease {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := map[string]lease{}
	for udid, h := range l.held {
		if l.now().Sub(h.last) < l.idle {
			out[udid] = h
		}
	}
	return out
}

// connected reports whether one of srv's sessions has the ID.
func connected(srv *mcp.Server) func(string) bool {
	return func(id string) bool {
		for ss := range srv.Sessions() {
			if ss.ID() == id {
				return true
			}
		}
		return false
	}
}

func sessionOf(req *mcp.CallToolRequest) (id, client string) {
	if req == nil || req.Session == nil {
		return "", ""
	}
	if p := req.Session.InitializeParams(); p != nil && p.ClientInfo != nil {
		client = p.ClientInfo.Name
	}
	return req.Session.ID(), client
}

// actOn picks the device and takes its lease for the calling session.
func (s *Server) actOn(ctx context.Context, req *mcp.CallToolRequest, udid string) (string, error) {
	udid, err := s.device(ctx, udid)
	if err != nil {
		return "", err
	}
	id, client := sessionOf(req)
	what := "a call"
	if req != nil && req.Params != nil {
		what = req.Params.Name
	}
	if err := s.leases.take(udid, id, client, what); err != nil {
		return "", err
	}
	return udid, nil
}

func (s *Server) releaseDevice(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
	id, _ := sessionOf(req)
	n := s.leases.release(id)
	if n == 0 {
		return text("This session held no device."), nil, nil
	}
	return text(fmt.Sprintf("Released %d device(s).", n)), nil, nil
}
