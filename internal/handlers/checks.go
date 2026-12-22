package handlers

import (
	"fmt"
	"net/http"
	"strings"

	"zenvosoft.com/label-compliance-checker/internal/domain"
	"zenvosoft.com/label-compliance-checker/internal/platform/auth"
	"zenvosoft.com/label-compliance-checker/internal/platform/fault"
	"zenvosoft.com/label-compliance-checker/internal/platform/web"
)

var artworkStates = []web.Option{
	{Value: "none", Label: "No text yet"},
	{Value: domain.CheckOpen, Label: "To correct"},
	{Value: domain.CheckReview, Label: "In review"},
	{Value: domain.CheckApproved, Label: "Approved"},
	{Value: "outdated", Label: "Approved, check again"},
}

func (h *handler) artworks(c *web.Ctx) error {
	list, err := h.svc.Artworks(c.Query("q"), c.Query("status"))
	if err != nil {
		return err
	}
	items, pager := web.Paginate(c, list, 25)
	return c.Render("artworks", "Artworks", struct {
		Q, Status string
		States    []web.Option
		Rows      []domain.ArtworkRow
		Pager     web.Pager
	}{c.Query("q"), c.Query("status"), artworkStates, items, pager})
}

func (h *handler) artworksCSV(c *web.Ctx) error {
	list, err := h.svc.Artworks("", "")
	if err != nil {
		return err
	}
	var rows [][]string
	for _, a := range list {
		latest, approved := "", ""
		if a.Latest.ID != 0 {
			latest = fmt.Sprint(a.Latest.No)
		}
		if a.Approved.ID != 0 {
			approved = fmt.Sprint(a.Approved.No)
		}
		rows = append(rows, []string{a.Artwork.Code, a.Artwork.Name, a.Spec.Product, a.Market.Code, latest, a.Latest.Status, approved,
			web.FormatDate(a.Approved.ApprovedAt), a.Approved.DecidedBy, strings.Join(a.Outdated, " ")})
	}
	return c.CSV("artworks.csv", []string{"artwork", "name", "product", "market", "latest_version", "latest_status", "approved_version", "approved_on", "approved_by", "check_again"}, rows)
}

func (h *handler) renderArtwork(c *web.Ctx, f *web.Form, id int64, isNew, invalid bool) error {
	specs, err := h.specOptions()
	if err != nil {
		return err
	}
	back := "/artworks"
	if !isNew {
		back = fmt.Sprintf("/artworks/%d", id)
	}
	return show(c, "artwork_form", "Artwork", invalid, editForm{F: f, New: isNew, Back: back, Options: specs})
}

func (h *handler) artworkForm(c *web.Ctx) error {
	id, isNew, err := record(c)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"spec_id": c.Query("spec")})
	if !isNew {
		v, err := h.svc.ArtworkDetail(id)
		if err != nil {
			return err
		}
		f = web.NewForm(map[string]string{"code": v.Artwork.Code, "name": v.Artwork.Name, "spec_id": web.IDString(v.Artwork.SpecID), "active": web.Checked(v.Artwork.Active)})
	}
	return h.renderArtwork(c, f, id, isNew, false)
}

func (h *handler) artworkSave(c *web.Ctx) error {
	id, isNew, err := record(c)
	if err != nil {
		return err
	}
	f := c.Form()
	a := domain.Artwork{Code: f.Text("code", "Code", 40, true), Name: f.Text("name", "Name", 120, true), SpecID: f.ID("spec_id", "Specification", true), Active: f.Bool("active")}
	a.ID = id
	return submit(c, f, "Artwork saved.", func() (string, error) {
		id, err := h.svc.SaveArtwork(c.Actor(), a)
		return fmt.Sprintf("/artworks/%d", id), err
	}, func() error { return h.renderArtwork(c, f, id, isNew, true) })
}

func (h *handler) artwork(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.ArtworkDetail(id)
	if err != nil {
		return err
	}
	return c.Render("artwork", v.Artwork.Code, v)
}

// labelText takes pasted text or an uploaded file.
func labelText(c *web.Ctx, f *web.Form) string {
	if t := f.Get("text"); t != "" {
		return f.Text("text", "The text", domain.MaxText, true)
	}
	raw, err := c.Upload("file")
	if err != nil || len(raw) == 0 {
		f.Fail("text", "Paste the text or choose a file.")
		return ""
	}
	t, err := domain.ReadText(raw)
	if err != nil {
		f.Absorb(err)
		return ""
	}
	t = strings.TrimSpace(t)
	f.Values.Set("text", t)
	return f.Text("text", "The text", domain.MaxText, true)
}

type textData struct {
	F *web.Form
	V domain.ArtworkView
}

func (h *handler) textForm(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.ArtworkDetail(id)
	if err != nil {
		return err
	}
	return c.Render("text_form", "Check a text", textData{web.NewForm(map[string]string{"text": v.Latest.Text}), v})
}

