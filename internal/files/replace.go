package files

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

var ErrConflict = errors.New("document changed")

// Replace checks the previous bytes immediately before installing the staged file.
// For new paths Link fails atomically if another writer has already created it.
func Replace(root *os.Root, name string, data []byte, mode fs.FileMode, exists bool, verify func([]byte) bool) error {
	tmp := filepath.Join(filepath.Dir(name), ".m2h-"+rand.Text())
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(mode.Perm())
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if !exists {
		if err = root.Link(tmp, name); errors.Is(err, fs.ErrExist) {
			return ErrConflict
		}
		return err
	}
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return ErrConflict
	}
	current, err := root.ReadFile(name)
	if err != nil {
		return err
	}
	if !verify(current) {
		return ErrConflict
	}
	return root.Rename(tmp, name)
}
