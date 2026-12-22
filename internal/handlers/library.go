package handlers

import (
	"fmt"

	"zenvosoft.com/label-compliance-checker/internal/domain"
	"zenvosoft.com/label-compliance-checker/internal/platform/web"
)

func categoryOptions() []web.Option {
	var out []web.Option
	for _, c := range domain.Categories {
		out = append(out, web.Option{Value: c, Label: c})
	}
	return out
}

var compareOptions = []web.Option{
	{Value: domain.CompareWords, Label: "Words, numbers and symbols"},
	{Value: domain.CompareExact, Label: "Every character, with case and punctuation"},
}

func (h *handler) statements(c *web.Ctx) error {
	list, err := h.svc.Statements(c.Query("q"), c.Query("category"), c.Query("all") == "")
	if err != nil {
		return err
	}
	items, pager := web.Paginate(c, list, 25)
	return c.Render("statements", "Approved wording", struct {
		Q, Category string
		All         bool
		Categories  []string
		Rows        []domain.StatementRow
		Pager       web.Pager
	}{c.Query("q"), c.Query("category"), c.Query("all") != "", domain.Categories, items, pager})
}

func (h *handler) statementsCSV(c *web.Ctx) error {
	list, err := h.svc.Library()
	if err != nil {
		return err
	}
	var rows [][]string
	for _, x := range list {
		w := x.Row.Wording
		rows = append(rows, []string{x.Statement.Code, x.Statement.Title, x.Statement.Category, x.Statement.Compare, w.Language, w.Text, w.Source,
			fmt.Sprint(w.No), x.Row.State, web.FormatDate(w.ValidFrom), w.WrittenBy, w.DecidedBy})
	}
	return c.CSV("approved-wording.csv", append(append([]string{}, domain.LibraryColumns...), "version", "state", "valid_from", "written_by", "decided_by"), rows)
}

func (h *handler) statementForm(c *web.Ctx) error {
	id, isNew, err := record(c)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"compare": domain.CompareWords})
	if !isNew {
		v, err := h.svc.StatementDetail(id)
		if err != nil {
			return err
		}
		s := v.Statement
		f = web.NewForm(map[string]string{"code": s.Code, "title": s.Title, "category": s.Category, "compare": s.Compare, "active": web.Checked(s.Active)})
	}
	return renderStatement(c, f, id, isNew, false)
}

func renderStatement(c *web.Ctx, f *web.Form, id int64, isNew, invalid bool) error {
	back := "/statements"
	if !isNew {
		back = fmt.Sprintf("/statements/%d", id)
	}
	return show(c, "statement_form", "Statement", invalid, editForm{F: f, New: isNew, Back: back, Options: categoryOptions(), More: compareOptions})
}

func (h *handler) statementSave(c *web.Ctx) error {
	id, isNew, err := record(c)
	if err != nil {
		return err
	}
	f := c.Form()
	s := domain.Statement{Code: f.Text("code", "Code", 30, true), Title: f.Text("title", "Title", 120, true),
		Category: f.Choice("category", "Category", categoryOptions(), true), Compare: f.Choice("compare", "Comparison", compareOptions, true), Active: f.Bool("active")}
	s.ID = id
	return submit(c, f, "Statement saved.", func() (string, error) {
		id, err := h.svc.SaveStatement(c.Actor(), s)
		return fmt.Sprintf("/statements/%d", id), err
	}, func() error { return renderStatement(c, f, id, isNew, true) })
}

func (h *handler) statement(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.StatementDetail(id)
	if err != nil {
		return err
	}
	return c.Render("statement", v.Statement.Label(), v)
}

func (h *handler) wordingForm(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.StatementDetail(id)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"language": c.Query("language")})
	// Start from the draft, or from the newest version.
	for _, w := range v.Wordings {
		if w.Wording.Language == c.Query("language") && w.State != domain.WordingDropped {
			f.Values.Set("text", w.Wording.Text)
			f.Values.Set("source", w.Wording.Source)
			break
		}
	}
	return c.Render("wording_form", "Wording", editForm{F: f, Title: v.Statement.Label(), Back: fmt.Sprintf("/statements/%d", id)})
}

