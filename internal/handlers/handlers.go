// Package handlers connects HTTP routes to the label service.
package handlers

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/label-compliance-checker/internal/domain"
	"zenvosoft.com/label-compliance-checker/internal/platform/auth"
	"zenvosoft.com/label-compliance-checker/internal/platform/fault"
	"zenvosoft.com/label-compliance-checker/internal/platform/web"
)

type handler struct{ svc *domain.Service }

// Register adds every route of the application.
func Register(app *web.App, svc *domain.Service) {
	h := &handler{svc: svc}
	app.Page("GET /dashboard", auth.Viewer, h.dashboard)

	app.Page("GET /artworks", auth.Viewer, h.artworks)
	app.Page("GET /artworks.csv", auth.Viewer, h.artworksCSV)
	app.Page("GET /artworks/new", auth.Operator, h.artworkForm)
	app.Page("POST /artworks/new", auth.Operator, h.artworkSave)
	app.Page("GET /artworks/{id}", auth.Viewer, h.artwork)
	app.Page("GET /artworks/{id}/edit", auth.Operator, h.artworkForm)
	app.Page("POST /artworks/{id}/edit", auth.Operator, h.artworkSave)
	app.Page("GET /artworks/{id}/text", auth.Operator, h.textForm)
	app.Page("POST /artworks/{id}/text", auth.Operator, h.textSave)

	app.Page("GET /checks/{id}", auth.Viewer, h.check)
	app.Page("GET /checks/{id}/findings.csv", auth.Viewer, h.checkCSV)
	app.Page("POST /checks/{id}/compare", auth.Operator, h.checkCompare)
	app.Page("POST /checks/{id}/visual", auth.Operator, h.checkVisual)
	app.Page("POST /checks/{id}/submit", auth.Operator, h.checkSubmit)
	app.Page("POST /checks/{id}/approve", auth.Supervisor, h.checkApprove)
	app.Page("POST /checks/{id}/reject", auth.Supervisor, h.checkReject)
	app.Page("POST /checks/{id}/withdraw", auth.Supervisor, h.checkWithdraw)
	app.Page("POST /findings/{id}/accept", auth.Supervisor, h.findingAccept)
	app.Page("POST /findings/{id}/reopen", auth.Supervisor, h.findingReopen)

	app.Page("GET /try", auth.Viewer, h.tryForm)
	app.Page("POST /try", auth.Viewer, h.tryRun)

	app.Page("GET /specs", auth.Viewer, h.specs)
	app.Page("GET /specs/new", auth.Supervisor, h.specForm)
	app.Page("POST /specs/new", auth.Supervisor, h.specSave)
	app.Page("GET /specs/{id}", auth.Viewer, h.spec)
	app.Page("GET /specs/{id}/edit", auth.Supervisor, h.specForm)
	app.Page("POST /specs/{id}/edit", auth.Supervisor, h.specSave)
	app.Page("POST /specs/{id}/statement", auth.Supervisor, h.requirementAdd)
	app.Page("POST /requirements/{id}/delete", auth.Supervisor, h.requirementDelete)
	app.Page("GET /specs/{id}/visual", auth.Supervisor, h.visualNew)
	app.Page("POST /specs/{id}/visual", auth.Supervisor, h.visualAdd)
	app.Page("GET /visuals/{id}/edit", auth.Supervisor, h.visualEdit)
	app.Page("POST /visuals/{id}/edit", auth.Supervisor, h.visualSave)

	app.Page("GET /statements", auth.Viewer, h.statements)
	app.Page("GET /statements.csv", auth.Viewer, h.statementsCSV)
	app.Page("GET /statements/new", auth.Supervisor, h.statementForm)
	app.Page("POST /statements/new", auth.Supervisor, h.statementSave)
	app.Page("GET /statements/import", auth.Supervisor, h.importForm)
	app.Page("POST /statements/import", auth.Supervisor, h.importSave)
	app.Page("GET /statements/{id}", auth.Viewer, h.statement)
	app.Page("GET /statements/{id}/edit", auth.Supervisor, h.statementForm)
	app.Page("POST /statements/{id}/edit", auth.Supervisor, h.statementSave)
	app.Page("GET /statements/{id}/wording", auth.Supervisor, h.wordingForm)
	app.Page("POST /statements/{id}/wording", auth.Supervisor, h.wordingSave)
	app.Page("POST /wordings/{id}/approve", auth.Supervisor, h.wordingApprove)
	app.Page("POST /wordings/{id}/drop", auth.Supervisor, h.wordingDrop)

	app.Page("GET /phrases", auth.Viewer, h.phrases)
	app.Page("GET /phrases/new", auth.Supervisor, h.phraseForm)
	app.Page("POST /phrases/new", auth.Supervisor, h.phraseSave)
	app.Page("GET /phrases/{id}/edit", auth.Supervisor, h.phraseForm)
	app.Page("POST /phrases/{id}/edit", auth.Supervisor, h.phraseSave)

	app.Page("GET /markets", auth.Viewer, h.markets)
	app.Page("GET /markets/new", auth.Supervisor, h.marketForm)
	app.Page("POST /markets/new", auth.Supervisor, h.marketSave)
	app.Page("GET /markets/{id}/edit", auth.Supervisor, h.marketForm)
	app.Page("POST /markets/{id}/edit", auth.Supervisor, h.marketSave)

	app.Page("GET /reports", auth.Viewer, h.reports)
	app.Page("GET /reports.csv", auth.Viewer, h.reportsCSV)
	app.Page("GET /settings", auth.Supervisor, h.settingsForm)
	app.Page("POST /settings", auth.Supervisor, h.settingsSave)
	h.registerAPI(app)
}

