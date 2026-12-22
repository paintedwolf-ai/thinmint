package query

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path"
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

// findPackManifests returns every pack manifest entry (pack.yaml, pack.yml,
// pack.json) present in dir via Lstat in canonical order.
func findPackManifests(dir string) ([]string, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, fmt.Errorf("%s: rule pack must be a non-symlink directory", dir)
	}
	var found []string
	for _, name := range packManifestNames {
		candidate := filepath.Join(dir, name)
		if _, err := os.Lstat(candidate); err == nil {
			found = append(found, candidate)
		}
	}
	return found, nil
}

// IsPackDir reports whether p is a directory containing one or more pack
// manifests (including symlinked or conflicting manifests, so LoadPack fails
// closed rather than falling back to directory glob loading).
func IsPackDir(p string) bool {
	found, err := findPackManifests(p)
	return err == nil && len(found) > 0
}

// LoadPack loads a rule pack directory using docload.DefaultLimits.
// Packs are loaded only from explicit operator-supplied paths, never
// auto-loaded from a scanned checkout.
func LoadPack(dir string) (PackInfo, []Source, error) {
	return LoadPackWithLimits(dir, docload.DefaultLimits())
}

// LoadPackWithLimits loads a rule pack directory containing a single pack.yaml
// (or pack.yml / pack.json) manifest and only its declared rule/predicate
// modules, enforcing docload.Limits cumulatively across the entire pack and
// rejecting symlinks on every path component.
func LoadPackWithLimits(dir string, lim docload.Limits) (PackInfo, []Source, error) {
	found, err := findPackManifests(dir)
	if err != nil {
		return PackInfo{}, nil, err
	}
	if len(found) == 0 {
		return PackInfo{}, nil, fmt.Errorf("%s: missing pack.yaml manifest", dir)
	}
	if len(found) > 1 {
		return PackInfo{}, nil, fmt.Errorf("%s: conflicting pack manifests: %s", dir, strings.Join(found, ", "))
	}
	manifestPath := found[0]
	st, err := os.Lstat(manifestPath)
	if err != nil {
		return PackInfo{}, nil, err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return PackInfo{}, nil, fmt.Errorf("symlink in rule pack manifest: %s", filepath.Base(manifestPath))
	}
	if !st.Mode().IsRegular() {
		return PackInfo{}, nil, fmt.Errorf("%s: rule pack manifest must be a regular file", manifestPath)
	}
	manifestSources, err := docload.LoadWithLimits(manifestPath, lim)
	if err != nil {
		return PackInfo{}, nil, err
	}
	doc, err := docload.DecodeWithLimits(manifestSources[0], lim)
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
	if len(modsDoc.Items()) > lim.MaxModules {
		return PackInfo{}, nil, modsDoc.Errorf("pack declares %d modules, exceeding limit of %d", len(modsDoc.Items()), lim.MaxModules)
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
	totalBytes := 0
	for _, item := range modsDoc.Items() {
		rawRel, ok := item.Text()
		if !ok || rawRel == "" || strings.Contains(rawRel, "\\") || filepath.IsAbs(rawRel) || strings.HasPrefix(rawRel, "/") {
			return PackInfo{}, nil, item.Errorf("module path must be a relative slash-separated path inside the pack")
		}
		canon := path.Clean(rawRel)
		if canon == "." || canon == ".." || strings.HasPrefix(canon, "../") || hasParentPathComponent(rawRel) {
			return PackInfo{}, nil, item.Errorf("module path %q escapes pack directory", rawRel)
		}
		if seen[canon] {
			return PackInfo{}, nil, item.Errorf("duplicate module %q", canon)
		}
		seen[canon] = true
		if err := rejectSymlinkComponents(dir, canon); err != nil {
			return PackInfo{}, nil, item.Errorf("%v", err)
		}
		remaining := lim.MaxBundle - totalBytes
		if remaining <= 0 {
			return PackInfo{}, nil, item.Errorf("pack exceeds bundle size limit of %d bytes", lim.MaxBundle)
		}
		modLim := lim
		modLim.MaxBundle = remaining
		if modLim.MaxFile > remaining {
			modLim.MaxFile = remaining
		}
		modPath := filepath.Join(dir, filepath.FromSlash(canon))
		loaded, err := docload.LoadWithLimits(modPath, modLim)
		if err != nil {
			return PackInfo{}, nil, err
		}
		for _, s := range loaded {
			totalBytes += len(s.Data)
			if totalBytes > lim.MaxBundle {
				return PackInfo{}, nil, item.Errorf("pack exceeds bundle size limit of %d bytes", lim.MaxBundle)
			}
			src := Source{Name: packName + "/" + canon, Data: s.Data}
			fmt.Fprintf(h, "%d:%s%d:%s", len(src.Name), src.Name, len(src.Data), src.Data)
			sources = append(sources, src)
		}
		modNames = append(modNames, canon)
	}
	return PackInfo{
		Name:       packName,
		Vocabulary: vocab,
		Digest:     fmt.Sprintf("%x", h.Sum(nil))[:24],
		Modules:    modNames,
	}, sources, nil
}

// rejectSymlinkComponents verifies that every directory component and the final
// regular file of canon under root is non-symlink.
func rejectSymlinkComponents(root, canon string) error {
	parts := strings.Split(canon, "/")
	cur := root
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		st, err := os.Lstat(cur)
		if err != nil {
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink component in rule pack path: %s", canon)
		}
		if i < len(parts)-1 && !st.IsDir() {
			return fmt.Errorf("non-directory component in rule pack path: %s", canon)
		}
		if i == len(parts)-1 && !st.Mode().IsRegular() {
			return fmt.Errorf("module %q must be a regular file inside the pack", canon)
		}
	}
	return nil
}

func hasParentPathComponent(raw string) bool {
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return true
		}
	}
	return false
}
