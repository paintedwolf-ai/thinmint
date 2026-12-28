package cliinterface

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

func readRepoCLIDocs(r *invariants.Run) map[string]string {
	docs := map[string]string{}
	root := r.Corpus.Root()
	raw, err := os.ReadFile(filepath.Join(root, "README.md"))
	r.Must(err)
	docs["README.md"] = string(raw)

	entries, err := os.ReadDir(filepath.Join(root, "docs"))
	r.Must(err)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") || e.Name() == "operators.md" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(root, "docs", e.Name()))
		r.Must(err)
		docs[filepath.ToSlash(filepath.Join("docs", e.Name()))] = string(raw)
	}
	return docs
}
