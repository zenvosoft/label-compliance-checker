package domain

import (
	"encoding/csv"
	"fmt"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/label-compliance-checker/internal/platform/audit"
	"zenvosoft.com/label-compliance-checker/internal/platform/fault"
	"zenvosoft.com/label-compliance-checker/internal/platform/store"
)

// Service is the entry point to all operations.
type Service struct {
	db           *store.DB
	log          *audit.Log
	settings     *store.Table[Settings, *Settings]
	markets      *store.Table[Market, *Market]
	statements   *store.Table[Statement, *Statement]
	wordings     *store.Table[Wording, *Wording]
	phrases      *store.Table[Phrase, *Phrase]
	specs        *store.Table[Spec, *Spec]
	requirements *store.Table[Requirement, *Requirement]
	visuals      *store.Table[Visual, *Visual]
	artworks     *store.Table[Artwork, *Artwork]
	checks       *store.Table[Check, *Check]
	findings     *store.Table[Finding, *Finding]
	answers      *store.Table[VisualResult, *VisualResult]
}

// New registers the tables.
func New(db *store.DB, log *audit.Log) *Service {
	return &Service{
		db:           db,
		log:          log,
		settings:     store.NewTable[Settings](db, "settings"),
		markets:      store.NewTable[Market](db, "markets"),
		statements:   store.NewTable[Statement](db, "statements"),
		wordings:     store.NewTable[Wording](db, "wordings"),
		phrases:      store.NewTable[Phrase](db, "phrases"),
		specs:        store.NewTable[Spec](db, "specs"),
		requirements: store.NewTable[Requirement](db, "requirements"),
		visuals:      store.NewTable[Visual](db, "visuals"),
		artworks:     store.NewTable[Artwork](db, "artworks"),
		checks:       store.NewTable[Check](db, "checks"),
		findings:     store.NewTable[Finding](db, "findings"),
		answers:      store.NewTable[VisualResult](db, "visual_results"),
	}
}

func same(a, b string) bool { return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) }

func has(text, search string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower(strings.TrimSpace(search)))
}

func (s *Service) rules(tx *store.Tx) Settings {
	if v, ok := s.settings.First(tx, nil); ok {
		return v
	}
	return defaults()
}

// Settings returns the company rules.
func (s *Service) Settings() (v Settings, err error) {
	err = s.db.View(func(tx *store.Tx) error { v = s.rules(tx); return nil })
	return v, err
}

// SaveSettings replaces the company rules.
func (s *Service) SaveSettings(actor string, v Settings) error {
	return s.db.Update(func(tx *store.Tx) error {
		old, exists := s.settings.First(tx, nil)
		var err error
		if exists {
			v.Meta = old.Meta
			err = s.settings.Update(tx, &v)
		} else {
			err = s.settings.Insert(tx, &v)
		}
		if err != nil {
			return err
		}
		return s.log.Add(tx, actor, "changed", "settings", v.ID, fmt.Sprintf("similarity %d %%, unknown text from %d words, waivers %t", v.Similarity, v.MinWords, v.Waivers))
	})
}

// ---- markets ----

// Markets lists markets by code.
func (s *Service) Markets(activeOnly bool) (out []Market, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		out = s.markets.List(tx, func(m Market) bool { return m.Active || !activeOnly })
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out, err
}

// Market loads one market.
func (s *Service) Market(id int64) (m Market, err error) {
	err = s.db.View(func(tx *store.Tx) error { m, err = s.markets.Get(tx, id); return err })
	return m, err
}

// SaveMarket adds or changes a market. languages is a list with commas.
func (s *Service) SaveMarket(actor string, m Market, languages string) error {
	seen := map[string]bool{}
	for _, l := range strings.FieldsFunc(strings.ToLower(languages), func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		if !languageCode(l) {
			return fault.Invalid("languages", "%q is not a language code. Write codes such as en, fr or pt-br.", l)
		}
		if !seen[l] {
			seen[l] = true
			m.Languages = append(m.Languages, l)
		}
	}
	if len(m.Languages) == 0 {
		return fault.Invalid("languages", "Enter at least one language.")
	}
	return s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.markets.First(tx, func(x Market) bool { return x.ID != m.ID && same(x.Code, m.Code) }); dup {
			return fault.Invalid("code", "Market %s already exists.", m.Code)
		}
		action := "changed"
		var err error
		if m.ID == 0 {
			action, m.Active = "created", true
			err = s.markets.Insert(tx, &m)
		} else {
			old, gerr := s.markets.Get(tx, m.ID)
			if gerr != nil {
				return gerr
			}
			if n := s.specs.Count(tx, func(x Spec) bool { return x.MarketID == m.ID && x.Active }); n > 0 && !m.Active {
				return fault.Invalid("active", "%d active specifications belong to this market.", n)
			}
			m.Meta = old.Meta
			err = s.markets.Update(tx, &m)
		}
		if err != nil {
			return err
		}
		return s.log.Add(tx, actor, action, "market", m.ID, m.Label()+": "+strings.Join(m.Languages, ", "))
	})
}

