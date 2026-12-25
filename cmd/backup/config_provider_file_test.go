// Copyright 2026 - offen.software <hioffen@posteo.de>
// SPDX-License-Identifier: MPL-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/offen/envconfig"
)

func TestLoadConfigValuesFromFiles(t *testing.T) {
	originalLookup := envconfig.Lookup
	t.Cleanup(func() { envconfig.Lookup = originalLookup })

	dir := t.TempDir()
	secret := filepath.Join(dir, "secret")
	if err := os.WriteFile(secret, []byte("s3cr3t"), 0600); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name               string
		values             map[string]string
		expectedPassphrase string
		expectedErrors     []string
	}{
		{
			name:               "existing file",
			values:             map[string]string{"GPG_PASSPHRASE_FILE": secret},
			expectedPassphrase: "s3cr3t",
		},
		{
			name:   "empty location",
			values: map[string]string{"GPG_PASSPHRASE_FILE": ""},
		},
		{
			name:           "missing file",
			values:         map[string]string{"GPG_PASSPHRASE_FILE": filepath.Join(dir, "typo")},
			expectedErrors: []string{"GPG_PASSPHRASE_FILE"},
		},
		{
			// Docker creates a directory when the source of a bind mount does not exist
			name:           "directory",
			values:         map[string]string{"GPG_PASSPHRASE_FILE": dir},
			expectedErrors: []string{"GPG_PASSPHRASE_FILE"},
		},
		{
			name: "multiple missing files",
			values: map[string]string{
				"GPG_PASSPHRASE_FILE":        filepath.Join(dir, "typo"),
				"AWS_SECRET_ACCESS_KEY_FILE": filepath.Join(dir, "other-typo"),
			},
			expectedErrors: []string{"GPG_PASSPHRASE_FILE", "AWS_SECRET_ACCESS_KEY_FILE"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			config, err := loadConfig(func(key string) (string, bool) {
				value, ok := test.values[key]
				return value, ok
			})

			if len(test.expectedErrors) != 0 {
				if err == nil {
					t.Fatal("Expected unreadable file to be rejected")
				}
				for _, key := range test.expectedErrors {
					if !strings.Contains(err.Error(), key) {
						t.Errorf("Expected error to mention %s, got %v", key, err)
					}
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}
			if config.GpgPassphrase != test.expectedPassphrase {
				t.Errorf("Got passphrase %q, want %q", config.GpgPassphrase, test.expectedPassphrase)
			}
		})
	}
}
