// Package tui is broom's on-screen interface: list of games, detail, installation and launching.
// Nothing slow ever runs inside Update: the operations live in goroutines and talk to the TUI
// through a channel of messages.
//
// The screen has two tabs. "Library" shows only the installed games, the ones that can be started
// straight away, and it is the one that opens first. "Search" queries a source (today the local
// catalogue, tomorrow the network too) and is there to find new things to install.
package tui

import (
	"fmt"
	"image"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/progress"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"broom/internal/catalog"
	"broom/internal/engine"
	"broom/internal/source"
	"broom/internal/store"
	"broom/internal/torrent"
)

// screen is the view currently shown.
type screen int

const (
	// screenList is the library: the games on the disk. It is what broom opens on, because that
	// is what one opens broom to do.
	screenList screen = iota
	// screenSearch is looking through the catalogue for something to install. It used to be the
	// second of two tabs, which put it in the way of everyone, all the time, to be used rarely:
	// it is a thing one goes and does, so it is opened with a key and takes the whole page.
	screenSearch
	screenDetail
	screenConfirm
)

type keyMap struct {
	Play, Install, Verify, Delete, Shortcut, Reload, Detail, Search, Back, Quit key.Binding
	// Move and Choose exist for the search page's help line. Moving is the list's own doing and
	// choosing is enter, which on that page installs rather than plays: both need saying there in
	// words that fit what they actually do.
	Move, Choose key.Binding
}

// ShortHelp is the line at the bottom of the library: everything one can do to a game one has.
func (k keyMap) ShortHelp() []key.Binding {
	return []key.Binding{k.Play, k.Install, k.Verify, k.Delete, k.Shortcut, k.Search, k.Detail, k.Reload, k.Quit}
}

func (k keyMap) FullHelp() [][]key.Binding { return [][]key.Binding{k.ShortHelp()} }

// searchKeys is the same map read for the search page. Playing, deleting and making a menu entry
// are all about a game one already has: offering them over a list of games one does not have is a
// help line that is wrong more often than right, and it pushes the keys that do work off the end.
type searchKeys keyMap

func (k searchKeys) ShortHelp() []key.Binding {
	return []key.Binding{k.Move, k.Choose, k.Detail, k.Back}
}

func (k searchKeys) FullHelp() [][]key.Binding { return [][]key.Binding{k.ShortHelp()} }

// helpKeys is the help of the page one is on.
func (m Model) helpKeys() help.KeyMap {
	if m.searching() {
		return searchKeys(m.keys)
	}
	return m.keys
}

func defaultKeys() keyMap {
	return keyMap{
		Play:    key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "play")),
		Install: key.NewBinding(key.WithKeys("i"), key.WithHelp("i", "install")),
		Verify:  key.NewBinding(key.WithKeys("v"), key.WithHelp("v", "check")),
		Delete:  key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "delete")),
		// "c" as in shortcut: creates the entry in the applications menu, or removes it.
		Shortcut: key.NewBinding(key.WithKeys("c"), key.WithHelp("c", "shortcut")),
		Reload:   key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "reload")),
		// "s" is the search, which is the thing one leaves the library to do. The detail goes
		// back on tab, where it was before the tabs existed and took that key from it.
		Search: key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "search")),
		Detail: key.NewBinding(key.WithKeys("tab", "shift+tab"), key.WithHelp("tab", "detail")),
		Back:   key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "library")),
		Move:   key.NewBinding(key.WithKeys("up", "down"), key.WithHelp("↑↓", "move")),
		Choose: key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "install")),
		Quit:   key.NewBinding(key.WithKeys("q", "ctrl+c"), key.WithHelp("q", "quit")),
	}
}

var (
	titleStyle     = lipgloss.NewStyle().Bold(true)
	errorStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	okStyle        = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	dimStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	labelStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("4"))
	activeTabStyle = lipgloss.NewStyle().Bold(true).Underline(true)
	boxStyle       = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("8")).Padding(0, 1)
	// The dialog is drawn over the list, so it needs a border that says where it starts and a
	// colour that says what it is about: nothing else in broom deletes anything.
	dialogStyle = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("1")).Padding(1, 2)
)

// infoLines is how many lines of text the box under the list holds. With the border that makes it
// four rows of the screen, and every row it takes is a game the list cannot show.
const infoLines = 2

// job describes the long operation under way.
type job struct {
	action      action
	id          string
	line        string
	file        string
	done, total int64
}

