package window

import (
	_ "embed"
	"fmt"
	"html/template"
	"strings"
)

// Page is everything the window shows, as plain data. Render escapes it; the
// page never carries a secret value (values travel only from the page to Go
// through the webview binding).
type Page struct {
	// Level is "medium" or "heavy"; it only styles the page (heavy: gold top
	// line and command bar), no level word is shown.
	Level string
	// CooldownMS and RequireScroll configure the page gates: it reads them
	// from data attributes and the approve button waits for every gate.
	CooldownMS    int
	RequireScroll bool

	// AgentName is the agent's name only, with no version.
	AgentName string
	Reason    string
	Command   string
	// Chips are the context chips, in the order given; only what applies.
	Chips []Chip
	// Fields are the masked inputs, one per secret plus the sudo password.
	Fields []Field
}

// Chip is one context chip, "<Verb> <Value>" (in ~/dev, uses TOKEN, as
// root). New marks a fact that changed since last time: the chip turns gold,
// with no text marker.
type Chip struct {
	Verb, Value string
	New         bool
}

// Field is one masked value field.
type Field struct{ Label string }

//go:embed approval.html
var approvalTemplateText string

var approvalTemplate = template.Must(template.New("approval").Parse(approvalTemplateText))

type viewField struct {
	Index int
	Label string
}

type view struct {
	Level         string
	CooldownMS    int
	RequireScroll bool
	Agent         string
	Reason        string
	Command       string
	Chips         []Chip
	Fields        []viewField
}

// Render builds the approval page. Every text goes through html/template's
// escaping after the invisible-character rendering, so neither markup nor
// hidden characters in the command, reason or names reach the page raw.
func Render(p Page) (string, error) {
	v := view{
		Level:         LineVisible(p.Level),
		CooldownMS:    p.CooldownMS,
		RequireScroll: p.RequireScroll,
		Agent:         LineVisible(p.AgentName),
		Reason:        LineVisible(p.Reason),
		Command:       Visible(p.Command),
	}
	for _, c := range p.Chips {
		v.Chips = append(v.Chips, Chip{Verb: LineVisible(c.Verb), Value: LineVisible(c.Value), New: c.New})
	}
	for i, f := range p.Fields {
		v.Fields = append(v.Fields, viewField{Index: i, Label: LineVisible(f.Label)})
	}
	var b strings.Builder
	if err := approvalTemplate.Execute(&b, v); err != nil {
		return "", fmt.Errorf("render approval page: %w", err)
	}
	return b.String(), nil
}
