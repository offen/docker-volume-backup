// Copyright 2026 - offen.software <hioffen@posteo.de>
// SPDX-License-Identifier: MPL-2.0

package dropbox

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dropbox/dropbox-sdk-go-unofficial/v6/dropbox"
	"github.com/dropbox/dropbox-sdk-go-unofficial/v6/dropbox/files"
	"github.com/offen/docker-volume-backup/internal/storage"
)

func noopLog(storage.LogLevel, string, string, ...any) {}

type fakeFilesClient struct {
	files.Client
	createFolderErr   error
	createFolderPaths []string
	commitPaths       []string
	listFolderPaths   []string
	deletePaths       []string
	listEntries       []files.IsMetadata
}

func (f *fakeFilesClient) CreateFolderV2(arg *files.CreateFolderArg) (*files.CreateFolderResult, error) {
	f.createFolderPaths = append(f.createFolderPaths, arg.Path)
	if f.createFolderErr != nil {
		return nil, f.createFolderErr
	}
	return &files.CreateFolderResult{}, nil
}

func (f *fakeFilesClient) UploadSessionStart(_ *files.UploadSessionStartArg, _ io.Reader) (*files.UploadSessionStartResult, error) {
	return &files.UploadSessionStartResult{SessionId: "test-session"}, nil
}

func (f *fakeFilesClient) UploadSessionAppendV2(_ *files.UploadSessionAppendArg, content io.Reader) error {
	if content != nil {
		_, _ = io.Copy(io.Discard, content)
	}
	return nil
}

func (f *fakeFilesClient) UploadSessionFinish(arg *files.UploadSessionFinishArg, _ io.Reader) (*files.FileMetadata, error) {
	f.commitPaths = append(f.commitPaths, arg.Commit.Path)
	return &files.FileMetadata{}, nil
}

func (f *fakeFilesClient) ListFolder(arg *files.ListFolderArg) (*files.ListFolderResult, error) {
	f.listFolderPaths = append(f.listFolderPaths, arg.Path)
	return &files.ListFolderResult{Entries: f.listEntries}, nil
}

func (f *fakeFilesClient) DeleteV2(arg *files.DeleteArg) (*files.DeleteResult, error) {
	f.deletePaths = append(f.deletePaths, arg.Path)
	return &files.DeleteResult{}, nil
}

func newTestBackend(remotePath string, client files.Client) *dropboxStorage {
	return &dropboxStorage{
		StorageBackend: &storage.StorageBackend{
			DestinationPath: normalizeRemotePath(remotePath),
			Log:             noopLog,
		},
		client:           client,
		concurrencyLevel: 1,
	}
}

func writeTempBackup(t *testing.T, name string) string {
	t.Helper()
	filePath := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(filePath, []byte("backup-data"), 0600); err != nil {
		t.Fatal(err)
	}
	return filepath.ToSlash(filePath)
}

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

