// Copyright 2022 - offen.software <hioffen@posteo.de>
// SPDX-License-Identifier: MPL-2.0

// Portions of this file are taken from package `targz`, Copyright (c) 2014 Fredrik Wallgren
// Licensed under the MIT License: https://github.com/walle/targz/blob/57fe4206da5abf7dd3901b4af3891ec2f08c7b08/LICENSE

package main

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/klauspost/compress/zstd"
	"github.com/klauspost/pgzip"
	"github.com/offen/docker-volume-backup/internal/errwrap"
	"github.com/offen/docker-volume-backup/internal/progress"
)

type missingSourceError struct {
	error
}

func (e missingSourceError) Unwrap() error {
	return e.error
}

func markMissingSource(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return missingSourceError{err}
	}
	return err
}

func createArchive(files []string, inputFilePath, outputFilePath string, compression string, compressionConcurrency int, failOnMissing bool) ([]error, error) {
	_, outputFilePath, err := makeAbsolute(stripTrailingSlashes(inputFilePath), outputFilePath)
	if err != nil {
		return nil, errwrap.Wrap(err, "error transposing given file paths")
	}
	if err := os.MkdirAll(filepath.Dir(outputFilePath), 0755); err != nil {
		return nil, errwrap.Wrap(err, "error creating output file path")
	}

	warnings, err := compress(files, outputFilePath, compression, compressionConcurrency, failOnMissing)
	if err != nil {
		return warnings, errwrap.Wrap(err, "error compressing archive")
	}

	return warnings, nil
}

// logFileSize regularly logs the size of a file that is being written until the
// returned function is called.
func (s *script) logFileSize(file string) (stop func()) {
	return progress.Start(func() {
		info, err := os.Stat(file)
		if err != nil {
			return
		}
		s.progressLogger.Info(
			fmt.Sprintf("Wrote %d MiB to `%s` so far.", info.Size()>>20, file),
		)
	})
}

func stripTrailingSlashes(path string) string {
	if len(path) > 0 && path[len(path)-1] == '/' {
		path = path[0 : len(path)-1]
	}

	return path
}

func makeAbsolute(inputFilePath, outputFilePath string) (string, string, error) {
	inputFilePath, err := filepath.Abs(inputFilePath)
	if err == nil {
		outputFilePath, err = filepath.Abs(outputFilePath)
	}

	return inputFilePath, outputFilePath, err
}

func compress(paths []string, outFilePath, algo string, concurrency int, failOnMissing bool) (warnings []error, retErr error) {
	file, err := os.Create(outFilePath)
	if err != nil {
		retErr = errwrap.Wrap(err, "error creating out file")
		return
	}
	defer func() {
		retErr = errors.Join(retErr, file.Close())
	}()

	prefix := path.Dir(outFilePath)
	compressWriter, err := getCompressionWriter(file, algo, concurrency)
	if err != nil {
		retErr = errwrap.Wrap(err, "error getting compression writer")
		return
	}
	tarWriter := tar.NewWriter(compressWriter)

	for _, p := range paths {
		if err := writeTarball(p, tarWriter, prefix); err != nil {
			wrapped := errwrap.Wrap(err, fmt.Sprintf("error writing %s to archive", p))
			var missing missingSourceError
			if !failOnMissing && errors.As(err, &missing) {
				warnings = append(warnings, wrapped)
				continue
			}
			retErr = wrapped
			return
		}
	}

	if err := tarWriter.Close(); err != nil {
		retErr = errwrap.Wrap(err, "error closing tar writer")
		return
	}

	if err := compressWriter.Close(); err != nil {
		retErr = errwrap.Wrap(err, "error closing compression writer")
		return
	}

	return
}

func getCompressionWriter(file *os.File, algo string, concurrency int) (io.WriteCloser, error) {
	switch algo {
	case "none":
		return &passThroughWriteCloser{file}, nil
	case "gz":
		w, err := pgzip.NewWriterLevel(file, 5)
		if err != nil {
			return nil, errwrap.Wrap(err, "gzip error")
		}

		if concurrency == 0 {
			concurrency = runtime.GOMAXPROCS(0)
		}

		if err := w.SetConcurrency(1<<20, concurrency); err != nil {
			return nil, errwrap.Wrap(err, "error setting concurrency")
		}

		return w, nil
	case "zst":
		compressWriter, err := zstd.NewWriter(file)
		if err != nil {
			return nil, errwrap.Wrap(err, "zstd error")
		}
		return compressWriter, nil
	default:
		return nil, errwrap.Wrap(nil, fmt.Sprintf("unsupported compression algorithm: %s", algo))
	}
}

func writeTarball(path string, tarWriter *tar.Writer, prefix string) (returnErr error) {
	fileInfo, err := os.Lstat(path)
	if err != nil {
		returnErr = markMissingSource(errwrap.Wrap(err, fmt.Sprintf("error getting file info for %s", path)))
		return
	}

	if fileInfo.Mode()&os.ModeSocket == os.ModeSocket {
		return nil
	}

	var link string
	if fileInfo.Mode()&os.ModeSymlink == os.ModeSymlink {
		var err error
		if link, err = os.Readlink(path); err != nil {
			returnErr = markMissingSource(errwrap.Wrap(err, fmt.Sprintf("error resolving symlink %s", path)))
			return
		}
	}

	var file *os.File
	if fileInfo.Mode().IsRegular() {
		file, err = os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			returnErr = markMissingSource(errwrap.Wrap(err, fmt.Sprintf("error opening %s", path)))
			return
		}
		defer func() {
			returnErr = errors.Join(returnErr, file.Close())
		}()
	}

	header, err := tar.FileInfoHeader(fileInfo, link)
	if err != nil {
		returnErr = errwrap.Wrap(err, "error getting file info header")
		return
	}
	header.Name = strings.TrimPrefix(path, prefix)

	err = tarWriter.WriteHeader(header)
	if err != nil {
		returnErr = errwrap.Wrap(err, "error writing file info header")
		return
	}

	if file == nil {
		return nil
	}

	_, err = io.Copy(tarWriter, file)
	if err != nil {
		returnErr = errwrap.Wrap(err, fmt.Sprintf("error copying %s to tar writer", path))
		return
	}

	return nil
}

type passThroughWriteCloser struct {
	target io.WriteCloser
}

func (p *passThroughWriteCloser) Write(b []byte) (int, error) {
	return p.target.Write(b)
}

func (p *passThroughWriteCloser) Close() error {
	return nil
}
