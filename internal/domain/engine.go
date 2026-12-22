package domain

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/label-compliance-checker/internal/platform/fault"
	"zenvosoft.com/label-compliance-checker/internal/platform/store"
)

const copySimilarity = 80 // percent; a second copy must be this close to be reported

var fieldName = regexp.MustCompile(`\{([a-z][a-z0-9_]*)\}`)

// fill replaces the fields of a wording with the values of the specification.
// It returns the names that have no value.
func fill(text string, fields map[string]string) (string, []string) {
	var missing []string
	out := fieldName.ReplaceAllStringFunc(text, func(x string) string {
		name := x[1 : len(x)-1]
		if name == "number" || name == "any" {
			return x
		}
		if v := fields[name]; v != "" {
			return v
		}
		missing = append(missing, name)
		return x
	})
	return out, missing
}

// valid returns the wording that applies on a day: the newest approved version
// that has started.
func (s *Service) valid(tx *store.Tx, statement int64, language string, day time.Time) (Wording, bool) {
	var best Wording
	for _, w := range s.wordings.List(tx, func(w Wording) bool {
		return w.StatementID == statement && w.Language == language && w.Status == WordingApproved && !w.ValidFrom.After(day)
	}) {
		if w.No > best.No {
			best = w
		}
	}
	return best, best.ID != 0
}

// Outcome is the result of comparing a text with a specification.
type Outcome struct {
	Findings []Finding
	Marks    []Mark
	Used     []Used
}

// Blocks counts blocking findings.
func (o Outcome) Blocks() int {
	n := 0
	for _, f := range o.Findings {
		if f.Block {
			n++
		}
	}
	return n
}

type job struct {
	statement Statement
	language  string
	mandatory bool
	wording   Wording
	text      string // with the fields filled in
	tokens    []token
	words     bool
	done      bool // found at least once without a difference
}

// label is a text cut in different ways.
type label struct {
	text string
	full [2][]token // all tokens: as written, and with hyphenated words joined
	word [2][]token // without punctuation
	n    int        // 2 when the text has hyphenated words
}

func newLabel(text string) label {
	l := label{text: text, n: 1}
	l.full[0] = tokenize(text, false)
	l.full[1] = tokenize(text, true)
	if len(l.full[0]) != len(l.full[1]) {
		l.n = 2
	}
	for i := range l.full {
		l.word[i] = comparable(l.full[i], true)
	}
	return l
}

func (l label) tokens(words bool, i int) []token {
	if words {
		return l.word[i]
	}
	return l.full[i]
}

