package tui

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"broom/internal/catalog"
	"broom/internal/source"
	"broom/internal/store"
)

const sha = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// testEnv prepares a catalogue with two games and an empty data directory.
func testEnv(t *testing.T) (catalogDir string, l store.Layout) {
	t.Helper()

	// The catalogue downloaded on this machine must not leak into the tests.
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	catalogDir = t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(catalogDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("own.yaml", `id: 0a5817a10bfe
name: Own Game
author: Somebody
description: It brings its own IWAD.
files:
  - url: file:///p/game.pk3
    sha256: "`+sha+`"
command:
  - [-iwad, game.pk3]
`)
	write("standard.yaml", `id: 0f61d24aa7ca
name: Needs Doom2
files:
  - url: file:///p/mod.wad
    sha256: "`+sha+`"
command:
  - [-iwad, doom2]
  - [-file, mod.wad]
`)
	return catalogDir, store.Layout{Root: t.TempDir()}
}

// ansi matches the colour codes.
var ansi = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// stripANSI removes the colour codes from the drawn text. It is needed because lipgloss, for bold
// with underline, wraps every single letter in escapes: on screen one reads "Library", but looking
// for "Library" inside the string finds nothing.
func stripANSI(s string) string { return ansi.ReplaceAllString(s, "") }

// install fakes a successful installation on the disk. Writing installed.json is not enough:
// InstallState compares the sources' signatures with the catalogue's and then checks the files are
// really there, so everything fetch does has to be reproduced, or the game comes out as needing an
// update instead of installed.
func install(t *testing.T, l store.Layout, g catalog.Game) {
	t.Helper()

	var names []string
	for _, f := range g.InstalledFiles() {
		p := filepath.Join(l.Files(g.ID), filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("fake"), 0o644); err != nil {
			t.Fatal(err)
		}
		names = append(names, f.Path)
	}

	signatures := make([]string, 0, len(g.Files))
	for _, f := range g.Files {
		signatures = append(signatures, f.Signature())
	}
	if err := l.WriteState(g.ID, store.State{Sources: signatures, Files: names}); err != nil {
		t.Fatal(err)
	}
}

// find looks a game up by name in the Search tab, and returns its position too: the order is
// alphabetical, so the tests do not have to guess indices. It looks there because that is the tab
// showing the whole catalogue, installed or not.
func find(t *testing.T, m Model, name string) (item, int) {
	t.Helper()

	for i, it := range m.results.Items() {
		if v := it.(item); v.game.Name == name {
			return v, i
		}
	}
	t.Fatalf("game %q not found among the results", name)
	return item{}, -1
}

// load builds the model, has it read the catalogue as Init would, and hands it the results of the
// first search too: the catalogue arrives with one message, the results with another, because the
// search always goes through a source.
func load(t *testing.T, dir string, l store.Layout) Model {
	t.Helper()

	m := New(dir, l, "/bin/echo") // a fake engine, so that detection succeeds
	updated, cmd := m.Update(m.Init()())
	m = updated.(Model)
	return runCmd(t, m, cmd)
}

// runCmd runs the commands returned by Update and hands their messages to the model, so that the
// tests see the final state. The commands waiting on the channel of the long operations are left
// alone: those would block, and nothing must start by itself in the tests.
func runCmd(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()

	if cmd == nil {
		return m
	}
	// A Batch cannot be inspected: the search is redone by hand, which is the only command that
	// matters for the state of the lists.
	res, err := source.Local{Games: m.games}.Search(t.Context(), m.query)
	if err != nil {
		t.Fatal(err)
	}
	updated, _ := m.Update(resultsMsg{query: m.query, results: res})
	return updated.(Model)
}

// messages runs a command and everything a batch holds, and gives back what came out. A key can
// return a batch of commands, so "the command is nil" is a poor test of whether the key did
// anything: what a test has to look at is the messages produced, or the state that changed.
func messages(t *testing.T, cmd tea.Cmd) []tea.Msg {
	t.Helper()

	if cmd == nil {
		return nil
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		var out []tea.Msg
		for _, c := range msg {
			out = append(out, messages(t, c)...)
		}
		return out
	case nil:
		return nil
	default:
		return []tea.Msg{msg}
	}
}

// has says whether a message of the given type came out.
func has[T any](msgs []tea.Msg) bool {
	for _, m := range msgs {
		if _, ok := m.(T); ok {
			return true
		}
	}
	return false
}

func TestLoadCatalogue(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)

	// The user's two games plus the two built-in ones.
	if len(m.games) != 4 {
		t.Fatalf("games = %d", len(m.games))
	}
	// A search with no query shows the catalogue minus what is already installed: the two
	// Freedooms are installed by definition, so what is left to install is the other two.
	if got := len(m.results.Items()); got != 2 {
		t.Fatalf("entries among the results = %d", got)
	}
	for _, it := range m.results.Items() {
		if g := it.(item); g.state == store.Installed {
			t.Errorf("%q is installed and must not be among the results", g.game.Name)
		}
	}
	// The library shows only the installed ones. Nothing is on the disk, but the two built-in
	// Freedooms have no files to download — they only use the shared IWAD — and for store they
	// are installed by definition. So the library is not empty: the two of them are in it.
	if got := len(m.list.Items()); got != 2 {
		t.Fatalf("the two Freedooms should have been in the library: %d entries", got)
	}
	for _, it := range m.list.Items() {
		if name := it.(item).game.Name; !strings.HasPrefix(name, "Freedoom") {
			t.Errorf("the library holds %q, which is not installed", name)
		}
	}

	// The order is alphabetical by name, not by id. The two Freedooms are missing from here
	// because they are installed, so what is left keeps its own order.
	var names []string
	for _, it := range m.results.Items() {
		names = append(names, it.(item).game.Name)
	}
	if want := []string{"Needs Doom2", "Own Game"}; !slices.Equal(names, want) {
		t.Errorf("order = %v, want %v", names, want)
	}
	names = names[:0]
	for _, it := range m.list.Items() {
		names = append(names, it.(item).game.Name)
	}
	if want := []string{"Freedoom Phase 1", "Freedoom Phase 2"}; !slices.Equal(names, want) {
		t.Errorf("library order = %v, want %v", names, want)
	}

	own, _ := find(t, m, "Own Game")
	if own.state != store.NotInstalled {
		t.Errorf("state = %v", own.state)
	}
	if !own.iwadReady {
		t.Error("a game bringing its own IWAD must not come out as missing one")
	}
	if own.playable() {
		t.Error("it is not installed, so it is not playable")
	}
	// Nothing on the right of its line: it is in the search, where every game is one that is not
	// installed and its IWAD is its own, so there is nothing left to say.
	if got := own.status(false); got != "" {
		t.Errorf("status = %q, want nothing", got)
	}
}

