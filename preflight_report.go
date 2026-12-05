package main

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"fmt"
	"html/template"
	"image"
	"image/color"
	imgpng "image/png"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// preflightIgnore is one entry in appbird.json's "preflight": {"ignore": [...]}. Rule names a
// finding's rule ("account-deletion") or a pattern ("usage-string.*"). File, when set, limits it
// to findings in matching files: a pattern ("Sources/Legacy/*.swift") or a folder ("Sources/Legacy/").
// Reason is why the finding doesn't apply. It shows up in reports.
type preflightIgnore struct {
	Rule   string `json:"rule"`
	File   string `json:"file,omitempty"`
	Reason string `json:"reason"`
}

func (ig preflightIgnore) matches(f preflightFinding) bool {
	if ok, _ := path.Match(ig.Rule, f.Rule); !ok && ig.Rule != f.Rule {
		return false
	}
	if ig.File == "" {
		return true
	}
	if strings.HasSuffix(ig.File, "/") {
		return strings.HasPrefix(f.File, ig.File)
	}
	ok, _ := path.Match(ig.File, f.File)
	return ok
}

// applyIgnores moves ignored findings out of Problems and Warnings.
func applyIgnores(r *preflightReport, ignores []preflightIgnore) {
	used := make([]bool, len(ignores))
	filter := func(in []preflightFinding) []preflightFinding {
		out := []preflightFinding{}
	next:
		for _, f := range in {
			for i, ig := range ignores {
				if ig.Rule != "" && ig.matches(f) {
					used[i] = true
					f.Ignored = ig.Reason
					if f.Ignored == "" {
						f.Ignored = "(no reason given)"
					}
					r.Ignored = append(r.Ignored, f)
					continue next
				}
			}
			out = append(out, f)
		}
		return out
	}
	r.Problems = filter(r.Problems)
	r.Warnings = filter(r.Warnings)
	r.UnusedIgnores = []preflightIgnore{}
	for i, ig := range ignores {
		if !used[i] {
			r.UnusedIgnores = append(r.UnusedIgnores, ig)
		}
	}
	if r.Ignored == nil {
		r.Ignored = []preflightFinding{}
	}
}

func findingTitle(f preflightFinding) string {
	switch {
	case f.Guideline == nil:
		return f.Rule
	case f.Guideline.ID == "ATS": // an Apple doc, not a numbered guideline
		return f.Guideline.Title
	}
	return f.Guideline.ID + " " + f.Guideline.Title
}

func printPreflight(w io.Writer, r *preflightReport) {
	fmt.Fprintf(w, "Preflight: a mock App Review of %s\n", r.Root)
	fmt.Fprintf(w, "Read %d source file(s), %d Info.plist(s), %d privacy manifest(s). Guidelines as of %s.\n",
		r.SourceFiles, r.InfoPlists, r.Manifests, r.GuidelinesUpdated)
	list := func(mark string, fs []preflightFinding) {
		for _, f := range fs {
			where := ""
			if f.Where() != "" {
				where = " (" + f.Where() + ")"
			}
			fmt.Fprintf(w, "  %s %s%s\n", mark, findingTitle(f), where)
			fmt.Fprintf(w, "    %s\n", f.Message)
			if f.Guideline != nil {
				fmt.Fprintf(w, "    %s\n", f.Guideline.URL)
			}
			fmt.Fprintf(w, "    rule: %s\n", f.Rule)
		}
	}
	if len(r.Problems) > 0 {
		fmt.Fprintf(w, "\nLikely rejections (%d):\n", len(r.Problems))
		list("✗", r.Problems)
	}
	if len(r.Warnings) > 0 {
		fmt.Fprintf(w, "\nWorth a look (%d):\n", len(r.Warnings))
		list("!", r.Warnings)
	}
	if len(r.Ignored) > 0 {
		fmt.Fprintf(w, "\nIgnored (%d):\n", len(r.Ignored))
		for _, f := range r.Ignored {
			fmt.Fprintf(w, "  - %s: %s\n", f.Rule, f.Ignored)
		}
	}
	if len(r.UnusedIgnores) > 0 {
		fmt.Fprintln(w, "\nThese ignore entries matched nothing, so you can remove them:")
		for _, ig := range r.UnusedIgnores {
			fmt.Fprintf(w, "  - %s\n", strings.TrimSpace(ig.Rule+" "+ig.File))
		}
	}
	if len(r.Reminders) > 0 {
		fmt.Fprintln(w, "\nCheck these yourself:")
		for _, m := range r.Reminders {
			fmt.Fprintln(w, "  -", m)
		}
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, preflightVerdict(r))
}

