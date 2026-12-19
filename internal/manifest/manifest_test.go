package manifest

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// plugin writes a plugin folder with a manifest and the given empty Lua files.
func plugin(t *testing.T, manifest string, files ...string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		path := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const valid = `
id = "acme.bell-notify"
name = "Bell notify"
version = "0.1.0"
description = "Turns a terminal bell into a notification."
homepage = "https://example.com"
license = "MIT"
rex_api = 7
config = "rex/config.lua"

[[scripts]]
name = "notify"
path = "rex/notify.lua"

[[scripts]]
name = "second-one"
path = "rex/second.lua"

[[build]]
run = ["make", "build"]
`

// The examples are what plugin authors copy, so they must stay valid. CI has no
// Rex, so this runs here as well as in the end-to-end tests.
func TestExamplesAreValid(t *testing.T) {
	dirs, err := filepath.Glob("../../examples/*")
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) == 0 {
		t.Fatal("found no examples")
	}
	for _, dir := range dirs {
		_, warnings, err := Load(dir)
		if err != nil {
			t.Errorf("%s: %v", dir, err)
		}
		if len(warnings) > 0 {
			t.Errorf("%s: %v", dir, warnings)
		}
	}
}

func TestLoadValid(t *testing.T) {
	dir := plugin(t, valid, "rex/config.lua", "rex/notify.lua", "rex/second.lua")
	m, warnings, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Errorf("warnings = %v", warnings)
	}
	if m.ID != "acme.bell-notify" || m.Name != "Bell notify" || m.Version != "0.1.0" || m.RexAPI != 7 {
		t.Errorf("fields: %+v", m)
	}
	if m.Config != "rex/config.lua" {
		t.Errorf("config = %q", m.Config)
	}
	if len(m.Scripts) != 2 || m.Scripts[1].Name != "second-one" || m.Scripts[1].Path != "rex/second.lua" {
		t.Errorf("scripts = %+v", m.Scripts)
	}
	if len(m.Build) != 1 || strings.Join(m.Build[0].Run, " ") != "make build" {
		t.Errorf("build = %+v", m.Build)
	}
}

func TestLoadAcceptsConfigOnlyAndScriptOnly(t *testing.T) {
	configOnly := plugin(t, "id=\"a.b\"\nname=\"n\"\nversion=\"1\"\nconfig=\"c.lua\"\n", "c.lua")
	if _, _, err := Load(configOnly); err != nil {
		t.Errorf("config only: %v", err)
	}
	scriptOnly := plugin(t, "id=\"a.b\"\nname=\"n\"\nversion=\"1\"\n[[scripts]]\nname=\"s\"\npath=\"s.lua\"\n", "s.lua")
	if _, _, err := Load(scriptOnly); err != nil {
		t.Errorf("script only: %v", err)
	}
}

func TestLoadWarnsAboutUnknownKeys(t *testing.T) {
	dir := plugin(t, "id=\"a.b\"\nname=\"n\"\nversion=\"1\"\nconfig=\"c.lua\"\nfuture_key=true\n", "c.lua")
	_, warnings, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "future_key") {
		t.Fatalf("warnings = %v", warnings)
	}
}

