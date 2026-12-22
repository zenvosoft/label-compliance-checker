package domain

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/label-compliance-checker/internal/platform/audit"
	"zenvosoft.com/label-compliance-checker/internal/platform/fault"
	"zenvosoft.com/label-compliance-checker/internal/platform/store"
)

// ArtworkRow is an artwork with its latest and its approved text.
type ArtworkRow struct {
	Artwork  Artwork
	Spec     Spec
	Market   Market
	Latest   Check
	Approved Check
	Outdated []string // why the approved text must be checked again
}

func (s *Service) artworkRow(tx *store.Tx, a Artwork) (row ArtworkRow, err error) {
	row.Artwork = a
	if row.Spec, err = s.specs.Get(tx, a.SpecID); err != nil {
		return row, err
	}
	if row.Market, err = s.markets.Get(tx, row.Spec.MarketID); err != nil {
		return row, err
	}
	for _, c := range s.checks.List(tx, func(c Check) bool { return c.ArtworkID == a.ID }) {
		row.Latest = c
		if c.Status == CheckApproved {
			row.Approved = c
		}
	}
	if row.Approved.ID != 0 && a.Active {
		row.Outdated = s.outdated(tx, row)
	}
	return row, nil
}

// outdated compares the wording used at the approval with what is needed now.
func (s *Service) outdated(tx *store.Tx, row ArtworkRow) []string {
	used := map[string]Used{}
	for _, u := range row.Approved.Used {
		used[fmt.Sprint(u.StatementID, u.Language)] = u
	}
	var out []string
	for _, r := range s.requirements.List(tx, func(r Requirement) bool { return r.SpecID == row.Spec.ID }) {
		st, err := s.statements.Get(tx, r.StatementID)
		if err != nil {
			continue
		}
		for _, lang := range row.Market.Languages {
			u, was := used[fmt.Sprint(st.ID, lang)]
			w, ok := s.valid(tx, st.ID, lang, time.Now())
			switch {
			case !was && r.Mandatory:
				out = append(out, fmt.Sprintf("%s (%s) is mandatory now.", st.Label(), lang))
			case was && ok && u.WordingID != w.ID && (r.Mandatory || u.Result == "found"):
				out = append(out, fmt.Sprintf("%s (%s) has new wording, version %d.", st.Label(), lang, w.No))
			}
		}
	}
	if row.Spec.UpdatedAt.After(row.Approved.RunAt) && len(out) == 0 {
		out = append(out, "The product data in the specification changed.")
	}
	return out
}

// Artworks lists artworks. state is a check state, "outdated" or "none".
func (s *Service) Artworks(search, state string) (out []ArtworkRow, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		for _, a := range s.artworks.List(tx, nil) {
			row, err := s.artworkRow(tx, a)
			if err != nil {
				return err
			}
			if !has(a.Code+" "+a.Name+" "+row.Spec.Label()+" "+row.Market.Code, search) {
				continue
			}
			switch state {
			case "":
			case "outdated":
				if len(row.Outdated) == 0 {
					continue
				}
			case "none":
				if row.Latest.ID != 0 {
					continue
				}
			default:
				if row.Latest.Status != state {
					continue
				}
			}
			out = append(out, row)
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Artwork.Code < out[j].Artwork.Code })
	return out, err
}

// SaveArtwork adds or changes an artwork.
func (s *Service) SaveArtwork(actor string, a Artwork) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		spec, err := s.specs.Get(tx, a.SpecID)
		if err != nil {
			return fault.Invalid("spec_id", "Choose a specification.")
		}
		if _, dup := s.artworks.First(tx, func(x Artwork) bool { return x.ID != a.ID && same(x.Code, a.Code) }); dup {
			return fault.Invalid("code", "Artwork %s already exists.", a.Code)
		}
		action := "changed"
		if a.ID == 0 {
			action, a.Active = "created", true
			if !spec.Active {
				return fault.Invalid("spec_id", "This specification is not active.")
			}
			err = s.artworks.Insert(tx, &a)
		} else {
			old, gerr := s.artworks.Get(tx, a.ID)
			if gerr != nil {
				return gerr
			}
			if old.SpecID != a.SpecID && s.checks.Count(tx, func(c Check) bool { return c.ArtworkID == a.ID }) > 0 {
				return fault.Invalid("spec_id", "Texts were already checked against the specification. Add a new artwork.")
			}
			if !a.Active && s.checks.Count(tx, func(c Check) bool { return c.ArtworkID == a.ID && c.Status == CheckReview }) > 0 {
				return fault.Invalid("active", "A text of this artwork is in review.")
			}
			a.Meta = old.Meta
			err = s.artworks.Update(tx, &a)
		}
		if err != nil {
			return err
		}
		return s.log.Add(tx, actor, action, "artwork", a.ID, a.Code+" "+a.Name+", "+spec.Label())
	})
	return a.ID, err
}

