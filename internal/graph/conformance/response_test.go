package conformance_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestConfiguredReturns(t *testing.T) {
	const setup = `import pytest
from other import f
from unittest.mock import MagicMock, AsyncMock

@pytest.mark.asyncio
async def test_it():
    `
	for _, c := range []struct {
		name, body          string
		configured, awaited bool
	}{
		{"call argument only", "m = MagicMock()\n    assert m(5) == 5", false, false},
		{"assigned response", "m = MagicMock()\n    m.total.return_value = 5\n    assert m.total() == 5", true, false},
		{"local import", "from unittest.mock import Mock\n    m = Mock(return_value=5)\n    assert m(4) == 5", true, false},
		{"constructor member", "m = MagicMock(total=MagicMock(return_value=5))\n    assert m.total() == 5", true, false},
		{"member on result", "m = MagicMock()\n    m.open.return_value.read.return_value = 5\n    assert m.open().read() == 5", true, false},
		{"member on method", "m = MagicMock()\n    m.open.read.return_value = 5\n    assert m.open().read() == 5", false, false},
		{"new binding", "m = MagicMock(return_value=4)\n    m = MagicMock(return_value=5)\n    assert m() == 5", true, false},
		{"write through alias", "m = MagicMock(return_value=4)\n    a = m\n    a.return_value = 5\n    assert m() == 5", true, false},
		{"pending", "m = AsyncMock(return_value=5)\n    assert m() == 5", true, false},
		{"awaited", "m = AsyncMock(return_value=5)\n    assert await m() == 5", true, true},
		{"pending member", "m = AsyncMock()\n    m.get.return_value = 5\n    assert m.get() == 5", true, false},
		{"awaited member", "m = AsyncMock()\n    m.get.return_value = 5\n    assert await m.get() == 5", true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := checkedCall(t, setup+c.body)
			configured := v.Origin.ConfiguredReturn
			if configured != c.configured || v.Awaited != c.awaited || v.Unknown || v.Origin.Unknown {
				t.Fatalf("configured=%v awaited=%v, value=%+v", configured, v.Awaited, v)
			}
			if configured && !dependsOnFive(v) {
				t.Error("missing dependency on the assigned response")
			}
		})
	}

	for _, body := range []string{
		"m = MagicMock(return_value=5)\n    m.side_effect = lambda: 6",
		"m = MagicMock(side_effect=lambda: 6)\n    m.return_value = 5",
		"m = MagicMock(return_value=5)\n    if f():\n        m.return_value = 6",
	} {
		v := checkedCall(t, setup+body+"\n    assert m() == 5")
		if !v.Origin.Unknown || v.Origin.ConfiguredReturn {
			t.Errorf("%s: expected an unresolved response, got %+v", body, v.Origin)
		}
	}

	g := lowered(t, python(setup+"m = MagicMock(spec=f)\n    m.total.return_value = 5\n    assert m.total() == 5\n"))
	v := comparisonCall(t, g, 1)
	op := v.Origin
	configured := op.ConfiguredReturn && !op.Unknown && !v.Unknown && dependsOnFive(v)
	open := !op.ConfiguredReturn && op.Unknown && v.Unknown && v.DoubleAutoMembers &&
		slices.ContainsFunc(g.Unknowns, func(u *graph.Unknown) bool {
			return u.Extent == graph.CallExtent && u.Call == op && u.MayReplace
		})
	settle(t, "configured member with a fixed spec", configured, open, fmt.Sprintf("origin %+v", op))
}

func dependsOnFive(v *graph.Value) bool {
	return slices.ContainsFunc(v.Deps, func(d *graph.Value) bool { return d.Kind == "number" && d.Raw == "5" })
}

func checkedCall(t *testing.T, src string) *graph.Value {
	t.Helper()
	return comparisonCall(t, lowered(t, python(src+"\n")), 1)
}

func comparisonCall(t *testing.T, g *graph.Test, checks int) *graph.Value {
	t.Helper()
	if g.Failed() || len(g.Checks) != checks || g.Checks[0].Kind != "equal" || len(g.Checks[0].Operands) != 2 {
		t.Fatalf("expected a comparison among %d checks, got %+v", checks, g.Checks)
	}
	v := g.Checks[0].Operands[0]
	if v.Origin == nil {
		t.Fatalf("missing compared operation for %+v", v)
	}
	return v
}

func TestPatchedReturns(t *testing.T) {
	for _, c := range []struct {
		target, call           string
		production, configured bool
	}{
		{"shop.price", "shop.price", true, true},
		{"shop.fetch", "shop.fetch", true, false},
		{"other.fetch", "p", false, false},
	} {
		t.Run(c.target, func(t *testing.T) {
			g := lowered(t, map[string]string{
				"shop.py": "def price(x):\n    return x*2\nasync def fetch(x):\n    return x\n",
				"test_shop.py": fmt.Sprintf(`import shop
from unittest.mock import patch

def test_it():
    with patch('%s') as p:
        p.return_value = 5
        assert %s(1) == 5
`, c.target, c.call),
			})
			v := comparisonCall(t, g, 1)
			op := v.Origin
			if op.Production != c.production || op.ConfiguredReturn != c.configured || op.Unknown == c.configured || v.Unknown == c.configured || c.configured && !dependsOnFive(v) {
				t.Fatalf("unexpected patched result %+v from %+v", v, op)
			}
			if len(g.Operations) != 2 || g.Operations[0].Replacement == nil || slices.Contains(g.Operations[0].Replacement.Answered, op) != c.production {
				t.Fatalf("wrong link to replacement for %s", c.target)
			}
		})
	}
}

func TestLocalImportedReturns(t *testing.T) {
	for _, c := range []struct {
		module, extra string
		checks        int
	}{
		{"unittest.mock", "", 1},
		{"unittest.mock", "    c.total.assert_called_once()\n", 2},
		{"vendorlib", "", 1},
	} {
		g := lowered(t, python(fmt.Sprintf(`def test_it():
    from %s import MagicMock
    c = MagicMock()
    c.total.return_value = 5
    assert c.total() == 5
%s`, c.module, c.extra)))
		v := comparisonCall(t, g, c.checks)
		if c.checks == 2 && g.Checks[1].Kind != "interaction" {
			t.Errorf("expected independent interaction, got %+v", g.Checks[1])
		}
		if c.module == "vendorlib" {
			if v.Origin.ConfiguredReturn || !v.Origin.Unknown || !slices.ContainsFunc(g.Unknowns, func(u *graph.Unknown) bool {
				return u.Extent == graph.CallExtent && u.Call == v.Origin
			}) {
				t.Fatalf("expected opaque vendor call, got %+v", v.Origin)
			}
		} else if !v.Origin.ConfiguredReturn || v.Origin.Unknown || v.Unknown || !dependsOnFive(v) {
			t.Fatalf("lost configured response for local import, got %+v", v)
		}
	}
}
