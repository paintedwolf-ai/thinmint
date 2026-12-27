package engine

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

// ErrIncompleteListing invalidates even an optional comparison. A prefix
// cannot establish that a file was absent.
var ErrIncompleteListing = errors.New("incomplete Git listing")

type listingLimits struct{ entries, bytes, record int }

func (l listingLimits) read(src io.Reader) (string, error) {
	in := bufio.NewReaderSize(src, l.record)
	var list strings.Builder
	for n := 1; ; n++ {
		row, err := in.ReadSlice(0)
		switch {
		case err == io.EOF && len(row) == 0:
			return list.String(), nil
		case err == bufio.ErrBufferFull || len(row) > l.record:
			return "", fmt.Errorf("%w: entry %d exceeds %d bytes", ErrIncompleteListing, n, l.record)
		case err != nil:
			return "", fmt.Errorf("%w: reading entry %d: %w", ErrIncompleteListing, n, err)
		case n > l.entries:
			return "", fmt.Errorf("%w: %d entries exceed limit %d", ErrIncompleteListing, n, l.entries)
		case len(row) > l.bytes-list.Len():
			return "", fmt.Errorf("%w: %d bytes exceed limit %d", ErrIncompleteListing, list.Len()+len(row), l.bytes)
		}
		list.Write(row)
	}
}

func (l listingLimits) output(cmd *exec.Cmd) (string, error) {
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	var stderr diagnosticPrefix
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return "", err
	}
	list, err := l.read(stdout)
	if err != nil {
		stdout.Close()
		cmd.Process.Kill()
	}
	wait := cmd.Wait()
	if err != nil {
		return "", err
	}
	if wait != nil {
		if exit, ok := wait.(*exec.ExitError); ok {
			exit.Stderr = stderr
		}
		return "", wait
	}
	return list, nil
}

// Keep draining even after the diagnostic prefix is full.
type diagnosticPrefix []byte

func (d *diagnosticPrefix) Write(p []byte) (int, error) {
	*d = append(*d, p[:min(len(p), 4096-len(*d))]...)
	return len(p), nil
}
