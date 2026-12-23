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

package controllers

import (
	"slices"
	"strings"
	"testing"

	atev1 "go.ate.dev/substrate/api/infra/k8s/ate/v1"
	"go.ate.dev/substrate/internal/egresspolicy"
	"go.ate.dev/substrate/internal/installdefaults"
)

// TestGuestHookPathArg checks that only a micro-VM pool carrying the
// annotation gets --guest-hook-path, and gets it exactly once.
func TestGuestHookPathArg(t *testing.T) {
	const hooks = "/usr/share/oci/hooks"
	tests := []struct {
		name        string
		class       atev1.SandboxClass
		annotations map[string]string
		noTemplate  bool
		want        string
	}{
		{name: "microvm with annotation", class: atev1.SandboxClassMicroVM, annotations: map[string]string{GuestHookPathAnnotation: hooks}, want: hooks},
		{name: "microvm without annotation", class: atev1.SandboxClassMicroVM, annotations: map[string]string{"other": "x"}},
		{name: "microvm without template", class: atev1.SandboxClassMicroVM, noTemplate: true},
		{name: "gvisor with annotation", class: atev1.SandboxClassGvisor, annotations: map[string]string{GuestHookPathAnnotation: hooks}},
		{name: "default class with annotation", class: "", annotations: map[string]string{GuestHookPathAnnotation: hooks}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var tmpl *atev1.WorkerPoolPodTemplate
			if !tt.noTemplate {
				tmpl = &atev1.WorkerPoolPodTemplate{Annotations: tt.annotations}
			}
			wp := testWorkerPoolApplyConfig(tmpl)
			wp.Spec.SandboxClasses = []atev1.WorkerPoolSandboxClass{{Name: tt.class}}
			args := buildDeploymentApplyConfig(wp, workerOTelSettings{}, WorkerPprofSettings{}, installdefaults.SystemNamespace, installdefaults.AteletServiceAccount, installdefaults.RouterServiceAccount, egresspolicy.DNSEgressPolicyEnforceInAtunnel, nil).Spec.Template.Spec.Containers[0].Args

			var got []string
			for _, a := range args {
				if strings.HasPrefix(a, "--guest-hook-path") {
					got = append(got, a)
				}
			}
			var want []string
			if tt.want != "" {
				want = []string{"--guest-hook-path=" + tt.want}
			}
			if !slices.Equal(got, want) {
				t.Errorf("guest hook args = %q, want %q", got, want)
			}
		})
	}
}

func TestKAPCurrentEpochDirArg(t *testing.T) {
	const dir = "/var/lib/ate/armoriq/kap-current-epoch"
	for _, tt := range []struct {
		name  string
		class atev1.SandboxClass
		want  []string
	}{
		{"microvm", atev1.SandboxClassMicroVM, []string{"--kap-current-epoch-dir=" + dir}},
		{"gvisor", atev1.SandboxClassGvisor, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			wp := testWorkerPoolApplyConfig(&atev1.WorkerPoolPodTemplate{Annotations: map[string]string{KAPCurrentEpochDirAnnotation: dir}})
			wp.Spec.SandboxClasses = []atev1.WorkerPoolSandboxClass{{Name: tt.class}}
			args := buildDeploymentApplyConfig(wp, workerOTelSettings{}, WorkerPprofSettings{}, installdefaults.SystemNamespace, installdefaults.AteletServiceAccount, installdefaults.RouterServiceAccount, egresspolicy.DNSEgressPolicyEnforceInAtunnel, nil).Spec.Template.Spec.Containers[0].Args
			var got []string
			for _, a := range args {
				if strings.HasPrefix(a, "--kap-current-epoch-dir") || strings.HasPrefix(a, "--guest-hook-path") {
					got = append(got, a)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("args = %q, want %q", got, tt.want)
			}
		})
	}
}
