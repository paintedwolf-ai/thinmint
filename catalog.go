package main

import (
	"embed"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

//go:embed rules predicates
var library embed.FS

func compile(path string, validate bool) (*query.Plan, error) {
	return compileFrom(library, path, validate)
}

func compileFrom(bundled fs.FS, path string, validate bool) (*query.Plan, error) {
	var sources []query.Source
	var pack *query.Pack
	for _, dir := range []string{"predicates", "rules"} {
		if dir == "rules" && path != "" {
			external, selected, err := query.Load(path)
			if err != nil {
				return nil, err
			}
			pack = selected
			sources = append(sources, external...)
			break
		}
		files, err := fs.ReadDir(bundled, dir)
		if err != nil {
			return nil, err
		}
		for _, entry := range files {
			if entry.IsDir() {
				return nil, fmt.Errorf("bundled %s contains unsupported nested directory %q", dir, entry.Name())
			}
			switch strings.ToLower(filepath.Ext(entry.Name())) {
			case ".yaml", ".yml", ".json":
			default:
				continue
			}
			name := dir + "/" + entry.Name()
			data, err := fs.ReadFile(bundled, name)
			if err != nil {
				return nil, err
			}
			sources = append(sources, query.Source{Name: name, Data: data, Bundled: true})
		}
	}
	plan, err := query.Compile(sources, engine.Registry())
	if err != nil {
		return nil, err
	}
	if !validate && len(plan.Rules) == 0 {
		return nil, fmt.Errorf("bundle contains no rules")
	}
	plan.Pack = pack
	return plan, nil
}
