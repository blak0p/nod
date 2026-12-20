package window

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func samplePage() Page {
	return Page{
		Level:         "heavy",
		CooldownMS:    3000,
		RequireScroll: true,
		AgentName:     "codex",
		Reason:        "deploy the site",
		Command:       "deploy.sh --prod",
		Chips: []Chip{
			{Verb: "in", Value: "/srv/site"},
			{Verb: "uses", Value: "TOKEN"},
		},
		Fields: []Field{{Label: "TOKEN"}},
	}
}

func mustRender(t *testing.T, p Page) string {
	t.Helper()
	html, err := Render(p)
	if err != nil {
		t.Fatal(err)
	}
	return html
}

// bodyText is the visible text of the rendered page: markup, style and
// script removed.
func bodyText(html string) string {
	for _, re := range []*regexp.Regexp{
		regexp.MustCompile(`(?s)<style.*?</style>`),
		regexp.MustCompile(`(?s)<script.*?</script>`),
		regexp.MustCompile(`(?s)<title.*?</title>`),
		regexp.MustCompile(`<[^>]*>`),
	} {
		html = re.ReplaceAllString(html, " ")
	}
	return html
}

func TestRenderLayoutOrder(t *testing.T) {
	html := mustRender(t, samplePage())
	order := []string{
		"nod", "approval",
		"codex", "wants to run",
		`id="reason"`, "deploy the site",
		`id="command"`, "deploy.sh --prod",
		`id="context"`, "/srv/site", "TOKEN",
		`type="password"`,
		"<kbd>Ctrl</kbd>+<kbd>Enter</kbd> approve · <kbd>Esc</kbd> deny",
		`id="deny"`, `id="approve"`,
	}
	pos := -1
	for _, s := range order {
		i := strings.Index(html[pos+1:], s)
		if i < 0 {
			t.Fatalf("%q missing or out of order after offset %d", s, pos)
		}
		pos += 1 + i
	}
}

func TestRenderEnglishOnlyNoMarkers(t *testing.T) {
	p := samplePage()
	p.Chips[0].New = true
	text := bodyText(mustRender(t, p))
	for _, bad := range []string{
		"Denegar", "Ejecutar", "Comando", "Datos de nod", "El agente dice", "Valores",
		"Programa", "Carpeta", "Secretos", "REPETIDO", "NUEVO", "nuevo", "Desplaza",
		"NEW", "REPEATED", "◆", "Heavy", "Medium",
	} {
		if strings.Contains(text, bad) {
			t.Errorf("visible text contains %q", bad)
		}
	}
	html := mustRender(t, p)
	if strings.Contains(html, "Desplaza") || strings.Contains(html, "Denegar") || strings.Contains(html, "Ejecutar") {
		t.Error("page script or markup still has Spanish strings")
	}
	if strings.Contains(html, `lang="es"`) || !strings.Contains(html, `lang="en"`) {
		t.Error("page language must be en")
	}
	for _, want := range []string{"Deny", "Approve", "wants to run"} {
		if !strings.Contains(text, want) {
			t.Errorf("visible text lacks %q", want)
		}
	}
}

func TestRenderNoFactTableNoAdapterVersion(t *testing.T) {
	html := mustRender(t, samplePage())
	for _, bad := range []string{`id="facts"`, "<dl", "<dt>", `id="level"`, `id="adapter"`, "0.2.0"} {
		if strings.Contains(html, bad) {
			t.Errorf("page contains %q", bad)
		}
	}
}

func TestRenderChangedChipIsGoldAndOthersAreNot(t *testing.T) {
	p := samplePage()
	p.Chips[1].New = true
	html := mustRender(t, p)
	if n := strings.Count(html, `class="chip changed"`); n != 1 {
		t.Fatalf("%d changed chips, want 1", n)
	}
	if !strings.Contains(html, `<span class="chip changed">uses <i>TOKEN</i></span>`) {
		t.Fatal("the new fact must render as a changed chip")
	}
	if !strings.Contains(html, `<span class="chip">in <i>/srv/site</i></span>`) {
		t.Fatal("a non-new fact must render as a plain chip")
	}
	if !strings.Contains(html, ".chip.changed") {
		t.Fatal("stylesheet lacks the gold changed chip")
	}
	p.Chips[1].New = false
	if strings.Contains(mustRender(t, p), `class="chip changed"`) {
		t.Fatal("no fact is new: no changed chip expected")
	}
}

