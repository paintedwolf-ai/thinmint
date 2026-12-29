package engine

import (
	"errors"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func TestBlobDeliveryStopsOnRefusal(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	testgit.IsolateProcess(t)
	testgit.Run(t, dir, "init", "-q")
	cmd := testgit.FixtureCommand(dir, "hash-object", "-w", "--stdin")
	cmd.Stdin = strings.NewReader("data")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	oid := strings.TrimSpace(string(out))
	refused := errors.New("refused")
	for _, stop := range []int{0, 1, 2} {
		requested, delivered := 0, 0
		err := blobs("", 2, func(i int) (string, int) {
			requested++
			return oid, 4
		}, func(i int, data []byte) error {
			if i != delivered || string(data) != "data" {
				t.Fatalf("unexpected blob %d: %q", i, data)
			}
			if i == stop {
				return refused
			}
			delivered++
			return nil
		})
		if delivered != stop || requested != min(2, stop+1) || errors.Is(err, refused) != (stop < 2) || stop == 2 && err != nil {
			t.Errorf("stop %d: requested %d delivered %d error %v", stop, requested, delivered, err)
		}
	}
}
