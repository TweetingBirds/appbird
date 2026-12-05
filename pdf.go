package main

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"image"
	"strings"
)

// A small PDF writer for `appbird preflight --pdf`: US Letter pages of wrapped Helvetica and
// Courier text, filled and stroked shapes, images and link areas. It keeps App Bird free of
// dependencies. Text uses the standard fonts with WinAnsi encoding, so characters outside
// Latin-1 become "?".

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
	dest       *pdfDest // a place in this document, instead of a URL
}

// pdfDest is a spot in the document: a page index and a distance from the page's top.
type pdfDest struct {
	page int
	top  float64
}

// pdfImage is an RGB image, deflated.
type pdfImage struct {
	w, h int
	data []byte
}

type pdfPage struct {
	content bytes.Buffer
	links   []pdfLink
}

type pdfDoc struct {
	pages  []*pdfPage
	images []pdfImage
	y      float64 // the next line's top, measured down from the page's top
	title  string
	onPage int // with drawOn, the page being drawn on; else -1, the last
}

func newPDF(title string) *pdfDoc {
	d := &pdfDoc{title: title, onPage: -1}
	d.newPage()
	return d
}

func (d *pdfDoc) page() *pdfPage {
	if d.onPage >= 0 {
		return d.pages[d.onPage]
	}
	return d.pages[len(d.pages)-1]
}

// drawOn runs draw with page i as the one the drawing helpers draw on, as for page footers.
func (d *pdfDoc) drawOn(i int, draw func()) {
	d.onPage = i
	draw()
	d.onPage = -1
}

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

// pdfFont is one of the standard fonts the writer uses.
type pdfFont int

const (
	fontRegular pdfFont = iota // Helvetica
	fontBold                   // Helvetica-Bold
	fontMono                   // Courier, for paths and rule ids
)

func fontOf(bold bool) pdfFont {
	if bold {
		return fontBold
	}
	return fontRegular
}

// roundedPath adds a rounded rectangle to the current path.
func (d *pdfDoc) roundedPath(x, top, w, h, r float64) {
	y := pdfPageH - top - h
	r = min(r, w/2, h/2)
	k := r * 0.5523 // Bézier circle constant
	c := &d.page().content
	fmt.Fprintf(c, "%.2f %.2f m %.2f %.2f l %.2f %.2f %.2f %.2f %.2f %.2f c ", x+r, y, x+w-r, y, x+w-r+k, y, x+w, y+r-k, x+w, y+r)
	fmt.Fprintf(c, "%.2f %.2f l %.2f %.2f %.2f %.2f %.2f %.2f c ", x+w, y+h-r, x+w, y+h-r+k, x+w-r+k, y+h, x+w-r, y+h)
	fmt.Fprintf(c, "%.2f %.2f l %.2f %.2f %.2f %.2f %.2f %.2f c ", x+r, y+h, x+r-k, y+h, x, y+h-r+k, x, y+h-r)
	fmt.Fprintf(c, "%.2f %.2f l %.2f %.2f %.2f %.2f %.2f %.2f c h ", x, y+r, x, y+r-k, x+r-k, y, x+r, y)
}

// roundRect fills a rounded rectangle.
func (d *pdfDoc) roundRect(x, top, w, h, r float64, c pdfColor) {
	fmt.Fprintf(&d.page().content, "%.3f %.3f %.3f rg ", c[0], c[1], c[2])
	d.roundedPath(x, top, w, h, r)
	d.page().content.WriteString("f\n")
}

// strokeRounded outlines a rounded rectangle with a line lw points wide.
func (d *pdfDoc) strokeRounded(x, top, w, h, r, lw float64, c pdfColor) {
	fmt.Fprintf(&d.page().content, "%.2f w %.3f %.3f %.3f RG ", lw, c[0], c[1], c[2])
	d.roundedPath(x, top, w, h, r)
	d.page().content.WriteString("S\n")
}

// circle fills a circle centered at (cx, cy), cy measured down from the page's top.
func (d *pdfDoc) circle(cx, cy, r float64, c pdfColor) {
	d.roundRect(cx-r, cy-r, 2*r, 2*r, r, c)
}

// line draws a straight line with round caps; the y values are measured down from the top.
func (d *pdfDoc) line(x1, y1, x2, y2, lw float64, c pdfColor) {
	fmt.Fprintf(&d.page().content, "%.2f w 1 J 1 j %.3f %.3f %.3f RG %.2f %.2f m %.2f %.2f l S\n",
		lw, c[0], c[1], c[2], x1, pdfPageH-y1, x2, pdfPageH-y2)
}

// text draws one line with its top at `top`.
func (d *pdfDoc) text(x, top float64, bold bool, size float64, c pdfColor, s string) {
	d.textF(x, top, fontOf(bold), size, c, s)
}

func (d *pdfDoc) textF(x, top float64, f pdfFont, size float64, c pdfColor, s string) {
	baseline := pdfPageH - top - size*0.8
	fmt.Fprintf(&d.page().content, "BT /F%d %.1f Tf %.3f %.3f %.3f rg %.2f %.2f Td (%s) Tj ET\n",
		int(f)+1, size, c[0], c[1], c[2], x, baseline, pdfEscape(s))
}

