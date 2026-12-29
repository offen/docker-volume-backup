// Copyright 2026 - offen.software <hioffen@posteo.de>
// SPDX-License-Identifier: MPL-2.0

package googledrive

import "testing"

func TestPruneQuery(t *testing.T) {
	const notFolder = "mimeType != 'application/vnd.google-apps.folder'"
	tests := []struct {
		name          string
		folderID      string
		pruningPrefix string
		expected      string
	}{
		{"no folder id", "", "db-", "'root' in parents and " + notFolder + " and name contains 'db-' and trashed = false"},
		{"root folder", "root", "db-", "'root' in parents and " + notFolder + " and name contains 'db-' and trashed = false"},
		{"folder id", "abc123", "db-", "'abc123' in parents and " + notFolder + " and name contains 'db-' and trashed = false"},
		{"no pruning prefix", "abc123", "", "'abc123' in parents and " + notFolder + " and name contains '' and trashed = false"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if result := pruneQuery(test.folderID, test.pruningPrefix); result != test.expected {
				t.Errorf("expected %q, got %q", test.expected, result)
			}
		})
	}
}