func preflightVerdict(r *preflightReport) string {
	if len(r.Problems) > 0 {
		return fmt.Sprintf("%d likely rejection(s). Fix them before you submit.", len(r.Problems))
	}
	return "No likely rejections found. This scan can't see everything App Review does."
}

//go:embed assets/appbird-icon.svg
var appIconSVG string

//go:embed assets/appbird-icon-1024.png
var appBirdIconPNG []byte

// shrink scales an image down to at most max pixels wide, averaging boxes of pixels.
func shrink(img image.Image, max int) image.Image {
	b := img.Bounds()
	if b.Dx() <= max {
		return img
	}
	h := b.Dy() * max / b.Dx()
	out := image.NewNRGBA(image.Rect(0, 0, max, h))
	for y := 0; y < h; y++ {
		for x := 0; x < max; x++ {
			x0, x1 := b.Min.X+x*b.Dx()/max, b.Min.X+(x+1)*b.Dx()/max
			y0, y1 := b.Min.Y+y*b.Dy()/h, b.Min.Y+(y+1)*b.Dy()/h
			var r, g, bl, a, n uint32
			for yy := y0; yy < y1; yy++ {
				for xx := x0; xx < x1; xx++ {
					cr, cg, cb, ca := img.At(xx, yy).RGBA()
					r, g, bl, a, n = r+cr, g+cg, bl+cb, a+ca, n+1
				}
			}
			if a == 0 {
				continue
			}
			// Un-premultiply, so the edges keep their color.
			out.SetNRGBA(x, y, color.NRGBA{uint8(r * 0xff / a), uint8(g * 0xff / a), uint8(bl * 0xff / a), uint8(a / n >> 8)})
		}
	}
	return out
}

