// Package state reads and writes the files rexd keeps between runs: the list of
// installed plugins, which the command line owns, and the status of event
// scripts, which the daemon owns.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/tornikegomareli/rexd/internal/fsutil"
	"github.com/tornikegomareli/rexd/internal/manifest"
)

const stateVersion = 1

// Kind says how a plugin got onto this machine.
type Kind string

const (
	// KindGit is a clone of a git repository.
	KindGit Kind = "git"
	// KindCopy is a copy of a local folder.
	KindCopy Kind = "copy"
	// KindLink is a symbolic link to a local folder, for plugin development.
	KindLink Kind = "link"
)

// State is the content of state.json.
type State struct {
	Version  int                `json:"version"`
	Settings Settings           `json:"settings"`
	Plugins  map[string]*Plugin `json:"plugins"`
}

// Settings are chosen by rexd setup and used by every later command.
type Settings struct {
	// RexConfig is the path of Rex's init.lua. Empty until rexd setup runs.
	RexConfig string `json:"rex_config,omitempty"`
	// Server is the value passed to rex -S. Empty means Rex's default server.
	Server string `json:"server,omitempty"`
}

// Plugin records one installed plugin.
type Plugin struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Kind    Kind   `json:"kind"`
	// Source is the clone URL or the absolute path of the local folder.
	Source string `json:"source"`
	// Ref is the branch, tag or commit asked for at install. Empty means the default branch.
	Ref string `json:"ref,omitempty"`
	// Commit is the checked out commit of a git plugin.
	Commit string `json:"commit,omitempty"`
	// Path is the plugin's folder in its git repository, when the plugin is not
	// the whole repository. The clone is kept whole, beside the plugin's folder.
	Path string `json:"path,omitempty"`
	// SourceHash is what a local folder held at the last install or update. A folder has no
	// commit, so this says if it changed.
	SourceHash string `json:"source_hash,omitempty"`
	// Main is the Lua module to start, for a plugin with no manifest.
	Main string `json:"main,omitempty"`
	// File is the Lua file of Main, relative to the plugin, when rexd loads it with
	// a loader of its own.
	File string `json:"file,omitempty"`
	// Overlay is the manifest a registry gave a plugin with none of its own.
	Overlay *manifest.Overlay `json:"overlay,omitempty"`
	// Options are the values set with rexd set: strings, numbers and booleans.
	Options map[string]any `json:"options,omitempty"`
	// Generation goes up on every install and update. The daemon restarts a
	// plugin's scripts when it changes.
	Generation  int       `json:"generation"`
	InstalledAt time.Time `json:"installed_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Hint says how to load the plugin again, the way it was installed.
func (p *Plugin) Hint() manifest.Hint {
	hint := manifest.Hint{Overlay: p.Overlay}
	if p.File != "" {
		hint.Module, hint.File = p.Main, p.File
	}
	return hint
}

// New returns an empty state.
func New() *State {
	return &State{Version: stateVersion, Plugins: map[string]*Plugin{}}
}

// Load reads the state at path. A missing file is an empty state.
func Load(path string) (*State, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return New(), nil
	}
	if err != nil {
		return nil, err
	}
	s := New()
	if err := json.Unmarshal(data, s); err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	if s.Version > stateVersion {
		return nil, fmt.Errorf("%s was written by a newer rexd (format %d); update rexd", path, s.Version)
	}
	if s.Plugins == nil {
		s.Plugins = map[string]*Plugin{}
	}
	return s, nil
}

// Save writes the state to path atomically.
func (s *State) Save(path string) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, append(data, '\n'), 0o644)
}

// SortedPlugins returns the plugins ordered by id.
func (s *State) SortedPlugins() []*Plugin {
	plugins := make([]*Plugin, 0, len(s.Plugins))
	for _, p := range s.Plugins {
		plugins = append(plugins, p)
	}
	slices.SortFunc(plugins, func(a, b *Plugin) int { return strings.Compare(a.ID, b.ID) })
	return plugins
}