// Installing from the search takes the game out of the search and puts it in the library.
func TestInstalledLeavesTheSearch(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)
	u, _ := m.Update(tea.WindowSizeMsg{Width: 78, Height: 18})
	m = u.(Model)
	m.page = screenSearch

	names := func(mm Model, which string) []string {
		var out []string
		items := mm.results.Items()
		if which == "library" {
			items = mm.list.Items()
		}
		for _, it := range items {
			out = append(out, it.(item).game.Name)
		}
		return out
	}
	// Own Game becomes installed on the disk, and a finished job refreshes both lists.
	g, _ := find(t, m, "Own Game")
	install(t, l, g.game)
	after, cmd := m.finished(doneMsg{action: actInstall, id: g.game.ID})
	m = after.(Model)
	for _, msg := range messages(t, cmd) {
		if r, ok := msg.(resultsMsg); ok {
			u, _ := m.Update(r)
			m = u.(Model)
		}
	}
	if slices.Contains(names(m, "search"), "Own Game") {
		t.Error("an installed game must not stay among the results")
	}
	if !slices.Contains(names(m, "library"), "Own Game") {
		t.Error("it had to move into the library")
	}
}

func slicesHas(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// Two pages, not two tabs: the library is what broom opens on, and the search is a thing one goes
// and does with "s". It used to be the second of two tabs, in the way of everyone all the time to
// be used rarely.
func TestSearchIsAPageOpenedWithS(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = updated.(Model)

	// It starts on the library, which holds only the installed ones: the two Freedooms.
	if m.searching() {
		t.Fatal("broom has to open on the library")
	}
	c := stripANSI(m.View().Content)
	if !strings.Contains(c, "Freedoom Phase 1") {
		t.Errorf("the library does not show the installed ones: %q", c)
	}
	if strings.Contains(c, "Own Game") {
		t.Errorf("the library shows a game that is not installed: %q", c)
	}
	// Nothing is spent on a bar switching between things any more.
	if strings.Contains(c, "Library (") || strings.Contains(c, "Search (") {
		t.Errorf("the tab bar should be gone: %q", c)
	}

	// "s" opens the search, and the games to install are there.
	after, cmd := m.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
	m = after.(Model)
	if cmd != nil {
		_ = cmd()
	}
	if !m.searching() {
		t.Fatal(`"s" had to open the search`)
	}
	if c := stripANSI(m.View().Content); !strings.Contains(c, "Own Game") {
		t.Errorf("the results are not shown: %q", c)
	}
	// Whoever goes there goes there to type, so the cursor is already in the line.
	if !m.input.Focused() {
		t.Fatal("opening the search the cursor should already be in the line")
	}

	// The "s" now types itself, it does not open anything.
	after, _ = m.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
	m = after.(Model)
	if m.input.Value() != "s" {
		t.Errorf("typed = %q", m.input.Value())
	}

	// One esc, one meaning: back to the library. It used to take two, because the first left the
	// line and the second closed the page, and nothing on screen said which of the two one was
	// about to get.
	after, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m = after.(Model)
	if m.searching() {
		t.Error("esc had to go back to the library")
	}
	if m.input.Focused() {
		t.Error("back in the library the cursor must not stay in the search line")
	}
}

// The search page has one mode and not two: the cursor stays in the field, the letters go into it
// and the arrows move through the results. Nothing on screen can say which of two modes one is in,
// so there is only one.
func TestTypingAndMovingAtTheSameTime(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)
	sized, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = sized.(Model)

	after, cmd := m.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
	m = after.(Model)
	if cmd != nil {
		_ = cmd()
	}

	// A letter goes into the field and narrows what is shown.
	after, cmd = m.Update(tea.KeyPressMsg{Code: 'o', Text: "o"})
	m = runCmd(t, after.(Model), cmd)
	if m.input.Value() != "o" {
		t.Fatalf("the letter did not reach the field: %q", m.input.Value())
	}

	// An arrow moves the selection, and the cursor is still in the field afterwards.
	before := m.results.Index()
	after, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = after.(Model)
	if m.results.Index() == before {
		t.Error("the arrow did not move through the results")
	}
	if !m.input.Focused() {
		t.Error("the cursor must not leave the field to let one move")
	}
	if m.input.Value() != "o" {
		t.Errorf("the arrow ended up in the field: %q", m.input.Value())
	}

	// And another letter still types, after having moved.
	after, cmd = m.Update(tea.KeyPressMsg{Code: 'w', Text: "w"})
	m = runCmd(t, after.(Model), cmd)
	if m.input.Value() != "ow" {
		t.Errorf("typing stopped working after moving: %q", m.input.Value())
	}
}

