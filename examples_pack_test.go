package main

import (
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestExampleProjectPack(t *testing.T) {
	packDir := filepath.Join("examples", "project-pack")
	info, sources, err := query.LoadPack(packDir)
	if err != nil {
		t.Fatalf("LoadPack(%s): %v", packDir, err)
	}
	if info.Name != "example-project-pack" || info.Vocabulary != query.VocabularyVersion || info.Digest == "" {
		t.Fatalf("unexpected pack info: %+v", info)
	}
	plan, err := query.Compile(sources, engine.Registry())
	if err != nil {
		t.Fatalf("Compile pack: %v", err)
	}
	rep, err := engine.TestRuleExamples(plan, engine.Options{Frameworks: frameworks.Builtin()})
	if err != nil {
		t.Fatalf("TestRuleExamples: %v", err)
	}
	if rep.Total == 0 {
		t.Fatal("expected inline rule examples in project pack")
	}
	for _, f := range rep.Failures {
		t.Errorf("rule %s example %s failed: %+v", f.RuleID, f.Example, f)
	}
	if rep.Passed != rep.Total {
		t.Fatalf("expected %d/%d examples passed, got %d", rep.Total, rep.Total, rep.Passed)
	}
}