// Model is the state of the TUI.
type Model struct {
	catalogDir string
	layout     store.Layout
	engine     engine.Engine
	engineErr  error

	games    []catalog.Game
	problems []catalog.Problem

	// list is the Library, results are the outcome of the search. They are two separate lists and
	// not a single one changing content, so that each remembers where it had got to: switching
	// from one tab to the other does not lose the place one was looking at.
	list     list.Model
	results  list.Model
	input    textinput.Model
	spinner  spinner.Model
	progress progress.Model
	help     help.Model
	keys     keyMap

	// page is the list one is on, screenList or screenSearch. screen is what is actually drawn:
	// the page itself, or the detail or the dialog opened over it. Keeping the two apart is what
	// lets a detail opened from the search go back to the search and not to the library.
	page   screen
	screen screen
	width  int
	height int

	// query is the last search actually asked for, the one whose results are awaited, and
	// awaiting says its answer has not come back yet. With the local source that is over within
	// the same frame; with one that goes to the network it is what the field says out loud
	// instead of showing a stale count as though it were the new one.
	query    string
	awaiting bool
	// confirm is the answer the cursor is on in the deletion dialog.
	confirm int

	events chan tea.Msg
	busy   *job
	// incoming are the free IWADs that are missing: they are downloaded in the background, without
	// blocking the list, and downloading is the one being dealt with right now.
	incoming      map[string]bool
	downloading   string
	downloadDone  int64
	downloadTotal int64
	// playAfter remembers that the installation was asked for in order to play straight after.
	playAfter bool

	status string
	err    error
}

// New prepares the TUI. The catalogue is read in Init, not here.
func New(catalogDir string, l store.Layout, enginePath string) Model {
	lst := list.New(nil, compactDelegate{library: true}, 0, 0)
	// No title, no count, and no filter of its own. The list's "/" was a second way of searching:
	// undocumented, and narrower than the real one because it only looked at the lines already on
	// screen. Bubbles reserves a row for it whether it is in use or not, and with "s" opening a
	// search of the whole catalogue that row is better spent on a game.
	lst.SetShowTitle(false)
	lst.SetShowStatusBar(false)
	lst.SetShowHelp(false)
	lst.SetFilteringEnabled(false)
	// Quitting is handled by us, otherwise the list swallows q and esc.
	lst.KeyMap.Quit = key.NewBinding()

	results := list.New(nil, compactDelegate{}, 0, 0)
	results.SetShowTitle(false)
	results.SetShowStatusBar(false)
	results.SetShowHelp(false)
	results.KeyMap.Quit = key.NewBinding()
	// In the Search tab the list's own filter would give two overlapping searches working on
	// different things: the list's one only on the entries already on screen, ours on the source.
	results.SetFilteringEnabled(false)

	in := textinput.New()
	in.Prompt = searchPrompt
	in.Placeholder = "name, author or genre"

	eng, err := engine.Detect(enginePath)
	return Model{
		catalogDir: catalogDir,
		layout:     l,
		engine:     eng,
		engineErr:  err,
		list:       lst,
		results:    results,
		input:      in,
		spinner:    spinner.New(spinner.WithSpinner(spinner.MiniDot)),
		progress:   progress.New(progress.WithDefaultBlend()),
		help:       help.New(),
		keys:       defaultKeys(),
		events:     make(chan tea.Msg, 32),
		incoming:   map[string]bool{},
	}
}

// Run opens the TUI and keeps it open until it exits. On closing it also stops the torrent
// sharing: nothing must keep uploading after the user has closed broom.
func Run(catalogDir string, l store.Layout, enginePath string) error {
	defer torrent.CloseAll()

	_, err := tea.NewProgram(New(catalogDir, l, enginePath)).Run()
	return err
}

func (m Model) Init() tea.Cmd { return loadCatalog(m.catalogDir) }

// Update handles the message and then measures the screen again. The footer only draws the lines
// it has something to say on, so it grows and shrinks as broom works: sizing the list once at
// start up would leave the rows a finished download gives back empty for the rest of the session.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	updated, ok := next.(Model)
	if !ok {
		return next, cmd
	}
	updated.resize()
	return updated, cmd
}

// resize hands the list every row the rest of the screen is not using.
func (m *Model) resize() {
	if m.width <= 0 || m.height <= 0 {
		return
	}
	// What is left once the others have had their share: one row of tabs, the footer as tall as
	// it is right now, and the box with its border when there is room for it. Nothing is held
	// back — the list is what fills the screen, and a row left over is a game not shown. In the
	// Search tab one more goes to the search line.
	box := 0
	if m.roomForBox() {
		box = infoLines + 2
	}
	// The library fills the page on its own. The search has its line above the list, so its list
	// is one row shorter: each is sized for the page it is on, not for the taller of the two.
	height := max(m.height-(m.footerHeight()+box), 3)
	m.list.SetSize(m.width, height)
	m.results.SetSize(m.width, max(height-searchRows, 3))
	// The field has to hold the prompt, what is typed, a gap and the count, all inside the border
	// and its padding. Getting this wrong wraps the line and the field silently becomes four rows
	// instead of three, which pushes the footer off the bottom of the screen.
	m.input.SetWidth(max(m.width-4-len(searchPrompt)-1-countWidth, 10))
	// With no width the help does not shorten itself: on a narrow terminal the shortcuts would
	// wrap and mess the footer up.
	m.help.SetWidth(m.width)
}

