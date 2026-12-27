package resolve

import (
	"fmt"
	"testing"
)

func TestSharedConfigurationBases(t *testing.T) {
	cost := func(depth int) float64 {
		support := map[string][]byte{"tsconfig0.json": []byte(`{"compilerOptions":{"baseUrl":"./src"}}`)}
		for i := 1; i <= depth; i++ {
			support[fmt.Sprintf("tsconfig%d.json", i)] = []byte(fmt.Sprintf(`{"extends":["./tsconfig%d", "./tsconfig%d"]}`, i-1, max(i-2, 0)))
		}
		top := fmt.Sprintf("tsconfig%d.json", depth)
		if got := newPaths(nil, support, false).configs[top].base; got != "src" {
			t.Fatalf("inherited base = %q", got)
		}
		return testing.AllocsPerRun(3, func() { newPaths(nil, support, false) })
	}
	small, large := cost(10), cost(20)
	if large > 3*small {
		t.Errorf("doubling shared configurations raised allocations from %.0f to %.0f", small, large)
	}
}
