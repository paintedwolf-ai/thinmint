package main

import (
	"embed"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

//go:embed rules predicates
var library embed.FS

var (
	bundledOnce sync.Once
	bundledPlan *query.Plan
	bundledErr  error
)

func compile(path string, validate bool) (*query.Plan, error) {
	if path == "" {
		bundledOnce.Do(func() {
			bundledPlan, bundledErr = compileUncached("")
		})
		if bundledErr != nil {
			return nil, bundledErr
		}
		if !validate && len(bundledPlan.Rules) == 0 {
			return nil, fmt.Errorf("bundle contains no rules")
		}
		return bundledPlan, nil
	}
	plan, err := compileUncached(path)
	if err == nil && !validate && len(plan.Rules) == 0 {
		return nil, fmt.Errorf("bundle contains no rules")
	}
	return plan, err
}

func compileUncached(path string) (*query.Plan, error) {
	var sources []query.Source
	for _, dir := range []string{"predicates", "rules"} {
		if dir == "rules" && path != "" {
			external, err := query.Load(path)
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
	return query.Compile(sources, engine.Registry())
}
