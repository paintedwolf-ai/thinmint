// Package evaluation builds reproducible local samples of declarations for
// independent human review. It never reads target source or runs a scan.
package evaluation

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
)

type Project struct {
	Repository string `json:"repository"`
	Revision   string `json:"revision"`
	Lineage    string `json:"lineage"`
	Split      string `json:"split"`
	Inventory  string `json:"inventory"`
}

type Plan struct {
	Catalog  string    `json:"catalog"`
	Projects []Project `json:"projects"`
}

type Unit struct {
	Change      string   `json:"change,omitempty"`
	Path        string   `json:"path"`
	Line        int      `json:"line"`
	Declaration string   `json:"declaration"`
	Language    string   `json:"language"`
	Framework   string   `json:"framework"`
	SourceHash  string   `json:"source_hash"`
	Tier        string   `json:"tier"`
	Rules       []string `json:"rules"`
	Strongest   []string `json:"strongest,omitempty"`
	Delta       *Delta   `json:"delta,omitempty"`
}

// Delta records what a revision did to a paired declaration's checks. It is
// present only with a base revision, for declarations paired without parse
// loss. SourcesChanged reports whether any production source of a supported
// language differs between the two revisions. Complete is false when either
// side has unresolved analysis that may hide checks.
type Delta struct {
	Retained       int  `json:"retained"`
	Added          int  `json:"added"`
	Removed        int  `json:"removed"`
	SourcesChanged bool `json:"sources_changed"`
	Complete       bool `json:"complete"`
}

// Case contains only information the blinded reviewer may see.
type Case struct {
	ID          string `json:"id"`
	Repository  string `json:"repository"`
	Revision    string `json:"revision"`
	Path        string `json:"path"`
	Line        int    `json:"line"`
	Declaration string `json:"declaration"`
	Language    string `json:"language"`
	Framework   string `json:"framework"`
	SourceHash  string `json:"source_hash"`
}

type Entry struct {
	Case
	Lineage    string   `json:"lineage"`
	Split      string   `json:"split"`
	Tier       string   `json:"tier"`
	Rules      []string `json:"rules"`
	Rank       string   `json:"rank"`
	Population int      `json:"population"`
	Selected   int      `json:"selected"`
}

type Sample struct {
	Catalog string  `json:"catalog"`
	Digest  string  `json:"digest"`
	Entries []Entry `json:"entries"`
}

type stratum struct{ split, language, tier string }

func digest(values ...string) string {
	h := sha256.New()
	for _, v := range values {
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(len(v)))
		h.Write(b[:])
		h.Write([]byte(v))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func validDigest(v string) bool {
	_, err := hex.DecodeString(v)
	return len(v) == 64 && err == nil && strings.ToLower(v) == v
}

func (u Unit) valid() bool {
	if u.Path == "" || u.Path == "." || path.IsAbs(u.Path) || path.Clean(u.Path) != u.Path || u.Path == ".." || strings.HasPrefix(u.Path, "../") {
		return false
	}
	if u.Line <= 0 || u.Declaration == "" || u.Language == "" || !validDigest(u.SourceHash) {
		return false
	}
	for _, r := range u.Rules {
		if strings.TrimSpace(r) == "" {
			return false
		}
	}
	if u.Delta != nil && (u.Delta.Retained < 0 || u.Delta.Added < 0 || u.Delta.Removed < 0) {
		return false
	}
	return slices.Contains([]string{"high", "medium", "low", "quiet", "skipped", "unresolved"}, u.Tier)
}

func capacity(s stratum, size int) int {
	switch s.tier {
	case "skipped":
		return 0
	case "unresolved":
		return min(size, 20)
	}
	if s.split == "holdout" {
		return min(size, 50)
	}
	if s.tier == "quiet" || s.tier == "low" {
		return min(size, 100)
	}
	return size
}

// Draw uses one independent frame per split, language and priority.
// Holding out a fork or an exact file copy separately would leak examples.
func Draw(plan Plan, read func(string) ([]Unit, error)) (Sample, error) {
	if !validDigest(plan.Catalog) || len(plan.Projects) == 0 {
		return Sample{}, fmt.Errorf("need a SHA-256 catalog digest and at least one project")
	}
	frames := map[stratum][]Entry{}
	splits := map[string]string{}
	ranks := map[string]bool{}
	var fingerprints []string
	files := map[string]string{}
	for _, p := range plan.Projects {
		if p.Repository == "" || p.Lineage == "" || p.Revision == "" || p.Inventory == "" || (p.Split != "development" && p.Split != "holdout") {
			return Sample{}, fmt.Errorf("incomplete project or invalid split for %q", p.Repository)
		}
		units, err := read(p.Inventory)
		if err != nil {
			return Sample{}, err
		}
		if len(units) == 0 {
			return Sample{}, fmt.Errorf("empty inventory for %q", p.Repository)
		}
		for _, u := range units {
			if !u.valid() {
				return Sample{}, fmt.Errorf("invalid declaration in %q at %q line %d", p.Repository, u.Path, u.Line)
			}
			file := digest(p.Repository, p.Revision, u.Path)
			if prior, ok := files[file]; ok && prior != u.SourceHash {
				return Sample{}, fmt.Errorf("inconsistent file digest for %q", u.Path)
			}
			files[file] = u.SourceHash
			for _, key := range []string{"repository:" + p.Repository, "lineage:" + p.Lineage, "source:" + u.SourceHash} {
				if prior, ok := splits[key]; ok && prior != p.Split {
					return Sample{}, fmt.Errorf("split leakage for %q", key)
				}
				splits[key] = p.Split
			}
			declaration := strconv.Itoa(u.Line) + ":" + u.Declaration
			rank := digest("thinmint-study-1", p.Repository, p.Revision, u.Path, declaration)
			if ranks[rank] {
				return Sample{}, fmt.Errorf("duplicate declaration identity in %q at %s", p.Repository, declaration)
			}
			ranks[rank] = true
			rules := slices.Clone(u.Rules)
			slices.Sort(rules)
			rules = slices.Compact(rules)
			id := digest("thinmint-case-1", rank, u.SourceHash, plan.Catalog, p.Lineage, p.Split, u.Language, u.Framework)
			fingerprints = append(fingerprints, digest(append([]string{id, u.Tier}, rules...)...))
			c := Case{id, p.Repository, p.Revision, u.Path, u.Line, u.Declaration, u.Language, u.Framework, u.SourceHash}
			s := stratum{p.Split, u.Language, u.Tier}
			frames[s] = append(frames[s], Entry{Case: c, Lineage: p.Lineage, Split: p.Split, Tier: u.Tier, Rules: rules, Rank: rank})
		}
	}
	slices.Sort(fingerprints)
	result := Sample{Catalog: plan.Catalog, Digest: digest(fingerprints...)}
	for s, entries := range frames {
		slices.SortFunc(entries, func(a, b Entry) int { return strings.Compare(a.Rank, b.Rank) })
		n := capacity(s, len(entries))
		for _, v := range entries[:n] {
			v.Selected = n
			v.Population = len(entries)
			result.Entries = append(result.Entries, v)
		}
	}
	// Avoid disclosing stratum boundaries by interleaving opaque case IDs.
	slices.SortFunc(result.Entries, func(a, b Entry) int { return strings.Compare(a.ID, b.ID) })
	return result, nil
}