// ArtworkView is everything on an artwork page.
type ArtworkView struct {
	ArtworkRow
	Checks  []Check // newest first
	Counts  map[int64]int
	History []audit.Entry
}

// ArtworkDetail loads an artwork page.
func (s *Service) ArtworkDetail(id int64) (v ArtworkView, err error) {
	err = s.db.View(func(tx *store.Tx) error { v, err = s.artworkView(tx, id); return err })
	return v, err
}

func (s *Service) artworkView(tx *store.Tx, id int64) (v ArtworkView, err error) {
	a, err := s.artworks.Get(tx, id)
	if err != nil {
		return v, err
	}
	if v.ArtworkRow, err = s.artworkRow(tx, a); err != nil {
		return v, err
	}
	list := s.checks.List(tx, func(c Check) bool { return c.ArtworkID == id })
	v.Counts = map[int64]int{}
	for i := len(list) - 1; i >= 0; i-- {
		c := list[i]
		v.Checks = append(v.Checks, c)
		v.Counts[c.ID] = s.findings.Count(tx, func(f Finding) bool { return f.CheckID == c.ID })
	}
	v.History = s.log.For(tx, "artwork", id)
	return v, nil
}

// ArtworkByCode loads an artwork by its code.
func (s *Service) ArtworkByCode(code string) (v ArtworkView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		a, ok := s.artworks.First(tx, func(a Artwork) bool { return same(a.Code, code) })
		if !ok {
			return store.ErrNotFound
		}
		v, err = s.artworkView(tx, a.ID)
		return err
	})
	return v, err
}

// NewCheck stores a text version of an artwork and compares it. An open
// version before it is closed.
func (s *Service) NewCheck(actor string, c Check) (int64, error) {
	if strings.TrimSpace(c.Text) == "" {
		return 0, fault.Invalid("text", "Enter the text of the label.")
	}
	if len([]rune(c.Text)) > MaxText {
		return 0, fault.Invalid("text", "The text has more than %d characters.", MaxText)
	}
	c.Text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(c.Text)
	err := s.db.Update(func(tx *store.Tx) error {
		a, err := s.artworks.Get(tx, c.ArtworkID)
		if err != nil {
			return err
		}
		if !a.Active {
			return fault.Invalid("", "The artwork is not active.")
		}
		for _, x := range s.checks.List(tx, func(x Check) bool { return x.ArtworkID == a.ID }) {
			c.No = max(c.No, x.No)
			if x.Status == CheckReview {
				return fault.Invalid("", "Version %d is in review. Decide it first.", x.No)
			}
			if x.Text == c.Text && x.Status == CheckOpen {
				return fault.Invalid("text", "The text is the same as in version %d.", x.No)
			}
			if x.Status == CheckOpen {
				x.Status = CheckSuperseded
				if err := s.checks.Update(tx, &x); err != nil {
					return err
				}
			}
		}
		if c.No > 0 && c.Change == "" {
			return fault.Invalid("change", "Write what changed since the last version.")
		}
		c.No++
		c.Status, c.CreatedBy = CheckOpen, actor
		if err := s.checks.Insert(tx, &c); err != nil {
			return err
		}
		if err := s.compare(tx, &c, a); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "checked", "artwork", a.ID, fmt.Sprintf("version %d, %d blocking findings", c.No, c.FirstBlocks))
	})
	return c.ID, err
}

