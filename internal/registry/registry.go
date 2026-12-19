// Package registry reads the list of plugins people install by name, as in
// "rexd install diffdeck".
package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/tornikegomareli/rexd/internal/fsutil"
	"github.com/tornikegomareli/rexd/internal/manifest"
)

// DefaultLocation is the registry rexd reads when REXD_REGISTRY is not set.
const DefaultLocation = "https://raw.githubusercontent.com/tornikegomareli/rexd-registry/main/index.json"

// format is the version of the index that this rexd reads.
const format = 1

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// IsName says if arg names a plugin in the registry, as opposed to a repository, a
// URL or a local path.
func IsName(arg string) bool {
	return namePattern.MatchString(arg)
}

// Plugin is one entry of the registry.
type Plugin struct {
	// Name is what people type, such as "diffdeck".
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"`
	// Source is what rexd install takes: owner/repo, owner/repo/folder or a git URL.
	Source string `json:"source"`
	// Ref is the branch, tag, commit or version range to install. Empty is the
	// default branch.
	Ref string `json:"ref,omitempty"`
	// Module and File say how to load a plugin with no manifest, when its files
	// leave it open: the name it loads under, and its Lua file.
	Module string `json:"module,omitempty"`
	File   string `json:"file,omitempty"`
	// Manifest is the manifest to use, for a plugin with none of its own.
	Manifest *manifest.Overlay `json:"manifest,omitempty"`
	// Install lists the steps of a plugin that installs with its own steps, such as
	// one that is a program. rexd shows them and does not run them.
	Install    []string `json:"install,omitempty"`
	Author     string   `json:"author,omitempty"`
	License    string   `json:"license,omitempty"`
	Categories []string `json:"categories,omitempty"`
	Platforms  []string `json:"platforms,omitempty"`
}

// Index is the whole registry.
type Index struct {
	Format  int      `json:"format"`
	Plugins []Plugin `json:"plugins"`
	// Saved is when a copy from the cache was fetched. It is zero for a fresh one.
	Saved time.Time `json:"-"`
}

// Find returns the plugin with that name.
func (ix *Index) Find(name string) (Plugin, bool) {
	i := slices.IndexFunc(ix.Plugins, func(p Plugin) bool { return p.Name == name })
	if i < 0 {
		return Plugin{}, false
	}
	return ix.Plugins[i], true
}

// Search returns the plugins that have every word in their name, title,
// description, author or categories, ignoring case. No words returns them all.
func (ix *Index) Search(words []string) []Plugin {
	var found []Plugin
	for _, p := range ix.Plugins {
		text := strings.ToLower(strings.Join(append([]string{p.Name, p.Title, p.Description, p.Author}, p.Categories...), " "))
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, strings.ToLower(w)) }) {
			found = append(found, p)
		}
	}
	return found
}

// Fetch reads the registry at location, a URL or a file, and keeps a copy at
// cache. If it cannot read location, it returns the copy, with Saved set.
func Fetch(ctx context.Context, location, cache string) (*Index, error) {
	data, err := read(ctx, location)
	if err == nil {
		var ix *Index
		if ix, err = parse(data); err == nil {
			if writeErr := fsutil.WriteFileAtomic(cache, data, 0o644); writeErr != nil {
				return nil, writeErr
			}
			return ix, nil
		}
	}
	err = fmt.Errorf("reading the registry at %s: %w", location, err)
	saved, statErr := os.Stat(cache)
	if statErr != nil {
		return nil, err
	}
	data, readErr := os.ReadFile(cache)
	if readErr != nil {
		return nil, err
	}
	ix, parseErr := parse(data)
	if parseErr != nil {
		return nil, err
	}
	ix.Saved = saved.ModTime()
	return ix, nil
}

func read(ctx context.Context, location string) ([]byte, error) {
	if !strings.HasPrefix(location, "https://") && !strings.HasPrefix(location, "http://") {
		return os.ReadFile(location)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 16<<20))
}

func parse(data []byte) (*Index, error) {
	var ix Index
	if err := json.Unmarshal(data, &ix); err != nil {
		return nil, err
	}
	if ix.Format != format {
		return nil, fmt.Errorf("it has format %d, and this rexd reads format %d; update rexd", ix.Format, format)
	}
	for _, p := range ix.Plugins {
		if !IsName(p.Name) || p.Source == "" {
			return nil, fmt.Errorf("it has an entry with the name %q and the source %q", p.Name, p.Source)
		}
	}
	return &ix, nil
}
