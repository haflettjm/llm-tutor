package scratchpad

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"
)

type Scratchpad struct {
	SessionID string `json:"session_id"`
	StartedAt string `json:"started_at"`
	UpdatedAt string `json:"updated_at"`
	Turn      int    `json:"turn"`
	Notes     []Note `json:"notes"`
}

type Note struct {
	Turn      int    `json:"turn"`
	Timestamp string `json:"timestamp"`
	Content   string `json:"content"`
}

// Repo is the interface callers use to read and write the session scratchpad.
// *Pad satisfies this interface; tests can substitute a fake.
type Repo interface {
	Get(sessionID string) Scratchpad
	Append(sessionID string, turn int, content string) error
	Clear(sessionID string) error
}

// Pad holds the in-session scratchpad in memory and writes to disk on every append.
type Pad struct {
	mu   sync.Mutex
	data map[string]Scratchpad
	path string
}

func Load(path string) (*Pad, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var file struct {
		Sessions map[string]Scratchpad `json:"sessions"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if file.Sessions == nil {
		var legacy Scratchpad
		if err := json.Unmarshal(data, &legacy); err != nil {
			return nil, fmt.Errorf("parse legacy %s: %w", path, err)
		}
		file.Sessions = map[string]Scratchpad{legacy.SessionID: legacy}
	}
	return &Pad{data: file.Sessions, path: path}, nil
}

func (p *Pad) Get(sessionID string) Scratchpad {
	p.mu.Lock()
	defer p.mu.Unlock()
	copy := p.data[sessionID]
	copy.Notes = append([]Note(nil), copy.Notes...)
	return copy
}

func (p *Pad) Append(sessionID string, turn int, content string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	pad := p.data[sessionID]
	pad.SessionID = sessionID
	pad.Turn = turn
	pad.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if pad.StartedAt == "" {
		pad.StartedAt = pad.UpdatedAt
	}
	pad.Notes = append(pad.Notes, Note{
		Turn:      turn,
		Timestamp: pad.UpdatedAt,
		Content:   content,
	})
	p.data[sessionID] = pad
	return p.save()
}

func (p *Pad) Clear(sessionID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.data, sessionID)
	return p.save()
}

func (p *Pad) save() error {
	data, err := json.MarshalIndent(struct {
		Sessions map[string]Scratchpad `json:"sessions"`
	}{p.data}, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal scratchpad: %w", err)
	}
	tmp := p.path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0644); err != nil {
		return fmt.Errorf("write %s: %w", tmp, err)
	}
	return os.Rename(tmp, p.path)
}