// compare runs the comparison and stores the findings. Findings that come up
// again keep their record, with the acceptance.
func (s *Service) compare(tx *store.Tx, c *Check, a Artwork) error {
	spec, err := s.specs.Get(tx, a.SpecID)
	if err != nil {
		return err
	}
	o, err := s.run(tx, spec, c.Text)
	if err != nil {
		return err
	}
	stored := map[string][]Finding{}
	for _, f := range s.findings.List(tx, func(f Finding) bool { return f.CheckID == c.ID }) {
		stored[f.key()] = append(stored[f.key()], f)
	}
	for _, f := range o.Findings {
		f.CheckID = c.ID
		k := f.key()
		if len(stored[k]) == 0 {
			if err := s.findings.Insert(tx, &f); err != nil {
				return err
			}
			continue
		}
		old := stored[k][0]
		stored[k] = stored[k][1:]
		f.Meta = old.Meta
		if old.Block == f.Block {
			f.AcceptedBy, f.AcceptedAt, f.Reason, f.Reference = old.AcceptedBy, old.AcceptedAt, old.Reason, old.Reference
		}
		if err := s.findings.Update(tx, &f); err != nil {
			return err
		}
	}
	for _, list := range stored {
		for _, f := range list {
			if err := s.findings.Delete(tx, f.ID); err != nil {
				return err
			}
		}
	}
	if c.RunAt.IsZero() {
		c.FirstBlocks = o.Blocks()
	}
	c.Marks, c.Used, c.RunAt = o.Marks, o.Used, time.Now().UTC()
	return s.checks.Update(tx, c)
}

// FindingRow is a finding with a decision made on an earlier version.
type FindingRow struct {
	Finding Finding
	Before  Finding // accepted earlier; zero ID: none
	Version int
}

// VisualRow is a visual point with its answer.
type VisualRow struct {
	Visual Visual
	Answer VisualResult // zero ID: open
}

// CheckView is everything on a check page.
type CheckView struct {
	ArtworkRow
	Check    Check
	Segments []Segment
	Findings []FindingRow
	Visuals  []VisualRow
	Used     []UsedRow
	Open     int
	Blocks   int
	Todo     []string // against submission
	Waivers  bool
	History  []audit.Entry
}

// UsedRow is a compared wording.
type UsedRow struct {
	Used      Used
	Statement Statement
	Wording   Wording
}

// Found reports a statement without a difference.
func (u UsedRow) Found() bool { return u.Used.Result == "found" }

// ResultText names the result.
func (u UsedRow) ResultText() string { return KindLabels[u.Used.Result] }

func (s *Service) checkView(tx *store.Tx, id int64) (v CheckView, err error) {
	if v.Check, err = s.checks.Get(tx, id); err != nil {
		return v, err
	}
	a, err := s.artworks.Get(tx, v.Check.ArtworkID)
	if err != nil {
		return v, err
	}
	if v.ArtworkRow, err = s.artworkRow(tx, a); err != nil {
		return v, err
	}
	v.Waivers = s.rules(tx).Waivers
	v.Segments = Segments(v.Check.Text, v.Check.Marks)
	numbers := map[int64]int{}
	for _, c := range s.checks.List(tx, func(c Check) bool { return c.ArtworkID == a.ID && c.No < v.Check.No }) {
		numbers[c.ID] = c.No
	}
	before := map[string]Finding{}
	for _, f := range s.findings.List(tx, func(f Finding) bool { return numbers[f.CheckID] > 0 && !f.Open() }) {
		before[f.key()] = f
	}
	for _, f := range s.findings.List(tx, func(f Finding) bool { return f.CheckID == id }) {
		row := FindingRow{Finding: f}
		if b, ok := before[f.key()]; ok {
			row.Before, row.Version = b, numbers[b.CheckID]
		}
		v.Findings = append(v.Findings, row)
		if f.Open() {
			v.Open++
			if f.Block {
				v.Blocks++
			}
		}
	}
	sort.SliceStable(v.Findings, func(i, j int) bool { return serious(v.Findings[i].Finding, v.Findings[j].Finding) })
	if v.Open > 0 {
		v.Todo = append(v.Todo, fmt.Sprintf("Findings to solve: %d.", v.Open))
	}
	answers := s.answers.List(tx, func(r VisualResult) bool { return r.CheckID == id })
	for _, x := range s.visuals.List(tx, func(x Visual) bool { return x.SpecID == v.Spec.ID }) {
		row := VisualRow{Visual: x}
		for _, r := range answers {
			if r.VisualID == x.ID {
				row.Answer = r // the last one counts
			}
		}
		if !x.Active && row.Answer.ID == 0 {
			continue
		}
		v.Visuals = append(v.Visuals, row)
		if row.Answer.ID == 0 {
			v.Todo = append(v.Todo, x.Name+" is not checked.")
		} else if !row.Answer.Passed {
			v.Todo = append(v.Todo, x.Name+" does not conform.")
		}
	}
	for _, u := range v.Check.Used {
		row := UsedRow{Used: u}
		if row.Statement, err = s.statements.Get(tx, u.StatementID); err != nil {
			return v, err
		}
		if u.WordingID != 0 {
			if row.Wording, err = s.wordings.Get(tx, u.WordingID); err != nil {
				return v, err
			}
		}
		v.Used = append(v.Used, row)
	}
	return v, nil
}