// run compares a label text with the approved wording of a specification.
//
//  1. Every approved text is searched word by word. Exact places are marked.
//  2. What was not found is searched again in the rest of the text, allowing
//     differences. Similarity = 1 − differing words ÷ approved words.
//  3. Forbidden phrases are searched outside of exactly approved text.
//  4. Longer pieces that belong to nothing are reported as unknown.
func (s *Service) run(tx *store.Tx, spec Spec, text string) (Outcome, error) {
	var out Outcome
	market, err := s.markets.Get(tx, spec.MarketID)
	if err != nil {
		return out, err
	}
	set, now := s.rules(tx), time.Now()
	l := newLabel(text)
	var jobs []*job
	for _, r := range s.requirements.List(tx, func(r Requirement) bool { return r.SpecID == spec.ID }) {
		st, err := s.statements.Get(tx, r.StatementID)
		if err != nil {
			return out, err
		}
		for _, lang := range market.Languages {
			j := &job{statement: st, language: lang, mandatory: r.Mandatory, words: st.Compare != CompareExact}
			w, ok := s.valid(tx, st.ID, lang, now)
			problem := ""
			if !ok {
				problem = "There is no approved wording in this language."
			} else {
				var missing []string
				j.wording = w
				if j.text, missing = fill(w.Text, spec.Fields); len(missing) > 0 {
					problem = "The specification has no value for {" + strings.Join(missing, "}, {") + "}."
				}
			}
			if problem != "" {
				if r.Mandatory {
					out.Findings = append(out.Findings, Finding{Kind: NoWording, Block: true, StatementID: st.ID, Statement: st.Label(), Language: lang, Advice: problem})
					out.Used = append(out.Used, Used{st.ID, lang, w.ID, NoWording})
				}
				continue
			}
			j.tokens = wording(j.text, j.words)
			jobs = append(jobs, j)
		}
	}
	// 1. exact places
	covered := make([]bool, len(text)+1)
	cover := func(m match, kind string) {
		out.Marks = append(out.Marks, Mark{m.start, m.end, kind})
		for i := m.start; i < m.end; i++ {
			covered[i] = true
		}
	}
	for _, j := range jobs {
		for i := 0; i < l.n && !j.done; i++ {
			for _, m := range exact(j.tokens, l.tokens(j.words, i), j.words) {
				cover(m, "ok")
				j.done = true
			}
		}
	}
	closed := func(t token) bool { return covered[t.start] }
	approved := append([]bool{}, covered...)
	// 2. similar places. Statements that were not found choose first.
	sort.SliceStable(jobs, func(a, b int) bool { return !jobs[a].done && jobs[b].done })
	for _, j := range jobs {
		f := Finding{StatementID: j.statement.ID, Statement: j.statement.Label(), Language: j.language, Expected: j.text, Block: j.mandatory}
		best, which, similar := match{}, 0, -1
		for i := 0; i < l.n; i++ {
			if m, ok := closest(j.tokens, l.tokens(j.words, i), j.words, closed); ok {
				if p := similarity(m.distance, len(j.tokens)); p > similar {
					best, which, similar = m, i, p
				}
			}
		}
		if j.done {
			out.Used = append(out.Used, Used{j.statement.ID, j.language, j.wording.ID, "found"})
			if similar < copySimilarity || len(j.tokens) < 4 {
				continue
			}
			f.Kind, f.Advice = Copy, "The statement stands on the label correctly, and again with a difference."
		} else if similar >= int(set.Similarity) {
			f.Kind = Changed
			if !j.mandatory {
				f.Advice = "This is close to an approved optional statement, but not the same."
			}
			if !j.words && len(exact(wording(j.text, true), l.word[which], true)) > 0 {
				f.Advice = "Only upper and lower case or punctuation differ."
			}
		} else {
			f.Kind = Missing
			if !j.mandatory {
				continue // an optional statement may be absent
			}
		}
		if !j.done {
			if w, m, i, ok := s.older(tx, j, spec, l); ok {
				best, which = m, i
				f.Kind, f.Advice = OldWording, fmt.Sprintf("The label has version %d. Version %d is valid since %s.", w.No, j.wording.No, j.wording.ValidFrom.Local().Format("2 Jan 2006"))
			}
			out.Used = append(out.Used, Used{j.statement.ID, j.language, j.wording.ID, f.Kind})
		}
		if f.Kind != Missing {
			t := l.tokens(j.words, which)[best.first : best.last+1]
			f.Found, f.Similarity = text[best.start:best.end], max(similar, 0)
			f.Parts = compare(j.tokens, t, j.words)
			cover(best, "changed")
		}
		out.Findings = append(out.Findings, f)
	}
	// 3. forbidden phrases
	for _, p := range s.phrases.List(tx, func(p Phrase) bool {
		return p.Active && (p.MarketID == 0 || p.MarketID == spec.MarketID)
	}) {
		seen := map[string]bool{}
		for i := 0; i < l.n; i++ {
			for _, m := range phrase(p.Text, l.word[i]) {
				inside := true
				for k := m.start; k < m.end; k++ {
					inside = inside && approved[k]
				}
				if inside || seen[fmt.Sprint(m.start)] {
					continue
				}
				seen[fmt.Sprint(m.start)] = true
				out.Marks = append(out.Marks, Mark{m.start, m.end, "forbidden"})
				out.Findings = append(out.Findings, Finding{Kind: Forbidden, Block: p.Block, Expected: p.Text, Found: around(text, m), Advice: p.Reason})
				for k := m.start; k < m.end; k++ {
					covered[k] = true
				}
			}
		}
	}
	// 4. unknown text
	var piece []token
	flush := func() {
		words := 0
		for _, t := range piece {
			if t.kind == wordToken || t.kind == numberToken {
				words++
			}
		}
		if len(piece) > 0 && int64(words) >= set.MinWords {
			from, to := piece[0].start, piece[len(piece)-1].end
			out.Marks = append(out.Marks, Mark{from, to, "unknown"})
			out.Findings = append(out.Findings, Finding{Kind: Unknown, Found: text[from:to], Advice: "This text is not in the approved wording of this product."})
		}
		piece = nil
	}
	for i, t := range l.full[0] {
		if covered[t.start] {
			flush()
			continue
		}
		// An empty line starts a new piece.
		if i > 0 && strings.Count(strings.ReplaceAll(text[l.full[0][i-1].end:t.start], "\r\n", "\n"), "\n") > 1 {
			flush()
		}
		piece = append(piece, t)
	}
	flush()
	sort.SliceStable(out.Findings, func(a, b int) bool { return serious(out.Findings[a], out.Findings[b]) })
	return out, nil
}

