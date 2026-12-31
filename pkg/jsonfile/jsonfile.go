// Package jsonfile writes JSON files that are never half written.
package jsonfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// leftovers are the temp files that could not be removed, by the file they were for. The next write uses them again,
// so a folder that lets nobody rename and remove does not fill up.
var leftovers sync.Map

// Write replaces the file at once. Only its owner can read it.
func Write(path string, value any) error {
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	temp, err := openTemp(path)
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	_, err = temp.Write(text.Bytes())
	if err = errors.Join(err, temp.Sync(), temp.Close()); err == nil {
		err = os.Rename(temp.Name(), path)
	}
	if err != nil {
		removeErr := os.Remove(temp.Name())
		if removeErr != nil {
			leftovers.Store(path, temp.Name())
		}
		return fmt.Errorf("write %s: %w", path, errors.Join(err, removeErr))
	}
	return nil
}

func openTemp(path string) (*os.File, error) {
	if name, found := leftovers.LoadAndDelete(path); found {
		temp, err := os.OpenFile(name.(string), os.O_WRONLY|os.O_TRUNC, 0o600)
		if err == nil || !errors.Is(err, fs.ErrNotExist) {
			if err != nil {
				leftovers.Store(path, name)
			}
			return temp, err
		}
	}
	return os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
}