// CheckDetail loads a check page.
func (s *Service) CheckDetail(id int64) (v CheckView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		if v, err = s.checkView(tx, id); err != nil {
			return err
		}
		v.History = s.log.For(tx, "check", id)
		return nil
	})
	return v, err
}

func (s *Service) openCheck(tx *store.Tx, id int64) (Check, error) {
	c, err := s.checks.Get(tx, id)
	if err == nil && c.Status != CheckOpen {
		err = fault.Invalid("", "Version %d is not open any more.", c.No)
	}
	return c, err
}

// Rerun compares again, after the wording or the specification changed.
func (s *Service) Rerun(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		c, err := s.openCheck(tx, id)
		if err != nil {
			return err
		}
		a, err := s.artworks.Get(tx, c.ArtworkID)
		if err != nil {
			return err
		}
		if err := s.compare(tx, &c, a); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "compared again", "check", id, "")
	})
}

// Accept closes a finding without a change of the label. A blocking finding
// needs the permission in the settings and a reference.
func (s *Service) Accept(actor string, id int64, reason, reference string) (check int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		f, err := s.findings.Get(tx, id)
		if err != nil {
			return err
		}
		check = f.CheckID
		c, err := s.openCheck(tx, check)
		if err != nil {
			return err
		}
		if !f.Open() {
			return fault.Invalid("", "The finding is already accepted.")
		}
		if c.CreatedBy == actor {
			return fault.Denied("You entered this text. Another person must accept findings.")
		}
		action := "accepted"
		if f.Block {
			if !s.rules(tx).Waivers {
				return fault.Invalid("", "A blocking finding cannot be accepted. Correct the label or the approved wording.")
			}
			if reference == "" {
				return fault.Invalid("", "A waiver needs a reference, for example the approval of the authority.")
			}
			action = "waived"
		}
		f.AcceptedBy, f.AcceptedAt, f.Reason, f.Reference = actor, time.Now().UTC(), reason, reference
		if err := s.findings.Update(tx, &f); err != nil {
			return err
		}
		return s.log.Add(tx, actor, action, "check", check, strings.TrimSpace(f.KindText()+" "+f.Statement+": "+reason+" "+reference))
	})
	return check, err
}

// Reopen takes an acceptance back.
func (s *Service) Reopen(actor string, id int64) (check int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		f, err := s.findings.Get(tx, id)
		if err != nil {
			return err
		}
		check = f.CheckID
		if _, err := s.openCheck(tx, check); err != nil {
			return err
		}
		if f.Open() {
			return fault.Invalid("", "The finding is open.")
		}
		f.AcceptedBy, f.AcceptedAt, f.Reason, f.Reference = "", time.Time{}, "", ""
		if err := s.findings.Update(tx, &f); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "acceptance taken back", "check", check, f.KindText()+" "+f.Statement)
	})
	return check, err
}

// Answer records a visual point.
func (s *Service) Answer(actor string, check, visual int64, value *float64, conforms bool, note string) error {
	return s.db.Update(func(tx *store.Tx) error {
		c, err := s.openCheck(tx, check)
		if err != nil {
			return err
		}
		a, err := s.artworks.Get(tx, c.ArtworkID)
		if err != nil {
			return err
		}
		v, err := s.visuals.Get(tx, visual)
		if err != nil || v.SpecID != a.SpecID || !v.Active {
			return fault.Invalid("", "This point does not belong to the specification.")
		}
		r := VisualResult{CheckID: check, VisualID: visual, Name: v.Name, Requirement: v.Requirement(), Passed: conforms, Note: note, By: actor}
		if v.Minimum != nil {
			if value == nil {
				return fault.Invalid("", "%s needs a measured value.", v.Name)
			}
			r.Value, r.Passed = value, *value >= *v.Minimum
		}
		if err := s.answers.Insert(tx, &r); err != nil {
			return err
		}
		verdict := "conforms"
		if !r.Passed {
			verdict = "does not conform"
		}
		return s.log.Add(tx, actor, "looked at", "check", check, v.Name+" "+verdict)
	})
}

