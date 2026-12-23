package conformance_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

)

func TestZZProfile(t *testing.T) {
	exe, _ := os.Executable()
	cliqueOf := func(n int) map[string]string {
		return golang("import \"testing\"\n\n" + clique(n, "func f%d(t *testing.T, n int) {\n", "\tif n > %d { f%d(t, n-1) }\n") + "func TestClique(t *testing.T) { f0(t, 9) }\n")
	}
	flat := func(n int) map[string]string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "    if a.f%d():\n        assert a.g%d() == %d\n", i, i, i)
		}
		return python("def test_total(a):\n" + b.String())
	}
	guarded := func(n int) map[string]string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "        a%d = make(%d)\n        a%d.size = 1\n        assert a%d.b\n", i, i, i, i)
		}
		return python("def test_total():\n    try:\n" + b.String() + "    finally:\n        clean()\n")
	}
	early := func(n int) map[string]string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "\ta%d, err := open(%d)\n\tif err != nil {\n\t\tt.Fatal(err)\n\t}\n\tdefer a%d.Close()\n", i, i, i)
		}
		return golang("import \"testing\"\n\nfunc TestA(t *testing.T) {\n" + b.String() + "}\n")
	}
	profiled := map[string]bool{"early200": true, "go9": true}
	for _, one := range []struct {
		name  string
		files map[string]string
	}{{"go4", cliqueOf(4)}, {"go5", cliqueOf(5)}, {"go6", cliqueOf(6)}, {"flat100", flat(100)}, {"flat200", flat(200)}, {"flat400", flat(400)}, {"try50", guarded(50)}, {"try100", guarded(100)}, {"try200", guarded(200)}, {"go9", cliqueOf(9)}, {"early50", early(50)}, {"early100", early(100)}, {"early200", early(200)}} {
		dir := t.TempDir()
		cpu, _ := os.Create(filepath.Join(dir, "cpu"))
		runtime.MemProfileRate = 64 << 10
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if profiled[one.name] {
			pprof.StartCPUProfile(cpu)
		}
		start := time.Now()
		x := lowered(t, one.files)
		took := time.Since(start)
		pprof.StopCPUProfile()
		runtime.ReadMemStats(&after)
		cpu.Close()
		t.Errorf("ZZ %s: %v, %d MiB, paths %d values %d ops %d", one.name, took.Round(time.Millisecond), (after.TotalAlloc-before.TotalAlloc)>>20, len(x.Paths), len(x.Values), len(x.Operations))
		if !profiled[one.name] {
			continue
		}
		mem, _ := os.Create(filepath.Join(dir, "mem"))
		runtime.GC()
		pprof.Lookup("allocs").WriteTo(mem, 0)
		mem.Close()
		for _, args := range [][]string{{"-top", "-nodecount=25", filepath.Join(dir, "cpu")}, {"-top", "-cum", "-nodecount=70", filepath.Join(dir, "cpu")}, {"-top", "-sample_index=alloc_space", "-nodecount=30", filepath.Join(dir, "mem")}} {
			cmd := exec.Command("go", append([]string{"tool", "pprof"}, append(args[:len(args)-1], exe, args[len(args)-1])...)...)
			out, err := cmd.CombinedOutput()
			for _, l := range strings.Split(string(out), "\n") {
				t.Logf("ZZP %s", l)
			}
			if err != nil {
				t.Log(err)
			}
		}
	}
}
