// Package handlers connects HTTP routes to the survey service.
package handlers

import (
	"fmt"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"zenvosoft.com/consumer-survey-app/internal/domain"
	"zenvosoft.com/consumer-survey-app/internal/platform/auth"
	"zenvosoft.com/consumer-survey-app/internal/platform/fault"
	"zenvosoft.com/consumer-survey-app/internal/platform/web"
)

type handler struct {
	svc   *domain.Service
	limit *limiter
}

// Register adds every route of the application.
func Register(app *web.App, svc *domain.Service) {
	h := &handler{svc: svc, limit: &limiter{seen: map[string]*window{}}}

	app.Page("GET /dashboard", auth.Viewer, h.dashboard)
	app.Page("GET /surveys", auth.Viewer, h.surveyList)
	app.Page("GET /surveys/new", auth.Supervisor, h.surveyNew)
	app.Page("POST /surveys/new", auth.Supervisor, h.surveySave)
	app.Page("GET /surveys/{id}", auth.Viewer, h.surveyShow)
	app.Page("GET /surveys/{id}/edit", auth.Supervisor, h.surveyEdit)
	app.Page("POST /surveys/{id}/edit", auth.Supervisor, h.surveySave)
	app.Page("POST /surveys/{id}/open", auth.Supervisor, h.surveyOpen)
	app.Page("POST /surveys/{id}/close", auth.Supervisor, h.surveyClose)
	app.Page("POST /surveys/{id}/copy", auth.Supervisor, h.surveyCopy)
	app.Page("POST /surveys/{id}/erase", auth.Supervisor, h.surveyErase)
	app.Page("GET /surveys/{id}/questions/new", auth.Supervisor, h.questionNew)
	app.Page("POST /surveys/{id}/questions/new", auth.Supervisor, h.questionSave)
	app.Page("GET /questions/{id}/edit", auth.Supervisor, h.questionEdit)
	app.Page("POST /questions/{id}/edit", auth.Supervisor, h.questionSave)
	app.Page("POST /questions/{id}/up", auth.Supervisor, h.questionUp)
	app.Page("POST /questions/{id}/down", auth.Supervisor, h.questionDown)
	app.Page("POST /questions/{id}/delete", auth.Supervisor, h.questionDelete)
	app.Page("GET /surveys/{id}/preview", auth.Viewer, h.preview)

	app.Page("GET /surveys/{id}/interview", auth.Operator, h.interviewForm)
	app.Page("POST /surveys/{id}/interview", auth.Operator, h.interview)
	app.Page("GET /interviews", auth.Operator, h.interviewList)
	app.Page("GET /interviews/{id}", auth.Operator, h.interviewDone)

	app.Page("GET /surveys/{id}/results", auth.Viewer, h.results)
	app.Page("GET /surveys/{id}/table", auth.Viewer, h.table)
	app.Page("GET /surveys/{id}/responses", auth.Supervisor, h.responseList)
	app.Page("GET /surveys/{id}/responses.csv", auth.Supervisor, h.responseCSV)
	app.Page("GET /responses/{id}", auth.Supervisor, h.responseShow)
	app.Page("POST /responses/{id}/exclude", auth.Supervisor, h.responseExclude)
	app.Page("POST /responses/{id}/erase", auth.Supervisor, h.responseErase)
	app.Page("GET /interviewers", auth.Supervisor, h.workers)
	app.Page("GET /contacts", auth.Supervisor, h.contactList)
	app.Page("GET /contacts.csv", auth.Supervisor, h.contactCSV)
	app.Page("POST /contacts/{id}/erase", auth.Supervisor, h.contactErase)

	// Pages for participants, without sign-in.
	app.Public("GET /p/{token}", h.publicForm)
	app.Public("POST /p/{token}", h.publicSave)
	app.Public("GET /r", h.codeForm)
	app.Public("GET /r/{code}", h.codePage)
	app.Public("POST /r/{code}/erase", h.codeErase)

	app.API("GET /api/v1/surveys", auth.Viewer, h.apiSurveys)
	app.API("GET /api/v1/surveys/{id}", auth.Viewer, h.apiSurvey)
	app.API("GET /api/v1/surveys/{id}/results", auth.Viewer, h.apiResults)
	app.API("POST /api/v1/surveys/{id}/responses", auth.Operator, h.apiRespond)
}

// limiter counts events per address. It lives in memory only, so no address
// is ever written to the disk.
type limiter struct {
	mu   sync.Mutex
	seen map[string]*window
}

