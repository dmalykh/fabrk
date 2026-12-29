// Package flock takes locks on files. The operating system releases a lock when its last holder ends.
package flock

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"syscall"
)

// Try takes the lock and creates the file if needed. It returns ok = false when somebody else has the lock.
// Closing the file releases the lock, unless another process got a copy of it.
func Try(path string) (file *os.File, ok bool, err error) {
	file, err = os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, false, fmt.Errorf("open the lock: %w", err)
	}
	if ok, err = lock(file, syscall.LOCK_EX); !ok {
		return nil, false, errors.Join(err, file.Close())
	}
	return file, true, nil
}

// TryShared takes a lock that several may have at the same time, as long as they fit together. The first one writes text into the
// file, and for the others joins says if they belong to it. Try stays out while anybody has it, and the other way round.
func TryShared(path, text string, joins func(text string) bool) (file *os.File, ok bool, err error) {
	file, err = os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, false, fmt.Errorf("open the lock: %w", err)
	}
	first, err := lock(file, syscall.LOCK_EX)
	if err == nil && first {
		if err = file.Truncate(0); err == nil {
			_, err = file.WriteString(text)
		}
	}
	if err == nil {
		ok, err = lock(file, syscall.LOCK_SH) // for the first one, others can come in from now on
	}
	if err == nil && ok && !first {
		var current []byte
		current, err = io.ReadAll(file)
		ok = joins(string(current))
	}
	if err != nil || !ok {
		return nil, false, errors.Join(err, file.Close())
	}
	return file, true, nil
}

// Held says if somebody has the lock.
func Held(path string) (bool, error) {
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("open the lock: %w", err)
	}
	free, err := lock(file, syscall.LOCK_SH)
	if free {
		// Closing is not enough: a process that starts right now has a copy of the file for a moment.
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	}
	return !free && err == nil, errors.Join(err, file.Close())
}

func lock(file *os.File, how int) (bool, error) {
	for {
		err := syscall.Flock(int(file.Fd()), how|syscall.LOCK_NB)
		switch {
		case err == nil:
			return true, nil
		case errors.Is(err, syscall.EWOULDBLOCK):
			return false, nil
		case !errors.Is(err, syscall.EINTR):
			return false, fmt.Errorf("lock %s: %w", file.Name(), err)
		}
	}
}
