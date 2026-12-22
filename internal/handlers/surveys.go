package handlers

import (
	"fmt"
	"slices"
	"strings"

	"zenvosoft.com/consumer-survey-app/internal/domain"
	"zenvosoft.com/consumer-survey-app/internal/platform/fault"
	"zenvosoft.com/consumer-survey-app/internal/platform/web"
)

var states = []web.Option{{Value: domain.Draft, Label: "Draft"}, {Value: domain.Open, Label: "Open"}, {Value: domain.Closed, Label: "Closed"}}

func (h *handler) surveyList(c *web.Ctx) error {
	list, err := h.svc.Surveys(c.Query("q"), c.Query("state"))
	if err != nil {
		return err
	}
	rows, pager := web.Paginate(c, list, 25)
	return c.Render("surveys", "Surveys", struct {
		F      *web.Form
		States []web.Option
		Rows   []domain.SurveyRow
		Pager  web.Pager
	}{web.NewForm(map[string]string{"q": c.Query("q"), "state": c.Query("state")}), states, rows, pager})
}

type surveyForm struct {
	F    *web.Form
	New  bool
	Free bool // everything can change, not only the goal
	Back string
}

func (h *handler) surveyNew(c *web.Ctx) error {
	f := web.NewForm(map[string]string{
		"goal": "100", "per_hour": "60", "keep_days": "90",
		"intro":  "We would like to know what you think. It takes about three minutes. Taking part is voluntary.",
		"thanks": "Thank you very much for your time.",
	})
	return c.Render("survey_form", "New survey", surveyForm{f, true, true, "/surveys"})
}

func (h *handler) surveyEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, _, err := h.svc.Survey(id)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{
		"title": x.Title, "product": x.Product, "intro": x.Intro, "thanks": x.Thanks,
		"goal": fmt.Sprint(x.Goal), "until": web.FormatDate(x.Until),
		"places": strings.Join(x.Places, "\n"), "samples": strings.Join(x.Samples, "\n"),
		"public": web.Checked(x.Public), "per_hour": fmt.Sprint(x.PerHour), "one_device": web.Checked(x.OneDevice),
		"owner": x.Owner, "contact": web.Checked(x.Contact), "purpose": x.Purpose, "keep_days": fmt.Sprint(x.KeepDays),
	})
	return c.Render("survey_form", "Edit survey", surveyForm{f, false, x.Status == domain.Draft, surveyPath(id)})
}

// lines splits a text box into its lines.
func lines(f *web.Form, name, label string, most, length int) (out []string) {
	text := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(f.Get(name))
	for _, x := range strings.Split(text, "\n") {
		if x = strings.TrimSpace(x); x != "" && !slices.Contains(out, x) {
			out = append(out, x)
			if len(x) > length {
				f.Fail(name, fmt.Sprintf("%s: a line can have %d characters at most.", label, length))
			}
		}
	}
	if len(out) > most {
		f.Fail(name, fmt.Sprintf("%s: enter %d lines at most.", label, most))
	}
	return out
}

