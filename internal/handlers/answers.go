package handlers

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"zenvosoft.com/consumer-survey-app/internal/domain"
	"zenvosoft.com/consumer-survey-app/internal/platform/auth"
	"zenvosoft.com/consumer-survey-app/internal/platform/fault"
	"zenvosoft.com/consumer-survey-app/internal/platform/web"
)

// item is one question on the page of a participant or interviewer.
type item struct {
	Q       domain.Question
	Name    string
	Choices []mark
	Value   string
	Error   string
	If      string // text for people without JavaScript
	IfName  string
	IfIs    string
}

type mark struct {
	N     int
	Label string
	On    bool
}

type askPage struct {
	Survey  domain.Survey
	Items   []item
	F       *web.Form
	Mode    string // public, interview or preview
	Places  []web.Option
	Samples []web.Option
}

func field(id int64) string { return fmt.Sprintf("q%d", id) }

// given reads the answers from a posted form.
func given(f *web.Form, list []domain.Question) (out map[int64]domain.Answer, wrong map[int64]string) {
	out, wrong = map[int64]domain.Answer{}, map[int64]string{}
	for _, q := range list {
		values, a := f.Values[field(q.ID)], domain.Answer{Q: q.ID}
		text := f.Get(field(q.ID))
		if text == "" {
			continue
		}
		switch q.Kind {
		case domain.Text:
			a.T = text
		case domain.Number:
			v, err := strconv.ParseFloat(strings.ReplaceAll(text, ",", "."), 64)
			if err != nil {
				wrong[q.ID] = "Please enter a number."
				continue
			}
			a.V = v
		default:
			for _, x := range values {
				n, err := strconv.Atoi(x)
				if err != nil {
					n = -1
				}
				a.N = append(a.N, n)
			}
		}
		out[q.ID] = a
	}
	return out, wrong
}

func (h *handler) askPage(x domain.Survey, list []domain.Question, f *web.Form, wrong map[int64]string, mode string) (askPage, error) {
	d := askPage{Survey: x, F: f, Mode: mode, Places: options(x.Places), Samples: options(x.Codes())}
	for _, q := range list {
		it := item{Q: q, Name: field(q.ID), Value: f.Get(field(q.ID)), Error: wrong[q.ID], If: conditionText(q, list)}
		if q.IfID != 0 {
			it.IfName, it.IfIs = field(q.IfID), strings.Trim(fmt.Sprint(q.IfIs), "[]")
		}
		for _, c := range q.Choices() {
			it.Choices = append(it.Choices, mark{c.N, c.Label, slices.Contains(f.Values[it.Name], strconv.Itoa(c.N))})
		}
		d.Items = append(d.Items, it)
	}
	if f.Get("started") == "" {
		f.Values.Set("started", strconv.FormatInt(time.Now().Unix(), 10))
		if mode == "interview" {
			f.Values.Set("ref", fmt.Sprintf("web-%d", time.Now().UnixNano()))
		}
	}
	if f.Get("sample") == "" && mode == "interview" {
		next, err := h.svc.NextSample(x)
		if err != nil {
			return d, err
		}
		f.Values.Set("sample", next)
	}
	return d, nil
}

func (h *handler) preview(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, list, err := h.svc.Survey(id)
	if err != nil {
		return err
	}
	d, err := h.askPage(x, list, web.NewForm(nil), nil, "preview")
	if err != nil {
		return err
	}
	return c.Render("ask", x.Title, d)
}

// save checks a filled questionnaire and stores it.
func (h *handler) save(x domain.Survey, list []domain.Question, f *web.Form, interviewer string) (domain.Response, map[int64]string, error) {
	answers, bad := given(f, list)
	checked, wrong := domain.CheckAnswers(list, answers)
	for id, m := range bad {
		wrong[id] = m
	}
	in := domain.Reply{
		Interviewer: interviewer, Answers: checked, Contact: x.Contact && f.Bool("contact"),
		Place: f.Text("place", "Place", 100, interviewer != "" && len(x.Places) > 0), Sample: f.Text("sample", "Code on the sample", 40, len(x.Samples) > 0),
	}
	if interviewer != "" {
		in.Ref = f.Text("ref", "Reference", 80, false)
	}
	if in.Contact {
		in.Name, in.Email = f.Text("name", "Name", 100, true), f.Text("email", "Email", 200, true)
	}
	in.Seconds = int(f.Int("seconds", "Seconds", 0, 1<<40, false))
	if start, err := strconv.ParseInt(f.Get("started"), 10, 64); err == nil && in.Seconds == 0 {
		in.Seconds = int(time.Now().Unix() - start)
	}
	if len(wrong) > 0 {
		f.Fail("", "Some answers are missing. They are marked below.")
	}
	if !f.OK() {
		return domain.Response{}, wrong, nil
	}
	r, _, err := h.svc.Submit(x.ID, in)
	if err != nil && f.Absorb(err) {
		err = nil
	}
	return r, wrong, err
}

func (h *handler) interviewForm(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, list, err := h.svc.Survey(id)
	if err != nil {
		return err
	}
	if !x.Running() {
		return fault.Invalid("", "This survey does not accept answers now.")
	}
	d, err := h.askPage(x, list, web.NewForm(map[string]string{"place": c.Query("place")}), nil, "interview")
	if err != nil {
		return err
	}
	return c.Render("ask", x.Title, d)
}

func (h *handler) interview(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, list, err := h.svc.Survey(id)
	if err != nil {
		return err
	}
	f := c.Form()
	r, wrong, err := h.save(x, list, f, c.Actor())
	if err != nil {
		return err
	}
	if r.ID != 0 {
		return c.Redirect(fmt.Sprintf("/interviews/%d", r.ID), "ok", "Interview saved.")
	}
	d, err := h.askPage(x, list, f, wrong, "interview")
	if err != nil {
		return err
	}
	return c.RenderInvalid("ask", x.Title, d)
}

