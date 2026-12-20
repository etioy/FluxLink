package admmobile

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/StrStark/advance-download-manager/internal/core"
)

type recorder struct {
	mu       sync.Mutex
	active   []int
	progress int
	done     []string
}

func (r *recorder) OnActiveChanged(n int) { r.mu.Lock(); r.active = append(r.active, n); r.mu.Unlock() }
func (r *recorder) OnProgress(int, int64, int64, int64, int64) {
	r.mu.Lock()
	r.progress++
	r.mu.Unlock()
}
func (r *recorder) OnMultiLinkChanged(bool)           {}
func (r *recorder) OnNetworkPolicyChanged(bool, bool) {}

func (r *recorder) OnDeleteExport(string) {}

func (r *recorder) OnDownloadComplete(id, name, path string, inBatch bool, elapsedSeconds int64) {
	r.mu.Lock()
	r.done = append(r.done, path)
	r.mu.Unlock()
}

func TestAndroidEntryPoint(t *testing.T) {
	payload := bytes.Repeat([]byte("adm!"), 1<<20) // 4 MiB
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(50 * time.Millisecond) // keep it running long enough to observe
		http.ServeContent(w, r, "file.bin", time.Now(), bytes.NewReader(payload))
	}))
	defer src.Close()

	data, dl := t.TempDir(), t.TempDir()
	url, err := Start(data, dl, "")
	if err != nil {
		t.Fatal(err)
	}
	defer Stop()
	if again, _ := Start(data, dl, ""); again != url {
		t.Fatal("Start is not idempotent")
	}
	rec := &recorder{}
	SetListener(rec)

	// The capability is carried in the fragment and sent as a bearer header.
	parts := strings.SplitN(url, "/#token=", 2)
	base, token := parts[0], parts[1]
	if r, _ := http.Get(base + "/api/ping"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", r.StatusCode)
	}
	c := &http.Client{}

	// A share before the UI subscribes is queued for PendingURLs.
	OpenURLs("check this out " + src.URL + "/file.bin")
	req, _ := http.NewRequest(http.MethodPost, base+"/api/call/PendingURLs", strings.NewReader("[]"))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var pending struct{ Result []string }
	json.NewDecoder(resp.Body).Decode(&pending)
	if len(pending.Result) != 1 || pending.Result[0] != src.URL+"/file.bin" {
		t.Fatalf("pending = %v", pending.Result)
	}

	// Add it through the API like the UI would.
	body := `[{"url":"` + src.URL + `/file.bin","connections":4,"allowHttp":true}]`
	req, _ = http.NewRequest(http.MethodPost, base+"/api/call/AddDownload", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	if r, err := c.Do(req); err != nil || r.StatusCode != 200 {
		t.Fatalf("AddDownload: %v", err)
	}

	deadline := time.Now().Add(15 * time.Second)
	for {
		rec.mu.Lock()
		n := len(rec.done)
		rec.mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("download did not finish; active=%v", rec.active)
		}
		time.Sleep(50 * time.Millisecond)
	}
	got, err := os.ReadFile(filepath.Join(dl, "file.bin"))
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("file mismatch: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.active) < 2 || rec.active[len(rec.active)-1] != 0 || !contains(rec.active, 1) {
		t.Fatalf("active transitions = %v, want to include 1 and end at 0", rec.active)
	}
	if rec.done[0] != filepath.Join(dl, "file.bin") {
		t.Fatalf("done path = %s", rec.done[0])
	}
}