// The detail goes back to the page it was opened from. It is opened over a list, and which list
// that is does not change just because something is drawn on top of it.
func TestTheDetailComesBackToWhereItWasOpened(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = updated.(Model)

	after, _ := m.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
	m = after.(Model)
	m.input.Blur() // done typing, the list keys are back

	after, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m = after.(Model)
	if m.screen != screenDetail {
		t.Fatalf("tab had to open the detail: %v", m.screen)
	}
	if !m.searching() {
		t.Error("the detail is drawn over the search, which is still the page underneath")
	}

	after, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m = after.(Model)
	if m.screen != screenSearch {
		t.Errorf("closing the detail had to come back to the search, not to the library: %v", m.screen)
	}
}

// The search narrows the results as one types, and asks them of the source instead of filtering by
// hand what is already on screen. It used to wait for enter, and a field one types into while
// nothing happens is not what a search box does anywhere else.
func TestSearch(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)
	m.page = screenSearch

	// The cursor is in the field from the moment the page opens, and never leaves it.
	if cmd := m.input.Focus(); cmd != nil {
		_ = cmd()
	}

	// Every keystroke asks the source again, and the answer narrows what is on screen.
	for _, r := range "doom2" {
		after, cmd := m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = after.(Model)
		if cmd == nil {
			t.Fatalf("typing %q asked the source nothing", r)
		}
		m = runCmd(t, m, cmd)
	}
	if m.query != "doom2" {
		t.Fatalf("query = %q", m.query)
	}
	if got := len(m.results.Items()); got != 1 {
		t.Fatalf("results for \"doom2\" = %d", got)
	}
	if name := m.results.Items()[0].(item).game.Name; name != "Needs Doom2" {
		t.Errorf("found %q", name)
	}

	// Enter has nothing left to search: on this page everything is a game one does not have, so
	// it installs the one under the cursor.
	after, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = after.(Model)
	if m.busy == nil || m.busy.action != actInstall {
		t.Errorf("enter had to install the chosen game: %+v", m.busy)
	}
}

// An answer that no longer matches what is being typed is thrown away. With the search running at
// every keystroke that is not a corner case any more, it is the normal way a slow source behaves.
func TestAStaleAnswerIsIgnored(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)
	m.page = screenSearch
	m.query = "own"

	before := len(m.results.Items())
	after, _ := m.Update(resultsMsg{query: "ow", results: nil})
	if got := len(after.(Model).results.Items()); got != before {
		t.Errorf("the answer to an older query replaced the results: %d", got)
	}
}

// While typing, the keys are text: "q" must not close broom.
func TestTypingQDoesNotQuit(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)
	m.page = screenSearch
	if cmd := m.input.Focus(); cmd != nil {
		_ = cmd()
	}

	after, cmd := m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	m = after.(Model)
	if cmd != nil {
		if _, quits := cmd().(tea.QuitMsg); quits {
			t.Fatal("the q should have typed itself, not closed broom")
		}
	}
	if m.input.Value() != "q" {
		t.Errorf("the q did not end up in the search line: %q", m.input.Value())
	}
}

// An answer arriving late, for a search that is by now superseded, must not replace the results of
// the current one. Today the source is local and instant, but a network one will not be.
func TestStaleResultsAreDropped(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)
	m.query = "doom2"

	res, err := source.Local{Games: m.games}.Search(t.Context(), "doom2")
	if err != nil {
		t.Fatal(err)
	}
	after, _ := m.Update(resultsMsg{query: "doom2", results: res})
	m = after.(Model)
	if len(m.results.Items()) != 1 {
		t.Fatalf("current results = %d", len(m.results.Items()))
	}

	// Now comes the answer of an earlier search, which used to find everything.
	old, err := source.Local{Games: m.games}.Search(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	after, _ = m.Update(resultsMsg{query: "", results: old})
	m = after.(Model)
	if got := len(m.results.Items()); got != 1 {
		t.Errorf("a superseded answer overwrote the results: %d entries", got)
	}
}

