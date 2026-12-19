package registry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const index = `{
  "format": 1,
  "plugins": [
    {"name": "diffdeck", "title": "DiffDeck", "description": "Git changes in a pane.", "source": "sab1tm/rex-diffdeck", "categories": ["git"], "future": true},
    {"name": "jira", "title": "Jira", "description": "Pick an issue.", "source": "herenereh/rex-jira", "author": "herenereh",
     "manifest": {"config": "jira.lua", "scripts": [{"name": "watch", "path": "watch.lua"}]}},
    {"name": "leaf", "title": "Leaf", "description": "Read PDFs.", "source": "acme/leaf", "install": ["brew install leaf"]}
  ]
}`

func TestIsName(t *testing.T) {
	for arg, want := range map[string]bool{
		"diffdeck": true, "rex-tree": true, "a1": true,
		"owner/repo": false, "./local": false, "Diffdeck": false, "-x": false,
		"acme.foo": false, "https://x": false, "": false,
	} {
		if IsName(arg) != want {
			t.Errorf("IsName(%q) = %v", arg, !want)
		}
	}
}

func TestFetchAFileFindAndSearch(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "index.json")
	if err := os.WriteFile(file, []byte(index), 0o644); err != nil {
		t.Fatal(err)
	}
	ix, err := Fetch(context.Background(), file, filepath.Join(dir, "cache.json"))
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := ix.Find("diffdeck"); !ok || p.Source != "sab1tm/rex-diffdeck" {
		t.Fatalf("Find: %+v %v", p, ok)
	}
	if p, _ := ix.Find("jira"); p.Manifest == nil || p.Manifest.Scripts[0].Path != "watch.lua" {
		t.Fatalf("manifest: %+v", p.Manifest)
	}
	if p, _ := ix.Find("leaf"); len(p.Install) != 1 {
		t.Fatalf("install: %+v", p)
	}
	if _, ok := ix.Find("nothing"); ok {
		t.Error("Find found a plugin that is not there")
	}
	names := func(ps []Plugin) string {
		var s []string
		for _, p := range ps {
			s = append(s, p.Name)
		}
		return strings.Join(s, ",")
	}
	for words, want := range map[string]string{
		"":              "diffdeck,jira,leaf",
		"GIT":           "diffdeck",
		"pick herenere": "jira",
		"git jira":      "",
	} {
		if got := names(ix.Search(strings.Fields(words))); got != want {
			t.Errorf("Search(%q) = %q, want %q", words, got, want)
		}
	}
}

func TestFetchKeepsACopyForWhenTheRegistryIsDown(t *testing.T) {
	up := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		w.Write([]byte(index))
	}))
	defer server.Close()
	cache := filepath.Join(t.TempDir(), "cache.json")

	ix, err := Fetch(context.Background(), server.URL, cache)
	if err != nil || len(ix.Plugins) != 3 || !ix.Saved.IsZero() {
		t.Fatalf("fresh: %+v, %v", ix, err)
	}
	up = false
	ix, err = Fetch(context.Background(), server.URL, cache)
	if err != nil || len(ix.Plugins) != 3 || ix.Saved.IsZero() {
		t.Fatalf("from the copy: %+v, %v", ix, err)
	}
	os.Remove(cache)
	if _, err := Fetch(context.Background(), server.URL, cache); err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("with no copy: %v", err)
	}
}

func TestFetchRefusesABadIndex(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"newer format": `{"format": 2, "plugins": []}`,
		"bad name":     `{"format": 1, "plugins": [{"name": "Bad Name", "source": "a/b"}]}`,
		"no source":    `{"format": 1, "plugins": [{"name": "x"}]}`,
		"not JSON":     `<html>`,
	} {
		file := filepath.Join(dir, "index.json")
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Fetch(context.Background(), file, filepath.Join(dir, "cache.json")); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
