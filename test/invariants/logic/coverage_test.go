package logic_test

import (
	"os"
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants/logic"
)

func TestMain(m *testing.M) {
	os.Exit(snibtest.Run(m, logic.Family))
}
