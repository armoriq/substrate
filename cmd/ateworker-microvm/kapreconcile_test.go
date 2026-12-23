//go:build linux

// Copyright 2026 The Agent Substrate Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//
// Written by ArmorIQ in 2026.

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReconcileRestoredAuthority(t *testing.T) {
	type files map[string]string
	tests := []struct {
		name      string
		off       bool
		durable   files // relative to durableDir
		current   files // relative to the current-epoch dir
		wantErr   string
		wantStale bool
	}{
		{name: "off", off: true, durable: files{"kap/kap-igroup": "g", "kap/kap-epoch": "1"}, current: files{"g": "5"}},
		{name: "never bound", current: files{"g": "5"}},
		{name: "no current epoch for igroup", durable: files{"kap/kap-igroup": "g", "kap/kap-epoch": "1"}},
		{name: "same epoch", durable: files{"kap/kap-igroup": "g", "kap/kap-epoch": "3"}, current: files{"g": "3"}},
		{name: "newer snapshot", durable: files{"kap/kap-igroup": "g", "kap/kap-epoch": "4\n"}, current: files{"g": "3\n"}},
		{name: "stale", durable: files{"kap/kap-igroup": "g", "kap/kap-epoch": "2"}, current: files{"g": "3"}, wantStale: true},
		{name: "igroup escapes", durable: files{"kap/kap-igroup": "../g", "kap/kap-epoch": "9"}, current: files{"g": "3"}, wantErr: "not a valid igroup name"},
		{name: "igroup dotdot", durable: files{"kap/kap-igroup": "..", "kap/kap-epoch": "9"}, wantErr: "not a valid igroup name"},
		{name: "epoch deleted", durable: files{"kap/kap-igroup": "g"}, current: files{"g": "3"}, wantErr: "records no authority epoch"},
		{name: "epoch garbage", durable: files{"kap/kap-igroup": "g", "kap/kap-epoch": "x9"}, current: files{"g": "3"}, wantErr: "not an epoch"},
		{name: "current garbage", durable: files{"kap/kap-igroup": "g", "kap/kap-epoch": "3"}, current: files{"g": "-1"}, wantErr: "not an epoch"},
		{name: "oversized record", durable: files{"kap/kap-igroup": "g", "kap/kap-epoch": strings.Repeat("9", 300)}, current: files{"g": "3"}, wantErr: "longer than"},
		{name: "file at durable root is ignored", durable: files{"kap-igroup": "g", "kap-epoch": "1"}, current: files{"g": "3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			durable, current := t.TempDir(), t.TempDir()
			write := func(root string, fs files) {
				for rel, body := range fs {
					p := filepath.Join(root, rel)
					if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			write(durable, tt.durable)
			write(current, tt.current)
			dir := current
			if tt.off {
				dir = ""
			}
			err := reconcileRestoredAuthority(context.Background(), dir, durable)
			var stale *kapStaleSnapshotError
			switch {
			case tt.wantStale:
				if !errors.As(err, &stale) {
					t.Fatalf("got %v, want a stale snapshot error", err)
				}
			case tt.wantErr != "":
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("got %v, want an error containing %q", err, tt.wantErr)
				}
			default:
				if err != nil {
					t.Fatalf("got %v, want nil", err)
				}
			}
		})
	}
}

func TestValidateKAPCurrentEpochDir(t *testing.T) {
	for _, tt := range []struct {
		path    string
		wantErr bool
	}{
		{"", false},
		{"/var/lib/ate/armoriq/kap-current-epoch", false},
		{"/var/lib/ate", true},
		{"/var/lib/ate-other/x", true},
		{"/etc/kap", true},
		{"/var/lib/ate/../x", true},
		{"var/lib/ate/x", true},
	} {
		if err := validateKAPCurrentEpochDir(tt.path); (err != nil) != tt.wantErr {
			t.Errorf("validateKAPCurrentEpochDir(%q) error = %v, want error %v", tt.path, err, tt.wantErr)
		}
	}
}
