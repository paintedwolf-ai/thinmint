package graph

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

//go:embed ts_bindings.js
var tsBridge string

type tsCall struct{ start, end int }

type tsInput struct {
	Lang   string `json:"lang"`
	Source string `json:"source"`
}

func externalTool(tool string) (string, error) {
	if !filepath.IsAbs(tool) {
		return "", errors.New("expected an absolute tool path")
	}
	real, err := filepath.EvalSymlinks(tool)
	if err != nil {
		return "", err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	cwd, err = filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(cwd, real)
	if err != nil || !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("tool must be outside the scanned checkout")
	}
	fi, err := os.Stat(real)
	if err != nil || !fi.Mode().IsRegular() {
		return "", errors.New("tool must be a regular file")
	}
	return real, nil
}

type cappedOutput struct{ data bytes.Buffer }

func (b *cappedOutput) Write(data []byte) (int, error) {
	if len(data)+b.data.Len() > 8<<20 {
		return 0, errors.New("TypeScript binding output limit")
	}
	return b.data.Write(data)
}

// BindTypeScript runs only after Add is complete and before Lowerer freezes
// the index. Never discover compilers or load configuration from the target.
func (idx *Index) BindTypeScript() error {
	if idx.TypeScript == "" {
		return nil
	}
	if idx.tsOverflow {
		return errors.New("TypeScript binding input exceeds 64 MiB")
	}
	compiler, err := externalTool(idx.TypeScript)
	if err != nil {
		return fmt.Errorf("TypeScript compiler: %w", err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		return err
	}
	node, err = externalTool(node)
	if err != nil {
		return fmt.Errorf("Node: %w", err)
	}
	dir, err := os.MkdirTemp("", "thinmint-bindings-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	var names []string
	for path, m := range idx.files {
		if m.tsSource != "" {
			names = append(names, path)
		}
	}
	sort.Strings(names)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	for i := 0; i < len(names); {
		first := i
		batch := []tsInput{}
		for size := 0; i < len(names) && size < 4<<20; i++ {
			path := names[i]
			m := idx.files[path]
			batch = append(batch, tsInput{Language(path), m.tsSource})
			size += len(m.tsSource)
			m.tsSource = ""
			idx.files[path] = m
		}
		data, err := json.Marshal(batch)
		if err != nil {
			return err
		}
		out := &cappedOutput{}
		cmd := exec.CommandContext(ctx, node, "--max-old-space-size=512", "--no-addons", "-e", tsBridge, compiler)
		cmd.Dir = dir
		cmd.Env = []string{}
		cmd.Stdin = bytes.NewReader(data)
		cmd.Stdout = out
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("isolated TypeScript binding pass failed: %w", err)
		}
		var results [][][]json.RawMessage
		if json.Unmarshal(out.data.Bytes(), &results) != nil || len(results) != len(batch) {
			return errors.New("invalid TypeScript result")
		}
		for j, calls := range results {
			path := names[first+j]
			m := idx.files[path]
			m.tsTargets = map[tsCall]string{}
			for _, pair := range calls {
				var site tsCall
				var ref string
				if len(pair) != 3 || json.Unmarshal(pair[0], &site.start) != nil || json.Unmarshal(pair[1], &site.end) != nil || json.Unmarshal(pair[2], &ref) != nil || site.start < 0 || site.end <= site.start || site.end > len(batch[j].Source) || ref == "" || m.tsTargets[site] != "" {
					return errors.New("invalid TypeScript binding")
				}
				m.tsTargets[site] = ref
			}
			idx.files[path] = m
		}
	}
	return nil
}