func languageCode(l string) bool {
	parts := strings.Split(l, "-")
	if len(parts) > 2 {
		return false
	}
	for i, p := range parts {
		if len(p) < 2 || len(p) > 4 || (i == 0 && len(p) > 3) {
			return false
		}
		for _, r := range p {
			if r < 'a' || r > 'z' {
				return false
			}
		}
	}
	return true
}

// ---- statements and wording ----

// StatementRow is a statement in a list.
type StatementRow struct {
	Statement Statement
	Languages []string // with valid wording
	Drafts    int
}

// Statements lists the library.
func (s *Service) Statements(search, category string, activeOnly bool) (out []StatementRow, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		now := time.Now()
		for _, st := range s.statements.List(tx, func(x Statement) bool {
			return (category == "" || x.Category == category) && (x.Active || !activeOnly)
		}) {
			row, text, seen := StatementRow{Statement: st}, st.Label(), map[string]bool{}
			for _, w := range s.wordings.List(tx, func(w Wording) bool { return w.StatementID == st.ID }) {
				if w.Status == WordingDraft {
					row.Drafts++
				}
				if v, ok := s.valid(tx, st.ID, w.Language, now); ok && !seen[w.Language] {
					seen[w.Language] = true
					row.Languages = append(row.Languages, w.Language)
					text += " " + v.Text
				}
			}
			sort.Strings(row.Languages)
			if has(text, search) {
				out = append(out, row)
			}
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Statement.Code < out[j].Statement.Code })
	return out, err
}

func (s *Service) putStatement(tx *store.Tx, actor string, v *Statement) error {
	if _, dup := s.statements.First(tx, func(x Statement) bool { return x.ID != v.ID && same(x.Code, v.Code) }); dup {
		return fault.Invalid("code", "Statement %s already exists.", v.Code)
	}
	action := "changed"
	var err error
	if v.ID == 0 {
		action, v.Active = "created", true
		err = s.statements.Insert(tx, v)
	} else {
		old, gerr := s.statements.Get(tx, v.ID)
		if gerr != nil {
			return gerr
		}
		if old.Active && !v.Active {
			for _, r := range s.requirements.List(tx, func(r Requirement) bool { return r.StatementID == v.ID }) {
				if spec, err := s.specs.Get(tx, r.SpecID); err == nil && spec.Active {
					return fault.Invalid("active", "The specification of %s still needs this statement.", spec.Label())
				}
			}
		}
		v.Meta = old.Meta
		err = s.statements.Update(tx, v)
	}
	if err != nil {
		return err
	}
	return s.log.Add(tx, actor, action, "statement", v.ID, v.Label()+", "+v.CompareText())
}

// SaveStatement adds or changes a statement.
func (s *Service) SaveStatement(actor string, v Statement) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error { return s.putStatement(tx, actor, &v) })
	return v.ID, err
}

// WordingRow is a wording with its place in time.
type WordingRow struct {
	Wording Wording
	State   string // draft, valid, future, earlier, dropped
}

// StatementView is everything on a statement page.
type StatementView struct {
	Statement Statement
	Wordings  []WordingRow
	Specs     []SpecRow
	Artworks  []ArtworkRow // approved with wording that is not valid any more
	Numbers   string       // set when the numbers differ between the languages
	History   []audit.Entry
}

// numbers lists the numbers of a text, sorted, 0,5 written as 0.5.
func numbers(text string) string {
	var list []string
	for _, t := range tokenize(text, false) {
		if t.kind == numberToken {
			list = append(list, strings.ReplaceAll(t.raw, ",", "."))
		}
	}
	sort.Strings(list)
	return strings.Join(list, " ")
}

