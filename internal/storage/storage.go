// Copyright 2022 - offen.software <hioffen@posteo.de>
// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"io"
	"os"
	"path"
	"time"

	"github.com/offen/docker-volume-backup/internal/errwrap"
	"github.com/offen/docker-volume-backup/internal/progress"
)

// Backend is an interface for defining functions which all storage providers support.
type Backend interface {
	Copy(file string) error
	Prune(deadline time.Time, pruningPrefix string) (*PruneStats, error)
	Name() string
}

// StorageBackend is a generic type of storage. Everything here are common properties of all storage types.
type StorageBackend struct {
	DestinationPath string
	Log             Log
}

// ObjectPrefix returns the prefix for looking up pruning candidates in an object
// storage. Object keys are matched by prefix only, so a destination path has to
// end with a slash. Otherwise `backup` would also select `backup-other/file`.
func (b *StorageBackend) ObjectPrefix(pruningPrefix string) string {
	prefix := path.Join(b.DestinationPath, pruningPrefix)
	if pruningPrefix == "" && prefix != "" && prefix != "/" {
		return prefix + "/"
	}
	return prefix
}

type LogLevel int

const (
	LogLevelInfo LogLevel = iota
	LogLevelWarning
	LogLevelProgress
)

type Log func(logType LogLevel, context string, msg string, params ...any)

// LogProgress regularly logs how much of the given file has been copied until
// the returned function is called. Clients read the file from start to end, so
// its offset can be used. Wrapping the file in a counting reader instead would
// hide methods like Seek or Stat, which some clients need for finding its size.
func (b *StorageBackend) LogProgress(context string, file *os.File) (stop func()) {
	return b.LogProgressFunc(context, file, func() (int64, error) {
		return file.Seek(0, io.SeekCurrent)
	})
}

// LogProgressFunc is like LogProgress, but for backends that know the number of
// copied bytes themselves.
func (b *StorageBackend) LogProgressFunc(context string, file *os.File, copied func() (int64, error)) (stop func()) {
	return progress.Start(func() {
		info, err := file.Stat()
		if err != nil {
			return
		}
		n, err := copied()
		if err != nil {
			return
		}
		b.Log(LogLevelProgress, context, "Copied %d of %d MiB (%.0f%%) so far.",
			n>>20, info.Size()>>20, float64(n)/float64(info.Size())*100,
		)
	})
}

// PruneStats is a wrapper struct for returning stats after pruning
type PruneStats struct {
	Total  uint
	Pruned uint
}

// DoPrune holds general control flow that applies to any kind of storage.
// Callers can pass in a thunk that performs the actual deletion of files.
func (b *StorageBackend) DoPrune(context string, lenMatches, lenCandidates int, deadline time.Time, doRemoveFiles func() error) error {
	if lenMatches != 0 && lenMatches != lenCandidates {
		if err := doRemoveFiles(); err != nil {
			return err
		}

		formattedDeadline, err := deadline.Local().MarshalText()
		if err != nil {
			return errwrap.Wrap(err, "error marshaling deadline")
		}
		b.Log(LogLevelInfo, context,
			"Pruned %d out of %d backups as they were older than the given deadline of %s.",
			lenMatches,
			lenCandidates,
			string(formattedDeadline),
		)
	} else if lenMatches != 0 && lenMatches == lenCandidates {
		b.Log(LogLevelWarning, context, "The current configuration would delete all %d existing backups.", lenMatches)
		b.Log(LogLevelWarning, context, "Refusing to do so, please check your configuration.")
	} else {
		b.Log(LogLevelInfo, context, "None of %d existing backups were pruned.", lenCandidates)
	}
	return nil
}