// fresh refuses a decision on a comparison that is out of date.
func (s *Service) fresh(tx *store.Tx, v CheckView) error {
	o, err := s.run(tx, v.Spec, v.Check.Text)
	if err != nil {
		return err
	}
	count := map[string]int{}
	for _, f := range o.Findings {
		count[f.key()]++
	}
	for _, f := range v.Findings {
		count[f.Finding.key()]--
	}
	stale := false
	for _, n := range count {
		stale = stale || n != 0
	}
	used := map[Used]bool{}
	for _, u := range v.Check.Used {
		used[u] = true
	}
	for _, u := range o.Used {
		stale = stale || !used[u]
	}
	if stale || len(o.Used) != len(v.Check.Used) {
		return fault.Invalid("", "The approved wording or the specification changed after this comparison. Compare again.")
	}
	return nil
}

// Submit sends a text without open findings to review.
func (s *Service) Submit(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.checkView(tx, id)
		if err != nil {
			return err
		}
		c := v.Check
		if c.Status != CheckOpen {
			return fault.Invalid("", "The text is not open any more.")
		}
		if len(v.Todo) > 0 {
			return fault.Invalid("", "%s", v.Todo[0])
		}
		if err := s.fresh(tx, v); err != nil {
			return err
		}
		c.Status, c.SubmittedBy = CheckReview, actor
		if err := s.checks.Update(tx, &c); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "submitted", "check", id, "")
	})
}

// Rejected is the decision that sends a text back.
const Rejected = "rejected"

// Decide approves or rejects a text in review, or withdraws an approval.
func (s *Service) Decide(actor string, id int64, status, note string) error {
	if status != CheckApproved && status != Rejected && status != CheckWithdrawn {
		return fault.Invalid("", "This decision is not known.")
	}
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.checkView(tx, id)
		if err != nil {
			return err
		}
		c := v.Check
		switch status {
		case CheckWithdrawn:
			if c.Status != CheckApproved {
				return fault.Invalid("", "Only an approved text can be withdrawn.")
			}
		default:
			if c.Status != CheckReview {
				return fault.Invalid("", "The text is not in review.")
			}
		}
		if status != CheckApproved && note == "" {
			return fault.Invalid("", "Write a reason.")
		}
		if status == CheckApproved {
			if actor == c.CreatedBy || actor == c.SubmittedBy {
				return fault.Denied("You entered or submitted this text. Another person must approve it.")
			}
			if err := s.fresh(tx, v); err != nil {
				return fault.Invalid("", "The approved wording or the specification changed after this comparison. Reject the text, so that it is compared again.")
			}
			for _, old := range s.checks.List(tx, func(x Check) bool { return x.ArtworkID == c.ArtworkID && x.Status == CheckApproved }) {
				old.Status = CheckSuperseded
				if err := s.checks.Update(tx, &old); err != nil {
					return err
				}
			}
		}
		c.Status, c.DecidedBy, c.DecidedAt, c.Decision = status, actor, time.Now().UTC(), note
		switch status {
		case CheckApproved:
			c.ApprovedAt = c.DecidedAt
		case Rejected:
			c.Status = CheckOpen // to be corrected or compared again
		}
		if err := s.checks.Update(tx, &c); err != nil {
			return err
		}
		if err := s.log.Add(tx, actor, status, "check", id, note); err != nil {
			return err
		}
		return s.log.Add(tx, actor, status, "artwork", c.ArtworkID, strings.TrimSpace(fmt.Sprintf("version %d %s", c.No, note)))
	})
}

// ---- dashboard and reports ----

// WordingWait is a draft that waits for a decision.
type WordingWait struct {
	Wording   Wording
	Statement Statement
}

// Dashboard collects what needs attention.
type Dashboard struct {
	Open, Review, Outdated []ArtworkRow
	Drafts                 []WordingWait
	Specs                  []SpecRow // with missing wording
	Approved               int
	Empty                  bool
}