func (m Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case catalogMsg:
		m.err = msg.err
		m.games, m.problems = msg.games, msg.problems
		for _, key := range missingFree(m.games, m.layout) {
			m.incoming[key] = true
		}
		cmds := m.refreshLists()
		if c := m.nextIWAD(); c != nil {
			cmds = append(cmds, c)
		}
		cmd := tea.Batch(cmds...)
		if n := len(m.problems); n > 0 {
			problem := "problems"
			if n == 1 {
				problem = "problem"
			}
			m.status = fmt.Sprintf("%d %s in the catalogue: broom validate", n, problem)
		}
		return m, cmd

	case resultsMsg:
		// An answer that does not concern the latest request is thrown away: with a slow source it
		// could arrive after a more recent search and replace its results.
		if msg.query != m.query {
			return m, nil
		}
		m.awaiting = false
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		cmd := m.results.SetItems(items(notInstalled(source.Games(msg.results), m.layout), m.layout, m.incoming))
		return m, cmd

	case shortcutMsg:
		m.err = msg.err
		switch {
		case msg.err != nil:
			m.status = "the shortcut could not be made"
		case msg.created:
			m.status = "shortcut created in " + msg.path
		default:
			m.status = "shortcut removed from the menu"
		}
		return m, nil

	case logMsg:
		// Sorted by operation: the bootstrap talks in the status line, everything else in the
		// line of its own bar.
		if msg.action == actIWAD {
			m.status = msg.text
		} else if m.busy != nil {
			m.busy.line = msg.text
		}
		return m, waitFor(m.events)

	case progressMsg:
		if msg.action == actIWAD {
			m.downloadDone, m.downloadTotal = msg.done, msg.total
		} else if m.busy != nil {
			m.busy.file, m.busy.done, m.busy.total = msg.file, msg.done, msg.total
		}
		return m, waitFor(m.events)

	case doneMsg:
		return m.finished(msg)

	case spinner.TickMsg:
		if m.busy == nil {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case tea.KeyPressMsg:
		return m.onKey(msg)
	}

	lst, cmd := m.activeList().Update(msg)
	m.setActiveList(lst)
	return m, cmd
}

// refreshLists rebuilds the two lists after something changed on the disk. The Library is worked
// out straight away; the results are asked of the source, because it is the source that decides
// what matches.
func (m *Model) refreshLists() []tea.Cmd {
	return []tea.Cmd{
		m.list.SetItems(items(installedOnly(m.games, m.layout), m.layout, m.incoming)),
		search(source.Local{Games: m.games}, m.query),
	}
}

// searching says whether the search is the thing on screen. The detail and the confirmation are
// opened over one list or the other and do not change which one that is.
func (m Model) searching() bool { return m.page == screenSearch }

// activeList is the list on screen.
func (m Model) activeList() list.Model {
	if m.searching() {
		return m.results
	}
	return m.list
}

// setActiveList writes back the list on screen.
func (m *Model) setActiveList(l list.Model) {
	if m.searching() {
		m.results = l
		return
	}
	m.list = l
}

// openSearch leaves the library for the search, with the cursor already in the line: whoever goes
// there, goes there to type. It did not use to, and the result was a line one could see, type into
// and get nothing out of.
func (m Model) openSearch() (tea.Model, tea.Cmd) {
	m.page, m.screen = screenSearch, screenSearch
	// The command is put aside before returning m, because Focus() changes m.input: working it
	// out inside the return would leave the order of the two things less than obvious.
	m.status = ""
	return m, m.input.Focus()
}

// closeSearch goes back to the library. The cursor leaves the line on the way out, otherwise "q"
// would stop quitting broom.
func (m Model) closeSearch() (tea.Model, tea.Cmd) {
	m.page, m.screen = screenList, screenList
	m.input.Blur()
	m.status = ""
	return m, nil
}

// nextIWAD starts the download of the next missing free IWAD, when none is already under way.
// It does not touch busy: the list stays usable while the file comes down.
func (m *Model) nextIWAD() tea.Cmd {
	if m.downloading != "" {
		return nil
	}
	for _, key := range slices.Sorted(maps.Keys(m.incoming)) {
		m.downloading = key
		m.downloadDone, m.downloadTotal = 0, 0
		return startIWAD(m.events, key, m.layout)
	}
	return nil
}

// finished closes the operation under way and refreshes the list.
func (m Model) finished(msg doneMsg) (tea.Model, tea.Cmd) {
	if msg.action == actIWAD {
		return m.finishedIWAD(msg)
	}

	act := msg.action
	m.busy = nil
	m.err = msg.err

	name := msg.id
	if g, ok := m.gameByID(msg.id); ok {
		name = g.Name
	}
	if msg.err == nil {
		m.status = fmt.Sprintf("%s: %s completed", name, act)
	} else {
		m.status = fmt.Sprintf("%s: %s failed", name, act)
	}

	cmds := m.refreshLists()
	if act == actInstall && msg.err == nil && m.playAfter {
		m.playAfter = false
		if g, ok := m.gameByID(msg.id); ok {
			m.busy = &job{action: actPlay, id: g.ID, line: "running"}
			cmds = append(cmds, startPlay(m.events, g, m.layout, m.engine), m.spinner.Tick)
		}
	} else {
		m.playAfter = false
	}
	return m, tea.Batch(cmds...)
}