// Installing a game makes it appear in the library.
func TestInstalledGameEntersTheLibrary(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)
	// It starts from the two built-in Freedooms, which have no files to install.
	if len(m.list.Items()) != 2 {
		t.Fatalf("the library should have started with the two Freedooms: %d", len(m.list.Items()))
	}

	g, ok := m.gameByID("0a5817a10bfe")
	if !ok {
		t.Fatal("test game not found")
	}
	install(t, l, g)

	after, _ := m.finished(doneMsg{action: actInstall, id: g.ID})
	m = after.(Model)
	if len(m.list.Items()) != 3 {
		t.Fatalf("the installed game should have entered the library: %d entries", len(m.list.Items()))
	}
	var found bool
	for _, it := range m.list.Items() {
		if it.(item).game.Name == "Own Game" {
			found = true
		}
	}
	if !found {
		t.Error("the game just installed is not in the library")
	}
}

// When the library really is empty, the message has to explain it and point the way out, instead
// of leaving an empty screen.
func TestEmptyLibraryExplainsTheWayOut(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)
	m.page = screenList
	m.list.SetItems(nil)

	c := stripANSI(m.emptyView())
	if !strings.Contains(c, "You have not installed anything yet") {
		t.Errorf("message = %q", c)
	}
	if !strings.Contains(c, "Press s to search") {
		t.Errorf("the message has to say how to get to the search: %q", c)
	}
}

// With "c" the applications menu entry of the chosen game is created, and pressing it again
// removes it. XDG_DATA_HOME points at a temporary directory, so the user's real menu is not
// touched: in the tests the games' layout comes from a directory of its own and not from DataDir,
// so redirecting the variable moves only the menu.
func TestShortcutInTheMenu(t *testing.T) {
	dir, l := testEnv(t)
	menu := t.TempDir()
	t.Setenv("XDG_DATA_HOME", menu)

	m := load(t, dir, l)
	// The library holds the two built-in Freedooms, installed by definition.
	if len(m.list.Items()) == 0 {
		t.Fatal("an installed game was needed")
	}
	m.page = screenList
	m.list.Select(0)
	chosen := m.list.Items()[0].(item).game

	after, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	m = after.(Model)
	if cmd == nil {
		t.Fatal(`"c" should have started the making of the shortcut`)
	}
	msg, ok := cmd().(shortcutMsg)
	if !ok {
		t.Fatalf("message = %T", msg)
	}
	if msg.err != nil {
		t.Fatalf("making it failed: %v", msg.err)
	}
	if !msg.created {
		t.Error("the first time the entry is to be created, not removed")
	}

	want := filepath.Join(menu, "applications", "broom-"+chosen.ID+".desktop")
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("the entry was not written where it should have been: %v", err)
	}
	updated, _ := m.Update(msg)
	if s := updated.(Model).status; !strings.Contains(s, "shortcut created") {
		t.Errorf("status = %q", s)
	}

	// Pressing it again removes it: the key is a switch.
	after, cmd = m.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	m = after.(Model)
	msg, _ = cmd().(shortcutMsg)
	if msg.err != nil || msg.created {
		t.Fatalf("second press: created=%v err=%v", msg.created, msg.err)
	}
	if _, err := os.Stat(want); !os.IsNotExist(err) {
		t.Errorf("the entry should have gone: %v", err)
	}
}

// For a game that is not installed the entry is not made: it would give an icon failing on click.
func TestShortcutOnlyWhenInstalled(t *testing.T) {
	dir, l := testEnv(t)
	t.Setenv("XDG_DATA_HOME", t.TempDir())

	m := load(t, dir, l)
	m.page = screenSearch
	_, i := find(t, m, "Own Game") // not installed
	m.results.Select(i)

	after, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	m = after.(Model)
	if has[shortcutMsg](messages(t, cmd)) {
		t.Error("no shortcut should have been made")
	}
	if !strings.Contains(m.status, "installed") {
		t.Errorf("status = %q", m.status)
	}
}

func TestMissingIWAD(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)

	needs, _ := find(t, m, "Needs Doom2")
	if needs.iwadReady {
		t.Fatal("doom2 is not in shared/, it should have come out as missing")
	}
	if !strings.Contains(needs.status(false), "IWAD doom2 missing") {
		t.Errorf("status = %q", needs.status(false))
	}
}

// At the first start the missing free IWADs are queued and downloaded one at a time, without
// blocking the list. No network is touched here: the returned commands are not run.
func TestBootstrapOfTheFreeIWADs(t *testing.T) {
	dir, l := testEnv(t) // shared/ is empty: Freedoom 1 and 2 are both missing
	m := load(t, dir, l)

	if len(m.incoming) != 2 {
		t.Fatalf("free IWADs queued = %v", m.incoming)
	}
	if m.downloading != "freedoom1" {
		t.Errorf("it should have started from the first in order: %q", m.downloading)
	}

	// The game's entry says so, instead of letting one believe it is simply missing. It is looked
	// for in the library: Freedoom has no files of its own, so it counts as installed and the
	// search does not list it.
	var freedoom item
	for _, it := range m.list.Items() {
		if v := it.(item); v.game.IWADKey() == "freedoom2" {
			freedoom = v
		}
	}
	if !strings.Contains(freedoom.status(true), "incoming") {
		t.Errorf("status = %q", freedoom.status(true))
	}

	// When the first arrives, the queue moves on by itself.
	after, _ := m.finished(doneMsg{action: actIWAD, id: "freedoom1"})
	m = after.(Model)
	if m.incoming["freedoom1"] {
		t.Error("freedoom1 should have left the queue")
	}
	if m.downloading != "freedoom2" {
		t.Errorf("it should have moved on to the next one: %q", m.downloading)
	}
	// Division of roles: the status line says how the one just finished went, the bar says what
	// is coming down now.
	if !strings.Contains(m.status, "freedoom1 ready") {
		t.Errorf("status = %q", m.status)
	}
	if !strings.Contains(m.iwadBar(), "freedoom2") {
		t.Errorf("bar = %q", m.iwadBar())
	}

	// With the second one finished too, the queue empties and the outcome remains.
	after, _ = m.finished(doneMsg{action: actIWAD, id: "freedoom2"})
	m = after.(Model)
	if len(m.incoming) != 0 || m.downloading != "" {
		t.Errorf("queue = %v, under way = %q", m.incoming, m.downloading)
	}
	if !strings.Contains(m.status, "freedoom2 ready") {
		t.Errorf("status = %q", m.status)
	}

	// An IWAD that is not free is not downloaded: it stays a problem to solve by hand.
	if m.incoming["doom2"] {
		t.Error("doom2 is not free, it must not be downloaded")
	}
}

