// Package manifest reads and validates rex-plugin.toml, the file that describes a plugin.
package manifest

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// FileName is the name of the manifest at the top of a plugin.
const FileName = "rex-plugin.toml"

const maxIDLength = 64

// ErrNotAPlugin means a folder has no manifest.
var ErrNotAPlugin = errors.New("no " + FileName + " and no Lua module found, so this is not a rexd plugin")

var (
	// An id is at least two dot-separated segments, such as "acme.bell-notify".
	// Segments become folders and Lua module names, so the alphabet stays small.
	idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*(\.[a-z0-9][a-z0-9-]*)+$`)
	// A script name becomes a file name and appears in status output.
	scriptNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	notInID           = regexp.MustCompile(`[^a-z0-9-]+`)
)

// Manifest describes a plugin.
type Manifest struct {
	// ID identifies the plugin, such as "acme.bell-notify".
	ID string `toml:"id"`
	// Name is the plugin's name for people.
	Name string `toml:"name"`
	// Version is the plugin's version, such as "0.1.0".
	Version string `toml:"version"`
	// Description says what the plugin does in one sentence.
	Description string `toml:"description"`
	// Homepage is an optional URL.
	Homepage string `toml:"homepage"`
	// License is an optional SPDX identifier, such as "MIT".
	License string `toml:"license"`
	// RexAPI is the lowest Rex API revision the plugin works with. Zero means any.
	RexAPI int `toml:"rex_api"`
	// Config is the path of the Lua file loaded into Rex's config. It defines
	// actions and key bindings.
	Config string `toml:"config"`
	// Scripts are Lua files the daemon keeps running to receive events.
	Scripts []Script `toml:"scripts"`
	// Build lists commands to run in the plugin's folder on install and update.
	Build []Build `toml:"build"`
	// Main is the Lua module to start, for a plugin with no manifest. See Adopt.
	Main string `toml:"-"`
	// MainFile is the file of Main, relative to the plugin, when rexd loads Main
	// with a loader of its own instead of package.path. See Adopt.
	MainFile string `toml:"-"`
}

// HasConfig says if the plugin loads code into Rex's config.
func (m *Manifest) HasConfig() bool {
	return m.Config != "" || m.Main != ""
}

// Hint says how to load a plugin with no manifest, where a registry knows more than
// the plugin's files say. Every field can be empty.
type Hint struct {
	// Listed is the name a registry gives the plugin.
	Listed string
	// Module is the name to load the plugin under.
	Module string
	// File is the Lua file of Module, relative to the plugin.
	File string
	// Overlay is the manifest to use, for a plugin with none of its own.
	Overlay *Overlay
}

var modulePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*$`)

// Adopt describes a plugin with no manifest: a Lua module that returns a table with
// a setup function. rexd looks for the module in this order:
//
//   - hint.File, loaded as hint.Module, or under the file's name.
//   - A module in rex/lua or lua, the format Amber installs.
//   - init.lua at the plugin's top. People clone such a plugin to plugins/<name>
//     beside their init.lua and load it as plugins.<name>, so rexd loads it under
//     that name, with the name the registry lists or the repository's name.
//     hint.Module overrides it.
//   - The only .lua file at the top, loaded under its own name or hint.Module.
//
// The id comes from where the plugin comes from, and commit is its version.
func Adopt(dir, location, commit string, hint Hint) (*Manifest, error) {
	owner, repo := sourceName(location)
	name := strings.TrimSuffix(repo, ".rex")
	version := versionOf(commit)
	if hint.Module != "" && !modulePattern.MatchString(hint.Module) {
		return nil, fmt.Errorf("%q is not a Lua module name", hint.Module)
	}
	m := &Manifest{ID: idPart(owner) + "." + idPart(name), Name: repo, Version: version}
	stem := func(file string) string { return strings.TrimSuffix(filepath.Base(file), ".lua") }
	if hint.File != "" {
		if err := checkLuaFile(dir, hint.File); err != nil {
			return nil, err
		}
		m.Main, m.MainFile = cmp.Or(hint.Module, stem(hint.File)), filepath.ToSlash(filepath.Clean(hint.File))
		return m, nil
	}
	modules := luaModules(dir)
	switch {
	case len(modules) == 1:
		m.Main = modules[0]
	case len(modules) > 1:
		if !slices.Contains(modules, name) {
			return nil, fmt.Errorf("it has several Lua modules (%s) and none is named %s, so rexd cannot tell which one to start; add a %s", strings.Join(modules, ", "), name, FileName)
		}
		m.Main = name
	case checkLuaFile(dir, "init.lua") == nil:
		m.Main, m.MainFile = cmp.Or(hint.Module, "plugins."+cmp.Or(hint.Listed, idPart(name))), "init.lua"
	default:
		top, _ := filepath.Glob(filepath.Join(dir, "*.lua"))
		if len(top) != 1 {
			return nil, ErrNotAPlugin
		}
		m.Main, m.MainFile = cmp.Or(hint.Module, stem(top[0])), filepath.Base(top[0])
	}
	return m, nil
}

