package query

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

const PackSchemaVersion = "thinmint.pack/v1"

// Pack identifies an explicitly selected rule pack in a run record. The digest
// covers module paths and contents, not where the pack is stored.
type Pack struct {
	Name       string   `json:"name"`
	Vocabulary string   `json:"vocabulary"`
	Digest     string   `json:"digest"`
	Modules    []string `json:"modules"`
}

// Load reads only the modules at an operator-supplied path. A directory with a
// pack manifest contributes the modules it declares. Any other file or
// directory is an ordinary bundle and has no Pack.
func Load(path string) ([]Source, *Pack, error) {
	manifests, err := packManifests(path)
	if err != nil {
		return nil, nil, err
	}
	if len(manifests) > 1 {
		return nil, nil, fmt.Errorf("conflicting pack manifests: %s", strings.Join(manifests, ", "))
	}
	if len(manifests) == 1 {
		return loadPack(path, manifests[0])
	}
	sources, err := LoadModules(path)
	return sources, nil, err
}

// packManifests uses Lstat so that a linked manifest is found and refused
// rather than treated as an ordinary bundle.
func packManifests(dir string) ([]string, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, nil
	}
	var found []string
	for _, name := range []string{"pack.yaml", "pack.json"} {
		manifest := filepath.Join(dir, name)
		if _, err := os.Lstat(manifest); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		found = append(found, manifest)
	}
	return found, nil
}

func loadPack(dir, manifest string) (sources []Source, pack *Pack, err error) {
	lim := docload.DefaultLimits()
	doc, err := docload.LoadFile(manifest, lim)
	if err != nil {
		return nil, nil, err
	}
	err = located(func() {
		root := (&reader{Source: Source{Name: doc.Name, Data: doc.Data}}).parse()
		root.keys("schema name vocabulary modules")
		if schema := root.get("schema"); schema.str() != PackSchemaVersion {
			schema.fail("expected schema %s, got %s", PackSchemaVersion, schema.str())
		}
		pack = &Pack{Name: root.get("name").str(), Vocabulary: root.get("vocabulary").str()}
		if pack.Vocabulary != VocabularyVersion {
			root.get("vocabulary").fail("pack %q needs vocabulary %s, but this thinmint offers %s", pack.Name, pack.Vocabulary, VocabularyVersion)
		}
		modules := root.get("modules").items()
		if len(modules) > lim.MaxModules {
			root.get("modules").fail("pack declares %d modules, more than %d", len(modules), lim.MaxModules)
		}
		digest := sha256.New()
		for _, module := range modules {
			rel := module.str()
			if slices.Contains(pack.Modules, rel) {
				module.fail("duplicate module %q", rel)
			}
			loaded, err := packModule(dir, rel, lim)
			if err != nil {
				module.fail("module %q: %v", rel, err)
			}
			lim.MaxBundle -= len(loaded.Data)
			fmt.Fprintf(digest, "%d:%s%d:%s", len(rel), rel, len(loaded.Data), loaded.Data)
			pack.Modules = append(pack.Modules, rel)
			sources = append(sources, loaded)
		}
		pack.Digest = fmt.Sprintf("%x", digest.Sum(nil))
	})
	if err != nil {
		return nil, nil, err
	}
	return sources, pack, nil
}

// packModule reads one regular file inside the pack. Requiring a clean relative
// path gives each module a single spelling and leaves no parent traversal.
func packModule(dir, rel string, lim docload.Limits) (Source, error) {
	if !fs.ValidPath(rel) || rel == "." || strings.Contains(rel, `\`) {
		return Source{}, fmt.Errorf("want a clean slash-separated path inside the pack")
	}
	path := dir
	parts := strings.Split(rel, "/")
	for _, part := range parts[:len(parts)-1] {
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if err != nil {
			return Source{}, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return Source{}, fmt.Errorf("%s is a symlink", path)
		}
	}
	loaded, err := docload.LoadFile(filepath.Join(dir, rel), lim)
	if err != nil {
		return Source{}, err
	}
	return Source{Name: loaded.Name, Data: loaded.Data}, nil
}
