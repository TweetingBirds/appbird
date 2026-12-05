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
	case !strings.HasPrefix(f.Guideline.ID, "ITMS-") && (f.Guideline.ID[0] < '0' || f.Guideline.ID[0] > '9'): // an Apple doc, not a numbered guideline
		return f.Guideline.Title
	}
	return f.Guideline.ID + " " + f.Guideline.Title
}

func printPreflight(w io.Writer, r *preflightReport) {
	fmt.Fprintf(w, "Preflight: a mock App Review of %s\n", r.Root)
	fmt.Fprintf(w, "Read %d source file(s), %d Info.plist(s), %d privacy manifest(s).%s Guidelines as of %s.\n",
		r.SourceFiles, r.InfoPlists, r.Manifests, r.BinaryNote(), r.GuidelinesUpdated)
	if r.Connect != nil {
		fmt.Fprintf(w, "App Store Connect: %s\n", r.Connect.Summary())
	}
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
	if len(r.Passed) > 0 {
		fmt.Fprintf(w, "\nPassed (%d):\n", len(r.Passed))
		for _, f := range r.Passed {
			fmt.Fprintf(w, "  ✓ %s\n    %s\n", findingTitle(f), f.Message)
		}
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
	"quote": findingQuote,
	"owl":   func() template.HTML { return template.HTML(appIconSVG) },
}).Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>Preflight report{{if .Name}}: {{.Name}}{{end}}</title>
<style>
:root {
  --sky:#2F80ED; --disc:#93BDF8; --marks:#1D5FC0; --beak:#F7B23B;
  --ink:#17243A; --muted:#566478; --faint:#8592A5; --line:#DBE3ED; --paper:#F1F5FA; --card:#fff; --quote:#F4F7FB;
  --bad:#C8352B; --bad-bg:#FCECEA; --warn:#AD6500; --warn-bg:#FDF3E1; --ign:#7C8798; --ign-bg:#EEF1F5; --ok:#1F7A3D; --ok-bg:#E6F4EA;
  --band:#2F80ED; --shadow:0 1px 2px rgba(23,36,58,.06), 0 4px 16px rgba(23,36,58,.06);
  --sans:-apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", system-ui, Helvetica, Arial, sans-serif;
  --mono:ui-monospace, "SF Mono", SFMono-Regular, Menlo, Consolas, monospace;
}
@media (prefers-color-scheme: dark) {
  :root {
    --ink:#E6ECF5; --muted:#A3AFC2; --faint:#76839A; --line:#2A3649; --paper:#0F1724; --card:#172234; --quote:#1C293D;
    --marks:#8DB8F7; --bad:#FF7B6E; --bad-bg:#3A1F22; --warn:#F4B04A; --warn-bg:#382B17; --ign:#93A0B4; --ign-bg:#222E40; --ok:#6FD08F; --ok-bg:#16301F;
    --band:#1D5FC0; --shadow:0 1px 2px rgba(0,0,0,.3);
  }
}
* { box-sizing: border-box; }
html { -webkit-text-size-adjust: 100%; }
body { margin: 0; font: 15px/1.55 var(--sans); color: var(--ink); background: var(--paper); }
a { color: var(--marks); }
a:focus-visible { outline: 2px solid var(--sky); outline-offset: 2px; border-radius: 4px; }
.wrap { max-width: 860px; margin: 0 auto; padding: 0 28px; }