var rank = map[string]int{NoWording: 0, Missing: 1, OldWording: 2, Changed: 3, Copy: 4, Forbidden: 5, Unknown: 6}

// serious sorts blocking findings first.
func serious(x, y Finding) bool {
	if x.Block != y.Block {
		return x.Block
	}
	return rank[x.Kind] < rank[y.Kind]
}

func similarity(distance, words int) int {
	if words == 0 {
		return 0
	}
	return int(math.Round(100 * (1 - float64(min(distance, words))/float64(words))))
}

// older looks for a superseded version of the same wording.
func (s *Service) older(tx *store.Tx, j *job, spec Spec, l label) (Wording, match, int, bool) {
	list := s.wordings.List(tx, func(w Wording) bool {
		return w.StatementID == j.statement.ID && w.Language == j.language && w.No < j.wording.No && w.Status == WordingApproved
	})
	for i := len(list) - 1; i >= 0; i-- {
		t, missing := fill(list[i].Text, spec.Fields)
		if len(missing) > 0 {
			continue
		}
		for k := 0; k < l.n; k++ {
			if m := exact(wording(t, j.words), l.tokens(j.words, k), j.words); len(m) > 0 {
				return list[i], m[0], k, true
			}
		}
	}
	return Wording{}, match{}, 0, false
}

// around returns a phrase with a few words before and after it.
func around(text string, m match) string {
	from, to := m.start, m.end
	for n := 0; from > 0 && n < 25; n++ {
		from--
		for from > 0 && text[from]&0xc0 == 0x80 {
			from--
		}
	}
	for n := 0; to < len(text) && n < 25; n++ {
		to++
		for to < len(text) && text[to]&0xc0 == 0x80 {
			to++
		}
	}
	if from > 0 {
		if i := strings.IndexAny(text[from:m.start], " \n\t"); i >= 0 {
			from += i + 1
		} else {
			from = m.start
		}
	}
	if to < len(text) {
		if i := strings.LastIndexAny(text[m.end:to], " \n\t"); i >= 0 {
			to = m.end + i
		} else {
			to = m.end
		}
	}
	return strings.Join(strings.Fields(text[from:to]), " ")
}

// Segment is a piece of the label text for display.
type Segment struct{ Kind, Text string }

// Segments cuts the text at its marks. Where marks overlap, the more serious
// one wins.
func Segments(text string, marks []Mark) []Segment {
	level := map[string]byte{"ok": 1, "unknown": 2, "changed": 3, "forbidden": 4}
	names := []string{"", "ok", "unknown", "changed", "forbidden"}
	at := make([]byte, len(text))
	for _, m := range marks {
		for i := max(m.Start, 0); i < m.End && i < len(text); i++ {
			at[i] = max(at[i], level[m.Kind])
		}
	}
	var out []Segment
	for i := 0; i < len(text); {
		j := i + 1
		for j < len(text) && at[j] == at[i] {
			j++
		}
		out = append(out, Segment{names[at[i]], text[i:j]})
		i = j
	}
	return out
}

// CheckText compares a text without storing anything.
func (s *Service) CheckText(product, market, text string) (o Outcome, spec Spec, err error) {
	if strings.TrimSpace(text) == "" {
		return o, spec, fault.Invalid("text", "Enter the text of the label.")
	}
	if len([]rune(text)) > MaxText {
		return o, spec, fault.Invalid("text", "The text has more than %d characters.", MaxText)
	}
	err = s.db.View(func(tx *store.Tx) error {
		m, ok := s.markets.First(tx, func(m Market) bool { return same(m.Code, market) })
		if !ok {
			return fault.Invalid("", "Market %q does not exist.", market)
		}
		if spec, ok = s.specs.First(tx, func(x Spec) bool { return same(x.Product, product) && x.MarketID == m.ID }); !ok {
			return fault.Invalid("", "There is no specification for %q in %s.", product, m.Code)
		}
		o, err = s.run(tx, spec, text)
		return err
	})
	return o, spec, err
}
