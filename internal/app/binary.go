package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

const (
	goneAfter    = 30 * time.Second // an upgrade can take the program away for a moment
	versionLimit = 10 * time.Second
)

// Binary watches the program file of the service. An upgrade puts another one in its place, and can delete the one that runs:
// then no command can start any more, and macOS takes away the right to use folders like Documents.
type Binary struct {
	path    string
	running os.FileInfo
	last    os.FileInfo // at the last look
	refused os.FileInfo // it does not work
	problem string      // of that one
	missing time.Time   // since when it is not there
}

// NewBinary remembers the file that is there now.
func NewBinary(path string) *Binary {
	info, _ := os.Stat(path)
	return &Binary{path: path, running: info, last: info}
}

// Look says if a new program can take over, or else what is wrong with the file.
func (b *Binary) Look(ctx context.Context) (replaced bool, problem string) {
	info, err := os.Stat(b.path)
	if err != nil || b.running == nil {
		if b.missing.IsZero() {
			b.missing = time.Now()
		}
		if time.Since(b.missing) > goneAfter {
			return false, fmt.Sprintf("the program %s is gone, so no command can start: fabrk stop, then fabrk start", b.path)
		}
		return false, ""
	}
	b.missing = time.Time{}
	complete := sameFile(info, b.last) // or it is still being written
	b.last = info
	switch {
	case !complete || sameFile(info, b.running):
		return false, ""
	case b.refused != nil && sameFile(info, b.refused):
		return false, b.problem
	}
	ctx, cancel := context.WithTimeout(ctx, versionLimit)
	defer cancel()
	if err := exec.CommandContext(ctx, b.path, "help").Run(); err != nil {
		b.refused, b.problem = info, fmt.Sprintf("the new program %s does not work, the old one goes on: %s", b.path, err)
		return false, b.problem
	}
	return true, ""
}

func sameFile(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// BecomeNew replaces this process by the program that is there now, so its number, its terminal and its log stay. It only returns an error.
func BecomeNew(exe string, environ []string) error {
	return fmt.Errorf("start the new version: %w", syscall.Exec(exe, []string{exe, "start", "--foreground"}, environ))
}