func (h *handler) wordingSave(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.StatementDetail(id)
	if err != nil {
		return err
	}
	f := c.Form()
	w := domain.Wording{StatementID: id, Language: f.Text("language", "Language", 8, true), Text: f.Text("text", "Wording", 4000, true), Source: f.Text("source", "Source", 200, false)}
	back := fmt.Sprintf("/statements/%d", id)
	return submit(c, f, "Draft saved. Another person must approve it.",
		func() (string, error) { return back, h.svc.WriteWording(c.Actor(), w) },
		func() error {
			return c.RenderInvalid("wording_form", "Wording", editForm{F: f, Title: v.Statement.Label(), Back: back})
		})
}

func (h *handler) decide(c *web.Ctx, approve bool, message string) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	from, note := f.Date("valid_from", "Valid from", false), f.Text("note", "Note", 300, false)
	if err := small(f); err != nil {
		return err
	}
	statement, err := h.svc.DecideWording(c.Actor(), id, approve, from, note)
	if err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/statements/%d", statement), "ok", message)
}

func (h *handler) wordingApprove(c *web.Ctx) error { return h.decide(c, true, "Wording approved.") }
func (h *handler) wordingDrop(c *web.Ctx) error    { return h.decide(c, false, "Draft dropped.") }

type importData struct {
	F       *web.Form
	Columns []string
}

func (h *handler) importForm(c *web.Ctx) error {
	return c.Render("import", "Import wording", importData{web.NewForm(nil), domain.LibraryColumns})
}

