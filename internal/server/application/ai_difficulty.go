package application

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

type AIPreset struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	DecisionMS uint32 `json:"decision_ms"`
	BombGapMS  uint32 `json:"bomb_gap_ms"`
}

func AIPresets() []AIPreset {
	return []AIPreset{
		{"beginner", "入门", 760, 3500},
		{"casual", "休闲", 500, 2200},
		{"normal", "标准", 300, 1100},
		{"expert", "高手", 100, 0},
		{"classic", "原策略", 100, 0},
	}
}

func AIPresetByID(id string) (AIPreset, bool) {
	for _, p := range AIPresets() {
		if p.ID == id {
			return p, true
		}
	}
	return AIPreset{}, false
}

// AISettings belongs to a server, never a particular player. Each game
// takes a value snapshot at preparation and keeps it until settlement.
type AISettings struct {
	mu     sync.Mutex
	path   string
	preset AIPreset
}

func OpenAISettings(dbPath, initial string) (*AISettings, error) {
	if initial == "" {
		initial = "casual"
	}
	preset, ok := AIPresetByID(initial)
	if !ok {
		return nil, fmt.Errorf("unknown AI difficulty %q", initial)
	}
	s := &AISettings{preset: preset}
	if dbPath == "" || dbPath == ":memory:" {
		return s, nil
	}
	s.path = dbPath + ".ai.json"
	raw, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var id string
	if err = json.Unmarshal(raw, &id); err != nil {
		return nil, fmt.Errorf("read AI difficulty: %w", err)
	}
	preset, ok = AIPresetByID(id)
	if !ok {
		return nil, fmt.Errorf("unknown saved AI difficulty %q", id)
	}
	s.preset = preset
	return s, nil
}

func (s *AISettings) Current() AIPreset {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.preset
}

func (s *AISettings) Set(id string) error {
	p, ok := AIPresetByID(id)
	if !ok {
		return fmt.Errorf("unknown AI difficulty %q", id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path != "" {
		f, err := os.CreateTemp(filepath.Dir(s.path), ".ai-*.tmp")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		err = json.NewEncoder(f).Encode(p.ID)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if err = os.Rename(f.Name(), s.path); err != nil {
			return err
		}
	}
	s.preset = p
	return nil
}
