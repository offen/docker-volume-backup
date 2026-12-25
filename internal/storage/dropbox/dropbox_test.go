// Copyright 2026 - offen.software <hioffen@posteo.de>
// SPDX-License-Identifier: MPL-2.0

package dropbox

import (
	"strings"
	"testing"

	"github.com/offen/docker-volume-backup/internal/storage"
)

func noopLog(storage.LogLevel, string, string, ...any) {}

func TestNormalizeRemotePath(t *testing.T) {
	for _, test := range []struct {
		input string
		want  string
	}{
		{input: "", want: ""},
		{input: "/", want: ""},
		{input: "///", want: ""},
		{input: ".", want: ""},
		{input: "./", want: ""},
		{input: "backup87998445656", want: "/backup87998445656"},
		{input: "/docker", want: "/docker"},
		{input: "docker/", want: "/docker"},
		{input: "/docker/", want: "/docker"},
		{input: "my/nested/dir", want: "/my/nested/dir"},
		{input: "/my//nested/dir/", want: "/my/nested/dir"},
		{input: "../escape", want: "/escape"},
		{input: "/ns:123456", want: "/ns:123456"},
		{input: "ns:123456", want: "ns:123456"},
		{input: "ns:123456/", want: "ns:123456"},
		{input: "ns:123456/.", want: "ns:123456"},
		{input: "ns:123456/backups", want: "ns:123456/backups"},
		{input: "ns:123456//backups/", want: "ns:123456/backups"},
		{input: "ns:123456/../backups", want: "ns:123456/backups"},
		{input: "ns:abc/backups", want: "/ns:abc/backups"},
		{input: "ns:123abc", want: "/ns:123abc"},
		{input: "ns:", want: "/ns:"},
	} {
		if got := normalizeRemotePath(test.input); got != test.want {
			t.Errorf("normalizeRemotePath(%q) = %q, want %q", test.input, got, test.want)
		}
	}
}

func TestNewStorageBackendMissingCredentials(t *testing.T) {
	for _, test := range []struct {
		name        string
		cfg         Config
		wantMissing []string
	}{
		{
			name:        "missing refresh token",
			cfg:         Config{AppKey: "key", AppSecret: "secret"},
			wantMissing: []string{"DROPBOX_REFRESH_TOKEN"},
		},
		{
			name:        "missing app key and secret",
			cfg:         Config{RefreshToken: "token"},
			wantMissing: []string{"DROPBOX_APP_KEY", "DROPBOX_APP_SECRET"},
		},
		{
			name:        "missing app secret",
			cfg:         Config{AppKey: "key", RefreshToken: "token"},
			wantMissing: []string{"DROPBOX_APP_SECRET"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := NewStorageBackend(test.cfg, noopLog)
			if err == nil {
				t.Fatal("Expected error for partially configured Dropbox backend, got nil")
			}
			for _, key := range test.wantMissing {
				if !strings.Contains(err.Error(), key) {
					t.Errorf("Expected error %q to mention %q", err.Error(), key)
				}
			}
		})
	}
}
