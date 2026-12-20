package core

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestCompletedRename(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(NewEncryptedStore(filepath.Join(dir, "history"), make([]byte, 32)), &recEmitter{})
	job := Job{ID: "a", Status: StatusCompleted, Filename: "old.pdf", URL: "https://example.org/a?token=private", Downloaded: 99, Size: 99, CompletedAt: 123, CreatedAt: 100, BatchID: "batch", Headers: map[string]string{"Authorization": "private"}, DestinationProof: "folder:old"}
	orig := job
	m.jobs["a"] = &job
	m.jobs["b"] = &Job{ID: "b", Filename: "busy.pdf", Status: StatusPaused}
	m.order = []string{"a", "b"}
	for _, args := range [][3]string{{"a", "old.pdf", "../unsafe"}, {"a", "old.pdf", "BUSY.pdf"}, {"a", "stale", "new.pdf"}, {"b", "busy.pdf", "new.pdf"}, {"a", "old.pdf", "CON"}} {
		if m.RenameCompleted(args[0], args[1], args[2]) == nil || !reflect.DeepEqual(job, orig) {
			t.Fatal(args)
		}
	}
	if err := m.RenameCompleted("a", "old.pdf", "new.pdf"); err != nil {
		t.Fatal(err)
	}
	orig.Filename = "new.pdf"
	orig.Category = "documents"
	orig.DestinationProof = "folder"
	st, err := m.store.Load()
	if err != nil || !reflect.DeepEqual(st.Jobs[0], orig) || !reflect.DeepEqual(job, orig) || st.Jobs[1].Filename != "busy.pdf" {
		t.Fatal("history or metadata changed", err)
	}
	bad := filepath.Join(dir, "blocked")
	if err := os.WriteFile(bad, []byte("occupied"), 0600); err != nil {
		t.Fatal(err)
	}
	m.store = NewStore(filepath.Join(bad, "history"))
	if m.RenameCompleted("a", "new.pdf", "lost.pdf") == nil || !reflect.DeepEqual(job, orig) {
		t.Fatal("failed persistence changed history")
	}
}