// At the first start the download bar sits under the list, not in its place: the games are visible
// and can be scrolled while Freedoom comes down.
func TestBarUnderTheList(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = updated.(Model)
	m.page = screenSearch // the library is empty of these: the games are on the search page

	// Before the server says how big it is, the bar cannot be drawn.
	if c := m.View().Content; !strings.Contains(c, "IWAD freedoom1") || !strings.Contains(c, "incoming") {
		t.Errorf("with the size unknown: %q", c)
	}

	after, _ := m.Update(progressMsg{action: actIWAD, id: "freedoom1", file: "freedoom-0.13.0.zip", done: 6 << 20, total: 24 << 20})
	m = after.(Model)
	c := m.View().Content
	if !strings.Contains(c, "6.0 MB of 24.0 MB") {
		t.Errorf("the bar does not show the progress: %q", c)
	}
	if !strings.Contains(c, "Own Game") {
		t.Error("the list has to stay visible while it downloads")
	}

	// Once everything is finished, the bar goes away.
	first, _ := m.finished(doneMsg{action: actIWAD, id: "freedoom1"})
	second, _ := first.(Model).finished(doneMsg{action: actIWAD, id: "freedoom2"})
	m = second.(Model)
	if c := m.View().Content; strings.Contains(c, "IWAD freedoom") && strings.Contains(c, "of 24.0 MB") {
		t.Errorf("the bar should have gone: %q", c)
	}
}

func TestFinishedOperation(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)
	m.busy = &job{action: actInstall, id: "0a5817a10bfe"}

	after, _ := m.finished(doneMsg{action: actInstall, id: "0a5817a10bfe", err: errors.New("disk full")})
	done := after.(Model)
	if done.busy != nil {
		t.Error("the operation should have come out as finished")
	}
	if done.err == nil || !strings.Contains(done.status, "failed") {
		t.Errorf("status = %q, err = %v", done.status, done.err)
	}

	m.busy = &job{action: actVerify, id: "0a5817a10bfe"}
	after, _ = m.finished(doneMsg{action: actVerify, id: "0a5817a10bfe"})
	done = after.(Model)
	if done.err != nil || !strings.Contains(done.status, "completed") {
		t.Errorf("status = %q, err = %v", done.status, done.err)
	}
}

func TestViewsAreNotEmpty(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = updated.(Model)
	m.page = screenSearch

	if v := m.View(); !strings.Contains(v.Content, "Own Game") || !v.AltScreen {
		t.Errorf("list view: altScreen=%v content=%q", v.AltScreen, v.Content)
	}

	// The detail shows the highlighted entry: it is chosen rather than trusting the order.
	_, i := find(t, m, "Own Game")
	m.results.Select(i)
	m.screen = screenDetail
	detail := m.View().Content
	for _, want := range []string{"Own Game", "Somebody", "game.pk3", "-iwad"} {
		if !strings.Contains(detail, want) {
			t.Errorf("the detail does not hold %q:\n%s", want, detail)
		}
	}

	m.screen = screenConfirm
	if c := m.View().Content; !strings.Contains(c, "Delete") || !strings.Contains(c, "saves") {
		t.Errorf("confirmation = %q", c)
	}

	m.screen = screenList
	m.busy = &job{action: actInstall, line: "copying mod.wad", file: "mod.wad", done: 50, total: 100}
	c := m.View().Content
	if !strings.Contains(c, "copying mod.wad") || !strings.Contains(c, "50 B of 100 B") {
		t.Errorf("job = %q", c)
	}
	// The list is no longer covered by a full-screen view.
	if !strings.Contains(c, "Own Game") {
		t.Errorf("the list should have stayed visible: %q", c)
	}
}

