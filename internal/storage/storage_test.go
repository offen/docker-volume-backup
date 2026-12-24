// Copyright 2026 - offen.software <hioffen@posteo.de>
// SPDX-License-Identifier: MPL-2.0

package storage

import "testing"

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
