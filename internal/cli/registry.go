package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/tornikegomareli/rexd/internal/manifest"
	"github.com/tornikegomareli/rexd/internal/paths"
	"github.com/tornikegomareli/rexd/internal/plugins"
	"github.com/tornikegomareli/rexd/internal/registry"
	"github.com/tornikegomareli/rexd/internal/state"
)

// registry reads the registry, from REXD_REGISTRY if it is set. When the registry
// is out of reach, it uses the last copy and says so.
func (a *app) registry(ctx context.Context) (*registry.Index, error) {
	dirs, err := paths.Default()
	if err != nil {
		return nil, err
	}
	location := os.Getenv("REXD_REGISTRY")
	if location == "" {
		location = registry.DefaultLocation
	}
	if err := os.MkdirAll(dirs.State, 0o755); err != nil {
		return nil, err
	}
	ix, err := registry.Fetch(ctx, location, filepath.Join(dirs.State, "registry.json"))
	if err != nil {
		return nil, err
	}
	if !ix.Saved.IsZero() {
		fmt.Fprintf(a.stderr, "The registry is out of reach, so rexd uses its copy from %s.\n", ix.Saved.Format("2 Jan 15:04"))
	}
	return ix, nil
}

// fromRegistry finds the source of the plugin that arg names in the registry. arg
// can end in @ref, as owner/repo can.
func (a *app) fromRegistry(ctx context.Context, arg, ref string) (plugins.Source, error) {
	name, argRef, hasRef := strings.Cut(arg, "@")
	if hasRef {
		if argRef == "" {
			return plugins.Source{}, usagef("%q has no ref after the @", arg)
		}
		if ref != "" {
			return plugins.Source{}, usagef("give the ref once: either %s@ref or --ref", name)
		}
		ref = argRef
	}
	ix, err := a.registry(ctx)
	if err != nil {
		return plugins.Source{}, err
	}
	p, ok := ix.Find(name)
	if !ok {
		return plugins.Source{}, fmt.Errorf("the registry has no plugin named %s; search it with: rexd search %s", name, name)
	}
	if len(p.Install) > 0 {
		return plugins.Source{}, fmt.Errorf("%s installs with its own steps, which rexd does not run. Read them first, then run them yourself:\n\n  %s", name, strings.Join(p.Install, "\n  "))
	}
	if ref == "" {
		ref = p.Ref
	}
	src, err := plugins.ParseSource(p.Source, ref, false)
	if err != nil || src.Kind != state.KindGit {
		return plugins.Source{}, fmt.Errorf("the registry lists %s with the source %q, which rexd cannot install", name, p.Source)
	}
	src.Hint = manifest.Hint{Listed: p.Name, Module: p.Module, File: p.File, Overlay: p.Manifest}
	return src, nil
}

func runSearch(ctx context.Context, a *app, args []string) error {
	fs := a.flags("search")
	asJSON := fs.Bool("json", false, "print as JSON")
	if err := a.parse(fs, args); err != nil {
		return err
	}
	ix, err := a.registry(ctx)
	if err != nil {
		return err
	}
	found := ix.Search(fs.Args())
	if *asJSON {
		if found == nil {
			found = []registry.Plugin{}
		}
		return a.printJSON(found)
	}
	if len(found) == 0 {
		fmt.Fprintf(a.stdout, "No plugin in the registry has %s.\n", strings.Join(fs.Args(), " and "))
		return nil
	}
	installed, err := installedSources()
	if err != nil {
		return err
	}
	table := tabwriter.NewWriter(a.stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "NAME\tDESCRIPTION")
	for _, p := range found {
		description := p.Description
		if len(p.Install) > 0 {
			description += " (own steps)"
		} else if src, err := plugins.ParseSource(p.Source, "", false); err == nil && installed[src.Location+"\x00"+src.Path] {
			description += " (installed)"
		}
		fmt.Fprintf(table, "%s\t%s\n", p.Name, description)
	}
	if err := table.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(a.stdout, "\nInstall one with: rexd install NAME")
	return nil
}

// installedSources lists where the installed plugins come from, as location and
// folder.
func installedSources() (map[string]bool, error) {
	dirs, err := paths.Default()
	if err != nil {
		return nil, err
	}
	current, err := state.Load(dirs.StateFile())
	if err != nil {
		return nil, err
	}
	sources := map[string]bool{}
	for _, p := range current.Plugins {
		sources[p.Source+"\x00"+p.Path] = true
	}
	return sources, nil
}
