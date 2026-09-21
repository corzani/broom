package catalog

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"sync"
)

// builtinFS holds the games broom always offers, without the user writing a YAML. They are free
// games played with the shared IWAD alone.
//
//go:embed builtin/*.yaml
var builtinFS embed.FS

// Builtin returns the games built into the binary. An error here would be a defect of the project,
// not of the user: that is why it stops at once, and a test rules it out.
var Builtin = sync.OnceValue(func() []Game {
	entries, err := builtinFS.ReadDir("builtin")
	if err != nil {
		panic("built-in catalogue cannot be read: " + err.Error())
	}

	games := make([]Game, 0, len(entries))
	for _, e := range entries {
		name := path.Join("builtin", e.Name())
		b, err := fs.ReadFile(builtinFS, name)
		if err != nil {
			panic(name + ": " + err.Error())
		}
		g, err := Parse(bytes.NewReader(b))
		if err != nil {
			panic(name + ": " + err.Error())
		}
		if err := g.Validate(); err != nil {
			panic(name + ": " + err.Error())
		}
		g.Source = "(built-in)"
		games = append(games, g)
	}
	Sort(games)
	return games
})

// LoadAll merges the built-in games with the ones written by the user. On an id clash the user
// wins, so that a built-in entry can be corrected without recompiling broom. A catalogue directory
// that does not exist is not a fatal error: the built-in games remain, and the fact is reported
// among the problems.
func LoadAll(dir string) (games []Game, problems []Problem, err error) {
	user, problems, err := Load(dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, nil, err
		}
		problems = append(problems, Problem{
			Path: dir,
			Err:  fmt.Errorf("the catalogue directory does not exist: create the games' YAML files, or use --catalog"),
		})
	}

	taken := map[string]bool{}
	for _, g := range user {
		taken[g.ID] = true
	}
	games = slices.Clone(user)
	for _, g := range Builtin() {
		if !taken[g.ID] {
			games = append(games, g)
		}
	}
	Sort(games)
	return games, problems, nil
}