func TestEmbeddedWebViewBootstrap(t *testing.T) {
	index, err := dist.ReadFile("dist/index.html")
	if os.IsNotExist(err) {
		t.Skip("frontend production bundle has not been copied into mobile/dist")
	}
	if err != nil {
		t.Fatal(err)
	}
	key := base64.RawStdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 32))
	page, err := Start(t.TempDir(), t.TempDir(), key)
	if err != nil {
		t.Fatal(err)
	}
	defer Stop()
	base, token, ok := strings.Cut(page, "/#token=")
	if !ok || token == "" {
		t.Fatal("startup URL is missing the fragment capability")
	}
	check := func(url, bearer string, want []byte) {
		t.Helper()
		req, err := http.NewRequest("GET", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != 200 || !bytes.Equal(body, want) {
			t.Fatalf("bootstrap response mismatch: status %d, read error %v", res.StatusCode, err)
		}
	}
	check(page, "", index)
	err = fs.WalkDir(dist, "dist/assets", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		want, err := dist.ReadFile(path)
		if err != nil {
			return err
		}
		check(base+strings.TrimPrefix(path, "dist"), "", want)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	check(base+"/api/ping", token, []byte("{\"kind\":\"android\"}\n"))
}

func TestPauseForExitCheckpoint(t *testing.T) {
	if PauseForExit() {
		t.Fatal("missing engine reported success")
	}
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer src.Close()
	data, dl := t.TempDir(), t.TempDir()
	key := base64.RawStdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 32))
	if _, err := Start(data, dl, key); err != nil {
		t.Fatal(err)
	}
	defer Stop()
	e := current()
	for i := 0; i < 5; i++ {
		name := string(rune('a'+i)) + ".bin"
		if _, err := e.m.Add(core.AddRequest{URL: src.URL + "/" + name, Filename: name, Dir: dl, AllowHTTP: true}); err != nil {
			t.Fatal(err)
		}
	}
	for end := time.Now().Add(4 * time.Second); ActiveCount() == 0 && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	if ActiveCount() == 0 || !HasQueued() {
		t.Fatal("expected both running and queued jobs")
	}
	if !PauseForExit() || ActiveCount() != 0 || HasQueued() {
		t.Fatal("pause was not confirmed")
	}
	// Read the checkpoint before Stop can flush another snapshot.
	saved, err := e.state.Load()
	if err != nil || len(saved.Jobs) != 5 {
		t.Fatalf("incomplete save: %v", err)
	}
	for _, job := range saved.Jobs {
		if job.Status != core.StatusPaused {
			t.Fatalf("unexpected saved status %s", job.Status)
		}
	}
	saved.Jobs[0].Downloaded++
	if exitCheckpointMatches(e.m.Snapshot(), saved) {
		t.Fatal("accepted stale checkpoint")
	}
	Stop()
	if _, err = Start(data, dl, key); err != nil {
		t.Fatal(err)
	}
	if len(current().m.Snapshot().Jobs) != 5 || ActiveCount() != 0 || HasQueued() {
		t.Fatal("restart lost pause state")
	}
}

func TestEncryptedStateKeyInitialization(t *testing.T) {
	data, dl := t.TempDir(), t.TempDir()
	raw := bytes.Repeat([]byte{0x42}, 32)
	key := base64.RawStdEncoding.EncodeToString(raw)
	if strings.Contains(key, "=") {
		t.Fatal("raw key unexpectedly contains padding")
	}
	if _, err := Start(data, dl, key); err != nil {
		t.Fatal(err)
	}
	Stop()
	b, err := os.ReadFile(filepath.Join(data, "state.json"))
	if err != nil || !bytes.HasPrefix(b, []byte("FLUXLINK1:")) {
		t.Fatalf("encrypted state not initialized: %v", err)
	}
	if _, err := Start(data, dl, key); err != nil {
		t.Fatalf("encrypted state recovery failed: %v", err)
	}
	Stop()
}

func TestStartupExportQueue(t *testing.T) {
	raw := bytes.Repeat([]byte{0x42}, 32)
	key := base64.RawStdEncoding.EncodeToString(raw)
	for _, tc := range []struct {
		name  string
		state *core.State
		want  string
	}{
		{"fresh", nil, "[]"},
		{"legacy empty state", &core.State{}, "[]"},
		{"legacy completed download", &core.State{Jobs: []core.Job{
			{ID: "old", Status: core.StatusCompleted},
		}}, "[]"},
		{"recover publication", &core.State{Jobs: []core.Job{
			{ID: "pending", Status: core.StatusCompleted, ExportPending: true},
			{ID: "paused", Status: core.StatusPaused, ExportPending: true},
		}}, `["pending"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, downloads := t.TempDir(), t.TempDir()
			if tc.state != nil {
				if err := core.NewEncryptedStore(filepath.Join(data, "state.json"), raw).Save(*tc.state); err != nil {
					t.Fatal(err)
				}
			}
			page, err := Start(data, downloads, key)
			if err != nil {
				t.Fatal(err)
			}
			defer Stop()
			if got := CompletedIDs(); got != tc.want {
				t.Fatalf("export queue = %s, want %s", got, tc.want)
			}
			base, token, ok := strings.Cut(page, "/#token=")
			if !ok {
				t.Fatal("missing API capability")
			}
			request, err := http.NewRequest("POST", base+"/api/call/GetState", strings.NewReader("[]"))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Authorization", "Bearer "+token)
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			var body struct{ Result core.State }
			if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != 200 || body.Result.Jobs == nil || body.Result.Batches == nil {
				t.Fatal("recovered state must contain job and batch arrays")
			}
		})
	}
}

func TestUnavailableNetworkSnapshot(t *testing.T) {
	if ls, err := decodeLinksSnapshot("[]"); err != nil || ls == nil || len(ls) != 0 {
		t.Fatalf("empty network snapshot: %v, %v", ls, err)
	}
	for _, bad := range []string{"", "null", "{}", "[null]", `[{"id":"net-1"}]`} {
		if _, err := decodeLinksSnapshot(bad); err == nil {
			t.Errorf("accepted malformed network snapshot %q", bad)
		}
	}
}

func contains(xs []int, v int) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}
