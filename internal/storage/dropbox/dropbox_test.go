// Copyright 2026 - offen.software <hioffen@posteo.de>
// SPDX-License-Identifier: MPL-2.0

package dropbox

import "testing"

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
