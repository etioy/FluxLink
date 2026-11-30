package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadPausesJobsWithRemovedProxyRoutes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	stateJSON := `{
		"jobs": [
			{"id":"inherits","status":"queued"},
			{"id":"direct","status":"queued","proxy":"direct"},
			{"id":"specific","status":"downloading","proxy":"profile-1"},
			{"id":"complete","status":"completed","proxy":"profile-1"}
		],
		"settings":{"maxActive":1,"defaultProxy":"system"}
	}`
	if err := os.WriteFile(path, []byte(stateJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	store := NewStore(path)
	state, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	jobs := make(map[string]Job, len(state.Jobs))
	for _, job := range state.Jobs {
		jobs[job.ID] = job
	}
	for _, id := range []string{"inherits", "specific"} {
		job := jobs[id]
		if job.Status != StatusPaused || !strings.Contains(job.Error, removedProxyRouteNotice) {
			t.Errorf("%s should be paused with a direct-route warning: %+v", id, job)
		}
	}
	if jobs["direct"].Status != StatusQueued {
		t.Errorf("explicit direct job should remain queued: %+v", jobs["direct"])
	}
	if jobs["complete"].Status != StatusCompleted {
		t.Errorf("completed job should remain unchanged: %+v", jobs["complete"])
	}

	saved, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var persisted struct {
		Jobs     []map[string]json.RawMessage `json:"jobs"`
		Settings map[string]json.RawMessage   `json:"settings"`
	}
	if err := json.Unmarshal(saved, &persisted); err != nil {
		t.Fatal(err)
	}
	for _, job := range persisted.Jobs {
		if _, ok := job["proxy"]; ok {
			t.Fatal("removed per-job proxy choice was persisted")
		}
	}
	for _, key := range []string{"defaultProxy", "proxyBypass", "proxies", "subscriptions"} {
		if _, ok := persisted.Settings[key]; ok {
			t.Fatalf("removed setting %q was persisted", key)
		}
	}
}

func TestEncryptedStoreRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	key := []byte("01234567890123456789012345678901")
	st := State{Settings: DefaultSettings()}
	if err := NewEncryptedStore(path, key).Save(st); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(raw), "downloadDir") {
		t.Fatal("state was not encrypted")
	}
	got, err := NewEncryptedStore(path, key).Load()
	if err != nil || got.Settings.DownloadDir != st.Settings.DownloadDir {
		t.Fatalf("encrypted round trip failed: %v", err)
	}
	if _, err := NewEncryptedStore(path, []byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")).Load(); err == nil {
		t.Fatal("wrong key unexpectedly decrypted state")
	}
}