type window struct {
	start time.Time
	n     int
}

// allow counts an event and reports whether it is within the limit per hour.
func (l *limiter) allow(key string, limit int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.seen) > 10000 {
		for k, w := range l.seen {
			if now.Sub(w.start) > time.Hour {
				delete(l.seen, k)
			}
		}
	}
	w := l.seen[key]
	if w == nil || now.Sub(w.start) > time.Hour {
		w = &window{start: now}
		l.seen[key] = w
	}
	w.n++
	return w.n <= limit
}

func address(c *web.Ctx) string {
	host, _, err := net.SplitHostPort(c.R.RemoteAddr)
	if err != nil {
		return c.R.RemoteAddr
	}
	return host
}

// wrong counts a wrong address or code, so that nobody can try them all.
func (h *handler) wrong(c *web.Ctx) error {
	if !h.limit.allow("wrong "+address(c), 30) {
		return fault.Denied("Too many wrong tries. Please try again in an hour.")
	}
	return nil
}

func formFault(f *web.Form) error {
	msgs := make([]string, 0, len(f.Errors))
	for _, m := range f.Errors {
		msgs = append(msgs, m)
	}
	sort.Strings(msgs)
	return fault.Invalid("", "%s", strings.Join(msgs, " "))
}

func options(list []string) []web.Option {
	out := make([]web.Option, 0, len(list))
	for _, x := range list {
		out = append(out, web.Option{Value: x, Label: x})
	}
	return out
}

func surveyPath(id int64) string { return fmt.Sprintf("/surveys/%d", id) }

// act runs an action of a small form and goes to the page that do returns.
func act(c *web.Ctx, message string, do func(id int64) (string, error)) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	to, err := do(id)
	if err != nil {
		return err
	}
	return c.Redirect(to, "ok", message)
}

func (h *handler) dashboard(c *web.Ctx) error {
	list, err := h.svc.Surveys("", domain.Open)
	if err != nil {
		return err
	}
	var d struct {
		Open       []domain.SurveyRow
		Today, All int
		Look       []domain.Worker
	}
	for _, r := range list {
		if r.Survey.Running() {
			d.Open = append(d.Open, r)
			d.Today += r.Today
			d.All += r.Complete
		}
	}
	if c.User.Can(auth.Supervisor) {
		workers, err := h.svc.Workers(0)
		if err != nil {
			return err
		}
		for _, w := range workers {
			if w.Look && w.Survey.Status == domain.Open {
				d.Look = append(d.Look, w)
			}
		}
	}
	return c.Render("dashboard", "Dashboard", d)
}

func (h *handler) workers(c *web.Ctx) error {
	list, err := h.svc.Workers(0)
	if err != nil {
		return err
	}
	rows, pager := web.Paginate(c, list, 50)
	return c.Render("interviewers", "Interviewers", struct {
		Rows  []domain.Worker
		Pager web.Pager
	}{rows, pager})
}

func (h *handler) contactList(c *web.Ctx) error {
	list, err := h.svc.Contacts(c.Query("q"))
	if err != nil {
		return err
	}
	rows, pager := web.Paginate(c, list, 25)
	return c.Render("contacts", "Contacts", struct {
		Q     string
		Rows  []domain.ContactRow
		Pager web.Pager
	}{c.Query("q"), rows, pager})
}

func (h *handler) contactCSV(c *web.Ctx) error {
	list, err := h.svc.Contacts("")
	if err != nil {
		return err
	}
	if err := h.svc.ContactsLeft(c.Actor(), len(list)); err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, r := range list {
		rows = append(rows, []string{r.Survey.Title, r.Contact.Name, r.Contact.Email, r.Contact.Purpose, web.FormatDate(r.Contact.CreatedAt), web.FormatDate(r.Contact.EraseAt)})
	}
	return c.CSV("contacts.csv", []string{"survey", "name", "email", "agreed to", "date", "erase on"}, rows)
}

func (h *handler) contactErase(c *web.Ctx) error {
	return act(c, "Contact erased.", func(id int64) (string, error) { return "/contacts", h.svc.EraseContact(c.Actor(), id) })
}

// setCookie remembers on the device that a survey was answered.
func setCookie(c *web.Ctx, surveyID int64) {
	http.SetCookie(c.W, &http.Cookie{
		Name: cookieName(surveyID), Value: "1", Path: "/p/", MaxAge: 180 * 24 * 3600,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: c.R.TLS != nil,
	})
}

func cookieName(surveyID int64) string { return fmt.Sprintf("answered_%d", surveyID) }
