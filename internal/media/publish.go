package media

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Remove only the published file we created, even if a different process replaced the name.
func removeSame(root *os.Root, name string, created os.FileInfo) {
	now, e := root.Lstat(name)
	if e == nil && created != nil && os.SameFile(created, now) {
		_ = root.Remove(name)
	}
}
func publish(ctx context.Context, root *os.Root, stage, name string) (os.FileInfo, error) {
	rel := filepath.Join(filepath.Base(stage), name)
	st, e := root.Lstat(rel)
	if e != nil {
		return nil, e
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("invalid staged output")
	}
	if e = root.Link(rel, name); e == nil {
		return st, nil
	} else if errors.Is(e, os.ErrExist) {
		return nil, e
	}
	// FAT and some network shares cannot hard link. Exclusive creation preserves the collision policy.
	src, e := root.Open(rel)
	if e != nil {
		return nil, e
	}
	defer src.Close()
	out, e := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return nil, e
	}
	created, e := out.Stat()
	if e == nil {
		buf := make([]byte, 128<<10)
		for {
			if e = ctx.Err(); e != nil {
				break
			}
			n, readErr := src.Read(buf)
			if n > 0 {
				if _, e = out.Write(buf[:n]); e != nil {
					break
				}
			}
			if readErr != nil {
				if readErr != io.EOF {
					e = readErr
				}
				break
			}
		}
	}
	closeErr := out.Close()
	if e == nil {
		e = closeErr
	}
	if e != nil {
		removeSame(root, name, created)
		return nil, e
	}
	return created, nil
}
