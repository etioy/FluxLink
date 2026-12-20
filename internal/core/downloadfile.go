package core

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

func (m *Manager) openJobRoot(j *Job, create bool) (*os.Root, error) {
	if m.privateRoot == "" {
		if create {
			if err := os.MkdirAll(j.Dir, 0o755); err != nil {
				return nil, err
			}
		}
		return os.OpenRoot(j.Dir)
	}
	rel, err := filepath.Rel(m.privateRoot, j.Dir)
	if err != nil || (rel != "." && (rel != j.ID || !filepath.IsLocal(rel) || filepath.Base(rel) != rel)) {
		return nil, errors.New("download directory is outside its staging root")
	}
	root, err := os.OpenRoot(m.privateRoot)
	if err != nil || rel == "." {
		return root, err
	}
	defer root.Close()
	if create {
		if err := root.Mkdir(rel, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
	}
	info, err := root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("invalid download staging directory")
	}
	jobRoot, err := root.OpenRoot(rel)
	if err != nil {
		return nil, err
	}
	opened, err := jobRoot.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		jobRoot.Close()
		return nil, errors.New("download staging directory changed")
	}
	return jobRoot, nil
}

func partialName(j *Job) (string, error) {
	if j.Filename == "" || !filepath.IsLocal(j.Filename) || filepath.Base(j.Filename) != j.Filename {
		return "", errors.New("invalid download filename")
	}
	base := j.partBase()
	if !filepath.IsLocal(base) || filepath.Base(base) != base || base == "." {
		return "", errors.New("invalid partial filename")
	}
	return base + ".part", nil
}

func linkCompleted(root *os.Root, from, to string) error {
	if err := root.Link(from, to); err != nil {
		return err
	}
	return root.Remove(from)
}

func openPartial(root *os.Root, j *Job, restart, newJob bool) (*os.File, error) {
	name, err := partialName(j)
	if err != nil {
		return nil, err
	}
	if newJob {
		return root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	}
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) && j.Downloaded == 0 && len(j.Segments) == 0 {
		return root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("partial download is not a regular file")
	}
	f, err := root.OpenFile(name, os.O_RDWR|noFollowFlag, 0)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		f.Close()
		return nil, errors.New("partial download changed during open")
	}
	if restart {
		err = f.Truncate(0)
	} else {
		for _, segment := range j.Segments {
			if segment.Start < 0 || segment.Done < 0 || segment.Start > opened.Size() || segment.Done > opened.Size()-segment.Start {
				err = errors.New("partial download does not match its saved progress")
				break
			}
		}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
