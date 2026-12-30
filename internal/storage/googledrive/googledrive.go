// Copyright 2025 - The Gemini CLI authors <gemini-cli@google.com>
// SPDX-License-Identifier: MPL-2.0

package googledrive

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/offen/docker-volume-backup/internal/errwrap"
	"github.com/offen/docker-volume-backup/internal/storage"
	"golang.org/x/oauth2/google"
	"google.golang.org/api/drive/v3"
	"google.golang.org/api/option"
)

type googleDriveStorage struct {
	storage.StorageBackend
	client      *drive.Service
	teamDriveID string
}

// Config allows to configure a Google Drive storage backend.
type Config struct {
	CredentialsJSON    string
	FolderID           string
	ImpersonateSubject string
	Endpoint           string
	TokenURL           string
	TeamDriveID        string
}

// NewStorageBackend creates and initializes a new Google Drive storage backend.
func NewStorageBackend(opts Config, logFunc storage.Log) (storage.Backend, error) {
	ctx := context.Background()

	credentialsBytes := []byte(opts.CredentialsJSON)

	config, err := google.JWTConfigFromJSON(credentialsBytes, drive.DriveScope)
	if err != nil {
		return nil, errwrap.Wrap(err, "unable to parse credentials")
	}
	if opts.ImpersonateSubject != "" {
		config.Subject = opts.ImpersonateSubject
	} else {
		return nil, errwrap.Wrap(nil, "GOOGLE_DRIVE_IMPERSONATE_SUBJECT cannot be left blank")
	}
	if opts.TokenURL != "" {
		config.TokenURL = opts.TokenURL
	}

	var clientOptions []option.ClientOption
	if opts.Endpoint != "" {
		clientOptions = append(clientOptions, option.WithEndpoint(opts.Endpoint))
	}
	clientOptions = append(clientOptions, option.WithTokenSource(config.TokenSource(ctx)))

	srv, err := drive.NewService(ctx, clientOptions...)
	if err != nil {
		return nil, errwrap.Wrap(err, "unable to create Drive client")
	}

	return &googleDriveStorage{
		StorageBackend: storage.StorageBackend{
			DestinationPath: opts.FolderID,
			Log:             logFunc,
		},
		client:      srv,
		teamDriveID: opts.TeamDriveID,
	}, nil
}

// Name returns the name of the storage backend
func (b *googleDriveStorage) Name() string {
	return "GoogleDrive"
}

// Copy copies the given file to the Google Drive storage backend.
func (b *googleDriveStorage) Copy(file string) (returnErr error) {
	_, name := filepath.Split(file)
	b.Log(storage.LogLevelInfo, b.Name(), "Starting upload for backup '%s'.", name)

	f, err := os.Open(file)
	if err != nil {
		returnErr = errwrap.Wrap(err, fmt.Sprintf("failed to open file %s", file))
		return
	}
	defer func() {
		returnErr = errors.Join(returnErr, f.Close())
	}()

	driveFile := &drive.File{Name: name}
	if b.DestinationPath != "" {
		driveFile.Parents = []string{b.DestinationPath}
	} else {
		driveFile.Parents = []string{"root"}
	}

	createCall := b.client.Files.Create(driveFile).SupportsAllDrives(true).Fields("id")
	stop := b.LogProgress(b.Name(), f)
	created, err := createCall.Media(f).Do()
	stop()
	if err != nil {
		returnErr = errwrap.Wrap(err, fmt.Sprintf("failed to upload %s", name))
		return
	}

	b.Log(storage.LogLevelInfo, b.Name(), "Finished upload for %s. File ID: %s", name, created.Id)
	return nil
}

// pruneQuery returns the search query for pruning candidates. Only files that
// are direct children of the folder Copy uploads to qualify. Folders are left
// out as deleting one also deletes its contents.
func pruneQuery(folderID, pruningPrefix string) string {
	if folderID == "" {
		folderID = "root"
	}
	return fmt.Sprintf(
		"'%s' in parents and mimeType != 'application/vnd.google-apps.folder' and name contains '%s' and trashed = false",
		folderID,
		pruningPrefix,
	)
}

// Prune rotates away backups according to the configuration and provided deadline for the Google Drive storage backend.
func (b *googleDriveStorage) Prune(deadline time.Time, pruningPrefix string) (*storage.PruneStats, error) {
	query := pruneQuery(b.DestinationPath, pruningPrefix)

	var allFiles []*drive.File
	pageToken := ""
	for {
		req := b.client.Files.List().Q(query).SupportsAllDrives(true).Fields("files(id, name, createdTime, parents)").PageToken(pageToken)
		if b.teamDriveID != "" {
			req = req.DriveId(b.teamDriveID).IncludeItemsFromAllDrives(true).Corpora("drive")
		}
		res, err := req.Do()
		if err != nil {
			return nil, errwrap.Wrap(err, "listing files")
		}
		allFiles = append(allFiles, res.Files...)
		pageToken = res.NextPageToken
		if pageToken == "" {
			break
		}
	}

	var matches []*drive.File
	var lenCandidates int
	for _, f := range allFiles {
		if !strings.HasPrefix(f.Name, pruningPrefix) {
			continue
		}
		lenCandidates++
		created, err := time.Parse(time.RFC3339, f.CreatedTime)
		if err != nil {
			b.Log(storage.LogLevelWarning, b.Name(), "Could not parse time for backup %s: %v", f.Name, err)
			continue
		}
		if created.Before(deadline) {
			matches = append(matches, f)
		}
	}

	stats := &storage.PruneStats{
		Total:  uint(lenCandidates),
		Pruned: uint(len(matches)),
	}

	pruneErr := b.DoPrune(b.Name(), len(matches), lenCandidates, deadline, func() error {
		for _, file := range matches {
			b.Log(storage.LogLevelInfo, b.Name(), "Deleting old backup file: %s", file.Name)
			if err := b.client.Files.Delete(file.Id).SupportsAllDrives(true).Do(); err != nil {
				b.Log(storage.LogLevelWarning, b.Name(), "Error deleting %s: %v", file.Name, err)
			}
		}
		return nil
	})

	return stats, pruneErr
}
