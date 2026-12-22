// Package domain compares label text with approved wording and keeps the
// wording library, the label specifications and the approvals.
package domain

import (
	"fmt"
	"strings"
	"time"

	"zenvosoft.com/label-compliance-checker/internal/platform/store"
)

// Settings are the rules of the company.
type Settings struct {
	store.Meta
	Similarity int64 `json:"similarity"` // percent; closer text counts as changed, not as missing
	MinWords   int64 `json:"min_words"`  // shorter pieces of unknown text are not reported
	Waivers    bool  `json:"waivers"`    // blocking findings may be waived with a reference
}

func defaults() Settings { return Settings{Similarity: 60, MinWords: 3} }

// Market is a country or region with the languages its labels need.
type Market struct {
	store.Meta
	Code      string   `json:"code"`
	Name      string   `json:"name"`
	Languages []string `json:"languages"`
	Active    bool     `json:"active"`
}

// Label is code and name.
func (m Market) Label() string { return m.Code + " " + m.Name }

// How a statement is compared.
const (
	CompareExact = "exact" // every character counts, except line breaks and look-alike characters
	CompareWords = "words" // upper and lower case and punctuation do not count
)

// Statement is a piece of approved wording, for example a warning. The text
// itself is in Wording, one line of versions for each language.
type Statement struct {
	store.Meta
	Code     string `json:"code"`
	Title    string `json:"title"`
	Category string `json:"category"`
	Compare  string `json:"compare"`
	Active   bool   `json:"active"`
}

// Label is code and title.
func (s Statement) Label() string { return s.Code + " " + s.Title }

// CompareText describes the comparison.
func (s Statement) CompareText() string {
	if s.Compare == CompareExact {
		return "Every character"
	}
	return "Words, numbers and symbols"
}

// Categories of statements.
var Categories = []string{"Product name", "Warning", "Ingredients", "Allergens", "Storage", "Directions", "Net quantity", "Claim", "Company details", "Lot and date", "Other"}

// Wording states.
const (
	WordingDraft    = "draft"
	WordingApproved = "approved" // the newest one that has started applies
	WordingDropped  = "dropped"
)

// Wording is one version of a statement in one language.
type Wording struct {
	store.Meta
	StatementID int64     `json:"statement_id"`
	Language    string    `json:"language"`
	No          int       `json:"no"`
	Text        string    `json:"text"`
	Source      string    `json:"source"`
	Status      string    `json:"status"`
	ValidFrom   time.Time `json:"valid_from"`
	WrittenBy   string    `json:"written_by"`
	DecidedBy   string    `json:"decided_by"`
	DecidedAt   time.Time `json:"decided_at"`
	Note        string    `json:"note"`
}

// Phrase is wording that must not appear.
type Phrase struct {
	store.Meta
	Text     string `json:"text"`
	Reason   string `json:"reason"`
	MarketID int64  `json:"market_id"` // 0: everywhere
	Block    bool   `json:"block"`
	Active   bool   `json:"active"`
}

// Spec says what the labels of a product in a market must carry.
type Spec struct {
	store.Meta
	Product  string            `json:"product"` // code
	Name     string            `json:"name"`
	MarketID int64             `json:"market_id"`
	Fields   map[string]string `json:"fields"` // values for fields in the wording
	Active   bool              `json:"active"`
}

// Label is code and name.
func (s Spec) Label() string { return s.Product + " " + s.Name }

// Requirement links a statement to a specification.
type Requirement struct {
	store.Meta
	SpecID      int64 `json:"spec_id"`
	StatementID int64 `json:"statement_id"`
	Mandatory   bool  `json:"mandatory"`
}

// Visual is something a person has to look at or measure.
type Visual struct {
	store.Meta
	SpecID  int64    `json:"spec_id"`
	Name    string   `json:"name"`
	Expect  string   `json:"expect"`
	Minimum *float64 `json:"minimum"`
	Unit    string   `json:"unit"`
	Active  bool     `json:"active"`
}

// Requirement describes what passes.
func (v Visual) Requirement() string {
	if v.Minimum == nil {
		return v.Expect
	}
	return strings.TrimSpace(fmt.Sprintf("at least %g %s", *v.Minimum, v.Unit))
}

