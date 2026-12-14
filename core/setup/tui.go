package setup

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/lipgloss"
	"golang.org/x/term"
)

// The picker reads keys itself in raw mode (golang.org/x/term) instead of using
// a TUI framework: Bubble Tea queries the terminal background in its package
// init, which would make every nod command (nod exec included) write an OSC
// query to the terminal and possibly stall waiting for the answer.

// Display names shown in the picker and the results.
var displayNames = map[string]string{
	"claude-code":  "Claude Code",
	"opencode":     "OpenCode",
	"codex":        "Codex",
	"pi":           "Pi",
	"gentle-shell": "Gentle Shell",
	"antigravity":  "Antigravity",
}

// Mid-tone colours read on light and dark backgrounds alike, so nothing ever
// has to ask the terminal for its background.
var (
	accent     = lipgloss.Color("#8B5CF6")
	green      = lipgloss.Color("#22C55E")
	red        = lipgloss.Color("#EF4444")
	yellow     = lipgloss.Color("#EAB308")
	dim        = lipgloss.Color("#808080")
	titleStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#FFFFFF")).Background(accent).Padding(0, 1)
	subStyle   = lipgloss.NewStyle().Foreground(dim)
	cursorSty  = lipgloss.NewStyle().Foreground(accent).Bold(true)
	nameSty    = lipgloss.NewStyle().Bold(true)
	checkOn    = lipgloss.NewStyle().Foreground(green).Bold(true)
	checkOff   = lipgloss.NewStyle().Foreground(dim)
	tagFound   = lipgloss.NewStyle().Foreground(green)
	tagMissing = lipgloss.NewStyle().Foreground(dim).Italic(true)
	keySty     = lipgloss.NewStyle().Foreground(accent).Bold(true)
	helpSty    = lipgloss.NewStyle().Foreground(dim)
	warnSty    = lipgloss.NewStyle().Foreground(yellow)
	frameSty   = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent).Padding(1, 2)
)

// picker is the state of the agent multi-select.
type picker struct {
	names     []string
	installed map[string]bool
	selected  map[string]bool
	cursor    int
	done      bool // confirmed with enter
	quit      bool // aborted
	notice    string
}

func newPicker(all, detected []string) picker {
	p := picker{names: all, installed: map[string]bool{}, selected: map[string]bool{}}
	for _, n := range detected {
		p.installed[n] = true
		p.selected[n] = true
	}
	return p
}

// handle applies one key: "up", "down", "home", "end", "enter", "esc",
// "ctrl+c", " " or a printable character.
func (p picker) handle(key string) picker {
	p.notice = ""
	switch key {
	case "up", "k":
		p.cursor = (p.cursor - 1 + len(p.names)) % len(p.names)
	case "down", "j", "tab":
		p.cursor = (p.cursor + 1) % len(p.names)
	case "home", "g":
		p.cursor = 0
	case "end", "G":
		p.cursor = len(p.names) - 1
	case " ", "x":
		n := p.names[p.cursor]
		if !p.installed[n] {
			p.notice = displayNames[n] + " is not installed: install its CLI first"
			break
		}
		p.selected[n] = !p.selected[n]
	case "a":
		// Select every installed agent, or clear them all if all are on.
		all := true
		for _, n := range p.names {
			if p.installed[n] && !p.selected[n] {
				all = false
			}
		}
		for _, n := range p.names {
			if p.installed[n] {
				p.selected[n] = !all
			}
		}
	case "enter":
		if len(p.chosen()) == 0 {
			p.notice = "nothing selected: press space to pick an agent, q to quit"
			break
		}
		p.done = true
	case "q", "esc", "ctrl+c":
		p.quit = true
	}
	return p
}

// chosen returns the selected agents in display order.
func (p picker) chosen() []string {
	var out []string
	for _, n := range p.names {
		if p.selected[n] {
			out = append(out, n)
		}
	}
	return out
}

func (p picker) View() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("nod setup") + "\n")
	b.WriteString(subStyle.Render("Choose the agents nod should be installed into") + "\n\n")
	for i, n := range p.names {
		cursor := "  "
		if i == p.cursor {
			cursor = cursorSty.Render("❯ ")
		}
		box := checkOff.Render("○")
		if p.selected[n] {
			box = checkOn.Render("◉")
		}
		name := fmt.Sprintf("%-13s", displayNames[n])
		tag := tagFound.Render("detected")
		switch {
		case !p.installed[n]:
			name = subStyle.Render(name)
			box = checkOff.Render("·")
			tag = tagMissing.Render("not installed")
		case i == p.cursor:
			name = cursorSty.Render(name)
		default:
			name = nameSty.Render(name)
		}
		fmt.Fprintf(&b, "%s%s  %s %s\n", cursor, box, name, tag)
	}
	b.WriteString("\n")
	if p.notice != "" {
		b.WriteString(warnSty.Render("! "+p.notice) + "\n")
	} else {
		b.WriteString(subStyle.Render(fmt.Sprintf("%d selected", len(p.chosen()))) + "\n")
	}
	help := []string{
		keySty.Render("↑/k ↓/j") + helpSty.Render(" move"),
		keySty.Render("space") + helpSty.Render(" toggle"),
		keySty.Render("a") + helpSty.Render(" all"),
		keySty.Render("enter") + helpSty.Render(" install"),
		keySty.Render("q") + helpSty.Render(" quit"),
	}
	b.WriteString(strings.Join(help, helpSty.Render("  ·  ")))
	return frameSty.Render(b.String()) + "\n"
}

