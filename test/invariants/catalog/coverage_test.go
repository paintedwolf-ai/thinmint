package catalog_test

import (
	"os"
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants/catalog"
)

func TestMain(m *testing.M) {
	os.Exit(snibtest.Run(m, catalog.Family))
}