// finishedIWAD closes the download of an IWAD and moves on to the next, when any are left.
func (m Model) finishedIWAD(msg doneMsg) (tea.Model, tea.Cmd) {
	delete(m.incoming, msg.id)
	m.downloading = ""
	m.downloadDone, m.downloadTotal = 0, 0
	if msg.err != nil {
		m.err = msg.err
		m.status = fmt.Sprintf("IWAD %s not downloaded", msg.id)
	} else {
		m.status = fmt.Sprintf("IWAD %s ready", msg.id)
	}

	cmds := m.refreshLists()
	if c := m.nextIWAD(); c != nil {
		cmds = append(cmds, c)
	}
	return m, tea.Batch(cmds...)
}

// onKey sorts the keys out by screen. While the list is filtering, nothing is touched.
func (m Model) onKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	// ctrl+c is the terminal's and not broom's: it goes through whatever is on screen.
	if msg.String() == "ctrl+c" {
		return m, tea.Quit
	}

	// What is drawn over the page answers first. The deletion dialog takes every key while it is
	// up, which is what makes it a dialog, and the detail has to answer even when it was opened
	// from the search, where the field would otherwise swallow the key that closes it.
	if m.screen == screenConfirm && m.busy == nil {
		return m.onKeyConfirm(msg)
	}
	if m.screen == screenDetail {
		if key.Matches(msg, m.keys.Back) || key.Matches(msg, m.keys.Detail) {
			m.screen = m.page
		}
		return m, nil
	}

	// On the search page the cursor never leaves the field, so the keys go there.
	if m.input.Focused() {
		return m.onKeySearch(msg)
	}

	if key.Matches(msg, m.keys.Quit) {
		return m, tea.Quit
	}

	if m.busy != nil {
		if key.Matches(msg, m.keys.Back) {
			m.status = "the operation under way cannot be cancelled yet"
		}
		return m, nil
	}
	return m.onKeyList(msg)
}

// onKeySearch handles the keys while the cursor is in the search line.
func (m Model) onKeySearch(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		return m.closeSearch()

	case "up", "down", "pgup", "pgdown", "home", "end":
		// The arrows move through the results while the letters keep going into the field. That
		// is the whole reason the cursor never leaves it: a page where typing and moving are two
		// modes has to be explained, and it was — in a line of status text that should never have
		// had to exist.
		lst, cmd := m.results.Update(msg)
		m.results = lst
		return m, cmd

	case "tab", "shift+tab":
		if _, ok := m.selected(); ok {
			m.screen = screenDetail
		}
		return m, nil

	case "enter":
		// Everything on this page is a game one does not have, so there is one thing to do to it.
		sel, ok := m.selected()
		switch {
		case !ok:
			return m, nil
		case m.busy != nil:
			m.status = "one operation at a time"
			return m, nil
		case !sel.ownFiles():
			m.status = "nothing to install: this game plays off the shared IWAD"
			return m, nil
		}
		return m.startJob(actInstall, sel.game, startInstall(m.events, sel.game, m.games, m.layout))
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)

	// The search runs at every keystroke. It was behind enter, and the result was a field one
	// typed into while nothing happened, which is not what a search box does anywhere else.
	//
	// What makes this safe with a source that is not instant is the guard already in the results
	// handler: an answer whose query is no longer the one being awaited is thrown away. That was
	// written for slow sources arriving out of order, and it is exactly what live typing needs.
	if q := m.input.Value(); q != m.query {
		m.query, m.awaiting, m.err = q, true, nil
		return m, tea.Batch(cmd, search(source.Local{Games: m.games}, q))
	}
	return m, cmd
}