func (h *handler) textSave(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.ArtworkDetail(id)
	if err != nil {
		return err
	}
	f := c.Form()
	x := domain.Check{ArtworkID: id, Text: labelText(c, f), Change: f.Text("change", "Change", 300, false)}
	return submit(c, f, "Text compared.", func() (string, error) {
		check, err := h.svc.NewCheck(c.Actor(), x)
		return fmt.Sprintf("/checks/%d", check), err
	}, func() error { return c.RenderInvalid("text_form", "Check a text", textData{f, v}) })
}

func (h *handler) check(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.CheckDetail(id)
	if err != nil {
		return err
	}
	return c.Render("check", fmt.Sprintf("%s, version %d", v.Artwork.Code, v.Check.No), v)
}

func (h *handler) checkCSV(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.CheckDetail(id)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, f := range v.Findings {
		rows = append(rows, findingCells(f.Finding))
	}
	return c.CSV(fmt.Sprintf("findings-%d-version-%d.csv", v.Artwork.ID, v.Check.No), findingHeader, rows)
}

func (h *handler) checkCompare(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	if err := h.svc.Rerun(c.Actor(), id); err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/checks/%d", id), "ok", "Compared again with the wording that is valid now.")
}

func (h *handler) checkVisual(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	visual, note := f.ID("visual_id", "Point", true), f.Text("note", "Note", 300, false)
	var value *float64
	if f.Get("value") != "" {
		n := f.Float("value", "Measured value", 0, 1e6, true)
		value = &n
	}
	result := f.Get("result")
	if value == nil && result != "yes" && result != "no" {
		f.Fail("result", "Enter the result.")
	}
	if err := small(f); err != nil {
		return err
	}
	if err := h.svc.Answer(c.Actor(), id, visual, value, result == "yes", note); err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/checks/%d#visual", id), "ok", "Result saved.")
}

func (h *handler) checkSubmit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	if err := h.svc.Submit(c.Actor(), id); err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/checks/%d", id), "ok", "Sent to review.")
}

func (h *handler) checkDecide(c *web.Ctx, status, message string) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	note := f.Text("note", "Note", 500, false)
	if err := small(f); err != nil {
		return err
	}
	if err := h.svc.Decide(c.Actor(), id, status, note); err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/checks/%d", id), "ok", message)
}

func (h *handler) checkApprove(c *web.Ctx) error {
	return h.checkDecide(c, domain.CheckApproved, "Text approved.")
}
func (h *handler) checkReject(c *web.Ctx) error {
	return h.checkDecide(c, domain.Rejected, "Text sent back.")
}
func (h *handler) checkWithdraw(c *web.Ctx) error {
	return h.checkDecide(c, domain.CheckWithdrawn, "Approval withdrawn.")
}

func (h *handler) findingAccept(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	reason, reference := f.Text("reason", "The reason", 300, true), f.Text("reference", "Reference", 200, false)
	if err := small(f); err != nil {
		return err
	}
	check, err := h.svc.Accept(c.Actor(), id, reason, reference)
	if err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/checks/%d#findings", check), "ok", "Finding accepted.")
}

func (h *handler) findingReopen(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	check, err := h.svc.Reopen(c.Actor(), id)
	if err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/checks/%d#findings", check), "ok", "Finding is open again.")
}

// ---- quick comparison ----

type tryData struct {
	F        *web.Form
	Specs    []web.Option
	Done     bool
	Outcome  domain.Outcome
	Segments []domain.Segment
}

func (h *handler) tryForm(c *web.Ctx) error {
	specs, err := h.specOptions()
	if err != nil {
		return err
	}
	return c.Render("try", "Quick comparison", tryData{F: web.NewForm(map[string]string{"spec_id": c.Query("spec")}), Specs: specs})
}