// editForm is the data of an add or edit page.
type editForm struct {
	F       *web.Form
	New     bool
	Back    string
	Title   string
	Options []web.Option
	More    []web.Option
}

// small turns the errors of a form without its own page into one message.
func small(f *web.Form) error {
	if f.OK() {
		return nil
	}
	msgs := make([]string, 0, len(f.Errors))
	for _, m := range f.Errors {
		msgs = append(msgs, m)
	}
	sort.Strings(msgs)
	return fault.Invalid("", "%s", strings.Join(msgs, " "))
}

// submit runs do when the form is valid, and shows the form again when it is
// refused. do returns the page to open next.
func submit(c *web.Ctx, f *web.Form, message string, do func() (string, error), again func() error) error {
	if f.OK() {
		path, err := do()
		if err == nil {
			return c.Redirect(path, "ok", message)
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return again()
}

func show(c *web.Ctx, page, title string, invalid bool, data any) error {
	if invalid {
		return c.RenderInvalid(page, title, data)
	}
	return c.Render(page, title, data)
}

// record returns the ID in the path, or true for an add page.
func record(c *web.Ctx) (id int64, isNew bool, err error) {
	if c.R.PathValue("id") == "" {
		return 0, true, nil
	}
	id, err = c.PathID()
	return id, false, err
}

func (h *handler) dashboard(c *web.Ctx) error {
	d, err := h.svc.Dashboard()
	if err != nil {
		return err
	}
	return c.Render("dashboard", "Dashboard", d)
}

// ---- markets ----

func (h *handler) markets(c *web.Ctx) error {
	list, err := h.svc.Markets(false)
	if err != nil {
		return err
	}
	items, pager := web.Paginate(c, list, 25)
	return c.Render("markets", "Markets", struct {
		Rows  []domain.Market
		Pager web.Pager
	}{items, pager})
}

func (h *handler) marketForm(c *web.Ctx) error {
	id, isNew, err := record(c)
	if err != nil {
		return err
	}
	f := web.NewForm(nil)
	if !isNew {
		m, err := h.svc.Market(id)
		if err != nil {
			return err
		}
		f = web.NewForm(map[string]string{"code": m.Code, "name": m.Name, "languages": strings.Join(m.Languages, ", "), "active": web.Checked(m.Active)})
	}
	return c.Render("market_form", "Market", editForm{F: f, New: isNew, Back: "/markets"})
}

func (h *handler) marketSave(c *web.Ctx) error {
	id, isNew, err := record(c)
	if err != nil {
		return err
	}
	f := c.Form()
	m := domain.Market{Code: strings.ToUpper(f.Text("code", "Code", 10, true)), Name: f.Text("name", "Name", 80, true), Active: f.Bool("active")}
	m.ID = id
	languages := f.Text("languages", "Languages", 200, true)
	return submit(c, f, "Market saved.",
		func() (string, error) { return "/markets", h.svc.SaveMarket(c.Actor(), m, languages) },
		func() error {
			return c.RenderInvalid("market_form", "Market", editForm{F: f, New: isNew, Back: "/markets"})
		})
}

func (h *handler) marketOptions() ([]web.Option, error) {
	list, err := h.svc.Markets(true)
	var out []web.Option
	for _, m := range list {
		out = append(out, web.Option{Value: web.IDString(m.ID), Label: m.Label() + " (" + strings.Join(m.Languages, ", ") + ")"})
	}
	return out, err
}

// ---- forbidden phrases ----

func (h *handler) phrases(c *web.Ctx) error {
	list, err := h.svc.Phrases(c.Query("q"))
	if err != nil {
		return err
	}
	items, pager := web.Paginate(c, list, 25)
	return c.Render("phrases", "Forbidden phrases", struct {
		Q     string
		Rows  []domain.PhraseRow
		Pager web.Pager
	}{c.Query("q"), items, pager})
}

func (h *handler) renderPhrase(c *web.Ctx, f *web.Form, isNew, invalid bool) error {
	markets, err := h.marketOptions()
	if err != nil {
		return err
	}
	return show(c, "phrase_form", "Forbidden phrase", invalid, editForm{F: f, New: isNew, Back: "/phrases", Options: markets})
}

func (h *handler) phraseForm(c *web.Ctx) error {
	id, isNew, err := record(c)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"block": "on"})
	if !isNew {
		p, err := h.svc.Phrase(id)
		if err != nil {
			return err
		}
		f = web.NewForm(map[string]string{"text": p.Text, "reason": p.Reason, "market_id": web.IDString(p.MarketID), "block": web.Checked(p.Block), "active": web.Checked(p.Active)})
	}
	return h.renderPhrase(c, f, isNew, false)
}