// Two downloads at once must not end up in the same bar: that was the real defect before, when the
// messages did not say which operation they came from.
func TestTwoProgressesDoNotMix(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m = updated.(Model)
	m.page = screenSearch

	// An installation asked for by the user while the bootstrap is still fetching an IWAD.
	m.busy = &job{action: actInstall, id: "0a5817a10bfe", line: "installation under way"}

	after, _ := m.Update(progressMsg{action: actIWAD, id: "freedoom1", file: "freedoom.zip", done: 1 << 20, total: 4 << 20})
	m = after.(Model)
	if m.busy.total != 0 {
		t.Errorf("the IWAD progress ended up in the installation bar: %+v", m.busy)
	}
	if m.downloadDone != 1<<20 || m.downloadTotal != 4<<20 {
		t.Errorf("IWAD bar = %d/%d", m.downloadDone, m.downloadTotal)
	}

	after, _ = m.Update(progressMsg{action: actInstall, id: "0a5817a10bfe", file: "mod.wad", done: 7, total: 10})
	m = after.(Model)
	if m.busy.done != 7 || m.busy.file != "mod.wad" {
		t.Errorf("installation bar = %+v", m.busy)
	}
	if m.downloadDone != 1<<20 {
		t.Errorf("the installation progress dirtied the IWAD bar: %d", m.downloadDone)
	}

	// Both bars are visible with their own numbers, and the list is still above them. The file
	// name is not looked for here: it belongs to the label on the left, which the log lines set,
	// and repeating it beside the bar was taking room away from the bar itself.
	c := stripANSI(m.View().Content)
	for _, want := range []string{"7 B of 10 B", "1.0 MB of 4.0 MB", "IWAD freedoom1", "Own Game"} {
		if !strings.Contains(c, want) {
			t.Errorf("%q is missing from the view:\n%s", want, c)
		}
	}
}

// With the built-in games the search is never empty: even with no catalogue of the user's,
// Freedoom Phase 1 and 2 remain, and the missing directory ends up among the problems.
func TestMissingCatalogue(t *testing.T) {
	_, l := testEnv(t)
	missing := filepath.Join(t.TempDir(), "missing")

	m := load(t, missing, l)
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = updated.(Model)
	// The two of them are installed by definition, so they are in the library and not among the
	// things left to install.
	if len(m.list.Items()) != 2 {
		t.Fatalf("the two built-in games should have remained: %d", len(m.list.Items()))
	}
	c := m.View().Content
	if !strings.Contains(c, "Freedoom Phase 2") {
		t.Errorf("the built-in games do not show up: %q", c)
	}

	// And the search, with nothing left to offer, says so instead of claiming the catalogue is
	// empty — which with two games in it would be a lie.
	m.page = screenSearch
	if c := stripANSI(m.View().Content); !strings.Contains(c, "Nothing left to install") {
		t.Errorf("the empty search does not explain itself: %q", c)
	}
	if !strings.Contains(c, "1 problem in the catalogue") {
		t.Errorf("the problem is not reported in the singular: %q", c)
	}
}

// noGamesView is only seen when there is nothing at all to show, but it has to stay correct.
func TestNoGamesView(t *testing.T) {
	_, l := testEnv(t)
	m := New("/some/directory", l, "/bin/echo")
	m.width = 100

	m.err = errors.New("open /some/directory: no such file or directory")
	if c := m.noGamesView(); !strings.Contains(c, "cannot be read") || !strings.Contains(c, "--catalog") {
		t.Errorf("with an error: %q", c)
	}

	m.err = nil
	if c := m.noGamesView(); !strings.Contains(c, "empty") || !strings.Contains(c, "/some/directory") {
		t.Errorf("with no error: %q", c)
	}
}

func TestHumanSize(t *testing.T) {
	for _, tt := range []struct {
		n    int64
		want string
	}{
		{512, "512 B"},
		{2048, "2.0 KB"},
		{5 << 20, "5.0 MB"},
		{3 << 30, "3.0 GB"},
	} {
		if got := humanSize(tt.n); got != tt.want {
			t.Errorf("humanSize(%d) = %q, want %q", tt.n, got, tt.want)
		}
	}
}

// A game with no files of its own — Freedoom, which plays off the shared IWAD — has nothing to
// install and nothing to check, and the only thing under games/<id>/ is what the user made. The
// verbs used to pretend otherwise: "d" offered to delete everything, while the only real effect
// was losing the saves and freeing no space at all.
func TestVerbsOnAGameWithNoFilesOfItsOwn(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)
	m.page = screenList
	m.list.Select(0)

	sel, ok := m.selected()
	if !ok || sel.ownFiles() {
		t.Fatal("a game with no files of its own was needed")
	}

	// i: nothing to install, and no job started. What says a job started is busy, which startJob
	// sets; the returned command is not a reliable sign, since a key can come back with commands
	// that have nothing to do with the verb.
	after, _ := m.Update(tea.KeyPressMsg{Code: 'i', Text: "i"})
	m = after.(Model)
	if m.busy != nil {
		t.Error("no installation should have started")
	}
	if !strings.Contains(m.status, "nothing to install") {
		t.Errorf("status = %q", m.status)
	}

	// v: the same.
	after, _ = m.Update(tea.KeyPressMsg{Code: 'v', Text: "v"})
	m = after.(Model)
	if m.busy != nil {
		t.Error("no check should have started")
	}
	if !strings.Contains(m.status, "nothing to check") {
		t.Errorf("status = %q", m.status)
	}

	// d with nothing of the user's on the disk: it says so instead of opening the confirmation.
	after, _ = m.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
	m = after.(Model)
	if m.screen == screenConfirm {
		t.Error("with nothing to delete the confirmation should not open")
	}
	if !strings.Contains(m.status, "nothing to delete") {
		t.Errorf("status = %q", m.status)
	}
}

