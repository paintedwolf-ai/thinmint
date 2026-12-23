package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv("UNSEEN_RUN") != "" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestExamples(t *testing.T) {
	outs := []string{"check.py"}
	for _, l := range []string{"py", "go"} {
		c := exec.Command(os.Args[0], filepath.Join("example", l), "example-"+l)
		c.Env = append(os.Environ(), "UNSEEN_RUN=1")
		c.Stderr = os.Stderr
		out, err := c.Output()
		if err != nil {
			t.Fatalf("%s: %v\n%s", l, err, out)
		}
		t.Logf("%s", out)
		f := filepath.Join(t.TempDir(), l+".jsonl")
		if err := os.WriteFile(f, out, 0o600); err != nil {
			t.Fatal(err)
		}
		outs = append(outs, f)
	}
	out, err := exec.Command("python3", outs...).CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatal(err)
	}
}
