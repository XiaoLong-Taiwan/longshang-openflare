//go:build !windows

// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package updater

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/Rain-kl/OpenFlare/pkg/logger"
)

const installedBinaryMode = 0o755

func replaceAndRestart(ctx context.Context, executable, stagedBinary string) error {
	logger.InfoF(ctx, "[Updater] Swapping executable: %s -> %s", executable, stagedBinary)
	backup := executable + ".old"

	if err := os.Remove(backup); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to remove previous backup: %w", err)
	}

	if err := os.Rename(executable, backup); err != nil {
		return fmt.Errorf("failed to back up current executable: %w", err)
	}

	if err := os.Rename(stagedBinary, executable); err != nil {
		return rollbackExecutable(executable, backup, fmt.Errorf("failed to replace current executable: %w", err))
	}

	if err := os.Chmod(executable, installedBinaryMode); err != nil { //nolint:gosec // the installed application binary must be executable.
		return rollbackExecutable(executable, backup, fmt.Errorf("failed to set executable permissions: %w", err))
	}

	stagingDir := filepath.Dir(stagedBinary)
	// Cleanup is best effort; a leftover staging directory must not block restart.
	_ = os.RemoveAll(stagingDir)

	logger.InfoF(ctx, "[Updater] Executing syscall.Exec to restart service: %s", executable)
	if err := syscall.Exec(executable, os.Args, os.Environ()); err != nil { //nolint:gosec // executable is resolved from os.Executable and never supplied by a request.
		return rollbackExecutable(executable, backup, fmt.Errorf("execute updated binary: %w", err))
	}
	return nil
}

func rollbackExecutable(executable, backup string, cause error) error {
	if err := os.Rename(backup, executable); err != nil {
		return errors.Join(cause, fmt.Errorf("restore original executable: %w", err))
	}
	return cause
}
