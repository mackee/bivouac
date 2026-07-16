// Package state persists the mapping between user-friendly MicroVM names and
// the opaque MicrovmId/endpoint AWS assigns them. AWS Lambda MicroVMs has no
// native "name" concept for a running MicroVM (only for images), so bivouac
// keeps this mapping locally.
package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Instance is a single tracked MicroVM.
type Instance struct {
	Name            string    `json:"name"`
	MicrovmId       string    `json:"microvmId"`
	Endpoint        string    `json:"endpoint"`
	ImageIdentifier string    `json:"imageIdentifier"`
	ImageVersion    string    `json:"imageVersion"`
	Region          string    `json:"region"`
	CreatedAt       time.Time `json:"createdAt"`

	// HttpIngress records whether the AWS-managed HTTP_INGRESS network
	// connector was attached when the MicroVM was started (`bivouac run
	// --http-ingress`). It is a pointer so state files written before this
	// field existed unmarshal as nil ("unknown") rather than false --
	// commands that need HTTP_INGRESS (e.g. `bivouac cp`) fail fast only
	// when it is definitely false, and attempt the operation when unknown.
	HttpIngress *bool `json:"httpIngress,omitempty"`
}

type fileFormat struct {
	Instances map[string]Instance `json:"instances"`
}

// Store is a JSON-file-backed store of tracked instances.
type Store struct {
	path string
	data fileFormat
}

// DefaultPath returns the default state file location, $XDG_CONFIG_HOME/bivouac/state.json
// falling back to ~/.bivouac/state.json.
func DefaultPath() (string, error) {
	if dir := os.Getenv("BIVOUAC_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, "state.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".bivouac", "state.json"), nil
}

// Open loads the state file at path, creating an empty store in memory if it
// does not exist yet. If path is empty, DefaultPath is used.
func Open(path string) (*Store, error) {
	if path == "" {
		p, err := DefaultPath()
		if err != nil {
			return nil, err
		}
		path = p
	}

	s := &Store{path: path, data: fileFormat{Instances: map[string]Instance{}}}

	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, fmt.Errorf("read state file %s: %w", path, err)
	}
	if len(b) == 0 {
		return s, nil
	}
	if err := json.Unmarshal(b, &s.data); err != nil {
		return nil, fmt.Errorf("parse state file %s: %w", path, err)
	}
	if s.data.Instances == nil {
		s.data.Instances = map[string]Instance{}
	}
	return s, nil
}

// Get returns the tracked instance for name, if any.
func (s *Store) Get(name string) (Instance, bool) {
	inst, ok := s.data.Instances[name]
	return inst, ok
}

// List returns all tracked instances.
func (s *Store) List() []Instance {
	out := make([]Instance, 0, len(s.data.Instances))
	for _, inst := range s.data.Instances {
		out = append(out, inst)
	}
	return out
}

// Put records or replaces the tracked instance under inst.Name and persists
// the store to disk.
func (s *Store) Put(inst Instance) error {
	if inst.Name == "" {
		return fmt.Errorf("instance name must not be empty")
	}
	s.data.Instances[inst.Name] = inst
	return s.save()
}

// Delete removes name from the store and persists the store to disk. It is a
// no-op if name is not tracked.
func (s *Store) Delete(name string) error {
	delete(s.data.Instances, name)
	return s.save()
}

func (s *Store) save() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("create state directory: %w", err)
	}

	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal state: %w", err)
	}

	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".state-*.json.tmp")
	if err != nil {
		return fmt.Errorf("create temp state file: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return fmt.Errorf("write temp state file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp state file: %w", err)
	}

	if err := os.Rename(tmpPath, s.path); err != nil {
		return fmt.Errorf("replace state file %s: %w", s.path, err)
	}
	return nil
}