func TestRenderChipsOnlyWhenPresent(t *testing.T) {
	p := samplePage()
	p.Chips = []Chip{{Verb: "in", Value: "/srv/site"}}
	p.Fields = nil
	html := mustRender(t, p)
	if strings.Count(html, `class="chip`) != 1 || strings.Contains(html, "uses ") || strings.Contains(html, "as <i>") {
		t.Fatal("only the folder chip expected")
	}
	if strings.Contains(html, `type="password"`) || strings.Contains(html, `class="field"`) {
		t.Fatal("no field expected when none is required")
	}
	p.Chips = append(p.Chips, Chip{Verb: "uses", Value: "A"}, Chip{Verb: "uses", Value: "B"}, Chip{Verb: "as", Value: "root"})
	p.Fields = []Field{{Label: "A"}, {Label: "B"}, {Label: "sudo password"}}
	html = mustRender(t, p)
	for _, want := range []string{"uses <i>A</i>", "uses <i>B</i>", "as <i>root</i>"} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if n := strings.Count(html, `type="password"`); n != 3 {
		t.Fatalf("%d password inputs, want 3", n)
	}
	if !strings.Contains(html, ">sudo password<") {
		t.Fatal("sudo field label missing")
	}
	if strings.Contains(html, "value=") {
		t.Fatal("inputs must not carry a value attribute")
	}
}

func TestRenderHeavyAndMediumStyling(t *testing.T) {
	html := mustRender(t, samplePage())
	for _, want := range []string{`data-level="heavy"`, `data-cooldown-ms="3000"`, `data-require-scroll="true"`,
		`body[data-level="heavy"]`, "prefers-color-scheme: dark", "prefers-color-scheme: light"} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	p := samplePage()
	p.Level, p.CooldownMS = "medium", 1000
	if !strings.Contains(mustRender(t, p), `data-level="medium"`) {
		t.Fatal("medium level lost")
	}
}

func TestRenderSelfContained(t *testing.T) {
	html := mustRender(t, samplePage())
	for _, bad := range []string{"http://", "https://", "@import", "<link", "src="} {
		if strings.Contains(html, bad) {
			t.Errorf("page is not self-contained: %q", bad)
		}
	}
}