// With saves on the disk the confirmation does open, but it promises only what it can deliver:
// the saves go, the IWAD stays in shared/.
func TestDeletingAGameThatOnlyHasSaves(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)
	m.page = screenList
	m.list.Select(0)
	g := m.list.Items()[0].(item).game

	// The user played and saved.
	if err := os.MkdirAll(l.Saves(g.ID), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.Saves(g.ID), "auto01.zds"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.list.SetItems(items(installedOnly(m.games, m.layout), m.layout, m.incoming))
	m.list.Select(0)

	after, _ := m.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
	m = after.(Model)
	if m.screen != screenConfirm {
		t.Fatalf("the confirmation should have opened: screen = %v", m.screen)
	}

	c := stripANSI(m.confirmView())
	if !strings.Contains(c, "Delete the saves") {
		t.Errorf("the dialog does not say what it deletes: %q", c)
	}
	if strings.Contains(c, "keep the saves") {
		t.Errorf("keeping the saves makes no sense here: %q", c)
	}
	if !strings.Contains(c, "shared/") {
		t.Errorf("it should say the IWAD stays: %q", c)
	}

	// Two answers, not three: there is nothing to remove alongside the saves.
	if n := len(m.confirmChoices()); n != 2 {
		t.Errorf("answers = %d, want 2", n)
	}
}

// The dialog is a dialog: it starts on the answer that does nothing, it is moved through and
// answered with enter, and while it is up no other key does anything else.
func TestTheDeletionDialogAnswers(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)
	m.page = screenList
	m.list.Select(0)
	g := m.list.Items()[0].(item).game
	if err := os.MkdirAll(l.Saves(g.ID), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.Saves(g.ID), "auto01.zds"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.list.SetItems(items(installedOnly(m.games, m.layout), m.layout, m.incoming))
	m.list.Select(0)

	open := func(t *testing.T) Model {
		t.Helper()
		after, _ := m.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
		opened := after.(Model)
		// Deleting cannot be undone, so the answer one arrives at without reading does nothing.
		if want := len(opened.confirmChoices()) - 1; opened.confirm != want {
			t.Fatalf("the cursor starts on %d, it has to start on Cancel (%d)", opened.confirm, want)
		}
		return opened
	}

	// Nothing gets past the dialog: tab does not open the detail underneath it.
	dlg := open(t)
	after, cmd := dlg.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if next := after.(Model); next.screen != screenConfirm || cmd != nil {
		t.Error("tab got past the dialog with the question still on screen")
	}

	// esc and q both answer nothing, and q above all does not close broom.
	for _, k := range []tea.KeyPressMsg{{Code: tea.KeyEsc}, {Code: 'q', Text: "q"}} {
		after, cmd := dlg.Update(k)
		next := after.(Model)
		if next.screen != screenList || next.busy != nil {
			t.Errorf("%v had to close the dialog without deleting anything", k)
		}
		if len(messages(t, cmd)) != 0 {
			t.Errorf("%v had to do nothing else", k)
		}
	}

	// enter on Cancel likewise.
	after, _ = dlg.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if next := after.(Model); next.screen != screenList || next.busy != nil {
		t.Error("enter on Cancel had to delete nothing")
	}

	// Moving up from Cancel reaches the answer that does delete, and enter takes it.
	dlg = open(t)
	up, _ := dlg.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	dlg = up.(Model)
	if dlg.confirm != 0 {
		t.Fatalf("with two answers, up from Cancel is the first: %d", dlg.confirm)
	}
	after, _ = dlg.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	next := after.(Model)
	if next.screen != screenList {
		t.Error("answering closes the dialog")
	}
	if next.busy == nil || next.busy.action != actDelete {
		t.Errorf("the deletion should have started: %+v", next.busy)
	}
}

// The store is a list of one line a game with a small box under it. Whatever the terminal size,
// what is drawn has to be exactly it: one line too many scrolls the top away and the tab bar is
// the first thing to go, one line too few is a game not shown.
func TestViewFitsTheTerminal(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)

	// With a job under way too: the bar and the file name it carries are the widest line broom
	// draws, and sizing the bar without counting them is how it used to run past the edge.
	m.busy = &job{action: actInstall, line: "copying something.wad", file: "something.wad", done: 5_000_000, total: 44_000_000}
	// And with an error that is two lines by itself. The footer has to be measured by what it
	// draws and not by how many entries it holds, or the screen goes up by a row.
	m.err = errors.New("first line of the trouble\n  and the command that puts it right")

	// The empty library and the full-screen views used to stop halfway down the screen, leaving
	// the footer floating in the middle of it.
	empty := load(t, dir, l)
	empty.list.SetItems(nil)

	for _, size := range [][2]int{{100, 30}, {80, 24}, {60, 20}, {40, 12}} {
		for _, c := range []struct {
			what   string
			model  Model
			page   screen
			screen screen
		}{
			{"library", m, screenList, screenList},
			{"search", m, screenSearch, screenSearch},
			{"empty library", empty, screenList, screenList},
			{"detail", m, screenList, screenDetail},
			{"confirmation", m, screenList, screenConfirm},
		} {
			c.model.page, c.model.screen = c.page, c.screen
			sized, _ := c.model.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			view := sized.(Model).View().Content
			if h := strings.Count(view, "\n") + 1; h != size[1] {
				t.Errorf("%dx%d, %s: %d lines drawn\n%s", size[0], size[1], c.what, h, view)
			}
			if w := lipgloss.Width(view); w > size[0] {
				t.Errorf("%dx%d, %s: %d columns drawn", size[0], size[1], c.what, w)
			}
			// Filling the screen with blank rows would pass the count above and still waste the
			// bottom of the terminal, which is exactly what the reserved footer lines did.
			lines := strings.Split(view, "\n")
			if last := strings.TrimSpace(stripANSI(lines[len(lines)-1])); last == "" {
				t.Errorf("%dx%d, %s: the last row of the screen is empty\n%s", size[0], size[1], c.what, view)
			}
		}
	}
}

