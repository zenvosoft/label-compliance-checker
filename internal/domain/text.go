package domain

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

type tokenKind int

const (
	wordToken   tokenKind = iota
	numberToken           // 250 or 0,5 or 1.000
	symbolToken           // changes the meaning: %, °, <, ±, a minus or a range dash
	punctToken            // ignored when only the words are compared
	fieldToken            // {number} or {any} in approved wording
)

// token is one unit of comparison with its place in the original text.
type token struct {
	kind       tokenKind
	raw        string // cleaned, with upper and lower case
	fold       string // for comparison without case
	space      bool   // white space comes before it
	start, end int    // byte offsets
}

// marks lists letters that can be written with a separate accent character.
// Text copied from PDF files often has them in two parts.
var marks = map[rune]string{
	'\u0300': "AÀEÈIÌOÒUÙaàeèiìoòuùNǸnǹ",
	'\u0301': "AÁEÉIÍOÓUÚYÝaáeéiíoóuúyýCĆcćNŃnńSŚsśZŹzźLĹlĺRŔrŕ",
	'\u0302': "AÂEÊIÎOÔUÛaâeêiîoôuûCĈcĉGĜgĝHĤhĥJĴjĵSŜsŝWŴwŵYŶyŷ",
	'\u0303': "AÃNÑOÕaãnñoõIĨiĩUŨuũ",
	'\u0308': "AÄEËIÏOÖUÜYŸaäeëiïoöuüyÿ",
	'\u030a': "AÅaåUŮuů",
	'\u030b': "OŐoőUŰuű",
	'\u030c': "CČcčDĎdďEĚeěNŇnňRŘrřSŠsšTŤtťZŽzž",
	'\u0304': "AĀaāEĒeēIĪiīOŌoōUŪuū",
	'\u0306': "AĂaăGĞgğ",
	'\u0307': "EĖeėZŻzżGĠgġCĊcċIİ",
	'\u0327': "CÇcçSŞsşTŢtţGĢKĶkķLĻlļNŅnņ",
	'\u0326': "SȘsșTȚtț",
	'\u0328': "AĄaąEĘeęIĮiįUŲuų",
}

func compose(base, mark rune) (rune, bool) {
	pairs := []rune(marks[mark])
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i] == base {
			return pairs[i+1], true
		}
	}
	return 0, false
}

// clean replaces characters that look the same but are coded differently.
func clean(r rune) string {
	switch r {
	case '\u00ad', '\u200b', '\u200c', '\u200d', '\u2060', '\ufeff', '\u200e', '\u200f':
		return "" // invisible
	case '\u2018', '\u2019', '\u201a', '\u02bc', '\u00b4', '`':
		return "'"
	case '\u201c', '\u201d', '\u201e', '\u00ab', '\u00bb':
		return "\""
	case '\u2010', '\u2011', '\u2012', '\u2013', '\u2014', '\u2212':
		return "-"
	case '\u00b5':
		return "\u03bc" // micro sign and Greek mu
	case '\u2126':
		return "\u03a9"
	case '\u00ba', '\u02da':
		return "°"
	case '\u2103':
		return "°C"
	case '\u2109':
		return "°F"
	case '\u2026':
		return "..."
	case '\ufb00':
		return "ff"
	case '\ufb01':
		return "fi"
	case '\ufb02':
		return "fl"
	case '\ufb03':
		return "ffi"
	case '\ufb04':
		return "ffl"
	}
	return string(r)
}

// glyph is a cleaned character with its place in the original text.
type glyph struct {
	r          rune
	start, end int
}

func glyphs(s string) []glyph {
	out := make([]glyph, 0, len(s))
	for i, r := range s {
		end := i + utf8.RuneLen(r)
		if r == utf8.RuneError {
			end = i + 1
		}
		if n := len(out); n > 0 && marks[r] != "" {
			if c, ok := compose(out[n-1].r, r); ok {
				out[n-1].r, out[n-1].end = c, end
				continue
			}
		}
		for _, x := range clean(r) {
			out = append(out, glyph{x, i, end})
		}
	}
	return out
}

// alone reports scripts that are written without spaces. Each character is
// compared by itself.
func alone(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar)
}

func letter(r rune) bool { return (unicode.IsLetter(r) || unicode.IsMark(r)) && !alone(r) }

