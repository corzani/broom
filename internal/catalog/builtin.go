package catalog

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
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

// LoadAll merges the three places a game can come from, in this order of precedence:
//
//  1. the YAML files the user wrote in dir;
//  2. the catalogue downloaded from wherever broom was told to fetch it, held in the file at
//     cached — empty, or missing on the disk, simply means there is none;
//  3. the games built into the binary.
//
// On an id clash the earlier layer wins. That is what lets a user correct a downloaded or built-in
// entry without recompiling anything and without the next update undoing the fix, and it is the
// same rule at both joins rather than two rules to remember.
//
// A catalogue directory that does not exist is not a fatal error: the other two layers remain, and
// the fact is reported among the problems. A downloaded catalogue that cannot be read is reported
// the same way: it is somebody else's file, so a broken one must not stop broom from starting.
func LoadAll(dir, cached string) (games []Game, problems []Problem, err error) {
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

	downloaded, problem := loadCached(cached)
	if problem != nil {
		problems = append(problems, *problem)
	}

	games = slices.Clone(user)
	for _, layer := range [][]Game{downloaded, Builtin()} {
		taken := map[string]bool{}
		for _, g := range games {
			taken[g.ID] = true
		}
		for _, g := range layer {
			if !taken[g.ID] {
				games = append(games, g)
			}
		}
	}
	Sort(games)
	return games, problems, nil
}

// loadCached reads the downloaded catalogue. Absent is the ordinary case and not a problem: broom
// works without one, and on a machine that has never fetched it there is nothing to report.
func loadCached(path string) ([]Game, *Problem) {
	if path == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, &Problem{Path: path, Err: err}
	}
	defer f.Close()

	games, err := ParseAll(f, "(downloaded)")
	if err != nil {
		return nil, &Problem{Path: path, Err: err}
	}
	return games, nil
}
