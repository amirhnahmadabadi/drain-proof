// Package snapshot loads a Drain Proof snapshot from JSON.
package snapshot

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/amirhnahmadabadi/drain-proof/internal/model"
)

// LoadFile reads a snapshot written by "drain-proof dump" or a test fixture.
func LoadFile(path string) (model.Snapshot, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return model.Snapshot{}, err
	}
	var snap model.Snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return model.Snapshot{}, fmt.Errorf("parse snapshot %s: %w", path, err)
	}
	return snap, nil
}

// WriteFile stores a snapshot as indented JSON.
func WriteFile(path string, snap model.Snapshot) error {
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}
