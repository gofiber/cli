package internal

import (
	"context"
	"io"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func key(s string) tea.KeyMsg {
	switch s {
	case "up":
		return tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "ctrl+c":
		return tea.KeyMsg{Type: tea.KeyCtrlC}
	case " ":
		return tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
	default:
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
	}
}

func press(m *MultiSelect, keys ...string) tea.Cmd {
	var cmd tea.Cmd
	for _, k := range keys {
		_, cmd = m.Update(key(k))
	}
	return cmd
}

func Test_MultiSelect_New(t *testing.T) {
	t.Parallel()

	m := NewMultiSelect("title", []string{"a", "b", "c"}, "b", "unknown")

	assert.Equal(t, "title", m.title)
	assert.Equal(t, []bool{false, true, false}, m.selected)
	assert.Equal(t, []string{"b"}, m.choices())
	assert.NotNil(t, m.p)
	assert.Nil(t, m.Init())
}

func Test_MultiSelect_Selected_NoConsole(t *testing.T) {
	t.Parallel()

	_, err := NewMultiSelect("", []string{"a"}).Selected()
	require.Error(t, err)
}

func Test_MultiSelect_Run(t *testing.T) {
	t.Parallel()

	scripted := func(ctx context.Context, input string) *MultiSelect {
		m := NewMultiSelect("", []string{"a", "b", "c"}, "a")
		m.p = tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(strings.NewReader(input)), tea.WithOutput(io.Discard))
		return m
	}

	selected, err := scripted(t.Context(), "j \r").run()
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, selected)

	_, err = scripted(t.Context(), "\x03").run()
	require.ErrorIs(t, err, ErrSelectionCanceled)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = scripted(ctx, "").run()
	require.ErrorContains(t, err, "run selection")
}

func Test_MultiSelect_Update(t *testing.T) {
	t.Parallel()

	m := NewMultiSelect("", []string{"a", "b", "c"}, "a")

	assert.Nil(t, press(m, "up"))
	assert.Equal(t, 0, m.cursor)

	press(m, "down", "j", "down")
	assert.Equal(t, 2, m.cursor)

	press(m, " ")
	assert.Equal(t, []string{"a", "c"}, m.choices())

	press(m, "k", "x")
	assert.Equal(t, []string{"a", "b", "c"}, m.choices())

	press(m, "a")
	assert.Empty(t, m.choices())

	press(m, "a")
	assert.Equal(t, []string{"a", "b", "c"}, m.choices())

	assert.Nil(t, press(m, "z"))
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 80})
	assert.Nil(t, cmd)
	assert.Equal(t, []string{"a", "b", "c"}, m.choices())

	assert.NotNil(t, press(m, "enter"))
	assert.False(t, m.canceled)
}

func Test_MultiSelect_Cancel(t *testing.T) {
	t.Parallel()

	for _, k := range []string{"esc", "ctrl+c", "q"} {
		m := NewMultiSelect("", []string{"a"})
		assert.NotNil(t, press(m, k), k)
		assert.True(t, m.canceled, k)
	}
}

func Test_MultiSelect_NoOptions(t *testing.T) {
	t.Parallel()

	m := NewMultiSelect("", nil)
	press(m, "down", " ", "a")
	assert.Empty(t, m.choices())
	assert.Contains(t, m.View(), "enter confirm")
}

func Test_MultiSelect_View(t *testing.T) {
	t.Parallel()

	m := NewMultiSelect("Pick", []string{"a", "b"}, "b")
	press(m, "down")

	assert.Equal(t, "Pick\n\n  [ ] a\n> [x] b\n\n(↑/↓ move, space toggle, a all, enter confirm, esc cancel)\n", m.View())
}
