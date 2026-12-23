package language

import (
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

const waitingFile = "unsupported.yaml"

// Unsupported is a language that is known, so that its files are named in a
// report, and in which no test is analyzed yet.
type Unsupported struct {
	Name        string   `doc:"surface,required"`
	DisplayName string   `doc:"display,required"`
	Extensions  []string `doc:"extensions,required"`
	Reason      string   `doc:"reason,required"` // in words for a user
}

var waiting = func() []Unsupported {
	data, err := files.ReadFile(waitingFile)
	if err != nil {
		panic(err)
	}
	n, err := docload.Decode(docload.Source{Name: "language/" + waitingFile, Data: data})
	if err != nil {
		panic(err)
	}
	var list struct {
		Unsupported []Unsupported `doc:"unsupported,required"`
	}
	if err := docload.Into(n, &list); err != nil {
		panic(err)
	}
	return list.Unsupported
}()

// Waiting returns the languages that are not supported yet, by name.
func Waiting() []Unsupported { return slices.Clone(waiting) }

// WaitingFor returns the language of a file if it is not supported yet.
func WaitingFor(name string) (Unsupported, bool) {
	ext := strings.ToLower(path.Ext(name))
	i := slices.IndexFunc(waiting, func(u Unsupported) bool { return slices.Contains(u.Extensions, ext) })
	if i < 0 {
		return Unsupported{}, false
	}
	return waiting[i], true
}
