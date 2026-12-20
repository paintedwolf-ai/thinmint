package query

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// PackInfo describes a loaded rule pack and its declared vocabulary version.
type PackInfo struct {
	Name       string   `json:"name"`
	Vocabulary string   `json:"vocabulary"`
	Digest     string   `json:"digest"`
	Modules    []string `json:"modules"`
}

// LoadPack loads a rule pack directory containing a pack.yaml (or pack.json)
// manifest and its declared rule/predicate modules. Packs are loaded only from
// explicit operator-supplied paths, never auto-loaded from a scanned checkout.
func LoadPack(dir string) (PackInfo, []Source, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return PackInfo{}, nil, err
	}
	if !info.IsDir() {
		return PackInfo{}, nil, fmt.Errorf("%s: rule pack must be a directory", dir)
	}
	manifestPath := ""
	for _, name := range []string{"pack.yaml", "pack.yml", "pack.json"} {
		candidate := filepath.Join(dir, name)
		if st, err := os.Lstat(candidate); err == nil && st.Mode().IsRegular() {
			manifestPath = candidate
			break
		}
	}
	if manifestPath == "" {
		return PackInfo{}, nil, fmt.Errorf("%s: missing pack.yaml manifest", dir)
	}
	manifestSources, err := Load(manifestPath)
	if err != nil {
		return PackInfo{}, nil, err
	}
	doc, err := Decode(manifestSources[0])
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
		loaded, err := Load(modPath)
		if err != nil {
			return PackInfo{}, nil, err
		}
		for _, s := range loaded {
			s.Name = packName + "/" + rel
			fmt.Fprintf(h, "%d:%s%d:%s", len(s.Name), s.Name, len(s.Data), s.Data)
			sources = append(sources, s)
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

func suggestName(target string, candidates map[string][]string) string {
	best := ""
	bestDist := 3
	for name := range candidates {
		d := editDistance(target, name)
		if d < bestDist || (d == bestDist && best != "" && name < best) {
			bestDist = d
			best = name
		}
	}
	if bestDist <= 2 {
		return best
	}
	return ""
}

func editDistance(a, b string) int {
	if a == b {
		return 0
	}
	la, lb := len(a), len(b)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}
	prev := make([]int, lb+1)
	curr := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		curr[0] = i
		for j := 1; j <= lb; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			curr[j] = min(prev[j]+1, min(curr[j-1]+1, prev[j-1]+cost))
		}
		prev, curr = curr, prev
	}
	return prev[lb]
}
