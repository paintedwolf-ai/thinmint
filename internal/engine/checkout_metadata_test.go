package engine

import (
	"errors"
	"testing"
)

func TestBaseModuleMetadata(t *testing.T) {
	const prefix = "100644 blob 1234567890abcdef1234567890abcdef12345678 "
	const path = "\tack.yaml\x00"
	for _, c := range []struct {
		size    string
		valid   bool
		refused bool
	}{
		{"12", true, false},
		{"13", false, true},
		{"18446744073709551615", false, true},
		{"BAD", false, false},
		{"-", false, false},
	} {
		entries, err := parseTreeEntries(prefix + c.size + path)
		if err != nil || len(entries) != 1 {
			t.Fatalf("lost entry with size %q: %v", c.size, err)
		}
		n, err := entries[0].moduleSize(12)
		if (err == nil) != c.valid || c.valid && n != 12 || errors.Is(err, ErrBaseModuleLimit) != c.refused {
			t.Fatalf("size %q yielded %d, %v", c.size, n, err)
		}
	}
	for _, broken := range []string{prefix + path, "100644 tree abc 12" + path, prefix + "12\x00"} {
		entries, err := parseTreeEntries(prefix + "12" + path + broken)
		if err == nil || len(entries) != 0 || errors.Is(err, ErrBaseModuleLimit) {
			t.Fatalf("returned a partial tree: %v, %v", entries, err)
		}
	}
}