func (m Model) onKeyList(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	sel, ok := m.selected()
	switch {
	case key.Matches(msg, m.keys.Reload):
		m.status = "catalogue reloaded"
		return m, loadCatalog(m.catalogDir)

	case key.Matches(msg, m.keys.Search):
		return m.openSearch()

	case !ok:
		// With no game selected the other actions make no sense.

	case key.Matches(msg, m.keys.Detail):
		m.screen = screenDetail
		return m, nil

	case key.Matches(msg, m.keys.Play):
		if m.engineErr != nil {
			m.err = m.engineErr
			return m, nil
		}
		if !sel.iwadReady {
			m.status = fmt.Sprintf("the IWAD %s is missing: broom iwad --import", sel.game.IWADKey())
			return m, nil
		}
		if sel.state != store.Installed {
			m.playAfter = true
			return m.startJob(actInstall, sel.game, startInstall(m.events, sel.game, m.games, m.layout))
		}
		return m.startJob(actPlay, sel.game, startPlay(m.events, sel.game, m.layout, m.engine))

	case key.Matches(msg, m.keys.Install):
		// A game with no files of its own has nothing to download: reporting "installation
		// completed" after doing nothing would be a lie.
		if !sel.ownFiles() {
			m.status = "nothing to install: this game plays off the shared IWAD"
			return m, nil
		}
		return m.startJob(actInstall, sel.game, startInstall(m.events, sel.game, m.games, m.layout))

	case key.Matches(msg, m.keys.Verify):
		if !sel.ownFiles() {
			m.status = "nothing to check: this game has no files of its own"
			return m, nil
		}
		return m.startJob(actVerify, sel.game, startVerify(m.events, sel.game, m.layout))

	case key.Matches(msg, m.keys.Delete):
		switch {
		case sel.ownFiles() && sel.state == store.NotInstalled:
			m.status = "there is nothing to delete"
			return m, nil
		case !sel.ownFiles() && !sel.hasSaves:
			// Nothing of its own on the disk, and the IWAD it plays with belongs to shared/.
			m.status = "there is nothing to delete: the IWAD stays in shared/"
			return m, nil
		}
		m.screen = screenConfirm
		// The cursor starts on "Cancel". Deleting a game is not undoable, so the answer one
		// arrives at by pressing enter without reading has to be the one that does nothing.
		m.confirm = max(len(m.confirmChoices())-1, 0)
		return m, nil

	case key.Matches(msg, m.keys.Shortcut):
		// A menu entry for a game that is not installed would give an icon failing on click.
		if sel.state != store.Installed {
			m.status = "the shortcut is made for an installed game"
			return m, nil
		}
		return m, shortcut(sel.game, m.catalogDir)
	}

	lst, cmd := m.activeList().Update(msg)
	m.setActiveList(lst)
	return m, cmd
}

func (m Model) onKeyConfirm(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	sel, ok := m.selected()
	choices := m.confirmChoices()
	if !ok || len(choices) == 0 {
		m.screen = m.page
		return m, nil
	}

	switch msg.String() {
	case "up", "k", "shift+tab":
		m.confirm = (m.confirm - 1 + len(choices)) % len(choices)
	case "down", "j", "tab":
		m.confirm = (m.confirm + 1) % len(choices)
	case "esc", "q":
		m.screen = m.page
		m.status = "deletion cancelled"
	case "enter", " ":
		c := choices[m.confirm]
		m.screen = m.page
		if c.stop {
			m.status = "deletion cancelled"
			return m, nil
		}
		return m.startJob(actDelete, sel.game, startDelete(m.events, sel.game, m.layout, c.keep))
	}
	return m, nil
}

// startJob marks the operation as under way and fires the command off.
func (m Model) startJob(a action, g catalog.Game, cmd tea.Cmd) (tea.Model, tea.Cmd) {
	m.err = nil
	m.busy = &job{action: a, id: g.ID, line: a.String() + " under way"}
	m.status = fmt.Sprintf("%s: %s", g.Name, a)
	return m, tea.Batch(cmd, m.spinner.Tick)
}

// selected returns the highlighted entry of the tab one is in.
func (m Model) selected() (item, bool) {
	it, ok := m.activeList().SelectedItem().(item)
	return it, ok
}

// gameByID looks a game up by id.
func (m Model) gameByID(id string) (catalog.Game, bool) {
	for _, g := range m.games {
		if g.ID == id {
			return g, true
		}
	}
	return catalog.Game{}, false
}

func (m Model) View() tea.View {
	var body string
	switch {
	case m.screen == screenConfirm:
		body = m.overlay(m.listView(), m.confirmView())
	case m.screen == screenDetail:
		body = m.wrap(m.detailView())
	default:
		body = m.listView()
	}

	// The body is what stretches: whatever the footer takes, everything above it fills the rest,
	// whether it is the list, the detail or a confirmation.
	if foot := m.footerHeight(); m.height > foot {
		body = lipgloss.NewStyle().Height(m.height - foot).Render(body)
	}
	screen := lipgloss.JoinVertical(lipgloss.Left, body, m.footer())
	// Nothing may stick out to the right. The help line is the one that does: bubbles adds the
	// last shortcut even when it no longer fits, as long as there is no room for its ellipsis
	// either, and a line one column too wide wraps and pushes the whole screen up.
	// The height is clamped as well, for the terminal so short that even the floors above cannot
	// be honoured: cutting the last rows keeps the list on screen, while letting it run over
	// scrolls the tabs and the first games off the top instead.
	if m.width > 0 && m.height > 0 {
		screen = lipgloss.NewStyle().MaxWidth(m.width).MaxHeight(m.height).Render(screen)
	}

	v := tea.NewView(screen)
	v.AltScreen = true
	v.WindowTitle = "broom"
	return v
}