// versionOf is the version of a plugin with no manifest: its short commit, or
// "local" for a local folder.
func versionOf(commit string) string {
	if commit == "" {
		return "local"
	}
	return commit[:min(len(commit), 7)]
}

// Overlay is a manifest that a registry gives a plugin with none of its own: its
// config code, event scripts and build steps.
type Overlay struct {
	Config  string   `json:"config,omitempty"`
	Scripts []Script `json:"scripts,omitempty"`
	Build   []Build  `json:"build,omitempty"`
}

// WriteOverlay writes o into dir as the plugin's manifest, with the id Adopt would
// give the plugin and its short commit as the version. A plugin with a manifest of
// its own keeps it. Load then reads and checks the result.
func WriteOverlay(dir, location, commit string, o *Overlay) error {
	path := filepath.Join(dir, FileName)
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	owner, repo := sourceName(location)
	name := strings.TrimSuffix(repo, ".rex")
	var b bytes.Buffer
	err := toml.NewEncoder(&b).Encode(struct {
		ID      string   `toml:"id"`
		Name    string   `toml:"name"`
		Version string   `toml:"version"`
		Config  string   `toml:"config,omitempty"`
		Scripts []Script `toml:"scripts,omitempty"`
		Build   []Build  `toml:"build,omitempty"`
	}{idPart(owner) + "." + idPart(name), repo, versionOf(commit), o.Config, o.Scripts, o.Build})
	if err != nil {
		return err
	}
	return os.WriteFile(path, b.Bytes(), 0o644)
}

// sourceName finds the owner and the repository in a clone URL. A local folder has
// the owner "local".
func sourceName(location string) (owner, repo string) {
	parts := strings.FieldsFunc(strings.TrimSuffix(strings.TrimRight(location, "/"), ".git"), func(r rune) bool {
		return r == '/' || r == ':'
	})
	repo = parts[len(parts)-1]
	if strings.HasPrefix(location, "/") || len(parts) < 2 {
		return "local", repo
	}
	return parts[len(parts)-2], repo
}

func idPart(name string) string {
	return strings.Trim(notInID.ReplaceAllString(strings.ToLower(name), "-"), "-")
}

// luaModules lists what require can find in a plugin's Lua folder, in order.
func luaModules(dir string) []string {
	for _, sub := range []string{"rex/lua", "lua"} {
		entries, err := os.ReadDir(filepath.Join(dir, filepath.FromSlash(sub)))
		if err != nil {
			continue
		}
		var modules []string
		for _, entry := range entries {
			name := entry.Name()
			switch {
			case entry.IsDir():
				if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(sub), name, "init.lua")); err == nil {
					modules = append(modules, name)
				}
			case filepath.Ext(name) == ".lua":
				modules = append(modules, strings.TrimSuffix(name, ".lua"))
			}
		}
		return modules
	}
	return nil
}

