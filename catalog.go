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
	var sources []query.Source
	for _, dir := range []string{"predicates", "rules"} {
		if dir == "rules" && path != "" {
			var external []query.Source
			var err error
			if query.IsPackDir(path) {
				_, external, err = query.LoadPack(path)
			} else {
				external, err = query.Load(path)
			}
			if err != nil {
				return nil, err
			}
			sources = append(sources, external...)
			break
		}
		files, err := fs.ReadDir(library, dir)
		if err != nil {
			return nil, err
		}
		for _, entry := range files {
			switch strings.ToLower(filepath.Ext(entry.Name())) {
			case ".yaml", ".yml", ".json":
			default:
				continue
			}
			name := dir + "/" + entry.Name()
			data, err := library.ReadFile(name)
			if err != nil {
				return nil, err
			}
			sources = append(sources, query.Source{Name: name, Data: data})
		}
	}
	plan, err := query.Compile(sources, engine.Registry())
	if err == nil && !validate && len(plan.Rules) == 0 {
		return nil, fmt.Errorf("bundle contains no rules")
	}
	return plan, err
}