func (s *Service) wordingRow(tx *store.Tx, w Wording) WordingRow {
	row := WordingRow{w, w.Status}
	if w.Status == WordingApproved {
		v, _ := s.valid(tx, w.StatementID, w.Language, time.Now())
		switch {
		case v.ID == w.ID:
			row.State = "valid"
		case w.No > v.No:
			row.State = "future"
		default:
			row.State = "earlier"
		}
	}
	return row
}

// StatementDetail loads a statement page.
func (s *Service) StatementDetail(id int64) (v StatementView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		if v.Statement, err = s.statements.Get(tx, id); err != nil {
			return err
		}
		for _, w := range s.wordings.List(tx, func(w Wording) bool { return w.StatementID == id }) {
			v.Wordings = append(v.Wordings, s.wordingRow(tx, w))
		}
		sort.SliceStable(v.Wordings, func(i, j int) bool {
			a, b := v.Wordings[i].Wording, v.Wordings[j].Wording
			if a.Language != b.Language {
				return a.Language < b.Language
			}
			return a.No > b.No
		})
		var lists []string
		differ, first := false, ""
		for _, w := range v.Wordings {
			if w.State == "valid" {
				n := numbers(w.Wording.Text)
				if len(lists) == 0 {
					first = n
				}
				differ = differ || n != first
				lists = append(lists, w.Wording.Language+": "+n)
			}
		}
		if differ {
			v.Numbers = strings.Join(lists, "; ")
		}
		used := map[int64]bool{}
		for _, r := range s.requirements.List(tx, func(r Requirement) bool { return r.StatementID == id }) {
			row, err := s.specRow(tx, r.SpecID)
			if err != nil {
				return err
			}
			used[r.SpecID] = true
			v.Specs = append(v.Specs, row)
		}
		for _, a := range s.artworks.List(tx, func(a Artwork) bool { return a.Active && used[a.SpecID] }) {
			row, err := s.artworkRow(tx, a)
			if err != nil {
				return err
			}
			if len(row.Outdated) > 0 {
				v.Artworks = append(v.Artworks, row)
			}
		}
		v.History = s.log.For(tx, "statement", id)
		return nil
	})
	return v, err
}

func checkWording(language, text string) error {
	if !languageCode(language) {
		return fault.Invalid("language", "Write a language code such as en, fr or pt-br.")
	}
	rest := fieldName.ReplaceAllString(text, " x ")
	if strings.ContainsAny(rest, "{}") {
		return fault.Invalid("text", "Write fields in lower case and in braces, for example {number}, {any} or {net_quantity}.")
	}
	fixed := false
	for _, t := range tokenize(fieldName.ReplaceAllString(text, " "), false) {
		fixed = fixed || t.kind != punctToken
	}
	if !fixed && !strings.Contains(text, "{") {
		return fault.Invalid("text", "The wording has no words.")
	}
	if !fixed && (strings.Contains(text, "{any}") || strings.Contains(text, "{number}")) {
		return fault.Invalid("text", "The wording needs fixed words next to {any} or {number}. Otherwise every text would fit.")
	}
	return nil
}

func (s *Service) putWording(tx *store.Tx, actor string, w Wording) error {
	st, err := s.statements.Get(tx, w.StatementID)
	if err != nil {
		return err
	}
	w.Language = strings.ToLower(strings.TrimSpace(w.Language))
	if err := checkWording(w.Language, w.Text); err != nil {
		return err
	}
	no := 0
	for _, x := range s.wordings.List(tx, func(x Wording) bool { return x.StatementID == w.StatementID && x.Language == w.Language }) {
		no = max(no, x.No)
		if x.Status == WordingDraft {
			x.Text, x.Source, x.WrittenBy = w.Text, w.Source, actor
			if err := s.wordings.Update(tx, &x); err != nil {
				return err
			}
			return s.log.Add(tx, actor, "draft changed", "statement", st.ID, fmt.Sprintf("%s version %d: %s", x.Language, x.No, x.Text))
		}
	}
	if v, ok := s.valid(tx, w.StatementID, w.Language, time.Now()); ok && v.Text == w.Text {
		return fault.Invalid("text", "This is the same as the valid wording in %s.", w.Language)
	}
	w.No, w.Status, w.WrittenBy = no+1, WordingDraft, actor
	if err := s.wordings.Insert(tx, &w); err != nil {
		return err
	}
	return s.log.Add(tx, actor, "draft written", "statement", st.ID, fmt.Sprintf("%s version %d: %s", w.Language, w.No, w.Text))
}

