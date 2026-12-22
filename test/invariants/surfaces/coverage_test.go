package surfaces_test

import (
	"os"
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants/surfaces"
)

func TestMain(m *testing.M) {
	os.Exit(snibtest.Run(m, surfaces.Family))
}
