package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func requireUnsupportedSurfaces(t *testing.T, got []engine.UnsupportedFiles, wantLangs ...string) {
	t.Helper()
	gotMap := map[string]engine.UnsupportedFiles{}
	for _, u := range got {
		if u.Language == "" || u.Reason == "" || u.Files <= 0 {
			t.Errorf("incomplete unsupported surface record: %+v", u)
		}
		gotMap[u.Language] = u
	}
	for _, lang := range wantLangs {
		if _, ok := gotMap[lang]; !ok {
			t.Errorf("missing unsupported surface %q in %+v", lang, got)
		}
	}
	if len(gotMap) != len(wantLangs) {
		t.Errorf("unsupported surfaces = %+v, want exact languages %v", got, wantLangs)
	}
}
