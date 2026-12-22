package handlers

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	"zenvosoft.com/consumer-survey-app/internal/domain"
	"zenvosoft.com/consumer-survey-app/internal/platform/auth"
	"zenvosoft.com/consumer-survey-app/internal/platform/fault"
	"zenvosoft.com/consumer-survey-app/internal/platform/web"
)

var ways = []web.Option{{Value: "interview", Label: "Interviews"}, {Value: "public", Label: "Public page"}}

// readFilter reads the filter of the results. The group is "question.answer".
func readFilter(c *web.Ctx) (domain.Filter, *web.Form) {
	f := web.NewForm(nil)
	for _, k := range []string{"sample", "place", "way", "group", "status", "who"} {
		f.Values.Set(k, c.Query(k))
	}
	out := domain.Filter{Sample: f.Get("sample"), Place: f.Get("place"), Way: f.Get("way"), Status: f.Get("status"), Interviewer: f.Get("who")}
	if q, n, ok := strings.Cut(f.Get("group"), "."); ok {
		out.QuestionID, _ = strconv.ParseInt(q, 10, 64)
		out.N, _ = strconv.Atoi(n)
	}
	return out, f
}

func (h *handler) results(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	filter, f := readFilter(c)
	filter.Status, filter.Interviewer = "", ""
	r, err := h.svc.Results(id, filter)
	if err != nil {
		return err
	}
	var groups []web.Option
	for _, q := range r.Questions {
		if q.List() {
			for _, x := range q.Choices() {
				groups = append(groups, web.Option{Value: fmt.Sprintf("%d.%d", q.ID, x.N), Label: fmt.Sprintf("%d. %s", q.Pos, x.Label)})
			}
		}
	}
	var days []web.Point
	for _, d := range r.Days {
		days = append(days, web.Point{Label: d.Date.Format("2 Jan"), Value: float64(d.Count), Text: strconv.Itoa(d.Count)})
	}
	return c.Render("results", r.Survey.Title+": results", struct {
		F                     *web.Form
		R                     domain.Results
		Places, Samples, Ways []web.Option
		Groups                []web.Option
		Days                  []web.Point
		SmallBase             int
	}{f, r, options(r.Survey.Places), sampleOptions(c, r.Survey), ways, groups, days, domain.SmallBase})
}

// sampleOptions names the samples. Only researchers see what a code means, so
// that interviewers cannot influence anybody.
func sampleOptions(c *web.Ctx, x domain.Survey) (out []web.Option) {
	if !c.User.Can(auth.Supervisor) {
		return options(x.Codes())
	}
	for _, code := range x.Codes() {
		out = append(out, web.Option{Value: code, Label: x.SampleLabel(code)})
	}
	return out
}

func (h *handler) table(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, list, err := h.svc.Survey(id)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"row": c.Query("row"), "col": c.Query("col")})
	var opts []web.Option
	for _, q := range list {
		if len(q.Choices()) > 0 {
			opts = append(opts, web.Option{Value: web.IDString(q.ID), Label: fmt.Sprintf("%d. %s", q.Pos, q.Text)})
		}
	}
	row, _ := strconv.ParseInt(f.Get("row"), 10, 64)
	col, _ := strconv.ParseInt(f.Get("col"), 10, 64)
	t, err := h.svc.Table(id, row, col)
	if err != nil {
		return err
	}
	return c.Render("table", x.Title+": table", struct {
		F         *web.Form
		Survey    domain.Survey
		Questions []web.Option
		T         domain.Cross
		SmallBase int
	}{f, x, opts, t, domain.SmallBase})
}

var statuses = []web.Option{
	{Value: domain.Complete, Label: "Complete"}, {Value: domain.Screened, Label: "Not in the target group"},
	{Value: domain.Full, Label: "Quota full"}, {Value: "excluded", Label: "Taken out"}, {Value: domain.Erased, Label: "Erased"},
}

func statusText(r domain.Response) string {
	if r.Excluded {
		return "Taken out"
	}
	for _, o := range statuses {
		if o.Value == r.Status {
			return o.Label
		}
	}
	return r.Status
}

type responseRow struct {
	R     domain.Response
	State string
}

func (h *handler) responseList(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, _, err := h.svc.Survey(id)
	if err != nil {
		return err
	}
	filter, f := readFilter(c)
	list, err := h.svc.Responses(id, filter)
	if err != nil {
		return err
	}
	page, pager := web.Paginate(c, list, 50)
	rows := make([]responseRow, 0, len(page))
	for _, r := range page {
		rows = append(rows, responseRow{r, statusText(r)})
	}
	return c.Render("responses", x.Title+": answers", struct {
		F                             *web.Form
		Survey                        domain.Survey
		States, Places, Samples, Ways []web.Option
		Rows                          []responseRow
		Pager                         web.Pager
	}{f, x, statuses, options(x.Places), sampleOptions(c, x), ways, rows, pager})
}

