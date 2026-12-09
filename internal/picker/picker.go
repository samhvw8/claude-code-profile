package picker

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const maxVisibleItems = 10

type filterMode int

const (
	filterAll filterMode = iota
	filterChecked
	filterUnchecked
)

func (f filterMode) String() string {
	switch f {
	case filterChecked:
		return "checked"
	case filterUnchecked:
		return "unchecked"
	default:
		return "all"
	}
}

// Item represents a selectable item.
type Item struct {
	ID       string
	Label    string
	Selected bool
}

// Tab represents a tab with items to select.
type Tab struct {
	Name     string
	Items    []Item
	cursor   int
	offset   int
	selected map[string]bool
}

type pickerModel struct {
	title       string
	tabs        []Tab
	currentTab  int
	showTabs    bool
	multiSelect bool
	done        bool
	quitting    bool
	searchInput textinput.Model
	searching   bool
	filter      filterMode
}

type keyBindings struct {
	Up, Down, Left, Right, Toggle, All, Filter, Search, Confirm, Quit key.Binding
}

var navKeys = keyBindings{
	Up:      key.NewBinding(key.WithKeys("up", "k")),
	Down:    key.NewBinding(key.WithKeys("down", "j")),
	Left:    key.NewBinding(key.WithKeys("left", "h")),
	Right:   key.NewBinding(key.WithKeys("right", "l")),
	Toggle:  key.NewBinding(key.WithKeys(" ", "tab")),
	All:     key.NewBinding(key.WithKeys("a")),
	Filter:  key.NewBinding(key.WithKeys("f")),
	Search:  key.NewBinding(key.WithKeys("/")),
	Confirm: key.NewBinding(key.WithKeys("enter")),
	Quit:    key.NewBinding(key.WithKeys("q", "ctrl+c")),
}

func newPickerModel(title string, tabs []Tab, showTabs, multiSelect bool) pickerModel {
	for i := range tabs {
		tabs[i].selected = make(map[string]bool)
		for j, item := range tabs[i].Items {
			if item.Selected {
				tabs[i].selected[item.ID] = true
				if !multiSelect && tabs[i].cursor == 0 {
					tabs[i].cursor = j
				}
			}
		}
	}
	ti := textinput.New()
	ti.Placeholder = "Type to search..."
	ti.CharLimit = 50
	ti.Width = 40
	return pickerModel{
		title:       title,
		tabs:        tabs,
		showTabs:    showTabs,
		multiSelect: multiSelect,
		searchInput: ti,
	}
}

func (m pickerModel) IsQuitting() bool { return m.quitting }
func (m pickerModel) Init() tea.Cmd    { return nil }

func (m pickerModel) filteredItems(tab *Tab) []Item {
	var filtered []Item
	for _, item := range tab.Items {
		if m.multiSelect {
			if m.filter == filterChecked && !tab.selected[item.ID] {
				continue
			}
			if m.filter == filterUnchecked && tab.selected[item.ID] {
				continue
			}
		}
		filtered = append(filtered, item)
	}
	if q := m.searchInput.Value(); q != "" {
		return sortByFuzzyScore(filtered, q)
	}
	return filtered
}

func (m *pickerModel) adjustScroll() {
	tab := &m.tabs[m.currentTab]
	n := len(m.filteredItems(tab))
	if tab.cursor >= n {
		tab.cursor = n - 1
	}
	if tab.cursor < 0 {
		tab.cursor = 0
	}
	if tab.cursor < tab.offset {
		tab.offset = tab.cursor
	}
	if tab.cursor >= tab.offset+maxVisibleItems {
		tab.offset = tab.cursor - maxVisibleItems + 1
	}
	if maxOff := max(n-maxVisibleItems, 0); tab.offset > maxOff {
		tab.offset = maxOff
	}
	if tab.offset < 0 {
		tab.offset = 0
	}
}

func (m *pickerModel) moveCursor(delta int) {
	tab := &m.tabs[m.currentTab]
	n := len(m.filteredItems(tab))
	if n == 0 {
		return
	}
	if delta < 0 {
		if tab.cursor > 0 {
			tab.cursor--
		} else {
			tab.cursor = n - 1
		}
		m.adjustScroll()
		return
	}
	if tab.cursor < n-1 {
		tab.cursor++
		m.adjustScroll()
	} else {
		tab.cursor = 0
		tab.offset = 0
	}
}

func (m *pickerModel) toggleCurrent() {
	if !m.multiSelect {
		return
	}
	tab := &m.tabs[m.currentTab]
	items := m.filteredItems(tab)
	if len(items) > 0 && tab.cursor < len(items) {
		id := items[tab.cursor].ID
		tab.selected[id] = !tab.selected[id]
	}
}