// tokenize splits a text. With join, a word that is hyphenated at the end of a
// line is put together again.
func tokenize(s string, join bool) []token {
	g := glyphs(s)
	var out []token
	space := true
	add := func(kind tokenKind, from, to int) {
		var b strings.Builder
		for _, x := range g[from:to] {
			b.WriteRune(x.r)
		}
		raw := b.String()
		fold := strings.ReplaceAll(strings.ToLower(raw), "ß", "ss")
		out = append(out, token{kind, raw, fold, space, g[from].start, g[to-1].end})
		space = false
	}
	for i := 0; i < len(g); {
		r := g[i].r
		switch {
		case unicode.IsSpace(r):
			space = true
			i++
		case letter(r):
			j := i + 1
			for j < len(g) && (letter(g[j].r) || (g[j].r == '\'' && j+1 < len(g) && letter(g[j+1].r))) {
				j++
			}
			if next := lineBreak(g, j); join && next > 0 {
				add(wordToken, i, j)
				k := next
				for k < len(g) && letter(g[k].r) {
					k++
				}
				rest := ""
				for _, x := range g[next:k] {
					rest += string(x.r)
				}
				t := &out[len(out)-1]
				t.raw += rest
				t.fold += strings.ReplaceAll(strings.ToLower(rest), "ß", "ss")
				t.end = g[k-1].end
				i = k
				continue
			}
			add(wordToken, i, j)
			i = j
		case unicode.IsDigit(r):
			j := i + 1
			for j < len(g) && (unicode.IsDigit(g[j].r) || ((g[j].r == '.' || g[j].r == ',') && j+1 < len(g) && unicode.IsDigit(g[j+1].r))) {
				j++
			}
			add(numberToken, i, j)
			i = j
		case r == '-' && i+1 < len(g) && unicode.IsDigit(g[i+1].r):
			add(symbolToken, i, i+1) // minus or range
			i++
		case alone(r):
			add(wordToken, i, i+1)
			i++
		case unicode.IsSymbol(r) || strings.ContainsRune("%‰&/@#*†‡", r):
			add(symbolToken, i, i+1)
			i++
		default:
			add(punctToken, i, i+1)
			i++
		}
	}
	return out
}

// lineBreak returns where a hyphenated word goes on after the line break, or 0.
func lineBreak(g []glyph, i int) int {
	if i >= len(g) || g[i].r != '-' {
		return 0
	}
	broken := false
	for i++; i < len(g) && unicode.IsSpace(g[i].r); i++ {
		broken = broken || g[i].r == '\n' || g[i].r == '\r'
	}
	if broken && i < len(g) && unicode.IsLower(g[i].r) {
		return i
	}
	return 0
}

// wording prepares approved text. {number} stands for one number and {any} for
// one or more words. Other fields are replaced before.
func wording(s string, words bool) []token {
	var out []token
	for s != "" {
		i, name := -1, ""
		for _, f := range []string{"{number}", "{any}"} {
			if k := strings.Index(s, f); k >= 0 && (i < 0 || k < i) {
				i, name = k, f
			}
		}
		if i < 0 {
			out = append(out, tokenize(s, false)...)
			break
		}
		out = append(out, tokenize(s[:i], false)...)
		out = append(out, token{kind: fieldToken, raw: name, fold: name, space: i > 0 && unicode.IsSpace(rune(s[i-1]))})
		s = s[i+len(name):]
	}
	return comparable(out, words)
}

func comparable(in []token, words bool) []token {
	if !words {
		return in
	}
	out := make([]token, 0, len(in))
	for _, t := range in {
		if t.kind != punctToken {
			out = append(out, t)
		}
	}
	return out
}

func equal(w, t token, words bool) bool {
	if w.kind == fieldToken {
		return w.raw == "{any}" || t.kind == numberToken
	}
	if words {
		return w.fold == t.fold
	}
	return w.raw == t.raw
}

// Part is a piece of a comparison.
type Part struct {
	Kind string `json:"kind"` // same, missing (only approved), added (only on the label)
	Text string `json:"text"`
}

// match is a place on the label that is equal or close to approved wording.
type match struct {
	start, end int // bytes
	first      int // token index
	last       int
	distance   int
}

const barrier = 1 << 20

// align finds approved wording w in the label t. It is the edit distance of
// words with a free start and end: a missing, an added and a replaced word
// cost 1 each. closed marks tokens that cannot be used. The result has the
// distance and the first token for each last token.
func align(w, t []token, words bool, closed func(token) bool) (dist, first []int) {
	n := len(t)
	dist, first = make([]int, n+1), make([]int, n+1)
	for j := range first {
		first[j] = j
	}
	shut := make([]bool, n)
	if closed != nil {
		for j := range t {
			shut[j] = closed(t[j])
		}
	}
	for i, x := range w {
		diag, diagFirst := dist[0], first[0]
		dist[0] = i + 1
		for j := 1; j <= n; j++ {
			up, upFirst := dist[j], first[j]
			sub, ins := 1, 1
			if equal(x, t[j-1], words) {
				sub = 0
			}
			if x.kind == fieldToken && x.raw == "{any}" {
				ins = 0
			}
			if shut[j-1] {
				sub, ins = barrier, barrier
			}
			best, from := diag+sub, diagFirst
			if up+1 < best {
				best, from = up+1, upFirst
			}
			if dist[j-1]+ins < best {
				best, from = dist[j-1]+ins, first[j-1]
			}
			diag, diagFirst = up, upFirst
			dist[j], first[j] = best, from
		}
	}
	return dist, first
}

