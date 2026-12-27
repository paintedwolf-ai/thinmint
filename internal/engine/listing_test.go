package engine

import (
	"errors"
	"strings"
	"testing"
	"testing/iotest"
)

func TestListingLimits(t *testing.T) {
	const pair = "x\x00a\nb\x00"
	for _, c := range []struct {
		name   string
		input  string
		limits listingLimits
		ok     bool
	}{
		{"empty tree", "", listingLimits{}, true},
		{"all exact", pair, listingLimits{2, 6, 4}, true},
		{"many short", "x\x00y\x00z\x00", listingLimits{2, 6, 4}, false},
		{"total", pair, listingLimits{2, 5, 4}, false},
		{"individual", pair, listingLimits{2, 6, 3}, false},
		{"missing terminator", pair + "z", listingLimits{3, 9, 4}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := c.limits.read(iotest.OneByteReader(strings.NewReader(c.input)))
			if c.ok {
				if err != nil || got != c.input {
					t.Fatalf("listing changed: %q, %v", got, err)
				}
			} else if !errors.Is(err, ErrIncompleteListing) || got != "" {
				t.Fatalf("returned partial listing %q, %v", got, err)
			}
		})
	}
}

func TestListingRefusesBeforeReadingRemainder(t *testing.T) {
	src := strings.NewReader(strings.Repeat("x", 256))
	limits := listingLimits{entries: 10, bytes: 256, record: 32}
	got, err := limits.read(src)
	if got != "" || !errors.Is(err, ErrIncompleteListing) {
		t.Fatalf("accepted overlong entry: %q, %v", got, err)
	}
	if src.Len() < 128 {
		t.Fatalf("read too far into a rejected entry, only %d bytes left", src.Len())
	}
}
