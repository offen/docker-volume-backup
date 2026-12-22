// Copyright 2026 - offen.software <hioffen@posteo.de>
// SPDX-License-Identifier: MPL-2.0

package main

import (
	"path/filepath"
	"testing"
)

func TestCertDecoderInvalidInput(t *testing.T) {
	for _, test := range []struct {
		name  string
		value string
	}{
		{name: "not PEM", value: "not a certificate"},
		{name: "path to missing file", value: filepath.Join(t.TempDir(), "missing.pem")},
	} {
		t.Run(test.name, func(t *testing.T) {
			var decoder CertDecoder
			if err := decoder.Decode(test.value); err == nil {
				t.Error("Expected input without a PEM block to be rejected")
			}
		})
	}
}