/* The band: App Bird's sky blue, with the owl's two eyes looking on from the right. */
.band { position: relative; overflow: hidden; background: var(--band); color: #fff; padding: 40px 0 76px; }
.band .wrap::before, .band .wrap::after { content: ""; position: absolute; z-index: -1; top: 50%; width: 250px; height: 250px; border-radius: 50%; background: var(--disc); opacity: .22; transform: translateY(-50%); }
.band .wrap::before { right: 150px; } .band .wrap::after { right: -50px; }
.band .wrap { position: relative; z-index: 1; display: flex; gap: 20px; align-items: center; }
.appicon { width: 72px; height: 72px; flex: none; border-radius: 22.37%; box-shadow: 0 0 0 1px rgba(255,255,255,.35), 0 6px 18px rgba(10,30,70,.28); }
.appicon.owl { background: #fff; padding: 9px; }
.appicon svg { display: block; width: 100%; height: 100%; }
h1 { font-size: 30px; line-height: 1.15; letter-spacing: -.018em; font-weight: 750; margin: 0; }
.by { margin: 6px 0 0; font-size: 15px; color: rgba(255,255,255,.92); }
.by a { color: #fff; font-weight: 650; text-decoration: underline; text-decoration-color: rgba(255,255,255,.45); text-underline-offset: 3px; }
.by a:hover { text-decoration-color: #fff; }
.meta { display: flex; flex-wrap: wrap; gap: 2px 18px; margin: 8px 0 0; padding: 0; list-style: none; font-size: 13px; color: rgba(255,255,255,.8); }
.meta code { font: 12.5px var(--mono); }

/* Summary: three counts and the verdict, in one panel that sits on the band's edge. */
.summary { margin-top: -48px; position: relative; z-index: 2; background: var(--card); border: 1px solid var(--line); border-radius: 16px; box-shadow: var(--shadow); overflow: hidden; }
.tiles { display: grid; grid-template-columns: repeat(4, 1fr); }
.tile { display: block; padding: 18px 22px 16px; color: var(--ink); text-decoration: none; }
.tile + .tile { border-left: 1px solid var(--line); }
a.tile:hover { background: var(--quote); }
a.tile:focus-visible { outline-offset: -3px; border-radius: 0; }
.tile b { display: block; font-size: 36px; line-height: 1; font-weight: 750; letter-spacing: -.02em; font-variant-numeric: tabular-nums; margin-bottom: 6px; }
.tile span { font-size: 14px; color: var(--muted); }
.tile.bad b { color: var(--bad); } .tile.warn b { color: var(--warn); } .tile.pass b { color: var(--ok); } .tile.ign b { color: var(--ign); }
.tile.zero b { color: var(--faint); opacity: .7; }
.connect { margin: 0; padding: 11px 22px; border-top: 1px solid var(--line); font-size: 14px; color: var(--muted); }
.connect b { color: var(--ink); font-weight: 650; }
.verdict { display: flex; gap: 10px; align-items: center; margin: 0; padding: 13px 22px; font-weight: 650; border-top: 1px solid var(--line); }
.verdict svg { width: 20px; height: 20px; flex: none; }
.verdict.bad { background: var(--bad-bg); color: var(--bad); } .verdict.ok { background: var(--ok-bg); color: var(--ok); }

/* Sections and finding cards. */
h2 { display: flex; align-items: center; gap: 10px; font-size: 20px; letter-spacing: -.01em; margin: 44px 0 14px; scroll-margin-top: 16px; }
h2 .n { font-size: 13px; font-weight: 700; min-width: 26px; padding: 1px 8px; border-radius: 99px; text-align: center; font-variant-numeric: tabular-nums; }
h2.bad .n { background: var(--bad-bg); color: var(--bad); } h2.warn .n { background: var(--warn-bg); color: var(--warn); } h2.ign .n { background: var(--ign-bg); color: var(--ign); } h2.pass .n { background: var(--ok-bg); color: var(--ok); }
.card { --sev: var(--warn); background: var(--card); border: 1px solid var(--line); border-radius: 12px; box-shadow: inset 4px 0 0 var(--sev), var(--shadow); padding: 18px 22px 16px 26px; margin: 0 0 14px; break-inside: avoid; }
.card.problem { --sev: var(--bad); }
.card.ignored { --sev: var(--ign); }
.card h3 { font-size: 16.5px; line-height: 1.35; letter-spacing: -.005em; margin: 0; font-weight: 680; }
.card h3 a { color: var(--ink); text-decoration: none; }
.card h3 a:hover { color: var(--marks); text-decoration: underline; text-underline-offset: 3px; }
.where { margin-top: 3px; font: 12.5px var(--mono); color: var(--muted); overflow-wrap: anywhere; }
.card .msg { margin: 10px 0 0; max-width: 68ch; }
blockquote { margin: 12px 0 0; padding: 10px 16px; background: var(--quote); border-left: 3px solid var(--disc); border-radius: 0 8px 8px 0; color: var(--muted); font-size: 14px; line-height: 1.55; }
.reason { margin: 12px 0 0; padding: 8px 12px; border-radius: 8px; background: var(--ign-bg); font-size: 14px; }
.reason b { color: var(--muted); font-weight: 650; }
.rule { margin-top: 12px; font: 12px var(--mono); color: var(--faint); }
.card.ignored h3, .card.ignored .msg { color: var(--muted); }

/* Lists: "Check these yourself" is a checklist, with boxes to tick on paper. */
ul { list-style: none; padding: 0; margin: 0; }
.checks li, .unused li { position: relative; padding: 10px 16px 10px 46px; background: var(--card); border: 1px solid var(--line); margin: -1px 0 0; }
.checks li:first-child, .unused li:first-child { border-radius: 12px 12px 0 0; }
.checks li:last-child, .unused li:last-child { border-radius: 0 0 12px 12px; }
.checks li:only-child, .unused li:only-child { border-radius: 12px; }
.checks li::before { content: ""; position: absolute; left: 16px; top: 13px; width: 16px; height: 16px; border: 1.5px solid var(--faint); border-radius: 4px; }
.unused li { padding-left: 16px; }
.passed li { position: relative; padding: 10px 16px 10px 46px; background: var(--card); border: 1px solid var(--line); margin: -1px 0 0; font-size: 14px; color: var(--muted); }
.passed li:first-child { border-radius: 12px 12px 0 0; } .passed li:last-child { border-radius: 0 0 12px 12px; } .passed li:only-child { border-radius: 12px; }
.passed li svg { position: absolute; left: 16px; top: 12px; width: 18px; height: 18px; color: var(--ok); }
.passed li b, .passed li b a { color: var(--ink); font-weight: 650; text-decoration: none; }
.passed li b a:hover { color: var(--marks); text-decoration: underline; text-underline-offset: 3px; }
.unused code { font: 13px var(--mono); }

footer { margin: 56px 0 0; padding: 22px 0 48px; border-top: 1px solid var(--line); color: var(--muted); font-size: 13px; }
.sign { display: flex; gap: 10px; align-items: center; margin-bottom: 10px; color: var(--ink); }
.sign svg { width: 28px; height: 28px; flex: none; }
.sign a { color: var(--ink); font-weight: 650; text-decoration: none; }
.sign a:hover { color: var(--marks); }
footer p { margin: 4px 0; max-width: 72ch; }

@media (max-width: 560px) {
  .wrap { padding: 0 16px; }
  .band { padding: 28px 0 68px; }
  .band .wrap::before, .band .wrap::after { width: 170px; height: 170px; }
  .band .wrap::before { right: 40px; } .band .wrap::after { right: -100px; }
  .band .wrap { align-items: flex-start; gap: 14px; }
  .appicon { width: 56px; height: 56px; } .appicon.owl { padding: 7px; }
  h1 { font-size: 23px; }
  .tiles { grid-template-columns: repeat(2, 1fr); }
  .tile:nth-child(3) { border-left: 0; } .tile:nth-child(n+3) { border-top: 1px solid var(--line); }
  .tile { padding: 14px 12px 12px; }
  .tile b { font-size: 28px; }
  .tile span { font-size: 12.5px; }
  .verdict { padding: 12px 14px; }
  .card { padding: 16px 16px 14px 20px; }
}

@media print {
  @page { margin: 14mm 12mm; }
  :root { --paper:#fff; --card:#fff; --quote:#F4F7FB; --shadow:none; }
  body { background: #fff; font-size: 11pt; }
  .wrap { max-width: none; padding: 0; }
  .band { -webkit-print-color-adjust: exact; print-color-adjust: exact; border-radius: 14px; padding: 24px 24px 60px; }
  .band .wrap { padding: 0; }
  .summary, .card, .verdict, h2 .n, blockquote, .reason { -webkit-print-color-adjust: exact; print-color-adjust: exact; }
  .summary { margin: -40px 18px 0; }
  h2 { break-after: avoid; margin-top: 28px; }
  .card { box-shadow: none; border-left: 4px solid var(--sev); padding-left: 23px; }
  .card h3 a::after { content: attr(href); display: block; margin-top: 2px; font: 400 8.5pt var(--mono); color: var(--marks); }
  .checks li, .unused li, .passed li { break-inside: avoid; }
  footer { padding-bottom: 0; }
}
</style>
</head>
<body>
<header class="band"><div class="wrap">{{if .IconURI}}<img class="appicon" src="{{.IconURI}}" alt="">{{else}}<span class="appicon owl">{{owl}}</span>{{end}}<div>
<h1>Preflight report{{if .Name}} for {{.Name}}{{end}}</h1>
<p class="by">A mock App Review by <a href="{{.RepoURL}}">App Bird</a></p>
<ul class="meta"><li>{{.GeneratedAt}}</li>{{if and .App (ne .App .Name)}}<li>{{.App}}</li>{{end}}<li><code>{{.Root}}</code></li></ul>
</div></div></header>
<main class="wrap">
<section class="summary">
<div class="tiles">
{{with len .Problems}}<a class="tile bad" href="#rejections"><b>{{.}}</b><span>Likely rejections</span></a>{{else}}<div class="tile bad zero"><b>0</b><span>Likely rejections</span></div>{{end}}
{{with len .Warnings}}<a class="tile warn" href="#worth-a-look"><b>{{.}}</b><span>Worth a look</span></a>{{else}}<div class="tile warn zero"><b>0</b><span>Worth a look</span></div>{{end}}
{{with len .Passed}}<a class="tile pass" href="#passed"><b>{{.}}</b><span>Passed</span></a>{{else}}<div class="tile pass zero"><b>0</b><span>Passed</span></div>{{end}}
{{with len .Ignored}}<a class="tile ign" href="#ignored"><b>{{.}}</b><span>Ignored</span></a>{{else}}<div class="tile ign zero"><b>0</b><span>Ignored</span></div>{{end}}
</div>
{{with .Connect}}<p class="connect"><b>App Store Connect:</b> {{.Summary}}</p>{{end}}
<p class="verdict {{if .Problems}}bad{{else}}ok{{end}}">{{if .Problems}}<svg viewBox="0 0 20 20" aria-hidden="true"><circle cx="10" cy="10" r="9" fill="currentColor"/><path d="M6.8 6.8l6.4 6.4M13.2 6.8l-6.4 6.4" stroke="#fff" stroke-width="2" stroke-linecap="round"/></svg>{{else}}<svg viewBox="0 0 20 20" aria-hidden="true"><circle cx="10" cy="10" r="9" fill="currentColor"/><path d="M5.8 10.4l2.8 2.8 5.6-6" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>{{end}}{{.Verdict}}</p>
</section>
{{define "card"}}<article class="card {{.Severity}}{{if .Ignored}} ignored{{end}}">
<h3>{{if .Guideline}}<a href="{{.Guideline.URL}}">{{title .}}</a>{{else}}{{title .}}{{end}}</h3>
{{if .Where}}<div class="where">{{.Where}}</div>{{end}}
<p class="msg">{{.Message}}</p>
{{if .Guideline}}<blockquote>{{quote .}}</blockquote>{{end}}
{{if .Ignored}}<p class="reason"><b>Ignored:</b> {{.Ignored}}</p>{{end}}
<div class="rule">rule: {{.Rule}}</div>
</article>{{end}}
{{if .Problems}}<h2 id="rejections" class="bad">Likely rejections <span class="n">{{len .Problems}}</span></h2>{{range .Problems}}{{template "card" .}}{{end}}{{end}}
{{if .Warnings}}<h2 id="worth-a-look" class="warn">Worth a look <span class="n">{{len .Warnings}}</span></h2>{{range .Warnings}}{{template "card" .}}{{end}}{{end}}
{{if .Passed}}<h2 id="passed" class="pass">Passed <span class="n">{{len .Passed}}</span></h2><ul class="passed">{{range .Passed}}<li><svg viewBox="0 0 20 20" aria-hidden="true"><circle cx="10" cy="10" r="9" fill="currentColor"/><path d="M5.8 10.4l2.8 2.8 5.6-6" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg><b>{{if .Guideline}}<a href="{{.Guideline.URL}}">{{title .}}</a>{{else}}{{title .}}{{end}}</b>. {{.Message}}</li>{{end}}</ul>{{end}}
{{if .Ignored}}<h2 id="ignored" class="ign">Ignored <span class="n">{{len .Ignored}}</span></h2>{{range .Ignored}}{{template "card" .}}{{end}}{{end}}
{{if .UnusedIgnores}}<h2>Ignore entries that matched nothing</h2><ul class="unused">{{range .UnusedIgnores}}<li><code>{{.Rule}}{{if .File}} {{.File}}{{end}}</code>{{if .Reason}}: {{.Reason}}{{end}}</li>{{end}}</ul>{{end}}
{{if .Reminders}}<h2>Check these yourself</h2><ul class="checks">{{range .Reminders}}<li>{{.}}</li>{{end}}</ul>{{end}}
<footer>
<div class="sign">{{owl}}<span><a href="{{.RepoURL}}">App Bird</a>. Metadata as code. PreFlight before TestFlight.</span></div>
<p>Read {{.SourceFiles}} source file(s), {{.InfoPlists}} Info.plist(s) and {{.Manifests}} privacy manifest(s).{{.BinaryNote}}
Quotes are from Apple’s <a href="https://developer.apple.com/app-store/review/guidelines/">App Review Guidelines</a> as of {{.GuidelinesUpdated}}.</p>
<p>This is a scan of the code, not App Review: it can’t see everything a reviewer does, and it can be wrong.</p>
</footer>
</main>
</body>
</html>
`))

// findingQuote is a finding's guideline text, in quotes when it is Apple's own words.
func findingQuote(f preflightFinding) string {
	if f.Guideline == nil {
		return ""
	}
	if strings.HasPrefix(f.Guideline.URL, guidelinesURL) {
		return "“" + f.Guideline.Quote + "”"
	}
	return f.Guideline.Quote
}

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
		ink    = hexColor("#17243A")
		muted  = hexColor("#566478")
		faint  = hexColor("#8592A5")
		line   = hexColor("#DBE3ED")
		sky    = hexColor("#2F80ED")
		disc   = hexColor("#93BDF8")
		marks  = hexColor("#1D5FC0")
		bad    = hexColor("#C8352B")
		badBg  = hexColor("#FCECEA")
		warn   = hexColor("#AD6500")
		warnBg = hexColor("#FDF3E1")
		ign    = hexColor("#7C8798")
		ignBg  = hexColor("#EEF1F5")
		ok     = hexColor("#1F7A3D")
		okBg   = hexColor("#E6F4EA")
		quote  = hexColor("#F4F7FB")
		white  = pdfColor{1, 1, 1}
	)
	title := "Preflight report"
	if name := reportName(r); name != "" {
		title += " for " + name
	}
	d := newPDF(title)
	width := pdfPageW - 2*pdfMargin

	// The band: App Bird's sky blue, with the owl's two eyes looking on from the right.
	const bandH, panelTop = 140.0, 106.0
	d.clipRounded(0, 0, pdfPageW, bandH, 0)
	d.rect(0, 0, pdfPageW, bandH, sky)
	eye := hexColor("#458DEF") // the disc color at 22% over the sky
	d.circle(452, 62, 96, eye)
	d.circle(586, 62, 96, eye)
	d.clipRounded(452-96, 62-96, 192, 192, 96)
	d.circle(586, 62, 96, hexColor("#5698F1"))
	d.endClip()
	d.endClip()

	// The app's icon, or the App Bird owl on a white tile.
	owl, owlErr := imgpng.Decode(bytes.NewReader(appBirdIconPNG))
	owlN := -1
	if owlErr == nil {
		owlN = d.addImage(shrink(owl, 128))
	}
	const iconX, iconTop, iconS = pdfMargin, 30.0, 60.0
	drewIcon := false
	if r.iconPNG != nil {
		if img, err := imgpng.Decode(bytes.NewReader(r.iconPNG)); err == nil {
			n := d.addImage(shrink(img, 192))
			d.clipRounded(iconX, iconTop, iconS, iconS, iconS*0.2237)
			d.drawImage(n, iconX, iconTop, iconS, iconS)
			d.endClip()
			drewIcon = true
		}
	}
	if !drewIcon && owlN >= 0 {
		d.roundRect(iconX, iconTop, iconS, iconS, iconS*0.2237, white)
		d.drawImage(owlN, iconX+7, iconTop+7, iconS-14, iconS-14)
		drewIcon = true
	}
	textX := pdfMargin
	if drewIcon {
		textX += iconS + 16
	}
	textW := pdfMargin + width - textX
	size := 22.0
	if tw := pdfWidth(title, true, size); tw > textW {
		size = max(14, size*textW/tw)
	}
	d.text(textX, 31, true, size, white, title)
	by := "A mock App Review by "
	d.text(textX, 59, false, 10.5, white, by)
	bx := textX + pdfWidth(by, false, 10.5)
	d.text(bx, 59, true, 10.5, white, "App Bird")
	d.link(bx, 57, pdfWidth("App Bird", true, 10.5), 15, appBirdRepo)
	d.line(bx, 71.5, bx+pdfWidth("App Bird", true, 10.5), 71.5, 0.6, disc)
	metaC := hexColor("#DCE9FD")
	mx, my := textX, 78.0
	meta := []string{r.GeneratedAt}
	if r.App != "" && r.App != reportName(r) {
		meta = append(meta, r.App)
	}
	for _, m := range meta {
		d.text(mx, my, false, 8.5, metaC, m)
		mx += pdfWidth(m, false, 8.5) + 14
	}
	rootLines := pdfWrapF(r.Root, fontMono, 8, textW)
	if len(rootLines) == 1 && mx+pdfWidthF(r.Root, fontMono, 8) <= pdfMargin+width {
		d.textF(mx, my+0.5, fontMono, 8, metaC, r.Root)
	} else {
		d.textF(textX, my+12, fontMono, 8, metaC, rootLines[0])
	}

	// Summary: four counts, App Store Connect's word and the verdict, in one panel that sits on the band's edge.
	const tileH, verdictH = 62.0, 30.0
	var connectLines []string
	connectH := 0.0
	if r.Connect != nil {
		connectLines = pdfWrapF("App Store Connect: "+r.Connect.Summary(), fontRegular, 9, width-32)
		connectH = float64(len(connectLines))*9*1.4 + 14
	}
	panelH := tileH + connectH + verdictH
	d.roundRect(pdfMargin, panelTop+2, width, panelH, 10, hexColor("#D5DEEA"))
	d.clipRounded(pdfMargin, panelTop, width, panelH, 10)
	d.rect(pdfMargin, panelTop, width, panelH, white)
	verdictColor, verdictBg := ok, okBg
	if len(r.Problems) > 0 {
		verdictColor, verdictBg = bad, badBg
	}
	d.rect(pdfMargin, panelTop+tileH+connectH, width, verdictH, verdictBg)
	d.endClip()
	d.line(pdfMargin, panelTop+tileH, pdfMargin+width, panelTop+tileH, 0.75, line)
	if connectH > 0 {
		d.line(pdfMargin, panelTop+tileH+connectH, pdfMargin+width, panelTop+tileH+connectH, 0.75, line)
		cy := panelTop + tileH + 7
		for i, l := range connectLines {
			lx := pdfMargin + 16
			if i == 0 {
				d.text(lx, cy, true, 9, ink, "App Store Connect:")
				lx += pdfWidth("App Store Connect: ", true, 9)
				l = strings.TrimPrefix(l, "App Store Connect: ")
			}
			d.text(lx, cy, false, 9, muted, l)
			cy += 9 * 1.4
		}
	}
	dests := map[string]*pdfDest{"rejections": {}, "warnings": {}, "passed": {}, "ignored": {}}
	tileW := width / 4
	for i, t := range []struct {
		key, label string
		n          int
		c          pdfColor
	}{{"rejections", "Likely rejections", len(r.Problems), bad}, {"warnings", "Worth a look", len(r.Warnings), warn},
		{"passed", "Passed", len(r.Passed), ok}, {"ignored", "Ignored", len(r.Ignored), ign}} {
		x := pdfMargin + float64(i)*tileW
		if i > 0 {
			d.line(x, panelTop, x, panelTop+tileH, 0.75, line)
		}
		c := t.c
		if t.n == 0 {
			c = hexColor("#B9C2CF")
		}
		d.text(x+16, panelTop+12, true, 24, c, fmt.Sprint(t.n))
		d.text(x+16, panelTop+42, false, 9.5, muted, t.label)
		if t.n > 0 {
			d.jump(x, panelTop, tileW, tileH, dests[t.key])
		}
	}
	d.strokeRounded(pdfMargin, panelTop, width, panelH, 10, 0.75, line)
	cx, cy := pdfMargin+23, panelTop+tileH+connectH+verdictH/2
	d.circle(cx, cy, 7, verdictColor)
	if len(r.Problems) > 0 {
		d.line(cx-2.6, cy-2.6, cx+2.6, cy+2.6, 1.4, white)
		d.line(cx+2.6, cy-2.6, cx-2.6, cy+2.6, 1.4, white)
	} else {
		d.line(cx-3.2, cy+0.2, cx-1, cy+2.4, 1.4, white)
		d.line(cx-1, cy+2.4, cx+3.2, cy-2.4, 1.4, white)
	}
	d.text(cx+14, cy-5, true, 10, verdictColor, preflightVerdict(r))
	d.y = panelTop + panelH + 10

	// heading starts a section; first is the height of what follows it, to keep them together.
	heading := func(s string, n int, c, bg pdfColor, dest *pdfDest, first float64) {
		d.y += 22
		d.need(28 + min(first, 200))
		if dest != nil {
			*dest = d.here()
		}
		d.text(pdfMargin, d.y, true, 15, ink, s)
		if n > 0 {
			label := fmt.Sprint(n)
			px := pdfMargin + pdfWidth(s, true, 15) + 9
			pw := max(20, pdfWidth(label, true, 8.5)+12)
			d.roundRect(px, d.y+1, pw, 14, 7, bg)
			d.text(px+(pw-pdfWidth(label, true, 8.5))/2, d.y+4, true, 8.5, c, label)
		}
		d.y += 28
	}

	// renderCard lays out a finding's text in dd, from dd.y down; the frame is drawn separately.
	const padX, padY = 18.0, 13.0
	renderCard := func(dd *pdfDoc, f preflightFinding) {
		x, w := pdfMargin+padX, width-padX-14
		dd.y += padY
		head := findingTitle(f)
		top := dd.y
		dd.paraF(x, w, fontBold, 11.5, 1.3, ink, head)
		if f.Guideline != nil {
			dd.link(x, top, min(pdfWidth(head, true, 11.5), w), dd.y-top, f.Guideline.URL)
			dd.paraF(x, w, fontMono, 7, 1.4, marks, f.Guideline.URL)
		}
		if f.Where() != "" {
			dd.paraF(x, w, fontMono, 8, 1.4, muted, f.Where())
		}
		dd.y += 5
		dd.paraF(x, w, fontRegular, 10, 1.42, ink, f.Message)
		if f.Guideline != nil {
			q := findingQuote(f)
			lines := pdfWrapF(q, fontRegular, 9, w-22)
			bh := float64(len(lines))*9*1.42 + 12
			dd.y += 6
			dd.need(min(bh, 120))
			dd.roundRect(x, dd.y, w, bh, 5, quote)
			dd.rect(x, dd.y, 2.5, bh, disc)
			dd.y += 6.5
			for _, l := range lines {
				dd.need(9 * 1.42)
				dd.text(x+13, dd.y, false, 9, muted, l)
				dd.y += 9 * 1.42
			}
			dd.y += 5.5
		}
		if f.Ignored != "" {
			lines := pdfWrapF("Ignored: "+f.Ignored, fontRegular, 9.5, w-20)
			bh := float64(len(lines))*9.5*1.4 + 11
			dd.y += 6
			dd.need(bh)
			dd.roundRect(x, dd.y, w, bh, 5, ignBg)
			dd.y += 6
			for i, l := range lines {
				lx := x + 10
				if i == 0 {
					dd.text(lx, dd.y, true, 9.5, muted, "Ignored:")
					lx += pdfWidth("Ignored: ", true, 9.5)
					l = strings.TrimPrefix(l, "Ignored: ")
				}
				dd.text(lx, dd.y, false, 9.5, ink, l)
				dd.y += 9.5 * 1.4
			}
			dd.y += 5
		}
		dd.y += 7
		dd.paraF(x, w, fontMono, 7.5, 1.4, faint, "rule: "+f.Rule)
		dd.y += padY - 4
	}
	// cardHeight is how tall a finding's card is, or a page and more when it doesn't fit on one.
	cardHeight := func(f preflightFinding) float64 {
		scratch := newPDF("")
		scratch.y = 0
		renderCard(scratch, f)
		if len(scratch.pages) > 1 {
			return pdfPageH
		}
		return scratch.y
	}
	card := func(f preflightFinding, bar pdfColor) {
		h := cardHeight(f)
		if h <= pdfPageH-2*pdfMargin {
			d.need(h)
			top := d.y
			d.clipRounded(pdfMargin, top, width, h, 7)
			d.rect(pdfMargin, top, 4, h, bar)
			d.endClip()
			d.strokeRounded(pdfMargin, top, width, h, 7, 0.75, line)
		} else {
			d.need(80)
		}
		renderCard(d, f)
		d.y += 10
	}
	if len(r.Problems) > 0 {
		heading("Likely rejections", len(r.Problems), bad, badBg, dests["rejections"], cardHeight(r.Problems[0]))
		for _, f := range r.Problems {
			card(f, bad)
		}
	}
	if len(r.Warnings) > 0 {
		heading("Worth a look", len(r.Warnings), warn, warnBg, dests["warnings"], cardHeight(r.Warnings[0]))
		for _, f := range r.Warnings {
			card(f, warn)
		}
	}
	if len(r.Passed) > 0 {
		// A compact list: a green check, what passed, and why.
		heading("Passed", len(r.Passed), ok, okBg, dests["passed"], 40)
		for i, f := range r.Passed {
			head := findingTitle(f)
			lines := pdfWrapF(f.Message, fontRegular, 9.5, width-26)
			d.need(float64(len(lines))*9.5*1.4 + 32)
			if i > 0 {
				d.line(pdfMargin, d.y, pdfMargin+width, d.y, 0.5, line)
			}
			d.y += 8
			cx, cy := pdfMargin+6, d.y+6
			d.circle(cx, cy, 6, ok)
			d.line(cx-2.7, cy+0.2, cx-0.8, cy+2.1, 1.2, white)
			d.line(cx-0.8, cy+2.1, cx+2.7, cy-2.1, 1.2, white)
			top := d.y
			d.paraF(pdfMargin+22, width-22, fontBold, 10, 1.4, ink, head)
			if f.Guideline != nil {
				d.link(pdfMargin+22, top, min(pdfWidth(head, true, 10), width-22), d.y-top, f.Guideline.URL)
			}
			d.paraF(pdfMargin+22, width-22, fontRegular, 9.5, 1.4, muted, f.Message)
			d.y += 6
		}
	}
	if len(r.Ignored) > 0 {
		heading("Ignored", len(r.Ignored), ign, ignBg, dests["ignored"], cardHeight(r.Ignored[0]))
		for _, f := range r.Ignored {
			card(f, ign)
		}
	}
	if len(r.UnusedIgnores) > 0 {
		heading("Ignore entries that matched nothing", 0, ink, ink, nil, 30)
		for _, ig := range r.UnusedIgnores {
			d.need(16)
			d.paraF(pdfMargin, width, fontMono, 9, 1.4, ink, strings.TrimSpace(ig.Rule+" "+ig.File))
			if ig.Reason != "" {
				d.paraF(pdfMargin, width, fontRegular, 9.5, 1.4, muted, ig.Reason)
			}
			d.y += 6
		}
	}
	if len(r.Reminders) > 0 {
		// A checklist, with boxes to tick on paper.
		heading("Check these yourself", 0, ink, ink, nil, 40)
		for i, m := range r.Reminders {
			lines := pdfWrapF(m, fontRegular, 10, width-26)
			d.need(float64(len(lines))*14 + 16)
			if i > 0 {
				d.line(pdfMargin, d.y, pdfMargin+width, d.y, 0.5, line)
			}
			d.y += 8
			d.strokeRounded(pdfMargin+1, d.y+1, 9.5, 9.5, 2, 0.9, faint)
			d.paraF(pdfMargin+22, width-22, fontRegular, 10, 1.4, ink, m)
			d.y += 6
		}
	}

	// Footer: who made the report, what it read, and what it can't do.
	d.y += 26
	d.need(70)
	d.line(pdfMargin, d.y, pdfMargin+width, d.y, 0.5, line)
	d.y += 12
	sx := pdfMargin
	if owlN >= 0 {
		d.drawImage(owlN, sx, d.y-2, 15, 15)
		sx += 21
	}
	d.text(sx, d.y+1, true, 9, ink, "App Bird")
	d.link(sx, d.y-1, pdfWidth("App Bird", true, 9), 13, appBirdRepo)
	d.text(sx+pdfWidth("App Bird", true, 9), d.y+1, false, 9, ink, ". Metadata as code. PreFlight before TestFlight.")
	d.y += 20
	d.paraF(pdfMargin, width, fontRegular, 8, 1.45, muted, fmt.Sprintf("Read %d source file(s), %d Info.plist(s) and %d privacy manifest(s).%s "+
		"Quotes are from Apple's App Review Guidelines (%s) as of %s.", r.SourceFiles, r.InfoPlists, r.Manifests, r.BinaryNote(), guidelinesURL, r.GuidelinesUpdated))
	d.paraF(pdfMargin, width, fontRegular, 8, 1.45, muted, "This is a scan of the code, not App Review: it can't see everything a reviewer does, and it can be wrong.")

	// Every page: a sky-blue edge after the first, and the report's name and page number.
	for i := range d.pages {
		d.drawOn(i, func() {
			if i > 0 {
				d.rect(0, 0, pdfPageW, 5, sky)
			}
			d.line(pdfMargin, pdfPageH-40, pdfMargin+width, pdfPageH-40, 0.5, line)
			d.text(pdfMargin, pdfPageH-33, false, 7.5, faint, title)
			label := fmt.Sprintf("Page %d of %d", i+1, len(d.pages))
			d.text(pdfMargin+width-pdfWidth(label, false, 7.5), pdfPageH-33, false, 7.5, faint, label)
		})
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
	fmt.Fprintf(w, "| [Likely rejections](#likely-rejections) | [Worth a look](#worth-a-look) | [Passed](#passed) | [Ignored](#ignored) |\n|---|---|---|---|\n| %d | %d | %d | %d |\n\n",
		len(r.Problems), len(r.Warnings), len(r.Passed), len(r.Ignored))
	if r.Connect != nil {
		fmt.Fprintf(w, "**App Store Connect:** %s\n\n", mdEscape(r.Connect.Summary()))
	}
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
	if len(r.Passed) > 0 {
		fmt.Fprintf(w, "\n## Passed\n\n")
		for _, f := range r.Passed {
			head := mdEscape(findingTitle(f))
			if f.Guideline != nil {
				head = fmt.Sprintf("[%s](%s)", head, f.Guideline.URL)
			}
			fmt.Fprintf(w, "- ✅ **%s**. %s\n", head, mdEscape(f.Message))
		}
	}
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
	fmt.Fprintf(w, "\n---\n\nRead %d source file(s), %d Info.plist(s) and %d privacy manifest(s) in `%s`.%s "+
		"Quotes are from Apple's [App Review Guidelines](%s) as of %s. "+
		"This is a scan of the code, not App Review: it can't see everything a reviewer does, and it can be wrong.\n",
		r.SourceFiles, r.InfoPlists, r.Manifests, r.Root, mdEscape(r.BinaryNote()), guidelinesURL, r.GuidelinesUpdated)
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
	if len(o.args) > 0 && o.binary == "" && isBuiltApp(o.args[len(o.args)-1]) {
		// appbird preflight Journal.ipa: the built app, with the repo found as usual.
		o.binary = o.args[len(o.args)-1]
		o.args = o.args[:len(o.args)-1]
	}
	if len(o.args) > 1 {
		return 2, userErr("Pass at most one folder: appbird preflight [path to the app's repo] [--binary App.ipa]")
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
	var conn *preflightConnect
	if cfg != nil {
		conn = a.checkConnect(o, *cfg)
	}
	r, err := runPreflight(root, cfg, conn != nil && conn.Checked)
	if err != nil {
		return 1, err
	}
	if o.binary != "" {
		if err := scanBuiltApp(r, o.binary); err != nil {
			return 1, err
		}
	}
	if conn != nil {
		conn.addTo(r)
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
