package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/sottey/fettle/internal/checker"
)

type CheckState struct {
	LastStatus         checker.Status `json:"last_status"`
	ConsecutiveFailures int            `json:"consecutive_failures"`
	LastNotified       time.Time      `json:"last_notified"`
}

type State struct {
	Checks map[string]CheckState `json:"checks"`
}

func Load() (*State, error) {
	home, _ := os.UserHomeDir()
	path := filepath.Join(home, ".config", "fettle", "state.json")
	
	f, err := os.Open(path)
	if err != nil {
		return &State{Checks: make(map[string]CheckState)}, nil
	}
	defer f.Close()

	var s State
	if err := json.NewDecoder(f).Decode(&s); err != nil {
		return &State{Checks: make(map[string]CheckState)}, nil
	}
	return &s, nil
}

func (s *State) Save() error {
	home, _ := os.UserHomeDir()
	path := filepath.Join(home, ".config", "fettle", "state.json")
	
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()

	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	return enc.Encode(s)
}
