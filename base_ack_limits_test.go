package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestBaseAcknowledgementLimits(t *testing.T) {
	bin := buildThinmintBinary(t)
	limits := docload.DefaultLimits()
	const ack = "schema: thinmint.ack/v1\nacknowledged: []\n#"
	padded := func(size int) string { return ack + strings.Repeat("x", size-len(ack)) }
	for _, extra := range []int{0, 1} {
		for _, kind := range []string{"file", "bundle", "count"} {
			t.Run(fmt.Sprintf("%s/extra=%d", kind, extra), func(t *testing.T) {
				base := map[string]string{}
				target := "acks"
				switch kind {
				case "file":
					target = "ack.yaml"
					base[target] = padded(limits.MaxFile + extra)
				case "bundle":
					// Leave room in the last module to cross only the bundle limit.
					n := limits.MaxBundle/limits.MaxFile + 1
					size := limits.MaxBundle / n
					for i := range n - 1 {
						base[fmt.Sprintf("acks/%d.yaml", i)] = padded(size)
					}
					base["acks/last.yaml"] = padded(limits.MaxBundle - (n-1)*size + extra)
				case "count":
					for i := range limits.MaxModules + extra {
						base[fmt.Sprintf("acks/%d.yaml", i)] = ack
					}
				}
				working := map[string]string{}
				for path := range base {
					working[path] = ack
				}
				rev := stageFixture(t, base, working)
				if kind == "count" && extra > 0 {
					if err := os.Remove("acks/0.yaml"); err != nil {
						t.Fatal(err)
					}
				}
				files, status, err := engine.ReadBaseModules(rev, target)
				if extra == 0 {
					if err != nil || status != engine.BaseFilePresent || len(files) != len(base) {
						t.Fatalf("exact limit returned %d files, status %v, %v", len(files), status, err)
					}
					for _, f := range files {
						if string(f.Data) != base[f.Name] {
							t.Fatalf("wrong bytes for %s", f.Name)
						}
					}
					return
				}
				if len(files) != 0 || status != engine.BaseFileUnreadable || !errors.Is(err, engine.ErrBaseModuleLimit) {
					t.Fatalf("overflow returned %d files, status %v, %v", len(files), status, err)
				}
				args := []string{"scan", "--format=json", "--acknowledged", target}
				if code, out, stderr := runBinary(t, bin, ".", args...); code != 0 || out == "" {
					t.Fatalf("current scan: %d, %s", code, stderr)
				}
				if code, out, stderr := runBinary(t, bin, ".", append(args, "--changed", rev)...); code != 2 || out != "" || stderr == "" {
					t.Fatalf("base overflow: %d, %d output bytes, %s", code, len(out), stderr)
				}
			})
		}
	}
}
