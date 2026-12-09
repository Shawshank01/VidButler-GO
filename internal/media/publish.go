package media

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
)

var errOutputConflict = errors.New("destination already exists or is inaccessible")

// Remove only the published file we created, even if a different process replaced the name.
func removeSame(root *os.Root, name string, created os.FileInfo) {
	now, e := root.Lstat(name)
	if e == nil && created != nil && os.SameFile(created, now) {
		_ = root.Remove(name)
	}
}

func statStagedOutput(root *os.Root, path string) (os.FileInfo, error) {
	st, err := root.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("invalid staged output")
	}
	if st.Size() == 0 {
		return nil, errNoOutput
	}
	return st, nil
}

func publish(ctx context.Context, root *os.Root, stage, name string) (os.FileInfo, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	rel := filepath.Join(filepath.Base(stage), name)
	st, e := statStagedOutput(root, rel)
	if e != nil {
		return nil, e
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

// Publish new files first and replace completed outputs last. Keep the prior
// version of each replacement until the rest of the batch has committed.
func publishOutputs(ctx context.Context, root *os.Root, dir string, files []os.DirEntry, pinned *os.FileInfo, refresh func(string) bool) (saved []string, err error) {
	return publishBatch(ctx, root, dir, files, pinned, refresh, nil)
}

// Publish the finished MP4 first. Leave occupied intermediate paths in place.
func publishHardsubFiles(ctx context.Context, root *os.Root, dir string, files []os.DirEntry, finished string, existing *[]string) (_ []string, err error) {
	names := make([]string, 0, len(files))
	for _, file := range files {
		if !validName(file.Name()) || !file.Type().IsRegular() {
			return nil, errors.New("unexpected output")
		}
		info, e := file.Info()
		if e != nil {
			return nil, e
		}
		if info.Size() == 0 {
			return nil, errNoOutput
		}
		names = append(names, file.Name())
	}
	finishedIndex := slices.Index(names, finished)
	if finishedIndex < 0 {
		return nil, errNoOutput
	}
	ordered := append([]string{finished}, names[:finishedIndex]...)
	ordered = append(ordered, names[finishedIndex+1:]...)
	created := make(map[string]os.FileInfo)
	defer func() {
		if err != nil {
			for name, info := range created {
				removeSame(root, name, info)
			}
		}
	}()
	var occupied []string
	for _, name := range ordered {
		info, e := publish(ctx, root, dir, name)
		if e == nil {
			created[name] = info
			continue
		}
		if !errors.Is(e, os.ErrExist) {
			return nil, e
		}
		if name == finished {
			st, e := root.Lstat(name)
			if e != nil || !st.Mode().IsRegular() {
				return nil, errOutputConflict
			}
			same, e := matchesOutput(ctx, root, filepath.Join(filepath.Base(dir), name), name, st)
			if e != nil {
				return nil, e
			}
			if !same {
				return nil, errOutputConflict
			}
		}
		occupied = append(occupied, name)
	}
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	*existing = occupied
	return names, nil
}

func publishBatch(ctx context.Context, root *os.Root, dir string, files []os.DirEntry, pinned *os.FileInfo, refresh func(string) bool, reused *[]string) (saved []string, err error) {
	type replacement struct {
		name     string
		original os.FileInfo
	}
	var replacements []replacement
	var newFiles, existing []string
	for _, f := range files {
		name := f.Name()
		if !validName(name) || !f.Type().IsRegular() {
			return nil, errors.New("unexpected output")
		}
		staged := filepath.Join(filepath.Base(dir), name)
		if _, e := statStagedOutput(root, staged); e != nil {
			return nil, e
		}
		st, e := root.Lstat(name)
		switch {
		case pinned != nil && *pinned != nil && name == (*pinned).Name():
			if e != nil || !os.SameFile(st, *pinned) {
				return nil, errors.New("conversion destination changed")
			}
			replacements = append(replacements, replacement{name, st})
		case errors.Is(e, os.ErrNotExist):
			newFiles = append(newFiles, name)
		case e == nil && st.Mode().IsRegular() && refresh != nil && refresh(name):
			replacements = append(replacements, replacement{name, st})
		case e == nil && st.Mode().IsRegular() && reused != nil:
			same, err := matchesOutput(ctx, root, staged, name, st)
			if err != nil {
				return nil, err
			}
			if !same {
				return nil, errOutputConflict
			}
			existing = append(existing, name)
		default:
			return nil, errOutputConflict
		}
		saved = append(saved, name)
	}
	created := map[string]os.FileInfo{}
	type undo struct {
		name, backup string
		installed    os.FileInfo
	}
	var replaced []undo
	defer func() {
		if err == nil {
			return
		}
		for _, u := range replaced {
			now, e := root.Lstat(u.name)
			if e == nil && os.SameFile(now, u.installed) {
				err = errors.Join(err, root.Rename(u.backup, u.name))
			}
		}
		for n, st := range created {
			removeSame(root, n, st)
		}
	}()
	for _, name := range newFiles {
		st, e := publish(ctx, root, dir, name)
		if e != nil {
			return nil, e
		}
		created[name] = st
	}
	var backupDir string
	if len(replacements) > 1 {
		backupDir, err = os.MkdirTemp(dir, ".previous-")
		if err != nil {
			return nil, err
		}
	}
	for i, r := range replacements {
		staged := filepath.Join(filepath.Base(dir), r.name)
		installed, e := statStagedOutput(root, staged)
		if e != nil {
			return nil, e
		}
		backup := ""
		if i < len(replacements)-1 {
			backup = filepath.Join(filepath.Dir(staged), filepath.Base(backupDir), r.name)
			if e = root.Link(r.name, backup); e != nil {
				src, e := openInput(root.Name(), r.name)
				if e != nil {
					return nil, e
				}
				e = copyPrivate(src, filepath.Join(backupDir, r.name))
				src.Close()
				if e != nil {
					return nil, e
				}
			}
		}
		if e = ctx.Err(); e != nil {
			return nil, e
		}
		now, e := root.Lstat(r.name)
		if e != nil || !os.SameFile(now, r.original) {
			return nil, errors.New("destination changed before replacement")
		}
		if e = root.Rename(staged, r.name); e != nil {
			return nil, e
		}
		if backup != "" {
			replaced = append(replaced, undo{r.name, backup, installed})
		}
	}
	if reused != nil {
		*reused = existing
	}
	return saved, nil
}

func matchesOutput(ctx context.Context, root *os.Root, staged, name string, observed os.FileInfo) (bool, error) {
	before, err := root.Lstat(staged)
	if err != nil || before.Size() != observed.Size() {
		return false, err
	}
	digest := func(path string) (string, error) {
		file, err := root.Open(path)
		if err != nil {
			return "", err
		}
		defer file.Close()
		hash := sha256.New()
		buf := make([]byte, 128<<10)
		for {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			n, err := file.Read(buf)
			hash.Write(buf[:n])
			if err == io.EOF {
				return string(hash.Sum(nil)), nil
			}
			if err != nil {
				return "", err
			}
		}
	}
	want, err := digest(staged)
	if err != nil {
		return false, err
	}
	got, err := digest(name)
	if err != nil || got != want {
		return false, err
	}
	after, err := root.Lstat(name)
	return err == nil && os.SameFile(observed, after) && observed.Size() == after.Size() && observed.ModTime().Equal(after.ModTime()), err
}
