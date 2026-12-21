package query

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

// PackInfo describes a loaded rule pack manifest and its content digest.
type PackInfo struct {
	Name       string   `json:"name"`
	Vocabulary string   `json:"vocabulary"`
	Digest     string   `json:"digest"`
	Modules    []string `json:"modules"`
}

var packManifestNames = []string{"pack.yaml", "pack.yml", "pack.json"}

// IsPackDir reports whether path is a directory containing a pack manifest
// (including a symlinked manifest, so LoadPack fails closed rather than falling
// back to directory glob loading).
func IsPackDir(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return false
	}
	for _, name := range packManifestNames {
		if _, err := os.Lstat(filepath.Join(path, name)); err == nil {
			return true
		}
	}
	return false
}

// LoadPack loads a rule pack directory containing a pack.yaml (or pack.yml /
// pack.json) manifest and only its declared rule/predicate modules. Packs are
// loaded only from explicit operator-supplied paths, never auto-loaded from a
// scanned checkout.
func LoadPack(dir string) (PackInfo, []Source, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return PackInfo{}, nil, err
	}
	if !info.IsDir() {
		return PackInfo{}, nil, fmt.Errorf("%s: rule pack must be a directory", dir)
	}
	manifestPath := ""
	for _, name := range packManifestNames {
		candidate := filepath.Join(dir, name)
		if st, err := os.Lstat(candidate); err == nil {
			if st.Mode()&os.ModeSymlink != 0 {
				return PackInfo{}, nil, fmt.Errorf("symlink in rule pack manifest: %s", name)
			}
			if st.Mode().IsRegular() {
				manifestPath = candidate
				break
			}
		}
	}
	if manifestPath == "" {
		return PackInfo{}, nil, fmt.Errorf("%s: missing pack.yaml manifest", dir)
	}
	manifestSources, err := docload.Load(manifestPath)
	if err != nil {
		return PackInfo{}, nil, err
	}
	doc, err := Decode(Source{Name: manifestSources[0].Name, Data: manifestSources[0].Data})
	if err != nil {
		return PackInfo{}, nil, err
	}
	if !doc.IsObject() {
		return PackInfo{}, nil, doc.Errorf("pack manifest must be a mapping")
	}
	schemaDoc, ok := doc.Field("schema")
	if !ok {
		return PackInfo{}, nil, doc.Errorf("missing schema")
	}
	schema, ok := schemaDoc.Text()
	if !ok || schema != PackSchemaVersion {
		return PackInfo{}, nil, schemaDoc.Errorf("expected schema %s", PackSchemaVersion)
	}
	nameDoc, ok := doc.Field("name")
	if !ok {
		return PackInfo{}, nil, doc.Errorf("missing name")
	}
	packName, ok := nameDoc.Text()
	if !ok || strings.TrimSpace(packName) == "" {
		return PackInfo{}, nil, nameDoc.Errorf("name must be non-empty text")
	}
	vocabDoc, ok := doc.Field("vocabulary")
	if !ok {
		return PackInfo{}, nil, doc.Errorf("missing vocabulary")
	}
	vocab, ok := vocabDoc.Text()
	if !ok || vocab != VocabularyVersion {
		return PackInfo{}, nil, vocabDoc.Errorf("pack %q requires vocabulary %q, but thinmint offers %q", packName, vocab, VocabularyVersion)
	}
	modsDoc, ok := doc.Field("modules")
	if !ok || !modsDoc.IsList() || len(modsDoc.Items()) == 0 {
		return PackInfo{}, nil, doc.Errorf("missing non-empty modules list")
	}
	for _, k := range doc.Keys() {
		if !slices.Contains([]string{"schema", "name", "vocabulary", "modules"}, k) {
			v, _ := doc.Field(k)
			return PackInfo{}, nil, v.Errorf("unknown field %q", k)
		}
	}

	h := sha256.New()
	var sources []Source
	var modNames []string
	seen := map[string]bool{}
	for _, item := range modsDoc.Items() {
		rel, ok := item.Text()
		if !ok || rel == "" || filepath.IsAbs(rel) || strings.Contains(rel, "..") {
			return PackInfo{}, nil, item.Errorf("module path must be a relative path inside the pack")
		}
		if seen[rel] {
			return PackInfo{}, nil, item.Errorf("duplicate module %q", rel)
		}
		seen[rel] = true
		modPath := filepath.Join(dir, filepath.FromSlash(rel))
		st, err := os.Lstat(modPath)
		if err != nil {
			return PackInfo{}, nil, err
		}
		if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			return PackInfo{}, nil, item.Errorf("module %q must be a regular file inside the pack", rel)
		}
		loaded, err := docload.Load(modPath)
		if err != nil {
			return PackInfo{}, nil, err
		}
		for _, s := range loaded {
			src := Source{Name: packName + "/" + rel, Data: s.Data}
			fmt.Fprintf(h, "%d:%s%d:%s", len(src.Name), src.Name, len(src.Data), src.Data)
			sources = append(sources, src)
		}
		modNames = append(modNames, rel)
	}
	return PackInfo{
		Name:       packName,
		Vocabulary: vocab,
		Digest:     fmt.Sprintf("%x", h.Sum(nil))[:24],
		Modules:    modNames,
	}, sources, nil
}
