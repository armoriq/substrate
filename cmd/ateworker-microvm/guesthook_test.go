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

import "testing"

func TestValidateGuestHookPath(t *testing.T) {
	for _, tt := range []struct {
		path    string
		wantErr bool
	}{
		{"", false},
		{"/usr/share/oci/hooks", false},
		{"/", false},
		{"usr/share/oci/hooks", true},
		{"/usr/share/oci/hooks/", true},
		{"/usr/share/../oci/hooks", true},
		{"/usr//share", true},
		{"./hooks", true},
	} {
		if err := validateGuestHookPath(tt.path); (err != nil) != tt.wantErr {
			t.Errorf("validateGuestHookPath(%q) error = %v, want error %v", tt.path, err, tt.wantErr)
		}
	}
}
