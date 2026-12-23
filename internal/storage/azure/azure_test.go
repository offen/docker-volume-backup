// Copyright 2026 - offen.software <hioffen@posteo.de>
// SPDX-License-Identifier: MPL-2.0

package azure

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/offen/docker-volume-backup/internal/storage"
)

func TestPruneStaysInRemotePath(t *testing.T) {
	now := time.Now().UTC()
	blobs := map[string]time.Time{
		"backup/old.tar.gz":       now.AddDate(0, 0, -14),
		"backup/new.tar.gz":       now,
		"backup-other/old.tar.gz": now.AddDate(0, 0, -14),
	}
	var mu sync.Mutex
	var deleted []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			mu.Lock()
			defer mu.Unlock()
			deleted = append(deleted, strings.TrimPrefix(r.URL.Path, "/account/container/"))
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		_, _ = fmt.Fprint(w, "<EnumerationResults><Blobs>")
		for name, modified := range blobs {
			if strings.HasPrefix(name, r.URL.Query().Get("prefix")) {
				_, _ = fmt.Fprintf(w, "<Blob><Name>%s</Name><Properties><Last-Modified>%s</Last-Modified></Properties></Blob>", name, modified.Format(http.TimeFormat))
			}
		}
		_, _ = fmt.Fprint(w, "</Blobs><NextMarker /></EnumerationResults>")
	}))
	defer server.Close()

	backend, err := NewStorageBackend(Config{
		AccountName:       "account",
		PrimaryAccountKey: "dGVzdA==",
		ContainerName:     "container",
		Endpoint:          server.URL + "/account/",
		RemotePath:        "backup",
	}, func(storage.LogLevel, string, string, ...any) {})
	if err != nil {
		t.Fatalf("unexpected error creating backend: %v", err)
	}

	if _, err := backend.Prune(now.AddDate(0, 0, -7), ""); err != nil {
		t.Fatalf("unexpected error pruning: %v", err)
	}

	if expected := []string{"backup/old.tar.gz"}; !slices.Equal(deleted, expected) {
		t.Errorf("expected %v to be deleted, got %v", expected, deleted)
	}
}
