package internal

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/muesli/termenv"
)

var ErrSelectionCanceled = errors.New("selection canceled")

type MultiSelect struct {
	p        *tea.Program
	title    string
	options  []string
	selected []bool
	cursor   int
	canceled bool
}

func NewMultiSelect(title string, options []string, preselected ...string) *MultiSelect {
	m := &MultiSelect{
		title:    title,
		options:  options,
		selected: make([]bool, len(options)),
	}
	for i, option := range options {
		m.selected[i] = slices.Contains(preselected, option)
	}
	m.p = tea.NewProgram(m, tea.WithOutput(termenv.NewOutput(os.Stdout)))
	return m
}

func (m *MultiSelect) Selected() ([]string, error) {
	if _, err := checkConsole(); err != nil {
		return nil, fmt.Errorf("check console: %w", err)
	}
	return m.run()
}

func (m *MultiSelect) run() ([]string, error) {
	if _, err := m.p.Run(); err != nil {
		return nil, fmt.Errorf("run selection: %w", err)
	}
	if m.canceled {
		return nil, ErrSelectionCanceled
	}
	return m.choices(), nil
}

func (m *MultiSelect) choices() []string {
	choices := make([]string, 0, len(m.options))
	for i, option := range m.options {
		if m.selected[i] {
			choices = append(choices, option)
		}
	}
	return choices
}

func (*MultiSelect) Init() tea.Cmd {
	return nil
}

func (m *MultiSelect) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	switch {
	case key.Type == tea.KeyCtrlC || key.Type == tea.KeyEsc || isRune(key, 'q'):
		m.canceled = true
		return m, tea.Quit
	case key.Type == tea.KeyEnter:
		return m, tea.Quit
	case key.Type == tea.KeyUp || isRune(key, 'k'):
		m.cursor = max(m.cursor-1, 0)
	case key.Type == tea.KeyDown || isRune(key, 'j'):
		m.cursor = max(min(m.cursor+1, len(m.options)-1), 0)
	case key.Type == tea.KeySpace || isRune(key, 'x'):
		if len(m.options) > 0 {
			m.selected[m.cursor] = !m.selected[m.cursor]
		}
	case isRune(key, 'a'):
		all := !slices.Contains(m.selected, false)
		for i := range m.selected {
			m.selected[i] = !all
		}
	default:
	}
	return m, nil
}

func isRune(key tea.KeyMsg, r rune) bool {
	return key.Type == tea.KeyRunes && len(key.Runes) == 1 && key.Runes[0] == r
}

func (m *MultiSelect) View() string {
	lines := make([]string, 0, len(m.options))
	for i, option := range m.options {
		cursor, check := " ", " "
		if i == m.cursor {
			cursor = ">"
		}
		if m.selected[i] {
			check = "x"
		}
		lines = append(lines, fmt.Sprintf("%s [%s] %s\n", cursor, check, option))
	}
	return m.title + "\n\n" + strings.Join(lines, "") + "\n(↑/↓ move, space toggle, a all, enter confirm, esc cancel)\n"
}
