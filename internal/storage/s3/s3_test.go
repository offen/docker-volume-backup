// Copyright 2026 - offen.software <hioffen@posteo.de>
// SPDX-License-Identifier: MPL-2.0

package s3

import (
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/offen/docker-volume-backup/internal/storage"
)

func TestPruneStaysInRemotePath(t *testing.T) {
	now := time.Now().UTC()
	objects := map[string]time.Time{
		"backup/old.tar.gz":       now.AddDate(0, 0, -14),
		"backup/new.tar.gz":       now,
		"backup-other/old.tar.gz": now.AddDate(0, 0, -14),
	}
	tests := []struct {
		name          string
		remotePath    string
		pruningPrefix string
		expected      []string
	}{
		{"remote path", "backup", "", []string{"backup/old.tar.gz"}},
		{"remote path with slash", "backup/", "", []string{"backup/old.tar.gz"}},
		{"remote path and pruning prefix", "backup", "o", nil},
		{"no remote path", "", "", []string{"backup-other/old.tar.gz", "backup/old.tar.gz"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var deleted []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/xml")
				query := r.URL.Query()
				switch {
				case query.Has("location"):
					_, _ = fmt.Fprint(w, "<LocationConstraint></LocationConstraint>")
				case r.Method == http.MethodPost && query.Has("delete"):
					var request struct {
						Object []struct{ Key string }
					}
					if err := xml.NewDecoder(r.Body).Decode(&request); err != nil {
						t.Errorf("unexpected error decoding request: %v", err)
					}
					for _, object := range request.Object {
						deleted = append(deleted, object.Key)
					}
					_, _ = fmt.Fprint(w, "<DeleteResult></DeleteResult>")
				case r.Method == http.MethodGet:
					_, _ = fmt.Fprint(w, "<ListBucketResult><IsTruncated>false</IsTruncated>")
					for key, modified := range objects {
						if strings.HasPrefix(key, query.Get("prefix")) {
							_, _ = fmt.Fprintf(w, "<Contents><Key>%s</Key><LastModified>%s</LastModified></Contents>", key, modified.Format(time.RFC3339))
						}
					}
					_, _ = fmt.Fprint(w, "</ListBucketResult>")
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
			}))
			defer server.Close()

			backend, err := NewStorageBackend(Config{
				Endpoint:        strings.TrimPrefix(server.URL, "http://"),
				EndpointProto:   "http",
				AccessKeyID:     "test",
				SecretAccessKey: "test",
				BucketName:      "bucket",
				BucketLookup:    "path",
				RemotePath:      test.remotePath,
			}, func(storage.LogLevel, string, string, ...any) {})
			if err != nil {
				t.Fatalf("unexpected error creating backend: %v", err)
			}

			if _, err := backend.Prune(now.AddDate(0, 0, -7), test.pruningPrefix); err != nil {
				t.Fatalf("unexpected error pruning: %v", err)
			}

			slices.Sort(deleted)
			if !slices.Equal(deleted, test.expected) {
				t.Errorf("expected %v to be deleted, got %v", test.expected, deleted)
			}
		})
	}
}
