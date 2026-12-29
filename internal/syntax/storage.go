package syntax

import (
	"errors"
	"fmt"
	"sync"

	ts "github.com/odvcencio/gotreesitter"
)

// Storage counts requests for tree arrays, interned attributes, source and support
// copies across a scan. Temporary parser work has a separate per-file limit.
type Storage struct {
	mu          sync.Mutex
	limit, used uint64
	arrayLimit  uintptr
}

const StorageLimit = 512 << 20

var ErrStorageLimit = errors.New("indexing stopped: scan syntax and source storage limit exceeded")

func NewStorage(limit uint64) *Storage { return &Storage{limit: limit, arrayLimit: arrayLimit} }

func (s *Storage) SetArrayLimit(bytes uintptr) {
	s.mu.Lock()
	s.arrayLimit = bytes
	s.mu.Unlock()
}

func (s *Storage) perFileLimit() uintptr {
	if s == nil {
		return arrayLimit
	}
	s.mu.Lock()
	limit := s.arrayLimit
	s.mu.Unlock()
	if limit == 0 {
		return arrayLimit
	}
	return limit
}

// Reserve charges each new allocation once. Reused trees need no new storage.
func (s *Storage) Reserve(bytes uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if bytes > s.limit-s.used {
		return fmt.Errorf("%w (limit %d bytes)", ErrStorageLimit, s.limit)
	}
	s.used += bytes
	return nil
}

// Refused distinguishes a scan-wide refusal or interrupted parse from an unreadable source file.
func Refused(err error) bool {
	return errors.Is(err, ErrStorageLimit) || errors.Is(err, ts.ErrParseStoppedEarly)
}