// WriteWording stores a draft. A draft that exists in the language is
// replaced.
func (s *Service) WriteWording(actor string, w Wording) error {
	return s.db.Update(func(tx *store.Tx) error { return s.putWording(tx, actor, w) })
}

// DecideWording approves or drops a draft. The writer cannot approve.
func (s *Service) DecideWording(actor string, id int64, approve bool, from time.Time, note string) (statement int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		w, err := s.wordings.Get(tx, id)
		if err != nil {
			return err
		}
		statement = w.StatementID
		if w.Status != WordingDraft {
			return fault.Invalid("", "This wording is already decided.")
		}
		action := "dropped"
		w.Status = WordingDropped
		if approve {
			if w.WrittenBy == actor {
				return fault.Denied("You wrote this text. Another person must approve it.")
			}
			if w.Source == "" {
				return fault.Invalid("", "Add the source first, for example the regulation or the registration document.")
			}
			action, w.Status, w.ValidFrom = "approved", WordingApproved, from
			if from.IsZero() {
				w.ValidFrom = time.Now()
			}
		} else if note == "" {
			return fault.Invalid("", "Write why the draft is dropped.")
		}
		w.DecidedBy, w.DecidedAt, w.Note = actor, time.Now().UTC(), note
		if err := s.wordings.Update(tx, &w); err != nil {
			return err
		}
		return s.log.Add(tx, actor, action, "statement", w.StatementID, strings.TrimSpace(fmt.Sprintf("%s version %d %s", w.Language, w.No, note)))
	})
	return statement, err
}

// LibraryColumns is the header of the library file.
var LibraryColumns = []string{"code", "title", "category", "compare", "language", "text", "source"}

// ImportLibrary adds statements and drafts from CSV, all or nothing. Existing
// statements keep their settings.
func (s *Service) ImportLibrary(actor, text string) (statements, drafts int, err error) {
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(strings.TrimPrefix(text, "\ufeff"))
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord = len(LibraryColumns)
	rows, err := r.ReadAll()
	if err != nil {
		return 0, 0, fault.Invalid("text", "The file could not be read: %v.", err)
	}
	if len(rows) < 2 || !same(strings.Join(rows[0], ","), strings.Join(LibraryColumns, ",")) {
		return 0, 0, fault.Invalid("text", "The first line must be: %s. At least one more line is needed.", strings.Join(LibraryColumns, ","))
	}
	err = s.db.Update(func(tx *store.Tx) error {
		for i, row := range rows[1:] {
			for k := range row {
				row[k] = strings.TrimSpace(row[k])
			}
			bad := func(m string) error { return fault.Invalid("text", "Record %d (%s): %s", i+1, row[0], m) }
			if row[0] == "" || len([]rune(row[0])) > 30 || len([]rune(row[1])) > 120 || len([]rune(row[5])) > 4000 || len([]rune(row[6])) > 200 {
				return bad("the code is empty or a value is too long.")
			}
			st, exists := s.statements.First(tx, func(x Statement) bool { return same(x.Code, row[0]) })
			if !exists {
				st = Statement{Code: row[0], Title: row[1], Category: "Other", Compare: CompareWords}
				if row[1] == "" {
					return bad("the title is missing.")
				}
				for _, c := range Categories {
					if same(c, row[2]) {
						st.Category = c
					}
				}
				if row[2] != "" && !same(st.Category, row[2]) {
					return bad("the category is not known.")
				}
				switch row[3] {
				case CompareExact:
					st.Compare = CompareExact
				case CompareWords, "":
				default:
					return bad("compare must be exact or words.")
				}
				if err := s.putStatement(tx, actor, &st); err != nil {
					return err
				}
				statements++
			}
			if err := s.putWording(tx, actor, Wording{StatementID: st.ID, Language: row[4], Text: row[5], Source: row[6]}); err != nil {
				if f, ok := fault.As(err); ok {
					return bad(f.Message)
				}
				return err
			}
			drafts++
		}
		return nil
	})
	return statements, drafts, err
}

// LibraryRow is a line of the library export.
type LibraryRow struct {
	Statement Statement
	Row       WordingRow
}

// Library lists every wording for export.
func (s *Service) Library() (out []LibraryRow, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		for _, st := range s.statements.List(tx, nil) {
			for _, w := range s.wordings.List(tx, func(w Wording) bool { return w.StatementID == st.ID }) {
				out = append(out, LibraryRow{st, s.wordingRow(tx, w)})
			}
		}
		return nil
	})
	return out, err
}

