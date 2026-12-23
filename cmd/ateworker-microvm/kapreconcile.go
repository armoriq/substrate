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
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Restore-time reconciliation of KAP authority.
//
// A snapshot captures authority as it was. Nothing in the restore path
// re-checks it: a MEMORY restore creates no container, so no OCI hook fires,
// and the guest resumes with the epoch it held when the snapshot was taken.
//
// The guest's prestart hook records the igroup and authority epoch it
// installed in the durable volume named kapDurableVolume, which every snapshot
// captures. After the durable volumes are re-materialised and before the VM
// starts, that epoch is compared with the igroup's current epoch, read from a
// node directory outside the snapshot. A lower snapshot epoch refuses the
// restore, so a stale guest never executes.
//
// The recorded epoch is reported by the guest. This refuses an honest guest
// coming back with superseded authority; it does not stop a compromised guest
// that forges its own record. That needs the host to record the epoch at bind
// time from the control plane.
//
// Off unless --kap-current-epoch-dir is set. With it set, an actor that never
// recorded an igroup, or an igroup with no current epoch on the node, restores
// as before. Anything malformed refuses the restore.
const (
	kapDurableVolume = "kap"
	kapEpochFile     = "kap-epoch"
	kapIgroupFile    = "kap-igroup"
	// Epoch and igroup files hold a short token; anything longer is malformed.
	kapRecordMaxBytes = 256
)

// kapIgroupName is what an igroup directory name may look like. It keeps a
// guest-written name from escaping the current-epoch directory.
var kapIgroupName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

type kapStaleSnapshotError struct {
	igroup        string
	snapshotEpoch uint64
	currentEpoch  uint64
}

func (e *kapStaleSnapshotError) Error() string {
	return fmt.Sprintf("refusing restore: igroup %q was snapshotted at authority epoch %d but its current epoch is %d",
		e.igroup, e.snapshotEpoch, e.currentEpoch)
}

// readKAPRecord returns the trimmed contents of a small record file, and false
// when it is missing or empty.
func readKAPRecord(path string) (string, bool, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("while opening %s: %w", path, err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, kapRecordMaxBytes+1))
	if err != nil {
		return "", false, fmt.Errorf("while reading %s: %w", path, err)
	}
	if len(raw) > kapRecordMaxBytes {
		return "", false, fmt.Errorf("refusing restore: %s is longer than %d bytes", path, kapRecordMaxBytes)
	}
	text := strings.TrimSpace(string(raw))
	return text, text != "", nil
}

func readKAPEpoch(path string) (uint64, bool, error) {
	text, ok, err := readKAPRecord(path)
	if err != nil || !ok {
		return 0, ok, err
	}
	epoch, err := strconv.ParseUint(text, 10, 64)
	if err != nil {
		return 0, false, fmt.Errorf("refusing restore: %s holds %q, not an epoch", path, text)
	}
	return epoch, true, nil
}

// reconcileRestoredAuthority refuses a restore whose recorded KAP authority has
// been superseded. durableDir holds the re-materialised durable volumes.
func reconcileRestoredAuthority(ctx context.Context, currentDir, durableDir string) error {
	if currentDir == "" {
		return nil
	}
	volDir := filepath.Join(durableDir, kapDurableVolume)
	igroup, ok, err := readKAPRecord(filepath.Join(volDir, kapIgroupFile))
	if err != nil || !ok {
		// No igroup recorded: this actor never bound one.
		return err
	}
	if !kapIgroupName.MatchString(igroup) {
		return fmt.Errorf("refusing restore: snapshot names igroup %q, which is not a valid igroup name", igroup)
	}
	current, ok, err := readKAPEpoch(filepath.Join(currentDir, igroup))
	if err != nil || !ok {
		// No current epoch on this node for the igroup: nothing to compare.
		return err
	}
	snapshot, ok, err := readKAPEpoch(filepath.Join(volDir, kapEpochFile))
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("refusing restore: snapshot names igroup %q but records no authority epoch", igroup)
	}
	if snapshot < current {
		return &kapStaleSnapshotError{igroup: igroup, snapshotEpoch: snapshot, currentEpoch: current}
	}
	slog.InfoContext(ctx, "KAP authority reconciled at restore",
		slog.String("igroup", igroup), slog.Uint64("snapshot_epoch", snapshot), slog.Uint64("current_epoch", current))
	return nil
}