func (h *handler) responseCSV(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, list, err := h.svc.Survey(id)
	if err != nil {
		return err
	}
	all, err := h.svc.Responses(id, domain.Filter{Status: domain.Complete})
	if err != nil {
		return err
	}
	head := []string{"response", "date", "way", "interviewer", "place", "sample", "seconds"}
	for _, q := range list {
		head = append(head, fmt.Sprintf("%d. %s", q.Pos, q.Text))
	}
	rows := make([][]string, 0, len(all))
	for _, r := range all {
		row := []string{fmt.Sprint(r.ID), web.FormatDateTime(r.CreatedAt), r.Way(), r.Interviewer, r.Place, x.SampleLabel(r.Sample), fmt.Sprint(r.Seconds)}
		for _, q := range list {
			a, ok := r.Get(q.ID)
			switch {
			case !ok:
				row = append(row, "")
			case q.Scale():
				row = append(row, fmt.Sprint(a.N[0]))
			default:
				row = append(row, domain.AnswerText(q, a, web.FormatFloat))
			}
		}
		rows = append(rows, row)
	}
	return c.CSV(fmt.Sprintf("survey-%d.csv", id), head, rows)
}

func (h *handler) responseShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.Response(id)
	if err != nil {
		return err
	}
	return c.Render("response", fmt.Sprintf("Response %d", id), struct {
		domain.ResponseView
		State string
		Rows  []answerRow
	}{v, statusText(v.Response), answerRows(v)})
}

func (h *handler) responseExclude(c *web.Ctx) error {
	f := c.Form()
	why := f.Text("why", "Reason", 300, false)
	if !f.OK() {
		return formFault(f)
	}
	return act(c, "Saved.", func(id int64) (string, error) {
		return fmt.Sprintf("/responses/%d", id), h.svc.Exclude(c.Actor(), id, why)
	})
}

func (h *handler) responseErase(c *web.Ctx) error {
	return act(c, "The answers and the contact were erased.", func(id int64) (string, error) {
		return fmt.Sprintf("/responses/%d", id), h.svc.Erase(c.Actor(), id)
	})
}

type apiSurvey struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Product  string `json:"product"`
	State    string `json:"state"`
	Goal     int    `json:"goal"`
	Complete int    `json:"complete"`
}

func (h *handler) apiSurveys(c *web.Ctx) error {
	list, err := h.svc.Surveys(c.Query("q"), c.Query("state"))
	if err != nil {
		return err
	}
	out := make([]apiSurvey, 0, len(list))
	for _, r := range list {
		out = append(out, apiSurvey{r.Survey.ID, r.Survey.Title, r.Survey.Product, strings.ToLower(r.Survey.StateText()), r.Survey.Goal, r.Complete})
	}
	return c.JSON(http.StatusOK, out)
}

type apiChoice struct {
	N     int     `json:"n"`
	Label string  `json:"label"`
	Count int     `json:"count"`
	Share float64 `json:"share_percent"`
}

type apiQuestion struct {
	ID       int64       `json:"id"`
	Position int         `json:"position"`
	Text     string      `json:"text"`
	Type     string      `json:"type"`
	Required bool        `json:"required"`
	OnlyIf   int64       `json:"only_if_question,omitempty"`
	OnlyIs   []int       `json:"only_if_answer,omitempty"`
	Base     int         `json:"base"`
	Mean     *float64    `json:"mean,omitempty"`
	NPS      *float64    `json:"nps,omitempty"`
	Answers  []apiChoice `json:"answers,omitempty"`
}

func round(v float64, places int) float64 {
	p := math.Pow10(places)
	return math.Round(v*p)/p + 0
}

func (h *handler) apiQuestions(id int64, filter domain.Filter) (domain.Results, []apiQuestion, error) {
	r, err := h.svc.Results(id, filter)
	out := make([]apiQuestion, 0, len(r.Stats))
	for _, s := range r.Stats {
		q := apiQuestion{ID: s.Question.ID, Position: s.Question.Pos, Text: s.Question.Text, Type: s.Question.Kind, Required: s.Question.Required, OnlyIf: s.Question.IfID, OnlyIs: s.Question.IfIs, Base: s.Base}
		if s.Base > 0 && (s.Question.Scale() || s.Question.Kind == domain.Number) {
			m := round(s.Mean, 3)
			q.Mean = &m
		}
		if s.Base > 0 && s.Question.Kind == domain.NPS {
			m := round(s.Score, 1)
			q.NPS = &m
		}
		for _, x := range s.Counts {
			q.Answers = append(q.Answers, apiChoice{x.N, x.Label, x.Count, round(x.Share, 1)})
		}
		out = append(out, q)
	}
	return r, out, err
}