// listView is the page one is on: the list, with the search line above it when that is what is
// being done, and the box under it. There is no tab bar any more — nothing to switch between.
func (m Model) listView() string {
	var parts []string
	if m.searching() {
		parts = append(parts, m.searchField())
	}

	lst := m.activeList()
	body := lst.View()
	if len(lst.Items()) == 0 {
		// The message stands where the list would have been and takes up as much room: an empty
		// library must not make the footer climb halfway up the screen.
		body = lipgloss.NewStyle().Height(lst.Height()).Render(m.wrap(m.emptyView()))
	}

	parts = append(parts, body)
	if m.roomForBox() {
		parts = append(parts, m.infoBox())
	}
	return strings.Join(parts, "\n")
}

// roomForBox says whether the screen is tall enough for the box under the list and a list worth
// the name at the same time: one row of tabs, three games, four rows of box and the footer at its
// shortest. Below that the box is the thing that goes — better three games and no box than one
// game and a box.
func (m Model) roomForBox() bool { return m.height >= 1+3+infoLines+2+1 }

// infoBox is the panel under the list: what is worth knowing about the game the cursor is on,
// before deciding to install it. It is deliberately small — two lines of text inside a border —
// because every row it takes is a row of the list, and the list is the thing being read. The rest
// of what broom knows about a game is one keystroke away in the detail view.
//
// There is no picture in it. The title screens are in the games' files and broom can read them —
// that is what internal/art and "broom cover" do — but a character cell holds at most six pixels,
// and a cover drawn that way is a smudge next to the thing it stands for. A real picture needs a
// terminal that takes sixel or the kitty graphics protocol, and the one this was written on takes
// neither.
//
// Nothing here touches the disk, so it costs nothing to redraw at every keystroke.
func (m Model) infoBox() string {
	// The style's width counts the border and the padding, so what is left for the text is four
	// columns less: one frame and one space on each side. Getting this wrong wraps the lines and
	// the box quietly grows past the four rows it is meant to take.
	box := boxStyle.Width(max(m.width, 24))
	w := max(m.width-4, 20)
	sel, ok := m.selected()
	if !ok {
		// A frame around nothing is worse than nothing, so with no game selected the box keeps
		// its rows and drops its border.
		return strings.Repeat("\n", infoLines+1)
	}

	// First line: who made it, at one end, and what it needs at the other. The name is already at
	// the top of the box's own line in the list, so what goes here is what the list leaves out.
	right := ""
	if key := sel.game.IWADKey(); key != "" {
		right = dimStyle.Render("IWAD " + key)
	} else {
		right = dimStyle.Render("own IWAD")
	}
	who := sel.game.Name
	if sel.game.Author != "" {
		who += " · " + sel.game.Author
	}
	head := spread(titleStyle.Render(truncate(who, w-lipgloss.Width(right)-1)), right, w)

	// The description comes out of a YAML block, so it arrives already broken into lines. Those
	// line breaks are not the author's wish, they are the width of the file: collapsing them lets
	// the text be cut to the box instead of keeping the ragged shape of the source.
	desc := dimStyle.Render(truncate(strings.Join(strings.Fields(sel.game.Description), " "), w))

	return box.Render(head + "\n" + desc)
}

// searchField is the line one types into, drawn as a field and not as a prompt: a border around
// it, and on the right what the typing is finding as it is typed.
func (m Model) searchField() string {
	n := len(m.results.Items())
	count := fmt.Sprintf("%d to install", n)
	switch {
	case m.awaiting:
		count = "searching…"
	case n == 1:
		count = "1 to install"
	case n == 0:
		count = "nothing found"
	}
	count = truncate(count, countWidth)

	w := max(m.width-4, 20)
	field := spread(m.input.View(), dimStyle.Render(count), w)
	return boxStyle.Width(max(m.width, 24)).Render(field)
}

const (
	// searchRows is how tall the field is, border included. The results list is sized around it.
	searchRows = 3
	// countWidth is the room kept on the right of the field for what the search is finding.
	countWidth = 14
	// searchPrompt is what the line typed into is introduced by, and is set on the input itself.
	searchPrompt = "search: "
)

// emptyView explains why the list is empty, which is a different matter on each of the two pages.
func (m Model) emptyView() string {
	if len(m.games) == 0 {
		return m.noGamesView()
	}
	if m.searching() {
		// The search leaves out what is already installed, so an empty page with a catalogue
		// behind it means one has everything, not that there is nothing. Saying "no games in the
		// catalogue" there would be a plain lie.
		switch {
		case m.query == "" && len(m.games) > 0:
			return strings.Join([]string{
				titleStyle.Render("Nothing left to install"),
				"",
				"Everything in the catalogue is already in the library.",
				"Press esc to go back to it.",
			}, "\n")
		case m.query == "":
			return titleStyle.Render("No games in the catalogue")
		}
		return strings.Join([]string{
			titleStyle.Render("No results for " + m.query),
			"",
			"The games already installed are not listed here: they are in the library.",
			"Press / to type again, esc to go back to it.",
		}, "\n")
	}
	return strings.Join([]string{
		titleStyle.Render("You have not installed anything yet"),
		"",
		"The library shows the games that are already on the disk and can be started.",
		"Press s to search the catalogue and find some to install.",
	}, "\n")
}