// exact returns every place where the wording stands without a difference.
func exact(w, t []token, words bool) []match {
	if len(w) == 0 || len(t) == 0 {
		return nil
	}
	dist, first := align(w, t, words, nil)
	var out []match
	next := 0
	for j := 1; j <= len(t); j++ {
		if dist[j] == 0 && first[j] >= next && first[j] < j {
			from := first[j]
			// {any} at the end takes the rest of the word, such as a lot code.
			for w[len(w)-1].raw == "{any}" && j < len(t) && !t[j].space {
				j++
			}
			out = append(out, match{t[from].start, t[j-1].end, from, j - 1, 0})
			next = j
		}
	}
	return out
}

// closest returns the most similar place that is still free.
func closest(w, t []token, words bool, closed func(token) bool) (match, bool) {
	if len(w) == 0 || len(t) == 0 {
		return match{}, false
	}
	dist, first := align(w, t, words, closed)
	best := -1
	for j := 1; j <= len(t); j++ {
		if first[j] < j && dist[j] < len(w) && (best < 0 || dist[j] < dist[best]) {
			best = j
		}
	}
	if best < 0 {
		return match{}, false
	}
	return match{t[first[best]].start, t[best-1].end, first[best], best - 1, dist[best]}, true
}

// compare explains the difference between the wording and a piece of the label.
func compare(w, t []token, words bool) []Part {
	m, n := len(w), len(t)
	d := make([][]int, m+1)
	for i := range d {
		d[i] = make([]int, n+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	insert := func(i int) int {
		if i > 0 && w[i-1].kind == fieldToken && w[i-1].raw == "{any}" {
			return 0
		}
		return 1
	}
	for i := 1; i <= m; i++ {
		for j := 1; j <= n; j++ {
			sub := 1
			if equal(w[i-1], t[j-1], words) {
				sub = 0
			}
			d[i][j] = min(d[i-1][j-1]+sub, d[i-1][j]+1, d[i][j-1]+insert(i))
		}
	}
	type step struct {
		kind string
		tok  token
	}
	var back []step
	for i, j := m, n; i > 0 || j > 0; {
		switch {
		case i > 0 && j > 0 && equal(w[i-1], t[j-1], words) && d[i][j] == d[i-1][j-1]:
			back = append(back, step{"same", t[j-1]})
			i, j = i-1, j-1
		case j > 0 && i > 0 && insert(i) == 0 && d[i][j] == d[i][j-1]:
			back = append(back, step{"same", t[j-1]})
			j--
		case i > 0 && j > 0 && d[i][j] == d[i-1][j-1]+1 && !equal(w[i-1], t[j-1], words):
			back = append(back, step{"added", t[j-1]}, step{"missing", w[i-1]})
			i, j = i-1, j-1
		case i > 0 && d[i][j] == d[i-1][j]+1:
			back = append(back, step{"missing", w[i-1]})
			i--
		default:
			back = append(back, step{"added", t[j-1]})
			j--
		}
	}
	// Put neighbouring changes together: first all that is missing, then all
	// that was added.
	var out []Part
	var missing, added []token
	write := func(kind string, list []token) {
		if len(list) > 0 {
			out = append(out, Part{kind, joinTokens(list)})
		}
	}
	var same []token
	for k := len(back) - 1; k >= 0; k-- {
		switch s := back[k]; s.kind {
		case "same":
			write("missing", missing)
			write("added", added)
			missing, added = nil, nil
			same = append(same, s.tok)
		default:
			write("same", same)
			same = nil
			if s.kind == "missing" {
				missing = append(missing, s.tok)
			} else {
				added = append(added, s.tok)
			}
		}
	}
	write("same", same)
	write("missing", missing)
	write("added", added)
	return out
}

func joinTokens(list []token) string {
	var b strings.Builder
	for i, t := range list {
		if i > 0 && t.space {
			b.WriteByte(' ')
		}
		b.WriteString(t.raw)
	}
	return b.String()
}

// phrase finds a forbidden phrase. A star at the end of a word stands for any
// ending: cure* finds cures and cured.
func phrase(p string, t []token) []match {
	type piece struct {
		tokens []token
		open   bool
	}
	var pieces []piece
	for _, word := range strings.Fields(p) {
		open := strings.HasSuffix(word, "*") && word != "*"
		pieces = append(pieces, piece{comparable(tokenize(strings.TrimSuffix(word, "*"), false), true), open})
	}
	var w []token
	open := map[int]bool{}
	for _, x := range pieces {
		w = append(w, x.tokens...)
		if x.open && len(w) > 0 {
			open[len(w)-1] = true
		}
	}
	if len(w) == 0 {
		return nil
	}
	var out []match
	for i := 0; i+len(w) <= len(t); i++ {
		ok := true
		for k := range w {
			if open[k] {
				ok = ok && strings.HasPrefix(t[i+k].fold, w[k].fold)
			} else {
				ok = ok && t[i+k].fold == w[k].fold
			}
		}
		if ok {
			out = append(out, match{t[i].start, t[i+len(w)-1].end, i, i + len(w) - 1, 0})
			i += len(w) - 1
		}
	}
	return out
}
