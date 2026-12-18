package backend

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	librespot "github.com/devgianlu/go-librespot"
)

// fileStateStore persists the librespot state (device id, credentials,
// last volume) as JSON. It matches go-librespot's own daemon layout, so an
// existing ~/.config/go-librespot/state.json can be reused.
type fileStateStore struct {
	path string
}

func (s *fileStateStore) Load() (*librespot.AppState, error) {
	state := &librespot.AppState{}
	content, err := os.ReadFile(s.path)
	switch {
	case err == nil:
		if err := json.Unmarshal(content, state); err != nil {
			return nil, fmt.Errorf("unmarshal state: %w", err)
		}
	case errors.Is(err, os.ErrNotExist):
	default:
		return nil, fmt.Errorf("read state: %w", err)
	}
	return state, nil
}

func (s *fileStateStore) Save(state *librespot.AppState) error {
	state.Lock()
	defer state.Unlock()

	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), filepath.Base(s.path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if err := json.NewEncoder(tmp).Encode(state); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, s.path)
}

// ClearCredentials removes stored login data so the next start re-runs the
// interactive OAuth flow.
func ClearCredentials(statePath string) error {
	s := &fileStateStore{path: statePath}
	state, err := s.Load()
	if err != nil {
		return err
	}
	state.Credentials.Username = ""
	state.Credentials.Data = nil
	return s.Save(state)
}