// wrap wraps the text to the width of the window: long lines, such as the engine's command line,
// would otherwise run over and mess the screen up.
func (m Model) wrap(s string) string {
	if m.width <= 0 {
		return s
	}
	return lipgloss.NewStyle().Width(m.width).Render(s)
}

// footerLines are the lines at the bottom of the screen: the shortcuts, what broom has to say,
// the bar of the operation under way and the bar of the IWAD coming in the background. Only the
// ones with something on them are there — a line kept empty as a placeholder is a row the list
// could have used, and three of them at the bottom of an idle screen is what the footer used to
// leave behind. The list always stays visible: no screen ever covers it.
func (m Model) footerLines() []string {
	lines := []string{m.help.View(m.helpKeys())}
	switch {
	case m.err != nil:
		lines = append(lines, errorStyle.Render("error: "+m.err.Error()))
	case m.status != "":
		lines = append(lines, dimStyle.Render(m.status))
	case m.engineErr != nil:
		lines = append(lines, errorStyle.Render(m.engineErr.Error()))
	}
	if bar := m.jobBar(); bar != "" {
		lines = append(lines, bar)
	}
	if bar := m.iwadBar(); bar != "" {
		lines = append(lines, bar)
	}
	return lines
}

func (m Model) footer() string { return strings.Join(m.footerLines(), "\n") }

// footerHeight is how many rows the footer takes on screen, which is not how many entries it has:
// one of them can be several lines by itself. An error that carries the command to put it right is
// the case in point, and counting the entries instead would push the screen up by a row.
func (m Model) footerHeight() int { return lipgloss.Height(m.footer()) }

// jobBar is the operation the user asked for: installation, check, game.
func (m Model) jobBar() string {
	if m.busy == nil {
		return ""
	}
	label := m.spinner.View() + " " + labelStyle.Render(m.busy.line)
	if m.busy.total <= 0 {
		return label
	}
	// Only the sizes go on the right. The name of the file is already in the label on the left,
	// and writing it twice takes room away from the one thing on the line that is worth having
	// wide, which is the bar.
	tail := dimStyle.Render(fmt.Sprintf("%s of %s", humanSize(m.busy.done), humanSize(m.busy.total)))

	// The bar gets everything the words leave it, and not a fixed share of the screen: the label
	// and the sizes are as long as they are, and a bar sized without counting them pushes the line
	// past the edge, where it wraps and shoves the whole screen up by one.
	bar := m.progress
	bar.SetWidth(max(m.width-lipgloss.Width(label)-lipgloss.Width(tail)-2, 10))
	return fmt.Sprintf("%s %s %s", label, bar.ViewAs(float64(m.busy.done)/float64(m.busy.total)), tail)
}

// iwadBar is the download going on in the background: at the first start it is Freedoom.
func (m Model) iwadBar() string {
	if m.downloading == "" {
		return ""
	}
	label := labelStyle.Render("IWAD " + m.downloading)
	if m.downloadTotal <= 0 {
		return label + " " + dimStyle.Render("incoming…")
	}
	tail := dimStyle.Render(fmt.Sprintf("%s of %s", humanSize(m.downloadDone), humanSize(m.downloadTotal)))
	bar := m.progress
	bar.SetWidth(max(m.width-lipgloss.Width(label)-lipgloss.Width(tail)-2, 10))
	return fmt.Sprintf("%s %s %s", label, bar.ViewAs(float64(m.downloadDone)/float64(m.downloadTotal)), tail)
}

// noGamesView explains why there is nothing at all. "No games" on its own would suggest an empty
// catalogue even when the directory does not exist in the first place.
func (m Model) noGamesView() string {
	lines := []string{titleStyle.Render("No games to show"), ""}
	if m.err != nil {
		lines = append(lines,
			errorStyle.Render("the catalogue cannot be read:"),
			"  "+m.err.Error(),
			"",
			"Create the directory with the games' YAML files inside,",
			"or start broom with --catalog DIRECTORY.",
		)
	} else {
		lines = append(lines,
			"The catalogue directory is empty:",
			"  "+m.catalogDir,
			"",
			"Every game is a .yaml file. `broom newid` generates the id to put inside,",
			"and `broom validate` checks that it is written properly.",
		)
	}
	if len(m.problems) > 0 {
		lines = append(lines, "", dimStyle.Render(fmt.Sprintf("%d files discarded because they are not valid: broom validate", len(m.problems))))
	}
	return strings.Join(lines, "\n")
}

// confirmChoice is one line of the deletion dialog: what it says, and what it does.
type confirmChoice struct {
	label string
	keep  bool // remove the files but leave the saves and the screenshots
	stop  bool // answer nothing and go back
}