// ---- forbidden phrases ----

// PhraseRow is a phrase with its market.
type PhraseRow struct {
	Phrase Phrase
	Market string
}

// Phrases lists forbidden phrases.
func (s *Service) Phrases(search string) (out []PhraseRow, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		for _, p := range s.phrases.List(tx, func(p Phrase) bool { return has(p.Text+" "+p.Reason, search) }) {
			row := PhraseRow{p, "All markets"}
			if m, err := s.markets.Get(tx, p.MarketID); p.MarketID != 0 && err == nil {
				row.Market = m.Label()
			}
			out = append(out, row)
		}
		return nil
	})
	return out, err
}

// Phrase loads one phrase.
func (s *Service) Phrase(id int64) (p Phrase, err error) {
	err = s.db.View(func(tx *store.Tx) error { p, err = s.phrases.Get(tx, id); return err })
	return p, err
}

// SavePhrase adds or changes a forbidden phrase.
func (s *Service) SavePhrase(actor string, p Phrase) error {
	letters := 0
	for _, t := range comparable(tokenize(strings.ReplaceAll(p.Text, "*", " "), false), true) {
		letters += len([]rune(t.raw))
	}
	if letters < 2 {
		return fault.Invalid("text", "The phrase is too short.")
	}
	return s.db.Update(func(tx *store.Tx) error {
		if p.MarketID != 0 {
			if _, err := s.markets.Get(tx, p.MarketID); err != nil {
				return fault.Invalid("market_id", "Choose a market.")
			}
		}
		if _, dup := s.phrases.First(tx, func(x Phrase) bool { return x.ID != p.ID && same(x.Text, p.Text) && x.MarketID == p.MarketID }); dup {
			return fault.Invalid("text", "This phrase is already in the list.")
		}
		action := "changed"
		var err error
		if p.ID == 0 {
			action, p.Active = "created", true
			err = s.phrases.Insert(tx, &p)
		} else {
			old, gerr := s.phrases.Get(tx, p.ID)
			if gerr != nil {
				return gerr
			}
			p.Meta = old.Meta
			err = s.phrases.Update(tx, &p)
		}
		if err != nil {
			return err
		}
		return s.log.Add(tx, actor, action, "phrase", p.ID, p.Text)
	})
}

// ---- specifications ----

// SpecRow is a specification with its market.
type SpecRow struct {
	Spec      Spec
	Market    Market
	Mandatory int
	Problems  int // statements without usable wording
}

func (s *Service) specRow(tx *store.Tx, id int64) (row SpecRow, err error) {
	if row.Spec, err = s.specs.Get(tx, id); err != nil {
		return row, err
	}
	if row.Market, err = s.markets.Get(tx, row.Spec.MarketID); err != nil {
		return row, err
	}
	for _, r := range s.requirements.List(tx, func(r Requirement) bool { return r.SpecID == id && r.Mandatory }) {
		row.Mandatory++
		for _, c := range s.cells(tx, row, r) {
			if c.Problem != "" {
				row.Problems++
				break
			}
		}
	}
	return row, nil
}

// Specs lists specifications.
func (s *Service) Specs(search string, activeOnly bool) (out []SpecRow, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		for _, x := range s.specs.List(tx, func(x Spec) bool { return x.Active || !activeOnly }) {
			row, err := s.specRow(tx, x.ID)
			if err != nil {
				return err
			}
			if has(x.Label()+" "+row.Market.Label(), search) {
				out = append(out, row)
			}
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Spec.Product < out[j].Spec.Product })
	return out, err
}

// ParseFields reads lines such as net_quantity = 250 ml.
func ParseFields(text string) (map[string]string, error) {
	out := map[string]string{}
	for i, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' }) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || v == "" || !fieldName.MatchString("{"+k+"}") || strings.ContainsAny(v, "{}") {
			return nil, fault.Invalid("fields", "Line %d must look like net_quantity = 250 ml. Names have small letters, digits and _ only.", i+1)
		}
		if k == "number" || k == "any" {
			return nil, fault.Invalid("fields", "%s has a fixed meaning. Choose another name.", k)
		}
		if _, dup := out[k]; dup {
			return nil, fault.Invalid("fields", "%s is there twice.", k)
		}
		out[k] = v
	}
	return out, nil
}