func TestCopyAndPruneRemotePaths(t *testing.T) {
	backupFile := writeTempBackup(t, "backup-new.tar.gz")
	now := time.Now()
	oldTime := now.Add(-48 * time.Hour)
	deadline := now.Add(-24 * time.Hour)

	for _, test := range []struct {
		name               string
		remotePath         string
		wantCreateFolders  []string
		wantCommitPaths    []string
		wantListFolderPath string
		wantDeletePaths    []string
	}{
		{
			name:               "empty remote path targets root",
			remotePath:         "",
			wantCreateFolders:  nil,
			wantCommitPaths:    []string{"/backup-new.tar.gz"},
			wantListFolderPath: "",
			wantDeletePaths:    []string{"/backup-old.tar.gz"},
		},
		{
			name:               "slash remote path targets root",
			remotePath:         "/",
			wantCreateFolders:  nil,
			wantCommitPaths:    []string{"/backup-new.tar.gz"},
			wantListFolderPath: "",
			wantDeletePaths:    []string{"/backup-old.tar.gz"},
		},
		{
			name:               "relative remote path gets leading slash",
			remotePath:         "docker/backups/",
			wantCreateFolders:  []string{"/docker/backups"},
			wantCommitPaths:    []string{"/docker/backups/backup-new.tar.gz"},
			wantListFolderPath: "/docker/backups",
			wantDeletePaths:    []string{"/docker/backups/backup-old.tar.gz"},
		},
		{
			name:               "absolute remote path",
			remotePath:         "/docker",
			wantCreateFolders:  []string{"/docker"},
			wantCommitPaths:    []string{"/docker/backup-new.tar.gz"},
			wantListFolderPath: "/docker",
			wantDeletePaths:    []string{"/docker/backup-old.tar.gz"},
		},
		{
			name:               "namespace root skips create folder",
			remotePath:         "ns:123456/",
			wantCreateFolders:  nil,
			wantCommitPaths:    []string{"ns:123456/backup-new.tar.gz"},
			wantListFolderPath: "ns:123456",
			wantDeletePaths:    []string{"ns:123456/backup-old.tar.gz"},
		},
		{
			name:               "namespace subfolder",
			remotePath:         "ns:123456/backups/",
			wantCreateFolders:  []string{"ns:123456/backups"},
			wantCommitPaths:    []string{"ns:123456/backups/backup-new.tar.gz"},
			wantListFolderPath: "ns:123456/backups",
			wantDeletePaths:    []string{"ns:123456/backups/backup-old.tar.gz"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := &fakeFilesClient{
				listEntries: []files.IsMetadata{
					&files.FileMetadata{
						Metadata:       files.Metadata{Name: "backup-old.tar.gz"},
						ServerModified: oldTime,
					},
					&files.FileMetadata{
						Metadata:       files.Metadata{Name: "backup-new.tar.gz"},
						ServerModified: now,
					},
				},
			}
			backend := newTestBackend(test.remotePath, client)

			if err := backend.Copy(backupFile); err != nil {
				t.Fatalf("Copy returned unexpected error: %v", err)
			}
			if !slices.Equal(client.createFolderPaths, test.wantCreateFolders) {
				t.Errorf("CreateFolderV2 paths = %v, want %v", client.createFolderPaths, test.wantCreateFolders)
			}
			if !slices.Equal(client.commitPaths, test.wantCommitPaths) {
				t.Errorf("UploadSessionFinish commit paths = %v, want %v", client.commitPaths, test.wantCommitPaths)
			}

			stats, err := backend.Prune(deadline, "backup-")
			if err != nil {
				t.Fatalf("Prune returned unexpected error: %v", err)
			}
			if stats.Total != 2 || stats.Pruned != 1 {
				t.Errorf("Prune stats = %+v, want Total=2 Pruned=1", stats)
			}
			if !slices.Equal(client.listFolderPaths, []string{test.wantListFolderPath}) {
				t.Errorf("ListFolder paths = %v, want [%q]", client.listFolderPaths, test.wantListFolderPath)
			}
			if !slices.Equal(client.deletePaths, test.wantDeletePaths) {
				t.Errorf("DeleteV2 paths = %v, want %v", client.deletePaths, test.wantDeletePaths)
			}
		})
	}
}

func TestCopyCreateFolderErrors(t *testing.T) {
	backupFile := writeTempBackup(t, "backup.tar.gz")

	createFolderErr := func(tag string) error {
		return files.CreateFolderV2APIError{
			EndpointError: &files.CreateFolderError{
				Path: &files.WriteError{
					Tagged: dropbox.Tagged{Tag: tag},
				},
			},
		}
	}

	t.Run("existing folder conflict is ignored", func(t *testing.T) {
		client := &fakeFilesClient{createFolderErr: createFolderErr(files.WriteErrorConflict)}
		backend := newTestBackend("/docker", client)

		if err := backend.Copy(backupFile); err != nil {
			t.Fatalf("Expected folder conflict to be ignored, got error: %v", err)
		}
		if !slices.Equal(client.commitPaths, []string{"/docker/backup.tar.gz"}) {
			t.Errorf("UploadSessionFinish commit paths = %v, want [/docker/backup.tar.gz]", client.commitPaths)
		}
	})

	t.Run("other create folder API error fails copy", func(t *testing.T) {
		client := &fakeFilesClient{createFolderErr: createFolderErr(files.WriteErrorMalformedPath)}
		backend := newTestBackend("/docker", client)

		if err := backend.Copy(backupFile); err == nil {
			t.Fatal("Expected non-conflict CreateFolderV2 API error to fail Copy, got nil")
		}
		if len(client.commitPaths) != 0 {
			t.Errorf("Expected no upload commit after CreateFolderV2 failure, got %v", client.commitPaths)
		}
	})
}
