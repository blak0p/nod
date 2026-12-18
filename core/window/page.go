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
	// Level and LevelLabel fill the level band ("medium"/"heavy" and
	// REPETIDO/NUEVO).
	Level      string
	LevelLabel string
	// CooldownMS and RequireScroll configure the page gates: it reads them
	// from data attributes and the approve button waits for every gate.
	CooldownMS    int
	RequireScroll bool

	AdapterName    string
	AdapterVersion string
	Reason         string
	Command        string
	// Facts are nod's own facts, shown in the order given (Programa,
	// Carpeta, Secretos, Root), always present.
	Facts []Fact
	// Fields are the masked inputs, one per secret plus the sudo password.
	Fields []Field
}

// Fact is one labelled line of nod's facts; New marks it «◆ nuevo».
type Fact struct {
	Label, Value string
	New          bool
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
	Level, LevelLabel string
	CooldownMS        int
	RequireScroll     bool
	Adapter           string
	Reason            string
	Command           string
	Facts             []Fact
	Fields            []viewField
}

// Render builds the approval page. Every text goes through html/template's
// escaping after the invisible-character rendering, so neither markup nor
// hidden characters in the command, reason or names reach the page raw.
func Render(p Page) (string, error) {
	v := view{
		Level:         LineVisible(p.Level),
		LevelLabel:    LineVisible(p.LevelLabel),
		CooldownMS:    p.CooldownMS,
		RequireScroll: p.RequireScroll,
		Adapter:       LineVisible(strings.TrimSpace(p.AdapterName + " " + p.AdapterVersion)),
		Reason:        LineVisible(p.Reason),
		Command:       Visible(p.Command),
	}
	if v.LevelLabel == "" {
		v.LevelLabel = "—" // no level set
	}
	for _, f := range p.Facts {
		v.Facts = append(v.Facts, Fact{Label: LineVisible(f.Label), Value: LineVisible(f.Value), New: f.New})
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