func (m pickerModel) updateState(msg tea.Msg) (pickerModel, tea.Cmd) {
	keyMsg, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	tab := &m.tabs[m.currentTab]
	if m.searching {
		switch keyMsg.String() {
		case "esc":
			m.searching = false
			m.searchInput.SetValue("")
			m.searchInput.Blur()
			tab.cursor, tab.offset = 0, 0
		case "enter":
			m.done = true
			return m, tea.Quit
		case "up":
			m.moveCursor(-1)
		case "down":
			m.moveCursor(1)
		case "tab":
			m.toggleCurrent()
		default:
			var cmd tea.Cmd
			m.searchInput, cmd = m.searchInput.Update(keyMsg)
			tab.cursor, tab.offset = 0, 0
			return m, cmd
		}
		return m, nil
	}

	switch {
	case key.Matches(keyMsg, navKeys.Quit):
		m.quitting = true
		return m, tea.Quit
	case key.Matches(keyMsg, navKeys.Search):
		m.searching = true
		m.searchInput.Focus()
		return m, textinput.Blink
	case key.Matches(keyMsg, navKeys.Left) && m.showTabs && m.currentTab > 0:
		m.currentTab--
		m.searchInput.SetValue("")
	case key.Matches(keyMsg, navKeys.Right) && m.showTabs && m.currentTab < len(m.tabs)-1:
		m.currentTab++
		m.searchInput.SetValue("")
	case key.Matches(keyMsg, navKeys.Up):
		m.moveCursor(-1)
	case key.Matches(keyMsg, navKeys.Down):
		m.moveCursor(1)
	case key.Matches(keyMsg, navKeys.Toggle):
		m.toggleCurrent()
	case key.Matches(keyMsg, navKeys.All) && m.multiSelect:
		items := m.filteredItems(tab)
		allSelected := true
		for _, it := range items {
			if !tab.selected[it.ID] {
				allSelected = false
				break
			}
		}
		for _, it := range items {
			tab.selected[it.ID] = !allSelected
		}
	case key.Matches(keyMsg, navKeys.Filter) && m.multiSelect:
		m.filter = (m.filter + 1) % 3
		tab.cursor, tab.offset = 0, 0
	case key.Matches(keyMsg, navKeys.Confirm):
		m.done = true
		return m, tea.Quit
	}
	return m, nil
}

func (m pickerModel) View() string {
	if m.done || m.quitting {
		return ""
	}
	var b strings.Builder
	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("69"))
	activeTabStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212")).Underline(true)
	inactiveTabStyle := lipgloss.NewStyle().Faint(true)
	selectedStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("42"))
	cursorStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("212"))
	faintStyle := lipgloss.NewStyle().Faint(true)
	scrollStyle := lipgloss.NewStyle().Faint(true).Foreground(lipgloss.Color("240"))

	b.WriteString(titleStyle.Render(m.title))
	if m.showTabs {
		b.WriteString("\n\n")
		var tabNames []string
		for i, tab := range m.tabs {
			cnt := 0
			for _, it := range tab.Items {
				if tab.selected[it.ID] {
					cnt++
				}
			}
			label := tab.Name
			if i == m.currentTab {
				label = activeTabStyle.Render(label)
			} else {
				label = inactiveTabStyle.Render(label)
			}
			tabNames = append(tabNames, label+" "+faintStyle.Render(fmt.Sprintf("(%d/%d)", cnt, len(tab.Items))))
		}
		b.WriteString(strings.Join(tabNames, "  │  "))
		if m.filter != filterAll {
			b.WriteString("  " + lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Render(fmt.Sprintf("[filter: %s]", m.filter)))
		}
		b.WriteString("\n" + strings.Repeat("─", 60))
	} else if m.multiSelect {
		cnt := 0
		for _, it := range m.tabs[0].Items {
			if m.tabs[0].selected[it.ID] {
				cnt++
			}
		}
		b.WriteString(" " + faintStyle.Render(fmt.Sprintf("(%d selected)", cnt)))
		if m.filter != filterAll {
			b.WriteString(" " + lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Render(fmt.Sprintf("[filter: %s]", m.filter)))
		}
	}
	b.WriteString("\n")

	if m.searching {
		b.WriteString("\n🔍 " + m.searchInput.View() + "\n")
	} else if m.searchInput.Value() != "" {
		b.WriteString("\n" + faintStyle.Render(fmt.Sprintf("Filter: %s (press / to edit, esc to clear)", m.searchInput.Value())) + "\n")
	}
	b.WriteString("\n")

	tab := m.tabs[m.currentTab]
	items := m.filteredItems(&tab)
	if len(items) == 0 {
		msg := "  (no items)"
		if m.searchInput.Value() != "" {
			msg = "  (no matching items)"
		}
		b.WriteString(faintStyle.Render(msg) + "\n")
	} else {
		if tab.offset > 0 {
			b.WriteString(scrollStyle.Render(fmt.Sprintf("  ↑ %d more above", tab.offset)) + "\n")
		}
		end := min(tab.offset+maxVisibleItems, len(items))
		for i := tab.offset; i < end; i++ {
			item := items[i]
			if !m.multiSelect {
				if i == tab.cursor {
					b.WriteString(cursorStyle.Render("> ") + selectedStyle.Render(item.Label) + "\n")
				} else {
					b.WriteString("  " + item.Label + "\n")
				}
				continue
			}
			cursor := "  "
			if i == tab.cursor {
				cursor = cursorStyle.Render("> ")
			}
			checked := "[ ]"
			if tab.selected[item.ID] {
				checked = selectedStyle.Render("[x]")
			}
			b.WriteString(fmt.Sprintf("%s%s %s\n", cursor, checked, item.Label))
		}
		if rem := len(items) - end; rem > 0 {
			b.WriteString(scrollStyle.Render(fmt.Sprintf("  ↓ %d more below", rem)) + "\n")
		}
	}

	b.WriteString("\n")
	switch {
	case !m.multiSelect && m.searching:
		b.WriteString(faintStyle.Render("↑/↓: navigate • enter: select • esc: clear"))
	case !m.multiSelect:
		b.WriteString(faintStyle.Render("↑/↓: navigate • /: search • enter: select • q: quit"))
	case m.searching:
		b.WriteString(faintStyle.Render("↑/↓: navigate • tab: toggle • enter: confirm • esc: clear"))
	case m.showTabs:
		b.WriteString(faintStyle.Render("←/→: switch tab • ↑/↓: navigate • space: toggle • a: all/none • f: filter • /: search • enter: confirm • q: quit"))
	default:
		b.WriteString(faintStyle.Render("↑/↓: navigate • space: toggle • a: all/none • f: filter • /: search • enter: confirm • q: quit"))
	}
	return b.String()
}

