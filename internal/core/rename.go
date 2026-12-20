package core

import (
	"errors"
	"strings"
)

// RenameCompleted records a verified native export rename. No file operations
// run here: the public file and its URI belong to the Android provider.
func (m *Manager) RenameCompleted(id, previous, name string) error {
	if name == "" || name == previous || name != SanitizeFilename(name) || strings.HasPrefix(name, ".") {
		return errors.New("invalid filename")
	}
	m.persistMu.Lock()
	defer m.persistMu.Unlock()
	state := m.Snapshot()
	var updated *Job
	for i := range state.Jobs {
		j := &state.Jobs[i]
		if j.ID == id && j.Status == StatusCompleted && j.Filename == previous {
			updated = j
		} else if j.Status != StatusCompleted && strings.EqualFold(j.Filename, name) {
			return errors.New("name reserved by unfinished download")
		}
	}
	if updated == nil || m.store == nil {
		return errors.New("completed download unavailable or changed")
	}
	updated.Filename = name
	updated.Category = CategoryFor(name)
	// Replacement authorization belongs to the previous file only.
	updated.DestinationProof, _, _ = strings.Cut(updated.DestinationProof, ":")
	if err := m.store.Save(state); err != nil {
		return errors.New("could not save download history")
	}
	m.mu.Lock()
	current := m.jobs[id]
	if current == nil || current.Status != StatusCompleted || current.Filename != previous {
		m.dirty = true
		m.mu.Unlock()
		return errors.New("download changed during rename")
	}
	current.Filename, current.Category, current.DestinationProof = name, updated.Category, updated.DestinationProof
	view := current.PublicView()
	m.mu.Unlock()
	m.emit.Emit(EventJob, view)
	return nil
}
