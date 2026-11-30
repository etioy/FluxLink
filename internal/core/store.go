package core

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const removedProxyRouteNotice = "This download previously used a proxy that is no longer available. Resume only if a direct connection is acceptable."

// Store persists State as JSON with atomic replace (write temp, fsync,
// rename), so a crash never leaves a half-written file behind.
type Store struct {
	mu   sync.Mutex
	path string
	key  []byte
}

func NewStore(path string) *Store { return &Store{path: path} }

func NewEncryptedStore(path string, key []byte) *Store {
	return &Store{path: path, key: append([]byte(nil), key...)}
}

func (s *Store) Load() (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var st State
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if len(s.key) > 0 {
		plain, decErr := decryptState(b, s.key)
		if decErr == nil {
			b = plain
		} else if strings.HasPrefix(string(b), "FLUXLINK1:") {
			return st, decErr
		}
	}
	if err := json.Unmarshal(b, &st); err != nil {
		// Keep the corrupt file for inspection and start clean.
		_ = os.Rename(s.path, s.path+".corrupt")
		return State{}, nil
	}
	// Legacy proxy choices must not turn into silent direct-route resumes.
	var legacy struct {
		Jobs []struct {
			ID    string          `json:"id"`
			Proxy json.RawMessage `json:"proxy"`
		} `json:"jobs"`
		Settings struct {
			DefaultProxy json.RawMessage `json:"defaultProxy"`
		} `json:"settings"`
	}
	if err := json.Unmarshal(b, &legacy); err != nil {
		return State{}, fmt.Errorf("read legacy route settings: %w", err)
	}
	_, defaultUsesProxy := legacyProxyChoice(legacy.Settings.DefaultProxy)
	proxyByJob := make(map[string]json.RawMessage, len(legacy.Jobs))
	for _, job := range legacy.Jobs {
		proxyByJob[job.ID] = job.Proxy
	}
	for i := range st.Jobs {
		job := &st.Jobs[i]
		choice, usesProxy := legacyProxyChoice(proxyByJob[job.ID])
		if !usesProxy && choice == "" {
			usesProxy = defaultUsesProxy
		}
		if !usesProxy || job.Status == StatusCompleted {
			continue
		}
		if job.Status == StatusQueued || job.Status.IsActive() {
			job.Status = StatusPaused
		}
		if job.Error != "" && !strings.HasSuffix(job.Error, "\n") {
			job.Error += "\n"
		}
		if !strings.Contains(job.Error, removedProxyRouteNotice) {
			job.Error += removedProxyRouteNotice
		}
	}
	return st, nil
}

func legacyProxyChoice(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return "", false
	}
	var choice string
	if err := json.Unmarshal(raw, &choice); err != nil {
		return "", true
	}
	return choice, choice != "" && choice != "direct"
}

func (s *Store) Save(st State) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if len(s.key) > 0 {
		b, err = encryptState(b, s.key)
		if err != nil {
			return err
		}
	}
	tmp := s.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func encryptState(plain, key []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := gcm.Seal(nil, nonce, plain, nil)
	buf := append(nonce, out...)
	encoded := base64.RawStdEncoding.EncodeToString(buf)
	return []byte("FLUXLINK1:" + encoded), nil
}

func decryptState(data, key []byte) ([]byte, error) {
	if !strings.HasPrefix(string(data), "FLUXLINK1:") {
		return data, nil
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(string(data), "FLUXLINK1:"))
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil || len(raw) < gcm.NonceSize() {
		if err == nil {
			err = errors.New("invalid encrypted state")
		}
		return nil, err
	}
	return gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
}
