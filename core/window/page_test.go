package window

import (
	"strings"
	"testing"
)

func samplePage() Page {
	return Page{
		AdapterName:    "codex",
		AdapterVersion: "0.2.0",
		Reason:         "deploy the site",
		Command:        "deploy.sh --prod",
		Facts: []Fact{
			{Label: "Programa", Value: "deploy.sh"},
			{Label: "Carpeta", Value: "/srv/site"},
			{Label: "Secretos", Value: "TOKEN"},
			{Label: "Root", Value: "no"},
		},
		Fields: []Field{{Label: "TOKEN"}},
	}
}

func TestRenderLayoutOrder(t *testing.T) {
	html, err := Render(samplePage())
	if err != nil {
		t.Fatal(err)
	}
	order := []string{
		`id="level"`, "codex", "0.2.0",
		"El agente dice", "deploy the site",
		`id="command"`, "deploy.sh --prod",
		"Programa", "Carpeta", "Secretos", "Root",
		`type="password"`,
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

func TestRenderOneInputPerField(t *testing.T) {
	p := samplePage()
	p.Fields = []Field{{Label: "A"}, {Label: "B"}, {Label: "sudo password"}}
	html, err := Render(p)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(html, `type="password"`); n != 3 {
		t.Fatalf("%d password inputs, want 3", n)
	}
	if strings.Contains(html, "◆ nuevo") {
		t.Fatal("no fact is new: no marker expected")
	}
	if strings.Contains(html, "value=") {
		t.Fatal("inputs must not carry a value attribute")
	}
}

func TestRenderNewMarkOnTheNewFactOnly(t *testing.T) {
	p := samplePage()
	p.Facts[1].New = true
	html, err := Render(p)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(html, "◆ nuevo"); n != 1 {
		t.Fatalf("%d new markers, want 1", n)
	}
	want := `<dt>Carpeta</dt><dd>/srv/site <span class="new">◆ nuevo</span></dd>`
	if !strings.Contains(html, want) {
		t.Fatalf("marker not inside the Carpeta dd; want %q", want)
	}
	if !strings.Contains(html, `<dt>Programa</dt><dd>deploy.sh</dd>`) {
		t.Fatal("a non-new fact must render with no marker")
	}
}

func TestRenderLevelAttributes(t *testing.T) {
	p := samplePage()
	p.Level, p.LevelLabel, p.CooldownMS, p.RequireScroll = "heavy", "NUEVO", 3000, true
	html, err := Render(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`data-level="heavy"`, `data-cooldown-ms="3000"`, `data-require-scroll="true"`, `>NUEVO<`,
		`[data-level="medium"]`, `[data-level="heavy"]`} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

func TestRenderGateScriptStatic(t *testing.T) {
	html, err := Render(samplePage())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"cooldownMs",                // cooldown setting read from the body
		"addEventListener('blur'",   // gate closes on blur
		"addEventListener('focus'",  // countdown restarts on focus
		"getElementById('command')", // scroll gate reads the command box
		"scrollHeight > ",           // overflow check
		"scrollTop + ",              // scrolled to the end
		"requireScroll",             //
		"addEventListener('resize'", // re-check after layout changes
		"Desplaza el comando hasta el final para poder ejecutar",
		"e.detail > 0",
		"e.ctrlKey",
		"e.key === 'Escape'",
		"denyBtn.focus()",
		"if (!ready()) return;",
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

func TestRenderGateHooks(t *testing.T) {
	p := samplePage()
	p.Level, p.LevelLabel, p.CooldownMS, p.RequireScroll = "heavy", "NUEVO", 3000, true
	html, err := Render(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`data-level="heavy"`, "NUEVO", `data-cooldown-ms="3000"`, `data-require-scroll="true"`} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}
