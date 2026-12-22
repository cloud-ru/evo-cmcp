// SPDX-FileCopyrightText: 2026 ООО «Облачные технологии» (Cloud.ru)
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"fmt"
	"io"
	"os"

	"github.com/cloud-ru/evo-cmcp/internal/i18n"
)

// FileTooLargeError reports a local state or receipt file exceeding the caller's byte limit.
type FileTooLargeError struct {
	Path     string
	MaxBytes int64
}

func (e *FileTooLargeError) Error() string {
	return i18n.Tf("%s exceeds maximum allowed size (%d bytes)", "Файл %s превышает допустимый размер (%d байт)", e.Path, e.MaxBytes)
}

func (e *FileTooLargeError) Is(target error) bool {
	_, ok := target.(*FileTooLargeError)
	return ok
}

// ErrFileTooLarge matches any *FileTooLargeError with errors.Is.
var ErrFileTooLarge error = &FileTooLargeError{}

// FileReplacedError reports two distinct regular files seen during one open.
type FileReplacedError struct{ Path string }

func (e *FileReplacedError) Error() string {
	return i18n.Tf("%s was replaced while being opened", "Файл %s заменён во время открытия", e.Path)
}

var lstatBeforeOpen = os.Lstat

func OpenNoFollow(path string, flag int, perm os.FileMode) (*os.File, error) {
	before, lerr := lstatBeforeOpen(path)
	if lerr == nil && !before.Mode().IsRegular() {
		return nil, notRegular(path)
	}
	f, err := os.OpenFile(path, flag|oNoFollow, perm)
	if err != nil {
		if after, aerr := os.Lstat(path); aerr == nil && !after.Mode().IsRegular() {
			return nil, notRegular(path)
		}
		return nil, err
	}
	// The file opened is the one at path now, as itself: the one Lstat saw,
	// or — created by this open — no link put in place between the two
	// (where O_NOFOLLOW is no flag).
	got, err := f.Stat()
	if err == nil && lerr != nil {
		before, lerr = os.Lstat(path)
	}
	if err != nil || lerr != nil || !before.Mode().IsRegular() || !got.Mode().IsRegular() {
		f.Close()
		return nil, notRegular(path)
	}
	if !os.SameFile(before, got) {
		f.Close()
		return nil, &FileReplacedError{path}
	}
	return f, nil
}

func ReadFileNoFollow(path string) ([]byte, error) {
	return ReadFileNoFollowLimit(path, 0)
}

// ReadFileNoFollowLimit reads a regular file without following symlinks and
// refuses files larger than maxBytes when maxBytes > 0.
func ReadFileNoFollowLimit(path string, maxBytes int64) ([]byte, error) {
	f, err := OpenNoFollow(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if maxBytes > 0 {
		if info, err := f.Stat(); err == nil && info.Size() > maxBytes {
			return nil, &FileTooLargeError{Path: path, MaxBytes: maxBytes}
		}
		data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
		if err != nil {
			return nil, err
		}
		if int64(len(data)) > maxBytes {
			return nil, &FileTooLargeError{Path: path, MaxBytes: maxBytes}
		}
		return data, nil
	}
	return io.ReadAll(f)
}

func notRegular(path string) error {
	return fmt.Errorf(i18n.T("%s is not a regular file (a symlink?): evo does not write or read through it; delete it",
		"%s — не обычный файл (символьная ссылка?): evo не пишет и не читает через него; удалите его"), path)
}