func (h *handler) phraseSave(c *web.Ctx) error {
	id, isNew, err := record(c)
	if err != nil {
		return err
	}
	f := c.Form()
	p := domain.Phrase{Text: f.Text("text", "Phrase", 200, true), Reason: f.Text("reason", "Reason", 300, true), MarketID: f.ID("market_id", "Market", false),
		Block: f.Bool("block"), Active: f.Bool("active")}
	p.ID = id
	return submit(c, f, "Phrase saved. Compare open texts again to use it.",
		func() (string, error) { return "/phrases", h.svc.SavePhrase(c.Actor(), p) },
		func() error { return h.renderPhrase(c, f, isNew, true) })
}

// ---- reports and settings ----

func period(c *web.Ctx) (*web.Form, time.Time, time.Time) {
	now := time.Now()
	f := web.NewForm(map[string]string{"from": c.Query("from"), "to": c.Query("to")})
	if f.Get("from") == "" {
		f.Values.Set("from", web.FormatDate(now.AddDate(0, 0, -89)))
	}
	if f.Get("to") == "" {
		f.Values.Set("to", web.FormatDate(now))
	}
	from, to := f.Date("from", "From", true), f.Date("to", "To", true)
	if f.OK() && to.Before(from) {
		f.Fail("to", "The end date is before the start date.")
	}
	return f, from, to.AddDate(0, 0, 1) // the end day is included
}

func points(list []domain.Count) []web.Point {
	var out []web.Point
	for _, x := range list {
		out = append(out, web.Point{Label: x.Label, Value: float64(x.N)})
	}
	return out
}

type reportData struct {
	F                 *web.Form
	R                 domain.Report
	Kinds, Statements []web.Point
}

func (h *handler) reports(c *web.Ctx) error {
	f, from, to := period(c)
	d := reportData{F: f}
	if !f.OK() {
		return c.RenderInvalid("reports", "Reports", d)
	}
	var err error
	if d.R, err = h.svc.Report(from, to); err != nil {
		return err
	}
	d.Kinds, d.Statements = points(d.R.Kinds), points(d.R.Statement)
	return c.Render("reports", "Reports", d)
}

func (h *handler) reportsCSV(c *web.Ctx) error {
	f, from, to := period(c)
	if err := small(f); err != nil {
		return err
	}
	list, err := h.svc.Findings(from, to)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, x := range list {
		rows = append(rows, append([]string{x.Artwork.Code, fmt.Sprint(x.Check.No), web.FormatDate(x.Check.CreatedAt)}, findingCells(x.Finding)...))
	}
	return c.CSV("findings.csv", append([]string{"artwork", "version", "entered_on"}, findingHeader...), rows)
}

var findingHeader = []string{"kind", "blocking", "statement", "language", "approved", "found", "similarity_percent", "advice", "accepted_by", "reason", "reference"}

func findingCells(f domain.Finding) []string {
	return []string{f.KindText(), yes(f.Block), f.Statement, f.Language, f.Expected, f.Found, fmt.Sprint(f.Similarity), f.Advice, f.AcceptedBy, f.Reason, f.Reference}
}

func yes(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

func (h *handler) settingsForm(c *web.Ctx) error {
	v, err := h.svc.Settings()
	if err != nil {
		return err
	}
	return c.Render("settings", "Rules", editForm{F: web.NewForm(map[string]string{
		"similarity": fmt.Sprint(v.Similarity), "min_words": fmt.Sprint(v.MinWords), "waivers": web.Checked(v.Waivers)})})
}

func (h *handler) settingsSave(c *web.Ctx) error {
	f := c.Form()
	v := domain.Settings{
		Similarity: f.Int("similarity", "Similarity", 30, 99, true),
		MinWords:   f.Int("min_words", "Unknown text", 1, 50, true),
		Waivers:    f.Bool("waivers"),
	}
	return submit(c, f, "Rules saved.",
		func() (string, error) { return "/settings", h.svc.SaveSettings(c.Actor(), v) },
		func() error { return c.RenderInvalid("settings", "Rules", editForm{F: f}) })
}