func (h *handler) tryRun(c *web.Ctx) error {
	specs, err := h.specOptions()
	if err != nil {
		return err
	}
	f := c.Form()
	d := tryData{F: f, Specs: specs}
	id, text := f.ID("spec_id", "Specification", true), labelText(c, f)
	if f.OK() {
		v, err := h.svc.SpecDetail(id)
		if err != nil {
			return err
		}
		d.Outcome, _, err = h.svc.CheckText(v.Spec.Product, v.Market.Code, text)
		if err == nil {
			d.Done, d.Segments = true, domain.Segments(text, d.Outcome.Marks)
			return c.Render("try", "Quick comparison", d)
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("try", "Quick comparison", d)
}

// ---- JSON API ----

func (h *handler) registerAPI(app *web.App) {
	app.API("GET /api/v1/specs/{product}/{market}", auth.Viewer, h.apiSpec)
	app.API("POST /api/v1/compare", auth.Viewer, h.apiCompare)
	app.API("GET /api/v1/artworks", auth.Viewer, h.apiArtworks)
	app.API("GET /api/v1/artworks/{code}", auth.Viewer, h.apiArtwork)
	app.API("POST /api/v1/artworks/{code}/texts", auth.Operator, h.apiText)
}

type apiFinding struct {
	Kind       string        `json:"kind"`
	Blocking   bool          `json:"blocking"`
	Statement  string        `json:"statement,omitempty"`
	Language   string        `json:"language,omitempty"`
	Approved   string        `json:"approved,omitempty"`
	Found      string        `json:"found,omitempty"`
	Similarity int           `json:"similarity_percent"`
	Advice     string        `json:"advice,omitempty"`
	Parts      []domain.Part `json:"parts,omitempty"`
	Accepted   bool          `json:"accepted"`
}

func toAPI(f domain.Finding) apiFinding {
	return apiFinding{f.Kind, f.Block, f.Statement, f.Language, f.Expected, f.Found, f.Similarity, f.Advice, f.Parts, !f.Open()}
}

func (h *handler) apiSpec(c *web.Ctx) error {
	v, err := h.svc.SpecByCode(c.R.PathValue("product"), c.R.PathValue("market"))
	if err != nil {
		return err
	}
	type text struct {
		Language string `json:"language"`
		Version  int    `json:"version"`
		Text     string `json:"text"`
		Problem  string `json:"problem,omitempty"`
	}
	type statement struct {
		Code      string `json:"code"`
		Title     string `json:"title"`
		Mandatory bool   `json:"mandatory"`
		Texts     []text `json:"texts"`
	}
	list := []statement{}
	for _, r := range v.Requirements {
		s := statement{r.Statement.Code, r.Statement.Title, r.Requirement.Mandatory, []text{}}
		for _, x := range r.Cells {
			s.Texts = append(s.Texts, text{x.Language, x.No, x.Text, x.Problem})
		}
		list = append(list, s)
	}
	return c.JSON(http.StatusOK, map[string]any{"product": v.Spec.Product, "market": v.Market.Code, "languages": v.Market.Languages, "active": v.Spec.Active, "statements": list})
}

func (h *handler) apiCompare(c *web.Ctx) error {
	var in struct {
		Product string `json:"product"`
		Market  string `json:"market"`
		Text    string `json:"text"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	o, _, err := h.svc.CheckText(in.Product, in.Market, in.Text)
	if err != nil {
		return err
	}
	list := []apiFinding{}
	for _, f := range o.Findings {
		list = append(list, toAPI(f))
	}
	return c.JSON(http.StatusOK, map[string]any{"blocking": o.Blocks(), "findings": list})
}

type apiArtworkRow struct {
	Code            string   `json:"code"`
	Name            string   `json:"name"`
	Product         string   `json:"product"`
	Market          string   `json:"market"`
	LatestVersion   int      `json:"latest_version"`
	LatestStatus    string   `json:"latest_status"`
	ApprovedVersion int      `json:"approved_version"` // 0: none
	ApprovedText    string   `json:"approved_text,omitempty"`
	CheckAgain      []string `json:"check_again"`
}

func artworkJSON(a domain.ArtworkRow, withText bool) apiArtworkRow {
	r := apiArtworkRow{a.Artwork.Code, a.Artwork.Name, a.Spec.Product, a.Market.Code, a.Latest.No, a.Latest.Status, a.Approved.No, "", append([]string{}, a.Outdated...)}
	if withText {
		r.ApprovedText = a.Approved.Text
	}
	return r
}

func (h *handler) apiArtworks(c *web.Ctx) error {
	list, err := h.svc.Artworks(c.Query("q"), c.Query("status"))
	if err != nil {
		return err
	}
	out := []apiArtworkRow{}
	for _, a := range list {
		out = append(out, artworkJSON(a, false))
	}
	return c.JSON(http.StatusOK, out)
}

func (h *handler) apiArtwork(c *web.Ctx) error {
	v, err := h.svc.ArtworkByCode(c.R.PathValue("code"))
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, artworkJSON(v.ArtworkRow, true))
}

// apiText stores a new text version, for example from an artwork system.
func (h *handler) apiText(c *web.Ctx) error {
	v, err := h.svc.ArtworkByCode(c.R.PathValue("code"))
	if err != nil {
		return err
	}
	var in struct {
		Text   string `json:"text"`
		Change string `json:"change"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if len([]rune(in.Change)) > 300 {
		return fault.Invalid("", "The change must be at most 300 characters.")
	}
	id, err := h.svc.NewCheck(c.Actor(), domain.Check{ArtworkID: v.Artwork.ID, Text: strings.TrimSpace(in.Text), Change: strings.TrimSpace(in.Change)})
	if err != nil {
		return err
	}
	d, err := h.svc.CheckDetail(id)
	if err != nil {
		return err
	}
	list := []apiFinding{}
	for _, f := range d.Findings {
		list = append(list, toAPI(f.Finding))
	}
	return c.JSON(http.StatusCreated, map[string]any{"artwork": v.Artwork.Code, "version": d.Check.No, "blocking": d.Blocks, "open": d.Open, "findings": list})
}