var preflightHTML = template.Must(template.New("report").Funcs(template.FuncMap{
	"title": findingTitle,
	"owl":   func() template.HTML { return template.HTML(appIconSVG) },
}).Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Preflight report{{if .Name}}: {{.Name}}{{end}}</title>
<style>
:root { --blue:#2F80ED; --ink:#1b2430; --muted:#5b6675; --line:#e3e8ef; --bad:#c62828; --warn:#b26a00; --ok:#2e7d32; }
* { box-sizing: border-box; }
body { margin: 0; font: 15px/1.5 -apple-system, BlinkMacSystemFont, "Segoe UI", Helvetica, Arial, sans-serif; color: var(--ink); background: #f6f8fb; }
main { max-width: 880px; margin: 0 auto; padding: 32px 24px 48px; }
header { display: flex; gap: 16px; align-items: center; }
header svg { width: 56px; height: 56px; flex: none; }
h1 { font-size: 24px; margin: 0; }
.sub { color: var(--muted); margin: 2px 0 0; font-size: 14px; }
.tiles { display: grid; grid-template-columns: repeat(3, 1fr); gap: 12px; margin: 24px 0; }
a.tile { color: inherit; text-decoration: none; } a.tile:hover { border-color: var(--blue); }
.appicon { width: 56px; height: 56px; border-radius: 22.5%; flex: none; box-shadow: 0 1px 3px rgba(0,0,0,.15); }
.sub a { color: var(--blue); text-decoration: none; }
.tile { background: #fff; border: 1px solid var(--line); border-radius: 12px; padding: 14px 16px; }
.tile b { display: block; font-size: 28px; line-height: 1.1; }
.tile.bad b { color: var(--bad); } .tile.warn b { color: var(--warn); } .tile.ign b { color: var(--muted); }
.verdict { padding: 12px 16px; border-radius: 10px; font-weight: 600; }
.verdict.bad { background: #fdecea; color: var(--bad); } .verdict.ok { background: #e8f5e9; color: var(--ok); }
h2 { font-size: 18px; margin: 32px 0 12px; }
.card { background: #fff; border: 1px solid var(--line); border-left: 4px solid var(--warn); border-radius: 10px; padding: 14px 18px; margin: 0 0 12px; break-inside: avoid; }
.card.problem { border-left-color: var(--bad); }
.card.ignored { border-left-color: #b0b8c4; opacity: .85; }
.card h3 { font-size: 15px; margin: 0 0 4px; }
.card h3 a { color: inherit; text-decoration: none; } .card h3 a:hover { text-decoration: underline; }
.where, .rule { font: 13px ui-monospace, SFMono-Regular, Menlo, monospace; color: var(--muted); }
.card p { margin: 6px 0; }
blockquote { margin: 8px 0 4px; padding: 6px 12px; border-left: 3px solid var(--line); color: var(--muted); font-size: 14px; }
.reason { font-size: 14px; } .reason b { color: var(--muted); }
ul { padding-left: 20px; } li { margin: 4px 0; }
footer { margin-top: 40px; color: var(--muted); font-size: 13px; border-top: 1px solid var(--line); padding-top: 12px; }
footer a { color: var(--blue); }
@media print { body { background: #fff; } main { padding: 0; } .tile, .card { border-color: #ccc; } }
</style>
</head>
<body>
<main>
<header>{{if .IconURI}}<img class="appicon" src="{{.IconURI}}" alt="">{{else}}{{owl}}{{end}}<div><h1>Preflight report{{if .Name}} for {{.Name}}{{end}}</h1>
<p class="sub">A mock App Review by <a href="{{.RepoURL}}">App Bird</a> · {{.GeneratedAt}}{{if and .App (ne .App .Name)}} · {{.App}}{{end}} · {{.Root}}</p></div></header>
<div class="tiles">
<a class="tile bad" href="#rejections"><b>{{len .Problems}}</b>Likely rejections</a>
<a class="tile warn" href="#worth-a-look"><b>{{len .Warnings}}</b>Worth a look</a>
<a class="tile ign" href="#ignored"><b>{{len .Ignored}}</b>Ignored</a>
</div>
<div class="verdict {{if .Problems}}bad{{else}}ok{{end}}">{{.Verdict}}</div>
{{define "card"}}<div class="card {{.Severity}}{{if .Ignored}} ignored{{end}}">
<h3>{{if .Guideline}}<a href="{{.Guideline.URL}}">{{title .}}</a>{{else}}{{title .}}{{end}}</h3>
{{if .Where}}<div class="where">{{.Where}}</div>{{end}}
<p>{{.Message}}</p>
{{if .Guideline}}<blockquote>{{.Guideline.Quote}}</blockquote>{{end}}
{{if .Ignored}}<p class="reason"><b>Ignored:</b> {{.Ignored}}</p>{{end}}
<div class="rule">rule: {{.Rule}}</div>
</div>{{end}}
{{if .Problems}}<h2 id="rejections">Likely rejections</h2>{{range .Problems}}{{template "card" .}}{{end}}{{end}}
{{if .Warnings}}<h2 id="worth-a-look">Worth a look</h2>{{range .Warnings}}{{template "card" .}}{{end}}{{end}}
{{if .Ignored}}<h2 id="ignored">Ignored</h2>{{range .Ignored}}{{template "card" .}}{{end}}{{end}}
{{if .UnusedIgnores}}<h2>Ignore entries that matched nothing</h2><ul>{{range .UnusedIgnores}}<li><span class="rule">{{.Rule}} {{.File}}</span>{{if .Reason}}: {{.Reason}}{{end}}</li>{{end}}</ul>{{end}}
{{if .Reminders}}<h2>Check these yourself</h2><ul>{{range .Reminders}}<li>{{.}}</li>{{end}}</ul>{{end}}
<footer>Read {{.SourceFiles}} source file(s), {{.InfoPlists}} Info.plist(s) and {{.Manifests}} privacy manifest(s).
Quotes are from Apple’s <a href="https://developer.apple.com/app-store/review/guidelines/">App Review Guidelines</a> as of {{.GuidelinesUpdated}}.
This is a scan of the code, not App Review: it can’t see everything a reviewer does, and it can be wrong.</footer>
</main>
</body>
</html>
`))

const appBirdRepo = "https://github.com/TweetingBirds/appbird"

type preflightHTMLData struct {
	*preflightReport
	Verdict string
	Name    string // the app's name, else its bundle ID
	IconURI template.URL
	RepoURL string
}

// reportName is what a report calls the app.
func reportName(r *preflightReport) string {
	if r.AppName != "" {
		return r.AppName
	}
	return r.App
}

func writePreflightHTML(w io.Writer, r *preflightReport) error {
	data := preflightHTMLData{preflightReport: r, Verdict: preflightVerdict(r), Name: reportName(r), RepoURL: appBirdRepo}
	if r.iconPNG != nil {
		data.IconURI = template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(r.iconPNG))
	}
	return preflightHTML.Execute(w, data)
}

func preflightPDF(r *preflightReport) []byte {
	var (
		ink   = hexColor("#1b2430")
		muted = hexColor("#5b6675")
		blue  = hexColor("#2F80ED")
		bad   = hexColor("#c62828")
		warn  = hexColor("#b26a00")
		grey  = hexColor("#b0b8c4")
		white = pdfColor{1, 1, 1}
	)
	title := "Preflight report"
	if name := reportName(r); name != "" {
		title += " for " + name
	}
	d := newPDF(title)
	width := pdfPageW - 2*pdfMargin

	// Header: the app's icon (or the App Bird owl), title, and where the report came from.
	d.rect(0, 0, pdfPageW, 96, blue)
	iconPNG := r.iconPNG
	if iconPNG == nil {
		iconPNG = appBirdIconPNG
	}
	textX := pdfMargin
	if img, err := imgpng.Decode(bytes.NewReader(iconPNG)); err == nil {
		n := d.addImage(shrink(img, 192))
		d.clipRounded(pdfMargin, 20, 56, 56, 12.6)
		d.drawImage(n, pdfMargin, 20, 56, 56)
		d.endClip()
		textX += 72
	}
	d.text(textX, 26, true, 20, white, title)
	by := "A mock App Review by "
	d.text(textX, 54, false, 10, white, by)
	bx := textX + pdfWidth(by, false, 10)
	d.text(bx, 54, true, 10, white, "App Bird")
	d.link(bx, 52, pdfWidth("App Bird", true, 10), 14, appBirdRepo)
	rest := " · " + r.GeneratedAt
	if r.App != "" && r.App != reportName(r) {
		rest += " · " + r.App
	}
	d.text(bx+pdfWidth("App Bird", true, 10), 54, false, 10, white, rest)
	d.y = 112
	d.para(pdfMargin, width, false, 9, muted, r.Root)
	d.y += 8

	// Summary tiles, each a link to its section.
	dests := map[string]*pdfDest{"rejections": {}, "warnings": {}, "ignored": {}}
	tileW := (width - 2*10) / 3
	for i, t := range []struct {
		key, label string
		n          int
		c          pdfColor
	}{{"rejections", "Likely rejections", len(r.Problems), bad}, {"warnings", "Worth a look", len(r.Warnings), warn}, {"ignored", "Ignored", len(r.Ignored), muted}} {
		x := pdfMargin + float64(i)*(tileW+10)
		d.rect(x, d.y, tileW, 52, hexColor("#e3e8ef"))
		d.rect(x+0.75, d.y+0.75, tileW-1.5, 50.5, white)
		d.text(x+12, d.y+9, true, 20, t.c, fmt.Sprint(t.n))
		d.text(x+12, d.y+34, false, 10, ink, t.label)
		if t.n > 0 {
			d.jump(x, d.y, tileW, 52, dests[t.key])
		}
	}
	d.y += 64
	verdictColor := hexColor("#2e7d32")
	if len(r.Problems) > 0 {
		verdictColor = bad
	}
	d.para(pdfMargin, width, true, 11, verdictColor, preflightVerdict(r))

	heading := func(s string, dest *pdfDest) {
		d.y += 14
		d.need(110) // keep a heading with its first card
		if dest != nil {
			*dest = d.here()
		}
		d.para(pdfMargin, width, true, 14, ink, s)
		d.y += 4
	}
	card := func(f preflightFinding, bar pdfColor) {
		d.need(60)
		startPage, startY := len(d.pages), d.y
		x, w := pdfMargin+12, width-12
		head := findingTitle(f)
		top := d.y
		d.para(x, w, true, 11, ink, head)
		if f.Guideline != nil {
			d.link(x, top, min(pdfWidth(head, true, 11), w), d.y-top, f.Guideline.URL)
		}
		if f.Where() != "" {
			d.para(x, w, false, 9, muted, f.Where())
		}
		d.y += 2
		d.para(x, w, false, 10, ink, f.Message)
		if f.Guideline != nil {
			d.y += 3
			quote := f.Guideline.Quote
			if strings.HasPrefix(f.Guideline.URL, guidelinesURL) { // Apple's words, not a summary
				quote = "“" + quote + "”"
			}
			d.para(x+8, w-8, false, 9, muted, quote)
			d.para(x+8, w-8, false, 8, blue, f.Guideline.URL)
		}
		if f.Ignored != "" {
			d.para(x, w, false, 9, ink, "Ignored: "+f.Ignored)
		}
		d.para(x, w, false, 8, muted, "rule: "+f.Rule)
		if len(d.pages) == startPage { // the bar on the left, when the card fit on one page
			d.rect(pdfMargin, startY, 3, d.y-startY, bar)
		}
		d.y += 10
	}
	if len(r.Problems) > 0 {
		heading("Likely rejections", dests["rejections"])
		for _, f := range r.Problems {
			card(f, bad)
		}
	}
	if len(r.Warnings) > 0 {
		heading("Worth a look", dests["warnings"])
		for _, f := range r.Warnings {
			card(f, warn)
		}
	}
	if len(r.Ignored) > 0 {
		heading("Ignored", dests["ignored"])
		for _, f := range r.Ignored {
			card(f, grey)
		}
	}
	if len(r.UnusedIgnores) > 0 {
		heading("Ignore entries that matched nothing", nil)
		for _, ig := range r.UnusedIgnores {
			d.para(pdfMargin+12, width-12, false, 10, ink, "• "+strings.TrimSpace(ig.Rule+" "+ig.File))
		}
	}
	if len(r.Reminders) > 0 {
		heading("Check these yourself", nil)
		for _, m := range r.Reminders {
			d.para(pdfMargin+12, width-12, false, 10, ink, "• "+m)
			d.y += 2
		}
	}
	d.y += 16
	d.para(pdfMargin, width, false, 8, muted, fmt.Sprintf("Read %d source file(s), %d Info.plist(s) and %d privacy manifest(s). "+
		"Quotes are from Apple's App Review Guidelines (%s) as of %s. This is a scan of the code, not App Review: it can't see everything a reviewer does, and it can be wrong.",
		r.SourceFiles, r.InfoPlists, r.Manifests, guidelinesURL, r.GuidelinesUpdated))
	for i, p := range d.pages {
		label := fmt.Sprintf("Page %d of %d", i+1, len(d.pages))
		fmt.Fprintf(&p.content, "BT /F1 8 Tf %.3f %.3f %.3f rg %.2f %.2f Td (%s) Tj ET\n",
			muted[0], muted[1], muted[2], pdfPageW-pdfMargin-pdfWidth(label, false, 8), 30.0, label)
	}
	return d.bytes()
}

// writePreflightMarkdown writes the report as GitHub-flavored Markdown, for a pull request,
// a wiki or the GitHub Actions job summary.
func writePreflightMarkdown(w io.Writer, r *preflightReport) {
	title := "Preflight report"
	if name := reportName(r); name != "" {
		title += " for " + name
	}
	fmt.Fprintf(w, "# %s\n\n", mdEscape(title))
	app := ""
	if r.App != "" && r.App != reportName(r) {
		app = " (`" + r.App + "`)"
	}
	fmt.Fprintf(w, "A mock App Review by [App Bird](%s), %s%s.\n\n", appBirdRepo, r.GeneratedAt, app)
	fmt.Fprintf(w, "| [Likely rejections](#likely-rejections) | [Worth a look](#worth-a-look) | [Ignored](#ignored) |\n|---|---|---|\n| %d | %d | %d |\n\n",
		len(r.Problems), len(r.Warnings), len(r.Ignored))
	fmt.Fprintf(w, "**%s**\n", preflightVerdict(r))
	section := func(name, mark string, fs []preflightFinding) {
		if len(fs) == 0 {
			return
		}
		fmt.Fprintf(w, "\n## %s\n", name)
		for _, f := range fs {
			head := mdEscape(findingTitle(f))
			if f.Guideline != nil {
				head = fmt.Sprintf("[%s](%s)", head, f.Guideline.URL)
			}
			fmt.Fprintf(w, "\n### %s %s\n\n", mark, head)
			if f.Where() != "" {
				fmt.Fprintf(w, "`%s`\n\n", f.Where())
			}
			fmt.Fprintf(w, "%s\n\n", mdEscape(f.Message))
			if f.Guideline != nil {
				fmt.Fprintf(w, "> %s\n\n", mdEscape(f.Guideline.Quote))
			}
			if f.Ignored != "" {
				fmt.Fprintf(w, "**Ignored:** %s\n\n", mdEscape(f.Ignored))
			}
			fmt.Fprintf(w, "Rule: `%s`\n", f.Rule)
		}
	}
	section("Likely rejections", "❌", r.Problems)
	section("Worth a look", "⚠️", r.Warnings)
	section("Ignored", "➖", r.Ignored)
	if len(r.UnusedIgnores) > 0 {
		fmt.Fprintf(w, "\n## Ignore entries that matched nothing\n\n")
		for _, ig := range r.UnusedIgnores {
			fmt.Fprintf(w, "- `%s`\n", strings.TrimSpace(ig.Rule+" "+ig.File))
		}
	}
	if len(r.Reminders) > 0 {
		fmt.Fprintf(w, "\n## Check these yourself\n\n")
		for _, m := range r.Reminders {
			fmt.Fprintf(w, "- %s\n", mdEscape(m))
		}
	}
	fmt.Fprintf(w, "\n---\n\nRead %d source file(s), %d Info.plist(s) and %d privacy manifest(s) in `%s`. "+
		"Quotes are from Apple's [App Review Guidelines](%s) as of %s. "+
		"This is a scan of the code, not App Review: it can't see everything a reviewer does, and it can be wrong.\n",
		r.SourceFiles, r.InfoPlists, r.Manifests, r.Root, guidelinesURL, r.GuidelinesUpdated)
}

var mdEscaper = strings.NewReplacer("<", "&lt;", ">", "&gt;", "*", "\\*", "_", "\\_", "[", "\\[", "]", "\\]", "`", "\\`")

func mdEscape(s string) string { return mdEscaper.Replace(s) }

// writePreflightReport writes the report in the format its file extension names.
func writePreflightReport(path string, r *preflightReport) error {
	var buf bytes.Buffer
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown":
		writePreflightMarkdown(&buf, r)
	case ".html", ".htm":
		if err := writePreflightHTML(&buf, r); err != nil {
			return err
		}
	case ".pdf":
		buf.Write(preflightPDF(r))
	default:
		return userErr("Can't tell the report format from %q. End it in .md, .html or .pdf.", path)
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func (a *app) cmdPreflight(o *options) (int, error) {
	if len(o.args) > 1 {
		return 2, userErr("Pass at most one folder: appbird preflight [path to the app's repo]")
	}
	for _, path := range o.reports {
		switch strings.ToLower(filepath.Ext(path)) {
		case ".md", ".markdown", ".html", ".htm", ".pdf":
		default:
			return 2, userErr("Can't tell the report format from %q. End it in .md, .html or .pdf.", path)
		}
	}
	var cfg *Config
	if c, err := findConfig(".", o.config); err == nil {
		cfg = &c
	} else if o.config != "" {
		return 1, err
	}
	root := "."
	if cfg != nil {
		root = cfg.Root
	}
	if len(o.args) == 1 {
		root = o.args[0]
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return 1, userErr("%s isn't a folder.", root)
	}
	root, _ = filepath.Abs(root)
	if cfg == nil && len(o.args) == 1 {
		if path, _ := configIn(root); path != "" {
			if c, err := findConfig(root, path); err == nil {
				cfg = &c
			}
		}
	}
	if cfg != nil && !strings.HasPrefix(cfg.Root+string(filepath.Separator), root+string(filepath.Separator)) &&
		!strings.HasPrefix(root+string(filepath.Separator), cfg.Root+string(filepath.Separator)) {
		cfg = nil // the config belongs to another repo
	}
	r, err := runPreflight(root, cfg)
	if err != nil {
		return 1, err
	}
	r.GeneratedAt = time.Now().Format("January 2, 2006 15:04 MST")
	r.GuidelinesUpdated = guidelinesUpdated
	var ignores []preflightIgnore
	if cfg != nil {
		r.App = cfg.BundleID
		ignores = cfg.Preflight.Ignore
	}
	applyIgnores(r, ignores)

	var buf bytes.Buffer
	printPreflight(&buf, r)
	if a.json {
		if err := a.printJSON(r); err != nil {
			return 1, err
		}
	} else {
		fmt.Fprint(a.out, buf.String())
	}
	for _, path := range o.reports {
		if err := writePreflightReport(path, r); err != nil {
			return 1, err
		}
		fmt.Fprintf(a.err, "Wrote %s\n", path)
	}
	if path := os.Getenv("GITHUB_STEP_SUMMARY"); path != "" {
		if f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			writePreflightMarkdown(f, r)
			f.Close()
		}
	}
	if len(r.Problems) > 0 {
		return 1, nil
	}
	return 0, nil
}