// Artwork is one printed component, such as a carton or a front label.
type Artwork struct {
	store.Meta
	Code   string `json:"code"`
	Name   string `json:"name"`
	SpecID int64  `json:"spec_id"`
	Active bool   `json:"active"`
}

// Check states.
const (
	CheckOpen       = "open"
	CheckReview     = "review"
	CheckApproved   = "approved"
	CheckSuperseded = "superseded"
	CheckWithdrawn  = "withdrawn"
)

// Check is one text version of an artwork with the result of the comparison.
type Check struct {
	store.Meta
	ArtworkID   int64     `json:"artwork_id"`
	No          int       `json:"no"`
	Text        string    `json:"text"`
	Change      string    `json:"change"`
	Status      string    `json:"status"`
	Marks       []Mark    `json:"marks"`
	Used        []Used    `json:"used"`
	RunAt       time.Time `json:"run_at"`
	CreatedBy   string    `json:"created_by"`
	SubmittedBy string    `json:"submitted_by"`
	DecidedBy   string    `json:"decided_by"`
	DecidedAt   time.Time `json:"decided_at"`
	Decision    string    `json:"decision"`
	ApprovedAt  time.Time `json:"approved_at"`  // stays when the text is superseded or withdrawn
	FirstBlocks int       `json:"first_blocks"` // blocking findings of the first run
}

// StatusText names the state.
func (c Check) StatusText() string {
	return map[string]string{CheckOpen: "To correct", CheckReview: "In review", CheckApproved: "Approved",
		CheckSuperseded: "Superseded", CheckWithdrawn: "Withdrawn"}[c.Status]
}

// Mark colours a piece of the label text.
type Mark struct {
	Start int    `json:"start"`
	End   int    `json:"end"`
	Kind  string `json:"kind"` // ok, changed, forbidden, unknown
}

// Used records which wording a check was compared with.
type Used struct {
	StatementID int64  `json:"statement_id"`
	Language    string `json:"language"`
	WordingID   int64  `json:"wording_id"`
	Result      string `json:"result"` // found, or the kind of the finding
}

// Finding kinds.
const (
	Missing    = "missing"
	Changed    = "changed"
	OldWording = "old"
	Copy       = "copy"
	Forbidden  = "forbidden"
	Unknown    = "unknown"
	NoWording  = "nowording"
)

// KindLabels names the finding kinds.
var KindLabels = map[string]string{
	Missing: "Missing", Changed: "Changed wording", OldWording: "Old wording", Copy: "Second copy differs",
	Forbidden: "Forbidden phrase", Unknown: "Text without approval", NoWording: "No approved wording",
}

// Finding is one problem of a check.
type Finding struct {
	store.Meta
	CheckID     int64     `json:"check_id"`
	Kind        string    `json:"kind"`
	Block       bool      `json:"block"`
	StatementID int64     `json:"statement_id"`
	Statement   string    `json:"statement"`
	Language    string    `json:"language"`
	Expected    string    `json:"expected"`
	Found       string    `json:"found"`
	Parts       []Part    `json:"parts"`
	Advice      string    `json:"advice"`
	Similarity  int       `json:"similarity"` // percent
	AcceptedBy  string    `json:"accepted_by"`
	AcceptedAt  time.Time `json:"accepted_at"`
	Reason      string    `json:"reason"`
	Reference   string    `json:"reference"`
}

// KindText names the kind.
func (f Finding) KindText() string { return KindLabels[f.Kind] }

// Open reports whether the finding still needs work.
func (f Finding) Open() bool { return f.AcceptedBy == "" }

// key identifies the same problem in another run or another version.
func (f Finding) key() string {
	return fmt.Sprintf("%s|%d|%s|%s|%s", f.Kind, f.StatementID, f.Language, strings.ToLower(strings.Join(strings.Fields(f.Found), " ")), f.Expected)
}

// VisualResult is the answer to a visual point.
type VisualResult struct {
	store.Meta
	CheckID     int64    `json:"check_id"`
	VisualID    int64    `json:"visual_id"`
	Name        string   `json:"name"`
	Requirement string   `json:"requirement"`
	Value       *float64 `json:"value"`
	Passed      bool     `json:"passed"`
	Note        string   `json:"note"`
	By          string   `json:"by"`
}