func (h *handler) surveySave(c *web.Ctx) error {
	d, title := surveyForm{F: c.Form(), New: true, Free: true, Back: "/surveys"}, "New survey"
	var id int64
	if c.R.PathValue("id") != "" {
		var err error
		if id, err = c.PathID(); err != nil {
			return err
		}
		old, _, err := h.svc.Survey(id)
		if err != nil {
			return err
		}
		d.New, d.Free, d.Back, title = false, old.Status == domain.Draft, surveyPath(id), "Edit survey"
	}
	f := d.F
	x := domain.Survey{
		Goal: int(f.Int("goal", "Goal", 0, 1000000, false)), Until: f.Date("until", "Last day", false),
		Places: lines(f, "places", "Places", 200, 100),
	}
	x.ID = id
	if d.Free {
		x.Title, x.Product = f.Text("title", "Title", 120, true), f.Text("product", "Product", 120, true)
		x.Intro, x.Thanks = f.Text("intro", "Welcome text", 2000, true), f.Text("thanks", "Thank-you text", 1000, true)
		x.Samples = lines(f, "samples", "Samples", 12, 100)
		x.Public, x.OneDevice, x.Contact = f.Bool("public"), f.Bool("one_device"), f.Bool("contact")
		x.PerHour = int(f.Int("per_hour", "Answers per hour from one internet connection", 1, 10000, true))
		x.Owner, x.Purpose = f.Text("owner", "Responsible", 300, false), f.Text("purpose", "Purpose", 300, false)
		x.KeepDays = int(f.Int("keep_days", "Days to keep a contact", 1, 730, true))
	}
	if f.OK() {
		newID, err := h.svc.SaveSurvey(c.Actor(), x)
		if err == nil {
			return c.Redirect(surveyPath(newID), "ok", "Survey saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("survey_form", title, d)
}

// questionLine is a question with the text of its condition.
type questionLine struct {
	Q       domain.Question
	If      string
	Choices []domain.Choice
}

func conditionText(q domain.Question, list []domain.Question) string {
	i := slices.IndexFunc(list, func(x domain.Question) bool { return x.ID == q.IfID })
	if q.IfID == 0 || i < 0 {
		return ""
	}
	words := make([]string, 0, len(q.IfIs))
	for _, n := range q.IfIs {
		words = append(words, list[i].Label(n))
	}
	return fmt.Sprintf("Only if question %d is: %s", list[i].Pos, strings.Join(words, " or "))
}

func (h *handler) surveyShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, list, err := h.svc.Survey(id)
	if err != nil {
		return err
	}
	res, err := h.svc.Results(id, domain.Filter{})
	if err != nil {
		return err
	}
	var qs []questionLine
	for _, q := range list {
		qs = append(qs, questionLine{q, conditionText(q, list), q.Choices()})
	}
	scheme := "http"
	if c.R.TLS != nil {
		scheme = "https"
	}
	var quotas []domain.Stat
	for _, s := range res.Stats {
		if slices.ContainsFunc(s.Counts, func(x domain.Count) bool { return x.Quota > 0 }) {
			quotas = append(quotas, s)
		}
	}
	return c.Render("survey", x.Title, struct {
		Survey    domain.Survey
		Questions []questionLine
		R         domain.Results
		Quotas    []domain.Stat
		Link      string
	}{x, qs, res, quotas, scheme + "://" + c.R.Host + "/p/" + x.Token})
}

func (h *handler) surveyOpen(c *web.Ctx) error {
	return act(c, "The survey is open.", func(id int64) (string, error) {
		return surveyPath(id), h.svc.SetStatus(c.Actor(), id, domain.Open)
	})
}

func (h *handler) surveyClose(c *web.Ctx) error {
	return act(c, "The survey is closed.", func(id int64) (string, error) {
		return surveyPath(id), h.svc.SetStatus(c.Actor(), id, domain.Closed)
	})
}

func (h *handler) surveyCopy(c *web.Ctx) error {
	return act(c, "This is the copy. Change it and open it.", func(id int64) (string, error) {
		copyID, err := h.svc.CopySurvey(c.Actor(), id)
		return surveyPath(copyID), err
	})
}

func (h *handler) surveyErase(c *web.Ctx) error {
	if !c.Form().Bool("sure") {
		return fault.Invalid("", "Tick the box to erase all answers.")
	}
	return act(c, "All answers and contacts of this survey were erased.", func(id int64) (string, error) {
		_, err := h.svc.EraseAnswers(c.Actor(), id)
		return surveyPath(id), err
	})
}

type questionForm struct {
	F       *web.Form
	New     bool
	Survey  domain.Survey
	Kinds   []web.Option
	Earlier []web.Option
	List    []questionLine // the earlier questions with their answer numbers
}

func (h *handler) questionForm(f *web.Form, surveyID int64, q domain.Question) (questionForm, error) {
	x, list, err := h.svc.Survey(surveyID)
	d := questionForm{F: f, New: q.ID == 0, Survey: x}
	for _, k := range domain.Kinds {
		d.Kinds = append(d.Kinds, web.Option{Value: k.Key, Label: k.Label})
	}
	for _, o := range list {
		if len(o.Choices()) > 0 && (q.ID == 0 || o.Pos < q.Pos) {
			d.Earlier = append(d.Earlier, web.Option{Value: web.IDString(o.ID), Label: fmt.Sprintf("%d. %s", o.Pos, o.Text)})
			d.List = append(d.List, questionLine{Q: o, Choices: o.Choices()})
		}
	}
	return d, err
}

func (h *handler) questionNew(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	d, err := h.questionForm(web.NewForm(map[string]string{"required": "on"}), id, domain.Question{})
	if err != nil {
		return err
	}
	if d.Survey.Status != domain.Draft {
		return fault.Invalid("", "The questions are fixed, because people have already seen them. Copy the survey to change them.")
	}
	return c.Render("question_form", "New question", d)
}

func (h *handler) questionEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	q, err := h.svc.Question(id)
	if err != nil {
		return err
	}
	is := make([]string, 0, len(q.IfIs))
	for _, n := range q.IfIs {
		is = append(is, fmt.Sprint(n))
	}
	f := web.NewForm(map[string]string{
		"text": q.Text, "hint": q.Hint, "kind": q.Kind, "options": q.OptionLines(), "required": web.Checked(q.Required),
		"if_id": web.IDString(q.IfID), "if_is": strings.Join(is, ", "),
	})
	d, err := h.questionForm(f, q.SurveyID, q)
	if err != nil {
		return err
	}
	return c.Render("question_form", "Edit question", d)
}

func (h *handler) questionSave(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	q, surveyID, title := domain.Question{}, id, "New question"
	if strings.HasPrefix(c.R.URL.Path, "/questions/") {
		if q, err = h.svc.Question(id); err != nil {
			return err
		}
		surveyID, title = q.SurveyID, "Edit question"
	}
	f := c.Form()
	q.SurveyID = surveyID
	q.Text, q.Hint, q.Kind = f.Text("text", "Question", 500, true), f.Text("hint", "Hint", 300, false), f.Text("kind", "Type", 20, true)
	q.Required, q.IfID = f.Bool("required"), f.ID("if_id", "Condition", false)
	if q.Options, err = domain.ParseOptions(f.Get("options")); err != nil {
		f.Absorb(err)
	}
	if q.IfIs, err = domain.ParseNumbers(f.Get("if_is")); err != nil {
		f.Absorb(err)
	}
	if f.OK() {
		err := h.svc.SaveQuestion(c.Actor(), q)
		if err == nil {
			if f.Get("next") != "" {
				return c.Redirect(surveyPath(surveyID)+"/questions/new", "ok", "Question saved.")
			}
			return c.Redirect(surveyPath(surveyID), "ok", "Question saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d, err := h.questionForm(f, surveyID, q)
	if err != nil {
		return err
	}
	return c.RenderInvalid("question_form", title, d)
}

func (h *handler) questionUp(c *web.Ctx) error {
	return act(c, "Question moved.", func(id int64) (string, error) {
		to, err := h.svc.MoveQuestion(c.Actor(), id, true)
		return surveyPath(to), err
	})
}

func (h *handler) questionDown(c *web.Ctx) error {
	return act(c, "Question moved.", func(id int64) (string, error) {
		to, err := h.svc.MoveQuestion(c.Actor(), id, false)
		return surveyPath(to), err
	})
}

func (h *handler) questionDelete(c *web.Ctx) error {
	return act(c, "Question deleted.", func(id int64) (string, error) {
		to, err := h.svc.DeleteQuestion(c.Actor(), id)
		return surveyPath(to), err
	})
}
