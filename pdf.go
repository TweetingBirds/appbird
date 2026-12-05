package main

import (
	"bytes"
	"fmt"
	"strings"
)

// A small PDF writer for `appbird preflight --pdf`: US Letter pages of wrapped Helvetica text,
// filled rectangles and link areas. It keeps App Bird free of dependencies. Text uses the
// standard Helvetica fonts with WinAnsi encoding, so characters outside Latin-1 become "?".

const (
	pdfPageW  = 612.0
	pdfPageH  = 792.0
	pdfMargin = 54.0
)

type pdfColor [3]float64

func hexColor(h string) pdfColor {
	var r, g, b int
	fmt.Sscanf(strings.TrimPrefix(h, "#"), "%02x%02x%02x", &r, &g, &b)
	return pdfColor{float64(r) / 255, float64(g) / 255, float64(b) / 255}
}

type pdfLink struct {
	x, y, w, h float64
	url        string
}

type pdfPage struct {
	content bytes.Buffer
	links   []pdfLink
}

type pdfDoc struct {
	pages []*pdfPage
	y     float64 // the next line's top, measured down from the page's top
	title string
}

func newPDF(title string) *pdfDoc {
	d := &pdfDoc{title: title}
	d.newPage()
	return d
}

func (d *pdfDoc) page() *pdfPage { return d.pages[len(d.pages)-1] }

func (d *pdfDoc) newPage() {
	d.pages = append(d.pages, &pdfPage{})
	d.y = pdfMargin
}

// need starts a new page unless h points fit below the current line.
func (d *pdfDoc) need(h float64) {
	if d.y+h > pdfPageH-pdfMargin {
		d.newPage()
	}
}

func (d *pdfDoc) rect(x, top, w, h float64, c pdfColor) {
	fmt.Fprintf(&d.page().content, "%.3f %.3f %.3f rg %.2f %.2f %.2f %.2f re f\n", c[0], c[1], c[2], x, pdfPageH-top-h, w, h)
}

// text draws one line with its top at `top`.
func (d *pdfDoc) text(x, top float64, bold bool, size float64, c pdfColor, s string) {
	font := "F1"
	if bold {
		font = "F2"
	}
	baseline := pdfPageH - top - size*0.8
	fmt.Fprintf(&d.page().content, "BT /%s %.1f Tf %.3f %.3f %.3f rg %.2f %.2f Td (%s) Tj ET\n",
		font, size, c[0], c[1], c[2], x, baseline, pdfEscape(s))
}

func (d *pdfDoc) link(x, top, w, h float64, url string) {
	d.page().links = append(d.page().links, pdfLink{x, pdfPageH - top - h, w, h, url})
}

// para writes wrapped text at x, width w, and moves down.
func (d *pdfDoc) para(x, w float64, bold bool, size float64, c pdfColor, s string) {
	lead := size * 1.35
	for _, line := range pdfWrap(s, bold, size, w) {
		d.need(lead)
		d.text(x, d.y, bold, size, c, line)
		d.y += lead
	}
}

func (d *pdfDoc) bytes() []byte {
	var out bytes.Buffer
	var offsets []int
	obj := func(body string) int {
		offsets = append(offsets, out.Len())
		n := len(offsets)
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", n, body)
		return n
	}
	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	// Fixed numbering: 1 catalog, 2 pages, 3 regular font, 4 bold font, 5 info, then per page.
	n := len(d.pages)
	pageNum := func(i int) int { return 6 + i*2 }
	var kids []string
	for i := range d.pages {
		kids = append(kids, fmt.Sprintf("%d 0 R", pageNum(i)))
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), n))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>")
	obj(fmt.Sprintf("<< /Title (%s) /Producer (App Bird %s) >>", pdfEscape(d.title), pdfEscape(version)))
	for i, p := range d.pages {
		var annots []string
		for _, l := range p.links {
			annots = append(annots, fmt.Sprintf("<< /Type /Annot /Subtype /Link /Rect [%.2f %.2f %.2f %.2f] /Border [0 0 0] /A << /S /URI /URI (%s) >> >>",
				l.x, l.y, l.x+l.w, l.y+l.h, pdfEscape(l.url)))
		}
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.0f %.0f] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents %d 0 R /Annots [%s] >>",
			pdfPageW, pdfPageH, pageNum(i)+1, strings.Join(annots, " ")))
		obj(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", p.content.Len(), p.content.String()))
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, off := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R /Info 5 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return out.Bytes()
}

// winAnsi maps the characters the report uses outside ASCII to WinAnsiEncoding.
var winAnsi = map[rune]byte{'‘': 0x91, '’': 0x92, '“': 0x93, '”': 0x94, '•': 0x95, '–': 0x96, '—': 0x97, '…': 0x85, '€': 0x80, '™': 0x99}

func pdfEncode(s string) []byte {
	var b []byte
	for _, r := range s {
		switch {
		case r == '\t':
			b = append(b, ' ')
		case r >= 0x20 && r < 0x7f, r >= 0xa0 && r <= 0xff:
			b = append(b, byte(r))
		case winAnsi[r] != 0:
			b = append(b, winAnsi[r])
		default:
			b = append(b, '?')
		}
	}
	return b
}

func pdfEscape(s string) string {
	var out strings.Builder
	for _, c := range pdfEncode(s) {
		if c == '(' || c == ')' || c == '\\' {
			out.WriteByte('\\')
		}
		out.WriteByte(c)
	}
	return out.String()
}

// Helvetica advance widths (1/1000 em) for ASCII 32-126, from the standard font metrics.
var helveticaWidths = [95]int{
	278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556,
	1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778,
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556,
	333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556,
	556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584,
}

func pdfWidth(s string, bold bool, size float64) float64 {
	total := 0
	for _, c := range pdfEncode(s) {
		w := 556
		if c >= 32 && c < 127 {
			w = helveticaWidths[c-32]
		}
		total += w
	}
	scale := 1.0
	if bold {
		scale = 1.07 // Helvetica-Bold runs a little wider
	}
	return float64(total) * size / 1000 * scale
}

// pdfWrap breaks s into lines no wider than w, keeping its own line breaks. A word longer
// than a line (a long path or URL) is split.
func pdfWrap(s string, bold bool, size, w float64) []string {
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		line := ""
		for _, word := range strings.Fields(para) {
			for pdfWidth(word, bold, size) > w {
				rs := []rune(word)
				cut := len(rs)
				for cut > 1 && pdfWidth(string(rs[:cut]), bold, size) > w {
					cut--
				}
				if line != "" {
					lines = append(lines, line)
					line = ""
				}
				lines = append(lines, string(rs[:cut]))
				word = string(rs[cut:])
			}
			try := word
			if line != "" {
				try = line + " " + word
			}
			if pdfWidth(try, bold, size) > w && line != "" {
				lines = append(lines, line)
				line = word
			} else {
				line = try
			}
		}
		lines = append(lines, line)
	}
	return lines
}
