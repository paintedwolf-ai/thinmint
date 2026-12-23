package shop

import (
	"os"
	"strings"
	"testing"

	"example.com/check"
)

type suite struct{ t *testing.T }

func same(t *testing.T, got, want int) {
	if got != want {
		t.Fatal("wrong")
	}
}

func TestSeen(t *testing.T) { same(t, Total(1, 2), 3) }

func TestOutside(t *testing.T) {
	if strings.TrimSpace(os.Getenv("A")) == "b" {
		t.Error("wrong")
	}
}

func TestHandle(t *testing.T) { check.Same(t, Total(1, 2), 3) }

func TestHeld(t *testing.T) { check.Suite(&suite{t}, Total(1, 2)) }

func TestCallback(t *testing.T) { check.Run(func() { same(t, Total(1, 2), 3) }) }

func TestUndeclared(t *testing.T) { verify(t, Total(1, 2)) }

func TestCalled(t *testing.T) {
	for _, f := range check.All {
		f(Total(1, 2))
	}
}
