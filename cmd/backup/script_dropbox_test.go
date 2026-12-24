// Copyright 2026 - offen.software <hioffen@posteo.de>
// SPDX-License-Identifier: MPL-2.0

package main

import (
	"strings"
	"testing"

	"github.com/offen/envconfig"
)

func TestDropboxPartialCredentialsInitError(t *testing.T) {
	originalLookup := envconfig.Lookup
	t.Cleanup(func() { envconfig.Lookup = originalLookup })

	for _, test := range []struct {
		name        string
		values      map[string]string
		wantMissing []string
	}{
		{
			name: "only remote path skips dropbox without error",
			values: map[string]string{
				"DROPBOX_REMOTE_PATH": "/backups",
			},
		},
		{
			name: "key and secret without refresh token errors",
			values: map[string]string{
				"DROPBOX_APP_KEY":    "app-key",
				"DROPBOX_APP_SECRET": "app-secret",
			},
			wantMissing: []string{"DROPBOX_REFRESH_TOKEN"},
		},
		{
			name: "refresh token without key and secret errors",
			values: map[string]string{
				"DROPBOX_REFRESH_TOKEN": "refresh-token",
			},
			wantMissing: []string{"DROPBOX_APP_KEY", "DROPBOX_APP_SECRET"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			config, err := loadConfig(func(key string) (string, bool) {
				value, ok := test.values[key]
				return value, ok
			})
			if err != nil {
				t.Fatal(err)
			}
			config.BackupArchive = ""

			s := newScript(config)
			defer func() {
				if hookErr := s.runHooks(nil); hookErr != nil {
					t.Error(hookErr)
				}
			}()

			err = s.init()
			if len(test.wantMissing) == 0 {
				if err != nil {
					t.Fatalf("Expected no error, got %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("Expected error when Dropbox credentials are partially configured, got nil")
			}
			for _, key := range test.wantMissing {
				if !strings.Contains(err.Error(), key) {
					t.Errorf("Expected error %q to mention %q", err.Error(), key)
				}
			}
		})
	}
}