// TestRenderWriteFixtures writes rendered pages for a manual screenshot when
// NOD_RENDER_DIR is set. It never opens a window.
func TestRenderWriteFixtures(t *testing.T) {
	dir := os.Getenv("NOD_RENDER_DIR")
	if dir == "" {
		t.Skip("NOD_RENDER_DIR not set")
	}
	long := strings.Repeat("curl -fsS https://api.example.com/v1/jobs/42/rerun \\\n  -H 'Accept: application/json' &&\n", 8) + "echo done"
	fixtures := map[string]Page{
		"heavy.html": {Level: "heavy", CooldownMS: 3000, RequireScroll: true, AgentName: "Pi",
			Reason: "Re-run the failed CI jobs after fixing the flaky test.", Command: long,
			Chips:  []Chip{{Verb: "in", Value: "~/dev/nod", New: true}, {Verb: "uses", Value: "GITHUB_TOKEN", New: true}},
			Fields: []Field{{Label: "GITHUB_TOKEN"}}},
		"medium.html": {Level: "medium", CooldownMS: 1000, RequireScroll: true, AgentName: "Claude Code",
			Reason: "Run the window tests again.", Command: "go test ./core/window/...",
			Chips: []Chip{{Verb: "in", Value: "~/dev/nod"}}},
		"sudo.html": {Level: "heavy", CooldownMS: 3000, RequireScroll: true, AgentName: "Codex",
			Reason: "Restart the nod service.", Command: "sudo systemctl restart nod",
			Chips:  []Chip{{Verb: "in", Value: "~/dev/infra", New: true}, {Verb: "as", Value: "root"}},
			Fields: []Field{{Label: "sudo password"}}},
	}
	for name, p := range fixtures {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(mustRender(t, p)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRenderEscapesHTMLAndHiddenCharacters(t *testing.T) {
	p := samplePage()
	p.Command = "echo '<script>x</script>' \u202e evil\x1b[2J"
	p.Reason = "<b>hi</b>\nsecond"
	html, err := Render(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, "<script>x") || strings.Contains(html, "<b>hi") {
		t.Fatal("page data was not HTML-escaped")
	}
	if strings.Contains(html, "\u202e") || strings.Contains(html, "\x1b") {
		t.Fatal("hidden characters reached the page raw")
	}
	for _, want := range []string{`&lt;script&gt;x`, `&lt;U&#43;202E&gt;`, `\x1b[2J`, `\n`} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

func TestRenderGateScriptStatic(t *testing.T) {
	html := mustRender(t, samplePage())
	for _, want := range []string{
		"cooldownMs",                // cooldown setting read from the body
		"addEventListener('blur'",   // gate closes on blur
		"addEventListener('focus'",  // countdown restarts on focus
		"getElementById('command')", // scroll gate reads the command box
		"scrollHeight > ",           // overflow check
		"scrollTop + ",              // scrolled to the end
		"requireScroll",             //
		"addEventListener('resize'", // re-check after layout changes
		"↓ scroll to the end of the command",
		"baseLabel + ' · '",
		"e.detail > 0",
		"e.ctrlKey",
		"e.key === 'Escape'",
		"denyBtn.focus()",
		"if (!ready()) return;",
		"window.nodGates",
		"window.nodRefresh",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("page script lacks %q", want)
		}
	}
}

func TestRenderFixedKeyBehaviour(t *testing.T) {
	html, err := Render(samplePage())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"nodApprove", "nodDeny", "Escape", "ctrlKey", "e.detail"} {
		if !strings.Contains(html, want) {
			t.Errorf("page script lacks %q", want)
		}
	}
	if strings.Contains(html, "location.") || strings.Contains(html, "XMLHttpRequest") || strings.Contains(html, "fetch(") {
		t.Fatal("values must only travel through the webview binding")
	}
}

func TestRenderRevealToggleOnlyWithFields(t *testing.T) {
	p := samplePage()
	if n := strings.Count(mustRender(t, p), `class="reveal"`); n != 1 {
		t.Fatalf("%d reveal buttons for one field, want 1", n)
	}
	p.Fields = []Field{{Label: "A"}, {Label: "B"}}
	if n := strings.Count(mustRender(t, p), `class="reveal"`); n != 2 {
		t.Fatalf("%d reveal buttons for two fields, want 2", n)
	}
	p.Fields = nil
	if strings.Contains(mustRender(t, p), `class="reveal"`) {
		t.Fatal("no field: no reveal button expected")
	}
}

func TestRenderRevealToggleStartsHiddenAndLabelled(t *testing.T) {
	html := mustRender(t, samplePage())
	if !strings.Contains(html, `<input id="f0" type="password"`) {
		t.Fatal("the field must start as type=password")
	}
	for _, want := range []string{
		`class="reveal" type="button" aria-label="Show value" aria-pressed="false"`,
		`'Show value'`, `'Hide value'`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

func TestRevealToggleDoesNotApproveOrTakeFocus(t *testing.T) {
	html := mustRender(t, samplePage())
	// A CRLF checkout must not panic the slice: normalize line ends first.
	html = strings.ReplaceAll(html, "\r\n", "\n")
	if !strings.Contains(html, "denyBtn.focus()") {
		t.Fatal("Deny keeps the initial focus")
	}
	i := strings.Index(html, "function toggleReveal")
	if i < 0 {
		t.Fatal("toggleReveal missing")
	}
	end := strings.Index(html[i:], "\n  }\n")
	if end < 0 {
		t.Fatal("toggleReveal end marker missing")
	}
	body := html[i : i+end]
	for _, bad := range []string{"approve(", "deny(", "nodApprove", "nodDeny", ".value", "console", "fetch", "XMLHttp", ".focus("} {
		if strings.Contains(body, bad) {
			t.Errorf("toggleReveal uses %q", bad)
		}
	}
	for _, want := range []string{"'text'", "'password'"} {
		if !strings.Contains(body, want) {
			t.Errorf("toggleReveal lacks %s", want)
		}
	}
	if !strings.Contains(html, "classList.contains('reveal')") {
		t.Error("keydown must let Enter through on the reveal button")
	}
}

func TestRenderEscapesHiddenCharactersInEveryField(t *testing.T) {
	p := Page{AgentName: "P‮i\x1b", Reason: "r​x", Command: "echo hi", RequireScroll: true,
		Chips:  []Chip{{Verb: "in", Value: "/tmp/a\nb‮/c\x1b[2J"}, {Verb: "uses", Value: "T​OK\nEN"}},
		Fields: []Field{{Label: "T‮OK\nEN"}}}
	h := mustRender(t, p)
	for _, bad := range []string{"‮", "​", "\x1b", "/tmp/a\nb"} {
		if strings.Contains(h, bad) {
			t.Errorf("raw %q reached the page", bad)
		}
	}
}