// FieldsText is the opposite of ParseFields.
func FieldsText(f map[string]string) string {
	names := make([]string, 0, len(f))
	for k := range f {
		names = append(names, k)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, k := range names {
		fmt.Fprintf(&b, "%s = %s\n", k, f[k])
	}
	return strings.TrimSpace(b.String())
}

// SaveSpec adds or changes a specification. copyFrom takes the requirements
// and visual points of another one.
func (s *Service) SaveSpec(actor string, x Spec, copyFrom int64) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		m, err := s.markets.Get(tx, x.MarketID)
		if err != nil {
			return fault.Invalid("market_id", "Choose a market.")
		}
		if _, dup := s.specs.First(tx, func(y Spec) bool { return y.ID != x.ID && same(y.Product, x.Product) && y.MarketID == x.MarketID }); dup {
			return fault.Invalid("product", "%s already has a specification for %s.", x.Product, m.Code)
		}
		action := "changed"
		if x.ID == 0 {
			action, x.Active = "created", true
			if !m.Active {
				return fault.Invalid("market_id", "%s is not active.", m.Code)
			}
			if err := s.specs.Insert(tx, &x); err != nil {
				return err
			}
			if copyFrom != 0 {
				if _, err := s.specs.Get(tx, copyFrom); err != nil {
					return fault.Invalid("copy_from", "The specification to copy does not exist.")
				}
				for _, r := range s.requirements.List(tx, func(r Requirement) bool { return r.SpecID == copyFrom }) {
					if err := s.requirements.Insert(tx, &Requirement{SpecID: x.ID, StatementID: r.StatementID, Mandatory: r.Mandatory}); err != nil {
						return err
					}
				}
				for _, v := range s.visuals.List(tx, func(v Visual) bool { return v.SpecID == copyFrom && v.Active }) {
					v.SpecID = x.ID
					if err := s.visuals.Insert(tx, &v); err != nil {
						return err
					}
				}
			}
		} else {
			old, err := s.specs.Get(tx, x.ID)
			if err != nil {
				return err
			}
			if old.MarketID != x.MarketID && s.artworks.Count(tx, func(a Artwork) bool { return a.SpecID == x.ID }) > 0 {
				return fault.Invalid("market_id", "Artworks use this specification. Add a new one for the other market.")
			}
			if old.Active && !x.Active && s.artworks.Count(tx, func(a Artwork) bool { return a.SpecID == x.ID && a.Active }) > 0 {
				return fault.Invalid("active", "Active artworks use this specification.")
			}
			x.Meta = old.Meta
			if err := s.specs.Update(tx, &x); err != nil {
				return err
			}
		}
		return s.log.Add(tx, actor, action, "spec", x.ID, x.Label()+" for "+m.Code)
	})
	return x.ID, err
}

// Cell is the wording of a requirement in one language.
type Cell struct {
	Language string
	No       int
	Text     string
	Problem  string
}

// RequirementRow is a requirement with its wording.
type RequirementRow struct {
	Requirement Requirement
	Statement   Statement
	Cells       []Cell
}

func (s *Service) cells(tx *store.Tx, row SpecRow, r Requirement) []Cell {
	var out []Cell
	for _, lang := range row.Market.Languages {
		c := Cell{Language: lang}
		if w, ok := s.valid(tx, r.StatementID, lang, time.Now()); ok {
			var missing []string
			c.No = w.No
			if c.Text, missing = fill(w.Text, row.Spec.Fields); len(missing) > 0 {
				c.Problem = "No value for {" + strings.Join(missing, "}, {") + "}"
			}
		} else {
			c.Problem = "No approved wording"
		}
		out = append(out, c)
	}
	return out
}

// SpecView is everything on a specification page.
type SpecView struct {
	SpecRow
	Requirements []RequirementRow
	Visuals      []Visual
	Artworks     []Artwork
	FieldText    string
	History      []audit.Entry
}

// SpecDetail loads a specification page.
func (s *Service) SpecDetail(id int64) (v SpecView, err error) {
	err = s.db.View(func(tx *store.Tx) error { v, err = s.specView(tx, id); return err })
	return v, err
}