func (h *handler) apiSurvey(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, list, err := h.svc.Survey(id)
	if err != nil {
		return err
	}
	type choice struct {
		N     int    `json:"n"`
		Label string `json:"label"`
	}
	type question struct {
		ID       int64    `json:"id"`
		Position int      `json:"position"`
		Text     string   `json:"text"`
		Type     string   `json:"type"`
		Required bool     `json:"required"`
		OnlyIf   int64    `json:"only_if_question,omitempty"`
		OnlyIs   []int    `json:"only_if_answer,omitempty"`
		Answers  []choice `json:"answers,omitempty"`
	}
	qs := make([]question, 0, len(list))
	for _, q := range list {
		o := question{ID: q.ID, Position: q.Pos, Text: q.Text, Type: q.Kind, Required: q.Required, OnlyIf: q.IfID, OnlyIs: q.IfIs}
		for _, x := range q.Choices() {
			o.Answers = append(o.Answers, choice(x))
		}
		qs = append(qs, o)
	}
	return c.JSON(http.StatusOK, map[string]any{"id": id, "title": x.Title, "product": x.Product, "state": strings.ToLower(x.StateText()), "places": x.Places, "samples": x.Codes(), "questions": qs})
}

func (h *handler) apiResults(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	filter, _ := readFilter(c)
	filter.Status, filter.Interviewer = "", ""
	r, qs, err := h.apiQuestions(id, filter)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, map[string]any{"id": id, "title": r.Survey.Title, "responses": r.Total, "not_in_group": r.Screened, "quota_full": r.Full, "taken_out": r.Excluded, "questions": qs})
}

// apiRespond stores a response from another device. The answers have the id
// of the question as key, and a number, a list of numbers or a text as value.
func (h *handler) apiRespond(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	var in struct {
		Ref     string         `json:"ref"`
		Place   string         `json:"place"`
		Sample  string         `json:"sample"`
		Seconds int            `json:"seconds"`
		Answers map[string]any `json:"answers"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if in.Ref == "" || len(in.Ref) > 80 {
		return fault.Invalid("ref", "ref is required, with 80 characters at most. Send the same ref again after a lost connection.")
	}
	_, list, err := h.svc.Survey(id)
	if err != nil {
		return err
	}
	answers := map[int64]domain.Answer{}
	for _, q := range list {
		v, ok := in.Answers[web.IDString(q.ID)]
		if !ok || v == nil {
			continue
		}
		delete(in.Answers, web.IDString(q.ID))
		a := domain.Answer{Q: q.ID}
		many, isList := v.([]any)
		if !isList {
			many = []any{v}
		}
		for _, x := range many {
			switch x := x.(type) {
			case string:
				if q.Kind != domain.Text {
					return fault.Invalid("answers", "Question %d needs a number.", q.ID)
				}
				a.T = strings.TrimSpace(x)
			case float64:
				if q.Kind == domain.Text {
					return fault.Invalid("answers", "Question %d needs a text.", q.ID)
				}
				if a.V = x; q.Kind != domain.Number {
					if x != math.Trunc(x) || math.Abs(x) > 1000 {
						return fault.Invalid("answers", "Question %d: %v is not an answer number.", q.ID, x)
					}
					a.N = append(a.N, int(x))
				}
			default:
				return fault.Invalid("answers", "Question %d: send a number, a list of numbers or a text.", q.ID)
			}
		}
		answers[q.ID] = a
	}
	for k := range in.Answers {
		return fault.Invalid("answers", "This survey has no question with the id %s.", k)
	}
	checked, wrong := domain.CheckAnswers(list, answers)
	for _, q := range list {
		if m, bad := wrong[q.ID]; bad {
			return fault.Invalid("answers", "Question %d: %s", q.ID, m)
		}
	}
	r, known, err := h.svc.Submit(id, domain.Reply{Interviewer: c.Actor(), Place: strings.TrimSpace(in.Place), Sample: strings.TrimSpace(in.Sample), Ref: in.Ref, Seconds: in.Seconds, Answers: checked})
	if err != nil {
		return err
	}
	status := http.StatusCreated
	if known {
		status = http.StatusOK
	}
	return c.JSON(status, map[string]any{"response": r.ID, "result": r.Status, "code": r.Code})
}