// confirmChoices are the answers offered for the game the cursor is on.
//
// A game with no files of its own has nothing to uninstall: the only thing under games/<id>/ is
// what the user made, and the IWAD it plays with stays in shared/ for the other games. Offering
// "delete everything" there would promise space that is not freed, so that game is asked a
// different question with one answer fewer.
func (m Model) confirmChoices() []confirmChoice {
	sel, ok := m.selected()
	switch {
	case !ok:
		return nil
	case !sel.ownFiles():
		return []confirmChoice{
			{label: "Delete the saves and the screenshots"},
			{label: "Cancel", stop: true},
		}
	}
	return []confirmChoice{
		{label: "Delete everything, saves included"},
		{label: "Delete the files, keep the saves", keep: true},
		{label: "Cancel", stop: true},
	}
}

// confirmView draws the deletion dialog: what is about to go, where it is, and the answers. It is
// a box and not a screen of its own, because what is being deleted is the game the cursor is on
// and the list behind it is what says which one that is.
func (m Model) confirmView() string {
	sel, ok := m.selected()
	if !ok {
		return ""
	}
	w := min(max(m.width-8, 28), 56) // the text inside the box

	lines := []string{titleStyle.Render(truncate("Delete "+sel.game.Name+"?", w))}
	if !sel.ownFiles() {
		lines = append(lines,
			dimStyle.Render("The game itself has nothing to remove: it plays off the"),
			dimStyle.Render("shared IWAD, which stays in shared/ and frees nothing here."))
	}
	lines = append(lines, dimStyle.Render(truncate(m.layout.Game(sel.game.ID), w)), "")

	for i, c := range m.confirmChoices() {
		if i == m.confirm {
			lines = append(lines, titleStyle.Render("› "+c.label))
			continue
		}
		lines = append(lines, "  "+c.label)
	}
	lines = append(lines, "", dimStyle.Render("↑↓ choose · enter confirm · esc cancel"))

	return dialogStyle.Width(w + 4).Render(strings.Join(lines, "\n"))
}

// overlay puts the dialog on top of what is already drawn, in the middle of it. The list stays
// where it was underneath: a question about "this game" is answered more easily with the line it
// is about still on screen.
func (m Model) overlay(base, box string) string {
	h := m.height - m.footerHeight()
	if box == "" || m.width <= 0 || h <= 0 {
		return base
	}

	// Compose draws a layer over the whole canvas, which is what the screen underneath wants;
	// the dialog is drawn into a rectangle of its own instead, and that is what puts it in the
	// middle without wiping what is around it.
	bw, bh := lipgloss.Width(box), lipgloss.Height(box)
	x, y := max((m.width-bw)/2, 0), max((h-bh)/2, 0)

	c := lipgloss.NewCanvas(m.width, h)
	c.Compose(lipgloss.NewLayer(lipgloss.NewStyle().Width(m.width).Height(h).Render(base)))
	lipgloss.NewLayer(box).Draw(c, image.Rect(x, y, x+bw, y+bh))
	return c.Render()
}

func (m Model) detailView() string {
	sel, ok := m.selected()
	if !ok {
		return ""
	}
	g := sel.game

	lines := []string{titleStyle.Render(g.Name)}
	if g.Author != "" {
		lines = append(lines, dimStyle.Render(g.Author))
	}
	if d := strings.TrimSpace(g.Description); d != "" {
		lines = append(lines, "", d)
	}

	state := sel.state.String()
	if sel.playable() {
		state = okStyle.Render(state)
	}
	iwad := g.IWADKey()
	if iwad == "" {
		iwad = "the game's own"
	} else if !sel.iwadReady {
		iwad = errorStyle.Render(iwad + " (missing)")
	}

	lines = append(lines, "",
		labelStyle.Render("id:       ")+g.ID,
		labelStyle.Render("state:    ")+state,
		labelStyle.Render("iwad:     ")+iwad,
		labelStyle.Render("directory:")+" "+m.layout.Game(g.ID),
		labelStyle.Render("size:     ")+humanSize(diskUsage(m.layout.Game(g.ID))),
		"",
		labelStyle.Render("files:"),
	)
	for _, f := range g.InstalledFiles() {
		lines = append(lines, "  "+f.Path)
	}
	lines = append(lines, "", labelStyle.Render("command line:"))
	if m.engineErr != nil {
		lines = append(lines, "  "+errorStyle.Render(m.engineErr.Error()))
	} else {
		lines = append(lines, "  "+engine.Quote(m.engine.Argv(g, m.layout)))
	}
	return strings.Join(lines, "\n")
}

// diskUsage adds up the size of the files inside dir.
func diskUsage(dir string) int64 {
	var total int64
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil //nolint:nilerr // an unreadable directory must not stop the count
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

// humanSize formats the bytes readably.
func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for x := n / unit; x >= unit; x /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGT"[exp])
}
