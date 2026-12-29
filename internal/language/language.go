// Package language defines the supported language surfaces and their file extensions.
package language

import (
	"path"
	"strings"
)

// Surface is one language as the front end reads it.
type Surface struct {
	Name        string
	DisplayName string
	Extensions  []string
}

var surfaces = []*Surface{
	{Name: "go", DisplayName: "Go", Extensions: []string{".go"}},
	{Name: "js", DisplayName: "JavaScript", Extensions: []string{".js", ".jsx", ".mjs", ".cjs"}},
	{Name: "py", DisplayName: "Python", Extensions: []string{".py"}},
	{Name: "rs", DisplayName: "Rust", Extensions: []string{".rs"}},
	{Name: "ts", DisplayName: "TypeScript", Extensions: []string{".ts", ".mts", ".cts"}},
	{Name: "tsx", DisplayName: "TSX", Extensions: []string{".tsx"}},
}

// Surfaces returns every surface in the order of their names.
func Surfaces() []*Surface { return surfaces }

// ForPath returns the surface that reads a file with this name.
func ForPath(name string) (*Surface, bool) {
	ext := strings.ToLower(path.Ext(name))
	for _, s := range surfaces {
		for _, x := range s.Extensions {
			if x == ext {
				return s, true
			}
		}
	}
	return nil, false
}