// decodeKeys splits one raw read (fast typing can deliver several keys at
// once) into key names.
func decodeKeys(b []byte) []string {
	if len(b) > 0 && b[0] == 0x1b {
		return []string{decodeKey(b)}
	}
	var keys []string
	for i := range b {
		if k := decodeKey(b[i : i+1]); k != "" {
			keys = append(keys, k)
		}
	}
	return keys
}

// decodeKey turns one raw read from the terminal into a key name.
func decodeKey(b []byte) string {
	switch {
	case len(b) == 0:
		return ""
	case len(b) >= 3 && b[0] == 0x1b && (b[1] == '[' || b[1] == 'O'):
		switch b[2] {
		case 'A':
			return "up"
		case 'B':
			return "down"
		case 'H':
			return "home"
		case 'F':
			return "end"
		}
		return ""
	case b[0] == 0x1b:
		return "esc"
	case b[0] == 0x03:
		return "ctrl+c"
	case b[0] == '\r' || b[0] == '\n':
		return "enter"
	case b[0] == '\t':
		return "tab"
	}
	return string(b[:1])
}

const (
	hideCursor = "\x1b[?25l"
	showCursor = "\x1b[?25h"
	clearLine  = "\r\x1b[2K"
)

// runPicker shows the picker on the terminal in raw mode and returns the
// confirmed choice. in must be a terminal (Run checks isTerminal first).
func runPicker(all, detected []string, in io.Reader, out io.Writer) ([]string, bool, error) {
	f, ok := in.(*os.File)
	if !ok {
		return nil, false, fmt.Errorf("the picker needs a terminal")
	}
	state, err := term.MakeRaw(int(f.Fd()))
	if err != nil {
		return nil, false, err
	}
	defer term.Restore(int(f.Fd()), state)

	p := newPicker(all, detected)
	lines := 0
	draw := func() {
		if lines > 0 {
			fmt.Fprintf(out, "\x1b[%dA\r\x1b[J", lines) // back to the top, clear below
		}
		view := p.View()
		lines = strings.Count(view, "\n")
		// Raw mode: a bare \n does not return the carriage.
		io.WriteString(out, strings.ReplaceAll(view, "\n", "\r\n"))
	}
	io.WriteString(out, hideCursor)
	defer io.WriteString(out, showCursor)
	draw()
	buf := make([]byte, 16)
	for !p.done && !p.quit {
		n, err := f.Read(buf)
		if err != nil {
			p.quit = true
			break
		}
		for _, key := range decodeKeys(buf[:n]) {
			p = p.handle(key)
		}
		draw()
	}
	// Leave no picker behind: the results take its place.
	fmt.Fprintf(out, "\x1b[%dA\r\x1b[J", lines)
	if !p.done {
		return nil, false, nil
	}
	return p.chosen(), true, nil
}

var spinFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// spin animates "<spinner> <name> <label>" on one line while work runs, then
// clears the line so the caller can print the result in its place.
func spin(out io.Writer, name, label string, work func()) {
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		tick := time.NewTicker(80 * time.Millisecond)
		defer tick.Stop()
		for i := 0; ; i++ {
			fmt.Fprintf(out, "%s%s %s %s", clearLine,
				cursorSty.Render(spinFrames[i%len(spinFrames)]),
				nameSty.Render(fmt.Sprintf("%-13s", displayNames[name])),
				subStyle.Render(label))
			select {
			case <-stop:
				io.WriteString(out, clearLine)
				return
			case <-tick.C:
			}
		}
	}()
	io.WriteString(out, hideCursor)
	work()
	close(stop)
	wg.Wait()
	io.WriteString(out, showCursor)
}

// resultLine renders one agent's outcome; styled only after the picker.
func resultLine(styled bool, name, status, detail string) string {
	if !styled {
		if status == "failed" {
			return fmt.Sprintf("%s: failed: %s", name, detail) // scripts match "failed:"
		}
		if detail != "" {
			return fmt.Sprintf("%s: %s (%s)", name, status, detail)
		}
		return fmt.Sprintf("%s: %s", name, status)
	}
	icon, sty := "✓", lipgloss.NewStyle().Foreground(green)
	switch status {
	case "skipped":
		icon, sty = "–", lipgloss.NewStyle().Foreground(yellow)
	case "failed":
		icon, sty = "✗", lipgloss.NewStyle().Foreground(red)
	case "already configured":
		sty = lipgloss.NewStyle().Foreground(dim)
	}
	line := fmt.Sprintf("%s %s %s", sty.Render(icon), nameSty.Render(fmt.Sprintf("%-13s", displayNames[name])), sty.Render(status))
	if detail != "" {
		line += " " + subStyle.Render(detail)
	}
	return line
}

// planLine renders one dry-run step.
func planLine(styled bool, name, step string) string {
	if !styled {
		return fmt.Sprintf("%s: would %s", name, step)
	}
	return fmt.Sprintf("%s %s %s", cursorSty.Render("→"), nameSty.Render(fmt.Sprintf("%-13s", displayNames[name])), subStyle.Render("would "+step))
}
