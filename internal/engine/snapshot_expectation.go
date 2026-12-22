package engine

import (
	"path"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func expectedSnapshotPath(testPath string) string {
	if testPath == "" {
		return ""
	}
	clean := path.Clean(strings.ReplaceAll(testPath, "\\", "/"))
	dir := path.Dir(clean)
	base := path.Base(clean)
	if base == "" || base == "." || base == "/" {
		return ""
	}
	if dir == "." {
		return path.Join("__snapshots__", base+".snap")
	}
	return path.Join(dir, "__snapshots__", base+".snap")
}

func trackedSnapshotExpectation(tracked map[string]bool, c *graph.Check) query.Truth {
	if c == nil || c.Variant != "snapshot" {
		return query.False
	}
	if tracked == nil {
		return query.Unknown
	}
	snapPath := expectedSnapshotPath(c.Path)
	if snapPath == "" {
		return query.Unknown
	}
	if tracked[snapPath] {
		return query.True
	}
	return query.False
}

func snapshotFileChanged(old, current *snapshot, testPath string) bool {
	if old == nil || current == nil {
		return false
	}
	snapPath := expectedSnapshotPath(testPath)
	if snapPath == "" || !old.tracked[snapPath] || !current.tracked[snapPath] {
		return false
	}
	return old.oids[snapPath] != current.oids[snapPath]
}

func snapshotExpectationRewritten(old, current *snapshot, t *graph.Test) bool {
	if old == nil || current == nil || t == nil || len(t.Checks) == 0 {
		return false
	}
	hasSnap := false
	for _, c := range t.Checks {
		if t.IsIdle(c) || c.Kind == "inert" {
			continue
		}
		if c.Variant != "snapshot" {
			return false
		}
		hasSnap = true
	}
	if !hasSnap {
		return false
	}
	snapPath := expectedSnapshotPath(t.Path)
	if snapPath == "" || !old.tracked[snapPath] || !current.tracked[snapPath] {
		return false
	}
	return old.oids[snapPath] != current.oids[snapPath]
}