func (d *pdfDoc) link(x, top, w, h float64, url string) {
	d.page().links = append(d.page().links, pdfLink{x: x, y: pdfPageH - top - h, w: w, h: h, url: url})
}

// jump makes an area that goes to dest, which may be filled in later.
func (d *pdfDoc) jump(x, top, w, h float64, dest *pdfDest) {
	d.page().links = append(d.page().links, pdfLink{x: x, y: pdfPageH - top - h, w: w, h: h, dest: dest})
}

// here is the current spot, for a jump to point at.
func (d *pdfDoc) here() pdfDest { return pdfDest{len(d.pages) - 1, d.y} }

// addImage stores an image and returns its number for drawImage.
func (d *pdfDoc) addImage(img image.Image) int {
	b := img.Bounds()
	var raw bytes.Buffer
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := img.At(x, y).RGBA()
			// Flatten transparency onto white.
			mix := func(c uint32) byte { return byte((c*a/0xffff + (0xffff - a)) >> 8) }
			raw.Write([]byte{mix(r), mix(g), mix(bl)})
		}
	}
	var z bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&z, zlib.BestCompression)
	zw.Write(raw.Bytes())
	zw.Close()
	d.images = append(d.images, pdfImage{b.Dx(), b.Dy(), z.Bytes()})
	return len(d.images) - 1
}

func (d *pdfDoc) drawImage(n int, x, top, w, h float64) {
	fmt.Fprintf(&d.page().content, "q %.2f 0 0 %.2f %.2f %.2f cm /Im%d Do Q\n", w, h, x, pdfPageH-top-h, n)
}

// clipRounded starts a rounded-rectangle clip; end it with endClip.
func (d *pdfDoc) clipRounded(x, top, w, h, r float64) {
	d.page().content.WriteString("q ")
	d.roundedPath(x, top, w, h, r)
	d.page().content.WriteString("W n\n")
}

func (d *pdfDoc) endClip() { d.page().content.WriteString("Q\n") }

// para writes wrapped text at x, width w, and moves down.
func (d *pdfDoc) para(x, w float64, bold bool, size float64, c pdfColor, s string) {
	d.paraF(x, w, fontOf(bold), size, 1.35, c, s)
}

// paraF is para in any font, with line spacing lead (a multiple of size).
func (d *pdfDoc) paraF(x, w float64, f pdfFont, size, lead float64, c pdfColor, s string) {
	for _, line := range pdfWrapF(s, f, size, w) {
		d.need(size * lead)
		d.textF(x, d.y, f, size, c, line)
		d.y += size * lead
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
	// Fixed numbering: 1 catalog, 2 pages, 3 regular font, 4 bold font, 5 info, 6 mono font,
	// then per page.
	n := len(d.pages)
	pageNum := func(i int) int { return 7 + i*2 }
	imageNum := func(i int) int { return 7 + n*2 + i }
	var kids []string
	for i := range d.pages {
		kids = append(kids, fmt.Sprintf("%d 0 R", pageNum(i)))
	}
	var xobjects []string
	for i := range d.images {
		xobjects = append(xobjects, fmt.Sprintf("/Im%d %d 0 R", i, imageNum(i)))
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), n))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>")
	obj(fmt.Sprintf("<< /Title (%s) /Producer (App Bird %s) >>", pdfEscape(d.title), pdfEscape(version)))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Courier /Encoding /WinAnsiEncoding >>")
	for i, p := range d.pages {
		var annots []string
		for _, l := range p.links {
			action := fmt.Sprintf("/A << /S /URI /URI (%s) >>", pdfEscape(l.url))
			if l.dest != nil {
				action = fmt.Sprintf("/Dest [%d 0 R /XYZ 0 %.2f 0]", pageNum(l.dest.page), pdfPageH-l.dest.top+12)
			}
			annots = append(annots, fmt.Sprintf("<< /Type /Annot /Subtype /Link /Rect [%.2f %.2f %.2f %.2f] /Border [0 0 0] %s >>",
				l.x, l.y, l.x+l.w, l.y+l.h, action))
		}
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.0f %.0f] /Resources << /Font << /F1 3 0 R /F2 4 0 R /F3 6 0 R >> /XObject << %s >> >> /Contents %d 0 R /Annots [%s] >>",
			pdfPageW, pdfPageH, strings.Join(xobjects, " "), pageNum(i)+1, strings.Join(annots, " ")))
		obj(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", p.content.Len(), p.content.String()))
	}
	for _, im := range d.images {
		obj(fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /FlateDecode /Length %d >>\nstream\n%s\nendstream",
			im.w, im.h, len(im.data), im.data))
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
	return pdfWidthF(s, fontOf(bold), size)
}

func pdfWidthF(s string, f pdfFont, size float64) float64 {
	if f == fontMono {
		return float64(len(pdfEncode(s))) * 0.6 * size
	}
	bold := f == fontBold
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
	return pdfWrapF(s, fontOf(bold), size, w)
}

func pdfWrapF(s string, f pdfFont, size, w float64) []string {
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		line := ""
		for _, word := range strings.Fields(para) {
			for pdfWidthF(word, f, size) > w {
				rs := []rune(word)
				cut := len(rs)
				for cut > 1 && pdfWidthF(string(rs[:cut]), f, size) > w {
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
			if pdfWidthF(try, f, size) > w && line != "" {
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
