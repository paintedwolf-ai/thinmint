// Command thinmint-eval samples private scanner inventories for blinded human
// review and scores strengthened-test pairs from saved reports.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/paintedwolf-ai/thinmint/internal/evaluation"
)

func decode[T any](name string) ([]T, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	var out []T
	for {
		var row T
		err = d.Decode(&row)
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("%s row %d: %w", name, len(out)+1, err)
		}
		out = append(out, row)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 2 && args[0] == "pairs" {
		pairs, err := decode[evaluation.Pair](args[1])
		if err != nil {
			return err
		}
		scores, err := evaluation.ScorePairs(pairs, func(name string) (*evaluation.PairReport, error) {
			if !filepath.IsAbs(name) {
				name = filepath.Join(filepath.Dir(args[1]), name)
			}
			data, err := os.ReadFile(name)
			if err != nil {
				return nil, err
			}
			var r evaluation.PairReport
			if err := json.Unmarshal(data, &r); err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
			return &r, nil
		})
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(scores)
	}
	if len(args) == 2 && (args[0] == "sample" || args[0] == "blind") || len(args) == 4 && args[0] == "score" {
		plans, err := decode[evaluation.Plan](args[1])
		if err != nil {
			return err
		}
		if len(plans) != 1 {
			return fmt.Errorf("expected a single plan object")
		}
		s, err := evaluation.Draw(plans[0], func(name string) ([]evaluation.Unit, error) {
			if !filepath.IsAbs(name) {
				name = filepath.Join(filepath.Dir(args[1]), name)
			}
			return decode[evaluation.Unit](name)
		})
		if err != nil {
			return err
		}
		enc := json.NewEncoder(out)
		switch args[0] {
		case "sample":
			return enc.Encode(s)
		case "blind":
			for _, r := range s.Blind() {
				if err := enc.Encode(r); err != nil {
					return err
				}
			}
			return nil
		case "score":
			a, err := decode[evaluation.Review](args[2])
			if err != nil {
				return err
			}
			b, err := decode[evaluation.Review](args[3])
			if err != nil {
				return err
			}
			result, err := evaluation.Score(s, a, b)
			if err != nil {
				return err
			}
			return enc.Encode(result)
		}
	}
	return fmt.Errorf("usage: thinmint-eval sample PLAN | blind PLAN | score PLAN FIRST SECOND | pairs PAIRS")
}
func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "thinmint-eval:", err)
		os.Exit(2)
	}
}