// Model is the Bubble Tea model for multi-select picker.
type Model struct{ pickerModel }

// SingleModel is the Bubble Tea model for single-select picker.
type SingleModel struct{ pickerModel }

// TabbedModel is the Bubble Tea model for multi-tab multi-select picker.
type TabbedModel struct{ pickerModel }

func New(title string, items []Item) Model {
	return Model{newPickerModel(title, []Tab{{Items: items}}, false, true)}
}
func NewSingle(title string, items []Item) SingleModel {
	return SingleModel{newPickerModel(title, []Tab{{Items: items}}, false, false)}
}
func NewTabbed(tabs []Tab) TabbedModel {
	return TabbedModel{newPickerModel("Create Profile - Select Items", tabs, true, true)}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	pm, cmd := m.updateState(msg)
	return Model{pm}, cmd
}
func (m SingleModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	pm, cmd := m.updateState(msg)
	return SingleModel{pm}, cmd
}
func (m TabbedModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	pm, cmd := m.updateState(msg)
	return TabbedModel{pm}, cmd
}

func (m Model) Selected() []string {
	var out []string
	for _, it := range m.tabs[0].Items {
		if m.tabs[0].selected[it.ID] {
			out = append(out, it.ID)
		}
	}
	return out
}

func (m SingleModel) Selected() string {
	items := m.filteredItems(&m.tabs[0])
	if len(items) > 0 && m.tabs[0].cursor < len(items) {
		return items[m.tabs[0].cursor].ID
	}
	return ""
}

func (m TabbedModel) GetTabSelections() map[string][]string {
	out := make(map[string][]string, len(m.tabs))
	for _, tab := range m.tabs {
		var sel []string
		for _, it := range tab.Items {
			if tab.selected[it.ID] {
				sel = append(sel, it.ID)
			}
		}
		out[tab.Name] = sel
	}
	return out
}

// Run runs the multi-select picker and returns selected item IDs.
func Run(title string, items []Item) ([]string, error) {
	fm, err := tea.NewProgram(New(title, items)).Run()
	if err != nil {
		return nil, err
	}
	res := fm.(Model)
	if res.IsQuitting() {
		return nil, nil
	}
	return res.Selected(), nil
}

// RunSingle runs the single-select picker and returns selected item ID.
func RunSingle(title string, items []Item) (string, error) {
	fm, err := tea.NewProgram(NewSingle(title, items)).Run()
	if err != nil {
		return "", err
	}
	res := fm.(SingleModel)
	if res.IsQuitting() {
		return "", nil
	}
	return res.Selected(), nil
}

// RunTabbed runs the tabbed picker and returns selected items per tab.
func RunTabbed(tabs []Tab) (map[string][]string, error) {
	fm, err := tea.NewProgram(NewTabbed(tabs)).Run()
	if err != nil {
		return nil, err
	}
	res := fm.(TabbedModel)
	if res.IsQuitting() {
		return nil, nil
	}
	return res.GetTabSelections(), nil
}
