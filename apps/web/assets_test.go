package webassets

import (
	"errors"
	"io/fs"
	"testing"
)

func TestEmbeddedRoot(t *testing.T) {
	assets := Embedded()
	if assets == nil {
		t.Fatal("Embedded should return the browser-ready source files")
	}
	for _, name := range []string{"index.html", "app/main.js", "app/styles.css", "vendor/preact.js", "vendor/htm.js", "manifest.webmanifest", "sw.js"} {
		data, err := fs.ReadFile(assets, name)
		if err != nil || len(data) == 0 {
			t.Errorf("expected embedded %s; length=%d err=%v", name, len(data), err)
		}
	}
}

func TestRemovedSampleIsNotEmbedded(t *testing.T) {
	if _, err := fs.Stat(Embedded(), "app/transit/fixtures.js"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the removed sample must not be in the production assets, got %v", err)
	}
}