// Script is an event script that the daemon keeps running.
type Script struct {
	// Name identifies the script within the plugin.
	Name string `toml:"name" json:"name"`
	// Path is the Lua file, relative to the plugin's folder.
	Path string `toml:"path" json:"path"`
}

// Build is one build step.
type Build struct {
	// Run is the program and its arguments. No shell reads it.
	Run []string `toml:"run" json:"run"`
}

// Load reads and validates the manifest in dir. Keys rexd does not know come
// back as warnings, so a plugin written for a newer rexd still loads.
func Load(dir string) (*Manifest, []string, error) {
	path := filepath.Join(dir, FileName)
	var m Manifest
	meta, err := toml.DecodeFile(path, &m)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, ErrNotAPlugin
	}
	if err != nil {
		return nil, nil, fmt.Errorf("reading %s: %w", FileName, err)
	}
	if err := m.validate(dir); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", FileName, err)
	}
	var warnings []string
	for _, key := range meta.Undecoded() {
		warnings = append(warnings, fmt.Sprintf("%s: unknown key %q is ignored", FileName, key.String()))
	}
	return &m, warnings, nil
}

// validate reports every problem at once, so an author fixes them in one pass.
func (m *Manifest) validate(dir string) error {
	var problems []error
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Errorf(format, args...))
	}

	switch {
	case m.ID == "":
		add("id is required")
	case len(m.ID) > maxIDLength:
		add("id %q is longer than %d characters", m.ID, maxIDLength)
	case !idPattern.MatchString(m.ID):
		add(`id %q must look like "owner.name": lowercase letters, digits and hyphens, separated by dots`, m.ID)
	}
	if strings.TrimSpace(m.Name) == "" {
		add("name is required")
	}
	if m.Version == "" {
		add("version is required")
	} else if strings.ContainsAny(m.Version, " \t\r\n") {
		add("version %q must not contain spaces", m.Version)
	}
	if m.RexAPI < 0 {
		add("rex_api must not be negative")
	}
	if m.Config == "" && len(m.Scripts) == 0 {
		add("a plugin needs a config file, at least one script, or both")
	}
	if m.Config != "" {
		if err := checkLuaFile(dir, m.Config); err != nil {
			add("config: %w", err)
		}
	}
	seen := map[string]bool{}
	for i, s := range m.Scripts {
		label := fmt.Sprintf("scripts[%d]", i)
		switch {
		case s.Name == "":
			add("%s: name is required", label)
		case !scriptNamePattern.MatchString(s.Name):
			add("%s: name %q must use lowercase letters, digits and hyphens", label, s.Name)
		case seen[s.Name]:
			add("%s: name %q is used twice", label, s.Name)
		}
		seen[s.Name] = true
		if s.Path == "" {
			add("%s: path is required", label)
		} else if err := checkLuaFile(dir, s.Path); err != nil {
			add("%s: %w", label, err)
		}
	}
	for i, b := range m.Build {
		if len(b.Run) == 0 || b.Run[0] == "" {
			add("build[%d]: run needs a program", i)
		}
	}
	return errors.Join(problems...)
}

// checkLuaFile checks that rel names a Lua file inside dir.
func checkLuaFile(dir, rel string) error {
	if filepath.IsAbs(rel) {
		return fmt.Errorf("path %q must be relative to the plugin", rel)
	}
	clean := filepath.Clean(rel)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return fmt.Errorf("path %q is outside the plugin", rel)
	}
	if filepath.Ext(clean) != ".lua" {
		return fmt.Errorf("path %q must be a .lua file", rel)
	}
	info, err := os.Stat(filepath.Join(dir, clean))
	if err != nil {
		return fmt.Errorf("path %q does not exist", rel)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("path %q is not a file", rel)
	}
	return nil
}
