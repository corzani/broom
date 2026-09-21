package tui

import (
	"fmt"
	"io"
	"strings"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// compactDelegate draws one game per line: the name on the left, what is known about it on the
// right, and a marker on the line the cursor is on.
//
// One line, not the two of the default delegate plus a blank one between them. A store is read by
// running down the names, and three lines a game means a screenful holds seven of them: the list
// stops being a list and becomes a stack of cards. What the second line used to say is in the box
// under the list, for the one game that is actually selected.
type compactDelegate struct {
	// library says this is the Library tab, where every game is installed by definition and the
	// state is therefore not worth a column. See item.status.
	library bool
}

func (compactDelegate) Height() int                         { return 1 }
func (compactDelegate) Spacing() int                        { return 0 }
func (compactDelegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }

func (d compactDelegate) Render(w io.Writer, m list.Model, index int, li list.Item) {
	it, ok := li.(item)
	if !ok {
		return
	}
	width := m.Width()
	if width < 8 {
		return
	}

	// The name is cut before it is coloured: cutting afterwards would fall in the middle of an
	// escape sequence. It is also the one that gives way, because which game a line is about can
	// be told from the start of its name, while a state word cut in half says nothing at all.
	// Half the line is the name's, and the state makes do with the rest. When it cannot, it drops
	// to its short form rather than eating into the name.
	status := it.status(d.library)
	if width-3-lipgloss.Width(status) < width/2 {
		status = it.shortStatus(d.library)
	}
	name := truncate(it.game.Name, width-3-lipgloss.Width(status))
	prefix := "  "
	if index == m.Index() {
		name, prefix = titleStyle.Render(name), "› "
	}
	fmt.Fprint(w, prefix+spread(name, it.statusStyle().Render(status), width-2))
}

// spread puts left at one end of a line w columns wide and right at the other, with at least one
// space between them. Both are drawn as they are: whatever does not fit is the caller's business,
// since only the caller knows which of the two can be cut.
func spread(left, right string, w int) string {
	gap := max(w-lipgloss.Width(left)-lipgloss.Width(right), 1)
	return left + strings.Repeat(" ", gap) + right
}

// truncate cuts s down to w columns, marking the cut with an ellipsis. Columns and not runes,
// because a name may hold a character that takes two of them. It works on plain text only.
func truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= w {
		return s
	}

	var b strings.Builder
	for _, r := range s {
		if lipgloss.Width(b.String()+string(r)) > w-1 {
			break
		}
		b.WriteRune(r)
	}
	return b.String() + "…"
}