func (h *handler) importSave(c *web.Ctx) error {
	f := c.Form()
	body := f.Get("text")
	if body == "" {
		raw, err := c.Upload("file")
		if err != nil || len(raw) == 0 {
			f.Fail("text", "Choose a CSV file or paste its text.")
		} else if body, err = domain.ReadText(raw); err != nil {
			f.Fail("text", "This is not a CSV file.")
		}
	}
	if f.OK() {
		statements, drafts, err := h.svc.ImportLibrary(c.Actor(), body)
		if err == nil {
			return c.Redirect("/statements", "ok", fmt.Sprintf("Import finished. New statements: %d. Drafts to approve: %d.", statements, drafts))
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("import", "Import wording", importData{f, domain.LibraryColumns})
}

// ---- specifications ----

func (h *handler) specs(c *web.Ctx) error {
	list, err := h.svc.Specs(c.Query("q"), c.Query("all") == "")
	if err != nil {
		return err
	}
	items, pager := web.Paginate(c, list, 25)
	return c.Render("specs", "Specifications", struct {
		Q     string
		All   bool
		Rows  []domain.SpecRow
		Pager web.Pager
	}{c.Query("q"), c.Query("all") != "", items, pager})
}

func (h *handler) specOptions() ([]web.Option, error) {
	list, err := h.svc.Specs("", true)
	var out []web.Option
	for _, s := range list {
		out = append(out, web.Option{Value: web.IDString(s.Spec.ID), Label: s.Spec.Label() + ", " + s.Market.Code})
	}
	return out, err
}

func (h *handler) renderSpec(c *web.Ctx, f *web.Form, id int64, isNew, invalid bool) error {
	markets, err := h.marketOptions()
	if err != nil {
		return err
	}
	d := editForm{F: f, New: isNew, Back: "/specs", Options: markets}
	if isNew {
		if d.More, err = h.specOptions(); err != nil {
			return err
		}
	} else {
		d.Back = fmt.Sprintf("/specs/%d", id)
	}
	return show(c, "spec_form", "Specification", invalid, d)
}

func (h *handler) specForm(c *web.Ctx) error {
	id, isNew, err := record(c)
	if err != nil {
		return err
	}
	f := web.NewForm(nil)
	if !isNew {
		v, err := h.svc.SpecDetail(id)
		if err != nil {
			return err
		}
		f = web.NewForm(map[string]string{"product": v.Spec.Product, "name": v.Spec.Name, "market_id": web.IDString(v.Spec.MarketID), "fields": v.FieldText, "active": web.Checked(v.Spec.Active)})
	}
	return h.renderSpec(c, f, id, isNew, false)
}

func (h *handler) specSave(c *web.Ctx) error {
	id, isNew, err := record(c)
	if err != nil {
		return err
	}
	f := c.Form()
	s := domain.Spec{Product: f.Text("product", "Product code", 40, true), Name: f.Text("name", "Name", 120, true), MarketID: f.ID("market_id", "Market", true), Active: f.Bool("active")}
	s.ID = id
	copyFrom := f.ID("copy_from", "Copy from", false)
	if s.Fields, err = domain.ParseFields(f.Text("fields", "Product data", 4000, false)); err != nil && !f.Absorb(err) {
		return err
	}
	return submit(c, f, "Specification saved.", func() (string, error) {
		id, err := h.svc.SaveSpec(c.Actor(), s, copyFrom)
		return fmt.Sprintf("/specs/%d", id), err
	}, func() error { return h.renderSpec(c, f, id, isNew, true) })
}

func (h *handler) spec(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.SpecDetail(id)
	if err != nil {
		return err
	}
	all, err := h.svc.Statements("", "", true)
	if err != nil {
		return err
	}
	used := map[int64]bool{}
	for _, r := range v.Requirements {
		used[r.Statement.ID] = true
	}
	var free []web.Option
	for _, s := range all {
		if !used[s.Statement.ID] {
			free = append(free, web.Option{Value: web.IDString(s.Statement.ID), Label: s.Statement.Label()})
		}
	}
	return c.Render("spec", v.Spec.Label(), struct {
		V    domain.SpecView
		Free []web.Option
	}{v, free})
}

func (h *handler) requirementAdd(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	r := domain.Requirement{SpecID: id, StatementID: f.ID("statement_id", "Statement", true), Mandatory: f.Get("need") != "optional"}
	if err := small(f); err != nil {
		return err
	}
	if err := h.svc.AddRequirement(c.Actor(), r); err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/specs/%d", id), "ok", "Statement saved in the specification.")
}

func (h *handler) requirementDelete(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	spec, err := h.svc.RemoveRequirement(c.Actor(), id)
	if err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/specs/%d", spec), "ok", "Statement removed from the specification.")
}

func readVisual(f *web.Form) domain.Visual {
	v := domain.Visual{Name: f.Text("name", "Name", 100, true), Expect: f.Text("expect", "What must be seen", 300, false), Unit: f.Text("unit", "Unit", 20, false), Active: f.Bool("active")}
	if f.Get("minimum") != "" {
		n := f.Float("minimum", "Smallest size", 0, 1e6, false)
		v.Minimum = &n
	}
	return v
}

func (h *handler) visualNew(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	if _, err := h.svc.SpecDetail(id); err != nil {
		return err
	}
	return c.Render("visual_form", "Visual point", editForm{F: web.NewForm(nil), New: true, Back: fmt.Sprintf("/specs/%d", id)})
}

func (h *handler) visualAdd(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	v := readVisual(f)
	v.SpecID = id
	back := fmt.Sprintf("/specs/%d", id)
	return submit(c, f, "Visual point saved.",
		func() (string, error) { return back, h.svc.SaveVisual(c.Actor(), v) },
		func() error {
			return c.RenderInvalid("visual_form", "Visual point", editForm{F: f, New: true, Back: back})
		})
}

func (h *handler) visualEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.Visual(id)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"name": v.Name, "expect": v.Expect, "unit": v.Unit, "active": web.Checked(v.Active)})
	if v.Minimum != nil {
		f.Values.Set("minimum", web.FormatFloat(*v.Minimum))
	}
	return c.Render("visual_form", "Visual point", editForm{F: f, Back: fmt.Sprintf("/specs/%d", v.SpecID)})
}

func (h *handler) visualSave(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	old, err := h.svc.Visual(id)
	if err != nil {
		return err
	}
	f := c.Form()
	v := readVisual(f)
	v.ID = id
	back := fmt.Sprintf("/specs/%d", old.SpecID)
	return submit(c, f, "Visual point saved.",
		func() (string, error) { return back, h.svc.SaveVisual(c.Actor(), v) },
		func() error { return c.RenderInvalid("visual_form", "Visual point", editForm{F: f, Back: back}) })
}
