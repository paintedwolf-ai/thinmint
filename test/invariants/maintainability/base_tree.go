// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0
//
// Ported from paintedwolf-code revision 945d18e78ac0dd24ef59f8f4ca5d01b345c9735b.

package maintainability

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

type baseTreeEntry struct {
	path string
	oid  string
}

// openBaseTree reads a committed git tree via ls-tree + cat-file --batch so
// tracked regular files are measured with exact raw blob bytes, independent of
// gitattributes such as export-ignore or export-subst. Symlinks and non-regular
// entries are skipped.
func openBaseTree(root, base string) (*workingTree, error) {
	lsRaw, err := testgit.Command(root, "ls-tree", "-r", "-z", base).Output()
	if err != nil {
		return nil, fmt.Errorf("list budget base %q: %w", base, err)
	}
	entries, err := parseLSTreeRegular(lsRaw)
	if err != nil {
		return nil, fmt.Errorf("parse budget base %q: %w", base, err)
	}
	tree := &workingTree{
		root:   root,
		paths:  make([]string, 0, len(entries)),
		bodies: make(map[string][]byte, len(entries)),
	}
	if len(entries) == 0 {
		return tree, nil
	}
	var stdin bytes.Buffer
	for _, e := range entries {
		stdin.WriteString(e.oid)
		stdin.WriteByte('\n')
	}
	cmd := testgit.Command(root, "cat-file", "--batch")
	cmd.Stdin = &stdin
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("cat-file stdout pipe for %q: %w", base, err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start cat-file for %q: %w", base, err)
	}
	bodies, readErr := readBatchBlobs(stdout, entries)
	if readErr != nil {
		_ = stdout.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		return nil, fmt.Errorf("read budget base %q blobs: %w", base, readErr)
	}
	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("cat-file for %q failed (%s): %w", base, strings.TrimSpace(stderr.String()), err)
	}
	for _, e := range entries {
		tree.paths = append(tree.paths, e.path)
	}
	tree.bodies = bodies
	slices.Sort(tree.paths)
	return tree, nil
}

func parseLSTreeRegular(raw []byte) ([]baseTreeEntry, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if raw[len(raw)-1] != 0 {
		return nil, fmt.Errorf("unterminated ls-tree -z output")
	}
	var out []baseTreeEntry
	for _, rec := range bytes.Split(raw[:len(raw)-1], []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		tab := bytes.IndexByte(rec, '\t')
		if tab <= 0 || tab+1 >= len(rec) {
			return nil, fmt.Errorf("malformed ls-tree record %q", string(rec))
		}
		meta := strings.Fields(string(rec[:tab]))
		if len(meta) != 3 {
			return nil, fmt.Errorf("malformed ls-tree metadata %q", string(rec[:tab]))
		}
		mode, typ, oid := meta[0], meta[1], meta[2]
		if typ != "blob" || (mode != "100644" && mode != "100755") {
			continue
		}
		out = append(out, baseTreeEntry{path: string(rec[tab+1:]), oid: oid})
	}
	return out, nil
}

func readBatchBlobs(r io.Reader, entries []baseTreeEntry) (map[string][]byte, error) {
	br := bufio.NewReader(r)
	bodies := make(map[string][]byte, len(entries))
	for _, e := range entries {
		header, err := br.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("header for %s (%s): %w", e.path, e.oid, err)
		}
		fields := strings.Fields(header)
		if len(fields) != 3 || fields[0] != e.oid || fields[1] != "blob" {
			return nil, fmt.Errorf("unexpected cat-file header for %s: %q", e.path, strings.TrimRight(header, "\r\n"))
		}
		size, err := strconv.ParseInt(fields[2], 10, 64)
		if err != nil || size < 0 {
			return nil, fmt.Errorf("invalid blob size for %s: %q", e.path, fields[2])
		}
		body := make([]byte, size)
		if _, err := io.ReadFull(br, body); err != nil {
			return nil, fmt.Errorf("short blob read for %s (%d bytes): %w", e.path, size, err)
		}
		delim, err := br.ReadByte()
		if err != nil || delim != '\n' {
			return nil, fmt.Errorf("missing blob terminator for %s: byte=%q err=%v", e.path, delim, err)
		}
		bodies[e.path] = body
	}
	if extra, err := br.ReadByte(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("unexpected trailing byte %q after batch (err=%v)", extra, err)
	}
	return bodies, nil
}