func TestLoadMissingManifest(t *testing.T) {
	_, _, err := Load(t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "not a rexd plugin") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadInvalidTOML(t *testing.T) {
	_, _, err := Load(plugin(t, "id = "))
	if err == nil || !strings.Contains(err.Error(), "reading rex-plugin.toml") {
		t.Fatalf("err = %v", err)
	}
}

func TestValidationProblems(t *testing.T) {
	base := "name=\"n\"\nversion=\"1\"\nconfig=\"c.lua\"\n"
	tests := []struct {
		name     string
		manifest string
		want     string
	}{
		{"missing id", base, "id is required"},
		{"id without a dot", `id="plugin"` + "\n" + base, "must look like"},
		{"id with uppercase", `id="Acme.plugin"` + "\n" + base, "must look like"},
		{"id with a path", `id="../evil.plugin"` + "\n" + base, "must look like"},
		{"id with a slash", `id="acme/plugin"` + "\n" + base, "must look like"},
		{"id too long", `id="a.` + strings.Repeat("b", 70) + `"` + "\n" + base, "longer than"},
		{"missing name", "id=\"a.b\"\nversion=\"1\"\nconfig=\"c.lua\"\n", "name is required"},
		{"missing version", "id=\"a.b\"\nname=\"n\"\nconfig=\"c.lua\"\n", "version is required"},
		{"version with a space", "id=\"a.b\"\nname=\"n\"\nversion=\"1 2\"\nconfig=\"c.lua\"\n", "must not contain spaces"},
		{"negative api", "id=\"a.b\"\nname=\"n\"\nversion=\"1\"\nconfig=\"c.lua\"\nrex_api=-1\n", "rex_api"},
		{"nothing to run", "id=\"a.b\"\nname=\"n\"\nversion=\"1\"\n", "needs a config file"},
		{"config missing", "id=\"a.b\"\nname=\"n\"\nversion=\"1\"\nconfig=\"gone.lua\"\n", "does not exist"},
		{"config outside", "id=\"a.b\"\nname=\"n\"\nversion=\"1\"\nconfig=\"../c.lua\"\n", "outside the plugin"},
		{"config absolute", "id=\"a.b\"\nname=\"n\"\nversion=\"1\"\nconfig=\"/etc/c.lua\"\n", "must be relative"},
		{"config not lua", "id=\"a.b\"\nname=\"n\"\nversion=\"1\"\nconfig=\"c.txt\"\n", "must be a .lua file"},
		{"script without a name", base2(`path="c.lua"`), "name is required"},
		{"script with a bad name", base2(`name="Bad Name"`, `path="c.lua"`), "must use lowercase"},
		{"script without a path", base2(`name="s"`), "path is required"},
		{"build without a program", "id=\"a.b\"\nname=\"n\"\nversion=\"1\"\nconfig=\"c.lua\"\n[[build]]\nrun=[]\n", "run needs a program"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := Load(plugin(t, tt.manifest, "c.lua", "c.txt"))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func base2(script ...string) string {
	return "id=\"a.b\"\nname=\"n\"\nversion=\"1\"\n[[scripts]]\n" + strings.Join(script, "\n") + "\n"
}

func TestDuplicateScriptNames(t *testing.T) {
	m := "id=\"a.b\"\nname=\"n\"\nversion=\"1\"\n[[scripts]]\nname=\"s\"\npath=\"c.lua\"\n[[scripts]]\nname=\"s\"\npath=\"c.lua\"\n"
	_, _, err := Load(plugin(t, m, "c.lua"))
	if err == nil || !strings.Contains(err.Error(), "used twice") {
		t.Fatalf("err = %v", err)
	}
}

func TestValidationReportsEveryProblem(t *testing.T) {
	_, _, err := Load(plugin(t, `config="gone.lua"`))
	if err == nil {
		t.Fatal("no error")
	}
	for _, want := range []string{"id is required", "name is required", "version is required", "does not exist"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q missing from: %v", want, err)
		}
	}
}

func writeTree(t *testing.T, files ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("return {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestAdoptFindsTheOnlyModule(t *testing.T) {
	dir := writeTree(t, "lua/smart-splits-rex/init.lua", "lua/smart-splits-rex/move.lua")
	m, err := Adopt(dir, "https://github.com/Rawnly/Smart_Splits.rex.git", "abcdef1234567", Hint{})
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "rawnly.smart-splits" || m.Main != "smart-splits-rex" || m.Version != "abcdef1" || m.Name != "Smart_Splits.rex" {
		t.Fatalf("%+v", m)
	}
	if !m.HasConfig() {
		t.Error("an adopted plugin has config code")
	}
}

func TestAdoptPrefersRexLua(t *testing.T) {
	dir := writeTree(t, "lua/for-neovim/init.lua", "rex/lua/for-rex.lua")
	m, err := Adopt(dir, "git@github.com:acme/thing.git", "abcdef1234567", Hint{})
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "acme.thing" || m.Main != "for-rex" {
		t.Fatalf("%+v", m)
	}
}

func TestAdoptChoosesTheModuleNamedAfterTheRepo(t *testing.T) {
	dir := writeTree(t, "lua/thing/init.lua", "lua/other.lua")
	m, err := Adopt(dir, "https://example.com/acme/thing.rex", "abcdef1234567", Hint{})
	if err != nil {
		t.Fatal(err)
	}
	if m.Main != "thing" {
		t.Fatalf("%+v", m)
	}
}

func TestAdoptALocalFolder(t *testing.T) {
	dir := writeTree(t, "lua/thing.lua")
	m, err := Adopt(dir, "/Users/me/My Plugin", "", Hint{})
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "local.my-plugin" || m.Version != "local" {
		t.Fatalf("%+v", m)
	}
}

func TestAdoptAnInitAtTheTop(t *testing.T) {
	dir := writeTree(t, "init.lua", "util.lua")
	m, err := Adopt(dir, "https://github.com/acme/Rex-Picker.git", "abcdef1234567", Hint{})
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "acme.rex-picker" || m.Main != "plugins.rex-picker" || m.MainFile != "init.lua" || !m.HasConfig() {
		t.Fatalf("%+v", m)
	}
	// A registry's name for the plugin is the name it loads under.
	if m, err = Adopt(dir, "https://github.com/acme/Rex-Picker.git", "abcdef1", Hint{Listed: "picker"}); err != nil || m.Main != "plugins.picker" || m.ID != "acme.rex-picker" {
		t.Fatalf("with a name: %+v, %v", m, err)
	}
	if m, err = Adopt(dir, "https://github.com/acme/Rex-Picker.git", "abcdef1", Hint{Listed: "picker", Module: "rex-picker"}); err != nil || m.Main != "rex-picker" {
		t.Fatalf("with a module: %+v, %v", m, err)
	}
	// A Lua folder wins over an init.lua at the top.
	if m, err = Adopt(writeTree(t, "init.lua", "lua/picker/init.lua"), "https://github.com/acme/picker", "abcdef1", Hint{}); err != nil || m.Main != "picker" || m.MainFile != "" {
		t.Fatalf("with a Lua folder: %+v, %v", m, err)
	}
}

func TestAdoptOneFileAtTheTop(t *testing.T) {
	dir := writeTree(t, "download.lua", "README.md")
	m, err := Adopt(dir, "https://github.com/acme/rex-download", "abcdef1", Hint{})
	if err != nil || m.Main != "download" || m.MainFile != "download.lua" || m.ID != "acme.rex-download" {
		t.Fatalf("%+v, %v", m, err)
	}
	if _, err := Adopt(writeTree(t, "a.lua", "b.lua"), "https://github.com/acme/x", "abcdef1", Hint{}); !errors.Is(err, ErrNotAPlugin) {
		t.Errorf("two files at the top: %v", err)
	}
}

func TestAdoptTheFileAHintNames(t *testing.T) {
	dir := writeTree(t, "rex/diffnote.lua", "lua/for-neovim/init.lua")
	m, err := Adopt(dir, "https://github.com/acme/diffnote", "abcdef1", Hint{Module: "plugins.diffnote", File: "rex/diffnote.lua"})
	if err != nil || m.Main != "plugins.diffnote" || m.MainFile != "rex/diffnote.lua" {
		t.Fatalf("%+v, %v", m, err)
	}
	if m, err = Adopt(dir, "https://github.com/acme/diffnote", "abcdef1", Hint{File: "./rex/diffnote.lua"}); err != nil || m.Main != "diffnote" || m.MainFile != "rex/diffnote.lua" {
		t.Fatalf("with no module: %+v, %v", m, err)
	}
	for _, hint := range []Hint{
		{File: "rex/missing.lua"},
		{File: "../outside.lua"},
		{File: "rex/diffnote.lua", Module: "bad/name"},
	} {
		if _, err := Adopt(dir, "https://github.com/acme/diffnote", "abcdef1", hint); err == nil {
			t.Errorf("%+v: no error", hint)
		}
	}
}

func TestWriteOverlay(t *testing.T) {
	dir := writeTree(t, "tint.lua", "listener.lua")
	overlay := &Overlay{Config: "tint.lua", Scripts: []Script{{Name: "listener", Path: "listener.lua"}}}
	if err := WriteOverlay(dir, "https://github.com/acme/rex-tint.git", "abcdef1234567", overlay); err != nil {
		t.Fatal(err)
	}
	m, warnings, err := Load(dir)
	if err != nil || len(warnings) > 0 {
		t.Fatalf("%v %v", warnings, err)
	}
	if m.ID != "acme.rex-tint" || m.Version != "abcdef1" || m.Config != "tint.lua" || len(m.Scripts) != 1 || m.Scripts[0].Path != "listener.lua" {
		t.Fatalf("%+v", m)
	}

	// A plugin's own manifest wins.
	own := writeTree(t, "rex/config.lua")
	if err := os.WriteFile(filepath.Join(own, FileName), []byte("id = \"acme.own\"\nname = \"Own\"\nversion = \"1.0\"\nconfig = \"rex/config.lua\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteOverlay(own, "https://github.com/acme/own", "abcdef1", overlay); err != nil {
		t.Fatal(err)
	}
	if m, _, err := Load(own); err != nil || m.ID != "acme.own" {
		t.Fatalf("own manifest: %+v, %v", m, err)
	}

	// An overlay that names a missing file fails the check.
	missing := writeTree(t, "a.lua")
	if err := WriteOverlay(missing, "https://github.com/acme/x", "abcdef1", &Overlay{Config: "missing.lua"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(missing); err == nil || !strings.Contains(err.Error(), "missing.lua") {
		t.Errorf("a missing file: %v", err)
	}
}

func TestAdoptRefusesWhatIsNoPlugin(t *testing.T) {
	for name, dir := range map[string]string{
		"no Lua folder": writeTree(t, "README.md"),
		"empty folder":  writeTree(t, "lua/notes.txt"),
	} {
		if _, err := Adopt(dir, "https://github.com/a/b", "abcdef1", Hint{}); !errors.Is(err, ErrNotAPlugin) {
			t.Errorf("%s: %v", name, err)
		}
	}
	dir := writeTree(t, "lua/one.lua", "lua/two.lua")
	if _, err := Adopt(dir, "https://github.com/a/b", "abcdef1", Hint{}); err == nil || !strings.Contains(err.Error(), "one, two") {
		t.Errorf("several modules: %v", err)
	}
}