func (s *Service) specView(tx *store.Tx, id int64) (v SpecView, err error) {
	if v.SpecRow, err = s.specRow(tx, id); err != nil {
		return v, err
	}
	for _, r := range s.requirements.List(tx, func(r Requirement) bool { return r.SpecID == id }) {
		st, err := s.statements.Get(tx, r.StatementID)
		if err != nil {
			return v, err
		}
		v.Requirements = append(v.Requirements, RequirementRow{r, st, s.cells(tx, v.SpecRow, r)})
	}
	sort.SliceStable(v.Requirements, func(i, j int) bool {
		a, b := v.Requirements[i], v.Requirements[j]
		if a.Requirement.Mandatory != b.Requirement.Mandatory {
			return a.Requirement.Mandatory
		}
		return a.Statement.Code < b.Statement.Code
	})
	v.Visuals = s.visuals.List(tx, func(x Visual) bool { return x.SpecID == id })
	v.Artworks = s.artworks.List(tx, func(a Artwork) bool { return a.SpecID == id })
	v.FieldText = FieldsText(v.Spec.Fields)
	v.History = s.log.For(tx, "spec", id)
	return v, nil
}

// SpecByCode finds a specification by product and market code.
func (s *Service) SpecByCode(product, market string) (v SpecView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		for _, x := range s.specs.List(tx, func(x Spec) bool { return same(x.Product, product) }) {
			if m, err := s.markets.Get(tx, x.MarketID); err == nil && same(m.Code, market) {
				v, err = s.specView(tx, x.ID)
				return err
			}
		}
		return store.ErrNotFound
	})
	return v, err
}

// AddRequirement adds a statement to a specification, or changes whether it is
// mandatory.
func (s *Service) AddRequirement(actor string, r Requirement) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, err := s.specs.Get(tx, r.SpecID); err != nil {
			return err
		}
		st, err := s.statements.Get(tx, r.StatementID)
		if err != nil || !st.Active {
			return fault.Invalid("", "Choose a statement that is in use.")
		}
		kind := "optional"
		if r.Mandatory {
			kind = "mandatory"
		}
		if old, ok := s.requirements.First(tx, func(x Requirement) bool { return x.SpecID == r.SpecID && x.StatementID == r.StatementID }); ok {
			if old.Mandatory == r.Mandatory {
				return fault.Invalid("", "%s is already %s here.", st.Code, kind)
			}
			old.Mandatory = r.Mandatory
			if err := s.requirements.Update(tx, &old); err != nil {
				return err
			}
		} else if err := s.requirements.Insert(tx, &r); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "statement added", "spec", r.SpecID, st.Label()+", "+kind)
	})
}

// RemoveRequirement takes a statement out of a specification.
func (s *Service) RemoveRequirement(actor string, id int64) (spec int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		r, err := s.requirements.Get(tx, id)
		if err != nil {
			return err
		}
		spec = r.SpecID
		st, err := s.statements.Get(tx, r.StatementID)
		if err != nil {
			return err
		}
		if err := s.requirements.Delete(tx, id); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "statement removed", "spec", spec, st.Label())
	})
	return spec, err
}

// Visual loads one visual point.
func (s *Service) Visual(id int64) (v Visual, err error) {
	err = s.db.View(func(tx *store.Tx) error { v, err = s.visuals.Get(tx, id); return err })
	return v, err
}

// SaveVisual adds or changes a visual point.
func (s *Service) SaveVisual(actor string, v Visual) error {
	if v.Minimum == nil && v.Expect == "" {
		return fault.Invalid("expect", "Describe what must be seen, or enter a smallest size.")
	}
	return s.db.Update(func(tx *store.Tx) error {
		action := "visual point changed"
		if v.ID == 0 {
			action, v.Active = "visual point added", true
			if _, err := s.specs.Get(tx, v.SpecID); err != nil {
				return err
			}
		} else {
			old, err := s.visuals.Get(tx, v.ID)
			if err != nil {
				return err
			}
			v.Meta, v.SpecID = old.Meta, old.SpecID
		}
		if _, dup := s.visuals.First(tx, func(x Visual) bool { return x.ID != v.ID && x.SpecID == v.SpecID && same(x.Name, v.Name) }); dup {
			return fault.Invalid("name", "This point is already in the list.")
		}
		var err error
		if v.ID == 0 {
			err = s.visuals.Insert(tx, &v)
		} else {
			err = s.visuals.Update(tx, &v)
		}
		if err != nil {
			return err
		}
		return s.log.Add(tx, actor, action, "spec", v.SpecID, v.Name+": "+v.Requirement())
	})
}