// Dashboard loads the start page.
func (s *Service) Dashboard() (d Dashboard, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		d.Empty = s.specs.Count(tx, nil) == 0
		for _, a := range s.artworks.List(tx, func(a Artwork) bool { return a.Active }) {
			row, err := s.artworkRow(tx, a)
			if err != nil {
				return err
			}
			switch row.Latest.Status {
			case CheckOpen:
				d.Open = append(d.Open, row)
			case CheckReview:
				d.Review = append(d.Review, row)
			}
			if len(row.Outdated) > 0 {
				d.Outdated = append(d.Outdated, row)
			} else if row.Approved.ID != 0 {
				d.Approved++
			}
		}
		for _, w := range s.wordings.List(tx, func(w Wording) bool { return w.Status == WordingDraft }) {
			st, err := s.statements.Get(tx, w.StatementID)
			if err != nil {
				return err
			}
			d.Drafts = append(d.Drafts, WordingWait{w, st})
		}
		for _, x := range s.specs.List(tx, func(x Spec) bool { return x.Active }) {
			row, err := s.specRow(tx, x.ID)
			if err != nil {
				return err
			}
			if row.Problems > 0 {
				d.Specs = append(d.Specs, row)
			}
		}
		return nil
	})
	return d, err
}

// Count is a bar of a report.
type Count struct {
	Label string
	N     int
}

// Report covers the texts entered in a period.
type Report struct {
	Texts     int
	New       int // first versions of an artwork
	Clean     int // first versions without a blocking finding
	Approved  int
	Rounds    float64 // average number of versions up to an approval
	Kinds     []Count
	Statement []Count
}

// CleanShare is the share of first versions without a blocking finding.
func (r Report) CleanShare() float64 {
	if r.New == 0 {
		return 0
	}
	return float64(r.Clean) / float64(r.New) * 100
}

// Report counts texts from from up to but not including to. Approvals count on
// the day of the decision.
func (s *Service) Report(from, to time.Time) (r Report, err error) {
	in := func(t time.Time) bool { return !t.Before(from) && t.Before(to) }
	err = s.db.View(func(tx *store.Tx) error {
		kinds, statements, chosen := map[string]int{}, map[string]int{}, map[int64]bool{}
		rounds, last := 0, map[int64]int{}
		for _, c := range s.checks.List(tx, nil) {
			if in(c.CreatedAt) {
				chosen[c.ID] = true
				r.Texts++
				if c.No == 1 {
					r.New++
					if c.FirstBlocks == 0 {
						r.Clean++
					}
				}
			}
			if !c.ApprovedAt.IsZero() {
				if in(c.ApprovedAt) {
					r.Approved++
					rounds += c.No - last[c.ArtworkID]
				}
				last[c.ArtworkID] = c.No
			}
		}
		for _, f := range s.findings.List(tx, func(f Finding) bool { return chosen[f.CheckID] }) {
			kinds[f.KindText()]++
			if f.Statement != "" {
				statements[f.Statement]++
			}
		}
		if r.Approved > 0 {
			r.Rounds = float64(rounds) / float64(r.Approved)
		}
		r.Kinds, r.Statement = counts(kinds, 10), counts(statements, 10)
		return nil
	})
	return r, err
}

func counts(m map[string]int, top int) []Count {
	var out []Count
	for k, n := range m {
		out = append(out, Count{k, n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].N != out[j].N {
			return out[i].N > out[j].N
		}
		return out[i].Label < out[j].Label
	})
	if len(out) > top {
		out = out[:top]
	}
	return out
}

// FindingExport is a finding with its artwork.
type FindingExport struct {
	Finding Finding
	Check   Check
	Artwork Artwork
}

// Findings lists the findings of texts entered in a period.
func (s *Service) Findings(from, to time.Time) (out []FindingExport, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		for _, c := range s.checks.List(tx, func(c Check) bool { return !c.CreatedAt.Before(from) && c.CreatedAt.Before(to) }) {
			a, err := s.artworks.Get(tx, c.ArtworkID)
			if err != nil {
				return err
			}
			for _, f := range s.findings.List(tx, func(f Finding) bool { return f.CheckID == c.ID }) {
				out = append(out, FindingExport{f, c, a})
			}
		}
		return nil
	})
	return out, err
}
