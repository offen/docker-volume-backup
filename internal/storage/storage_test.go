// Copyright 2026 - offen.software <hioffen@posteo.de>
// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestObjectPrefix(t *testing.T) {
	tests := []struct {
		name            string
		destinationPath string
		pruningPrefix   string
		expected        string
	}{
		{"path", "backup", "", "backup/"},
		{"path with trailing slash", "backup/", "", "backup/"},
		{"nested path", "stacks/app", "", "stacks/app/"},
		{"path and pruning prefix", "backup", "db-", "backup/db-"},
		{"pruning prefix only", "", "db-", "db-"},
		{"no path", "", "", ""},
		{"root path", "/", "", "/"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			b := &StorageBackend{DestinationPath: test.destinationPath}
			if result := b.ObjectPrefix(test.pruningPrefix); result != test.expected {
				t.Errorf("expected %q, got %q", test.expected, result)
			}
		})
	}
}

func TestLogProgress(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "backup.tar"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if err := file.Truncate(4 << 20); err != nil {
		t.Fatal(err)
	}

	synctest.Test(t, func(t *testing.T) {
		var lines []string
		b := &StorageBackend{Log: func(_ LogLevel, _ string, msg string, params ...any) {
			lines = append(lines, fmt.Sprintf(msg, params...))
		}}

		stop := b.LogProgress("Test", file)
		if _, err := file.Read(make([]byte, 1<<20)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(90 * time.Second)
		stop()
		time.Sleep(time.Hour)

		if expected := []string{"Copied 1 of 4 MiB (25%) so far."}; !slices.Equal(lines, expected) {
			t.Errorf("expected %q, got %q", expected, lines)
		}
	})
}
