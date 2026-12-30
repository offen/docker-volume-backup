// Copyright 2026 - offen.software <hioffen@posteo.de>
// SPDX-License-Identifier: MPL-2.0

package s3

import "testing"

func TestOptimalPartSize(t *testing.T) {
	const mib = 1024 * 1024
	tests := []struct {
		name         string
		fileSize     int64
		configuredMB int64
		expected     int64
	}{
		{"empty file", 0, 0, 16 * mib},
		{"small file", 1 * mib, 0, 16 * mib},
		{"exactly 10000 default parts", 10000 * 16 * mib, 0, 16 * mib},
		{"one byte over 10000 default parts", 10000*16*mib + 1, 0, 32 * mib},
		{"configured part size", 100 * mib, 5, 5 * mib},
		{"file not larger than configured part size", 5 * mib, 5, 16 * mib},
		{"configured part size too small for file", 100000 * mib, 5, 5 * mib},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := optimalPartSize(test.fileSize, test.configuredMB); got != test.expected {
				t.Errorf("expected %d, got %d", test.expected, got)
			}
		})
	}
}

func TestIsVirtualHostSupported(t *testing.T) {
	tests := []struct {
		endpoint string
		bucket   string
		secure   bool
		expected bool
	}{
		{"s3.amazonaws.com", "backup", true, true},
		{"s3.eu-central-1.amazonaws.com", "backup", true, true},
		{"s3-external-1.amazonaws.com", "backup", true, true},
		{"s3.cn-north-1.amazonaws.com.cn", "backup", true, true},
		{"S3.AMAZONAWS.COM:443", "backup", true, true},
		{"s3.amazonaws.com", "my.backup", true, false},
		{"s3.amazonaws.com", "my.backup", false, true},
		{"storage.googleapis.com", "backup", true, true},
		{"oss-cn-hangzhou.aliyuncs.com", "backup", true, true},
		{"minio:9000", "backup", false, false},
		{"storage.example.com", "backup", true, false},
		{"[::1]:9000", "backup", false, false},
	}
	for _, test := range tests {
		t.Run(test.endpoint+"/"+test.bucket, func(t *testing.T) {
			if got := isVirtualHostSupported(test.endpoint, test.bucket, test.secure); got != test.expected {
				t.Errorf("expected %v, got %v", test.expected, got)
			}
		})
	}
}
