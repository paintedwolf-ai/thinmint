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
			configured := v.Origin != nil && v.Origin.ConfiguredReturn
			if configured != c.configured || v.Awaited != c.awaited || v.Unknown || v.Origin != nil && v.Origin.Unknown {
				t.Fatalf("configured=%v awaited=%v, value=%+v", configured, v.Awaited, v)
			}
			if configured && !slices.ContainsFunc(v.Deps, func(d *graph.Value) bool { return d.Kind == "number" && d.Raw == "5" }) {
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
		if v.Origin == nil || !v.Origin.Unknown || v.Origin.ConfiguredReturn {
			t.Errorf("%s: expected an unresolved response, got %+v", body, v.Origin)
		}
	}

	v := checkedCall(t, setup+"m = MagicMock(spec=f)\n    m.total.return_value = 5\n    assert m.total() == 5")
	settle(t, "configured member with a fixed spec", v.Origin != nil && v.Origin.ConfiguredReturn, v.Unknown, fmt.Sprintf("origin %+v", v.Origin))
}

func checkedCall(t *testing.T, src string) *graph.Value {
	t.Helper()
	g := lowered(t, python(src+"\n"))
	if g.Failed() || len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 {
		t.Fatalf("expected a comparison in %s", src)
	}
	return g.Checks[0].Operands[0]
}