func (h *handler) interviewList(c *web.Ctx) error {
	list, err := h.svc.Today(c.Actor())
	if err != nil {
		return err
	}
	type row struct {
		domain.Mine
		State string
	}
	page, pager := web.Paginate(c, list, 25)
	rows := make([]row, 0, len(page))
	for _, m := range page {
		rows = append(rows, row{m, statusText(m.Response)})
	}
	return c.Render("interviews", "My interviews", struct {
		Count int
		Rows  []row
		Pager web.Pager
	}{len(list), rows, pager})
}

func (h *handler) interviewDone(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.Response(id)
	if err != nil {
		return err
	}
	if v.Response.Interviewer != c.Actor() && !c.User.Can(auth.Supervisor) {
		return fault.Denied("This is the interview of another person.")
	}
	return c.Render("interview_done", "Interview saved", v)
}

func (h *handler) open(c *web.Ctx) (domain.Survey, []domain.Question, error) {
	x, list, err := h.svc.SurveyByToken(c.R.PathValue("token"))
	if err != nil {
		if e := h.wrong(c); e != nil {
			return x, nil, e
		}
	}
	return x, list, err
}

// again reports whether this device has already answered.
func again(c *web.Ctx, x domain.Survey) bool {
	_, err := c.R.Cookie(cookieName(x.ID))
	return x.OneDevice && err == nil
}

func (h *handler) publicForm(c *web.Ctx) error {
	x, list, err := h.open(c)
	if err != nil {
		return err
	}
	if !x.Running() || again(c, x) {
		return c.Render("public_end", x.Title, struct {
			Survey domain.Survey
			Again  bool
		}{x, x.Running()})
	}
	d, err := h.askPage(x, list, web.NewForm(nil), nil, "public")
	if err != nil {
		return err
	}
	return c.Render("ask", x.Title, d)
}

func (h *handler) publicSave(c *web.Ctx) error {
	x, list, err := h.open(c)
	if err != nil {
		return err
	}
	if again(c, x) {
		return fault.Denied("Your answers from this device are already here. Thank you.")
	}
	// Reading and checking costs little, storing costs space: the first limit
	// is wide and counts every try, the second counts what would be stored.
	who := fmt.Sprintf("%d %s", x.ID, address(c))
	if !h.limit.allow("try "+who, x.PerHour*5) {
		return fault.Denied("Too many answers come from your internet connection. Please try again in an hour.")
	}
	f := c.Form()
	answers, bad := given(f, list)
	if _, wrong := domain.CheckAnswers(list, answers); len(wrong)+len(bad) == 0 && !h.limit.allow("save "+who, x.PerHour) {
		return fault.Denied("Too many answers come from your internet connection. Please try again in an hour.")
	}
	r, wrong, err := h.save(x, list, f, "")
	if err != nil {
		return err
	}
	if r.ID == 0 {
		d, err := h.askPage(x, list, f, wrong, "public")
		if err != nil {
			return err
		}
		return c.RenderInvalid("ask", x.Title, d)
	}
	if x.OneDevice {
		setCookie(c, x.ID)
	}
	if r.Status != domain.Complete {
		return c.Render("public_out", x.Title, x)
	}
	return c.Redirect("/r/"+r.Code, "ok", "Your answers are saved.")
}

func (h *handler) codeForm(c *web.Ctx) error {
	f := web.NewForm(map[string]string{"code": c.Query("code")})
	if !c.R.URL.Query().Has("code") {
		return c.Render("code", "Your answers", f)
	}
	code := strings.ReplaceAll(f.Text("code", "Code", 60, true), " ", "")
	if f.OK() {
		if err := h.wrongCode(c, code); err != nil {
			if !f.Absorb(err) {
				return err
			}
		} else {
			return c.Redirect("/r/"+code, "ok", "Here are your answers.")
		}
	}
	return c.RenderInvalid("code", "Your answers", f)
}

func (h *handler) wrongCode(c *web.Ctx, code string) error {
	if _, _, _, err := h.svc.ByCode(code); err != nil {
		if e := h.wrong(c); e != nil {
			return e
		}
		return fault.Invalid("code", "No answers belong to this code. Maybe they were already erased.")
	}
	return nil
}

func (h *handler) codePage(c *web.Ctx) error {
	code := c.R.PathValue("code")
	if err := h.wrongCode(c, code); err != nil {
		if _, ok := fault.As(err); ok {
			return fault.Denied("No answers belong to this code. Maybe they were already erased.")
		}
		return err
	}
	r, x, contact, err := h.svc.ByCode(code)
	if err != nil {
		return err
	}
	v, err := h.svc.Response(r.ID)
	if err != nil {
		return err
	}
	return c.Render("mine", "Your answers", struct {
		Survey  domain.Survey
		Code    string
		Contact bool
		Rows    []answerRow
	}{x, code, contact, answerRows(v)})
}

func (h *handler) codeErase(c *web.Ctx) error {
	code := c.R.PathValue("code")
	if err := h.wrongCode(c, code); err != nil {
		return err
	}
	if err := h.svc.EraseByCode(code); err != nil {
		return err
	}
	return c.Redirect("/r", "ok", "Your answers were erased.")
}

type answerRow struct {
	Q     domain.Question
	Given bool
	Text  string
}

func answerRows(v domain.ResponseView) (out []answerRow) {
	for _, l := range v.Lines {
		out = append(out, answerRow{l.Question, l.Given, domain.AnswerText(l.Question, l.Answer, web.FormatFloat)})
	}
	return out
}