// One game, one line. The default delegate gives every entry a title, a description under it and a
// blank line after: three rows a game turns the list into a stack of cards.
func TestOneLinePerGame(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)
	sized, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = sized.(Model)

	var lines []string
	for _, line := range strings.Split(stripANSI(m.list.View()), "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}

	for _, it := range m.list.Items() {
		g := it.(item)
		n := 0
		for _, line := range lines {
			if strings.Contains(line, g.game.Name) {
				n++
				if !strings.Contains(line, g.status(true)) {
					t.Errorf("the state is not on the same line as the name: %q", line)
				}
			}
		}
		if n != 1 {
			t.Errorf("%q is on %d lines, it has to be on one", g.game.Name, n)
		}
	}
}

// Each page holds games in one installation state, so writing that state on every one of its lines
// says nothing. What is worth a column is what the page does not already imply.
func TestTheStateIsNotRepeatedOnEveryLine(t *testing.T) {
	game := catalog.Game{Name: "Game", IWAD: "doom2"}

	for _, tc := range []struct {
		what    string
		it      item
		library bool
		want    string
	}{
		{"installed, in the library", item{state: store.Installed, iwadReady: true, game: game}, true, ""},
		{"not installed, in the search", item{state: store.NotInstalled, iwadReady: true, game: game}, false, ""},
		// The state that the page does not imply is exactly the one worth showing.
		{"needs updating, in the search", item{state: store.Outdated, iwadReady: true, game: game}, false, "needs updating"},
		{"installed, outside the library", item{state: store.Installed, iwadReady: true, game: game}, false, "installed"},
		// And what no page implies stays wherever it is.
		{"missing IWAD, in the library", item{state: store.Installed, game: game}, true, "IWAD doom2 missing"},
		{"missing IWAD, in the search", item{state: store.NotInstalled, game: game}, false, "IWAD doom2 missing"},
		{"both worth saying", item{state: store.Outdated, game: game}, false, "needs updating · IWAD doom2 missing"},
	} {
		if got := tc.it.status(tc.library); got != tc.want {
			t.Errorf("%s: status = %q, want %q", tc.what, got, tc.want)
		}
	}

	// On a narrow line the IWAD shrinks to a mark, and what the page implies still goes.
	narrow := item{state: store.Installed, game: game}
	if got := narrow.shortStatus(true); got != "!" {
		t.Errorf("short status in the library = %q", got)
	}
}

// The box under the list follows the selection, and stays the size it promised: two lines of text
// and a border around them, whatever the description holds.
func TestInfoBoxFollowsTheSelection(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)
	m.page = screenSearch
	sized, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = sized.(Model)

	_, i := find(t, m, "Own Game")
	m.results.Select(i)

	box := stripANSI(m.infoBox())
	for _, want := range []string{"Own Game", "Somebody"} {
		if !strings.Contains(box, want) {
			t.Errorf("the box does not hold %q:\n%s", want, box)
		}
	}
	if strings.Contains(box, "Freedoom") {
		t.Errorf("it is showing another game:\n%s", box)
	}
	if h := strings.Count(box, "\n") + 1; h != infoLines+2 {
		t.Errorf("the box is %d rows, it has to be %d", h, infoLines+2)
	}
}

// A store says what an install is about to cost, before it costs it. It says it where the decision
// is made — beside the game one is looking at — and only while it is still a decision: on a game
// already on the disk the number answers a question nobody is asking.
func TestTheBoxSaysWhatTheDownloadCosts(t *testing.T) {
	dir, l := testEnv(t)
	m := load(t, dir, l)
	sized, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = sized.(Model)
	m.page = screenSearch

	_, i := find(t, m, "Own Game")
	items := m.results.Items()
	it := items[i].(item)
	it.game.Files[0].Size = 44161687
	it.state = store.NotInstalled
	items[i] = it
	_ = m.results.SetItems(items)
	m.results.Select(i)

	if box := stripANSI(m.infoBox()); !strings.Contains(box, "42.1 MB") {
		t.Errorf("the box does not say what it weighs:\n%s", box)
	}

	// Installed, the same entry says nothing about downloading.
	it.state = store.Installed
	items[i] = it
	_ = m.results.SetItems(items)
	m.results.Select(i)
	if box := stripANSI(m.infoBox()); strings.Contains(box, "42.1 MB") {
		t.Errorf("an installed game must not advertise a download:\n%s", box)
	}
}
