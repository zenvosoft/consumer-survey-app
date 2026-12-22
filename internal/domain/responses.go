package domain

import (
	"context"
	"crypto/subtle"
	"fmt"
	"log/slog"
	"net/mail"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"zenvosoft.com/consumer-survey-app/internal/platform/fault"
	"zenvosoft.com/consumer-survey-app/internal/platform/store"
)

// Shown reports whether a question is asked after the given answers.
func Shown(q Question, list []Question, answers map[int64]Answer) bool {
	if q.IfID == 0 {
		return true
	}
	i := slices.IndexFunc(list, func(x Question) bool { return x.ID == q.IfID })
	if i < 0 || !Shown(list[i], list, answers) {
		return false
	}
	return slices.ContainsFunc(answers[q.IfID].N, func(n int) bool { return slices.Contains(q.IfIs, n) })
}

// CheckAnswers keeps the answers to questions that were asked, and returns a
// message for every question that is missing or wrong.
func CheckAnswers(list []Question, given map[int64]Answer) (out []Answer, wrong map[int64]string) {
	wrong = map[int64]string{}
	for _, q := range list {
		if !Shown(q, list, given) {
			continue
		}
		a, ok := given[q.ID]
		if !ok || (len(a.N) == 0 && a.T == "" && q.Kind != Number) {
			if q.Required {
				wrong[q.ID] = "Please answer this question."
			}
			continue
		}
		switch {
		case q.Kind == Text:
			if utf8.RuneCountInString(a.T) > 2000 {
				wrong[q.ID] = "Please write at most 2000 characters."
			}
			a = Answer{Q: q.ID, T: a.T}
		case q.Kind == Number:
			if a.V < -1e9 || a.V > 1e9 || a.V != a.V {
				wrong[q.ID] = "Please enter a smaller number."
			}
			a = Answer{Q: q.ID, V: a.V}
		default:
			for _, n := range a.N {
				if !slices.ContainsFunc(q.Choices(), func(c Choice) bool { return c.N == n }) {
					wrong[q.ID] = "Please choose an answer from the list."
				}
			}
			if q.Kind != Multi && len(a.N) != 1 {
				wrong[q.ID] = "Please choose one answer."
			}
			sort.Ints(a.N)
			a = Answer{Q: q.ID, N: slices.Compact(a.N)}
		}
		out = append(out, a)
	}
	return out, wrong
}

// Reply is a filled questionnaire on its way into the store.
type Reply struct {
	Interviewer string // empty on the public page
	Place       string
	Sample      string
	Ref         string
	Seconds     int
	Answers     []Answer // checked with CheckAnswers
	Contact     bool     // the person agreed to be contacted
	Name, Email string
}

// Submit stores a response. A person outside the target group, or in a group
// that is full, is only counted: the answers are not kept.
func (s *Service) Submit(surveyID int64, in Reply) (r Response, known bool, err error) {
	code, err := digits(20)
	if err != nil {
		return r, false, err
	}
	err = s.db.Update(func(tx *store.Tx) error {
		x, err := s.surveys.Get(tx, surveyID)
		if err != nil {
			return err
		}
		if in.Ref != "" {
			if old, ok := s.responses.First(tx, func(o Response) bool { return o.SurveyID == surveyID && o.Ref == in.Ref }); ok {
				r, known = old, true
				return nil
			}
		}
		if !x.Running() {
			return fault.Invalid("", "This survey does not accept answers now.")
		}
		if in.Interviewer == "" && !x.Public {
			return store.ErrNotFound
		}
		if in.Interviewer != "" && len(x.Places) > 0 && !slices.Contains(x.Places, in.Place) {
			return fault.Invalid("place", "Choose the place from the list.")
		}
		if codes := x.Codes(); len(codes) > 0 && !slices.Contains(codes, in.Sample) {
			return fault.Invalid("sample", "Choose the code on the sample.")
		}
		if in.Seconds < 0 || in.Seconds > 4*3600 {
			in.Seconds = 0
		}
		r = Response{SurveyID: surveyID, Status: Complete, Code: code, Ref: in.Ref, Interviewer: in.Interviewer, Place: in.Place, Sample: in.Sample, Seconds: in.Seconds, Answers: in.Answers}
		if r.Status, err = s.place(tx, x, r); err != nil {
			return err
		}
		if r.Status != Complete {
			r.Answers, r.Code = nil, ""
		}
		if err := s.responses.Insert(tx, &r); err != nil {
			return err
		}
		if in.Contact && x.Contact && r.Status == Complete {
			if a, err := mail.ParseAddress(in.Email); err != nil || a.Address != in.Email {
				return fault.Invalid("email", "Please enter a valid email address.")
			}
			c := Contact{SurveyID: surveyID, ResponseID: r.ID, Name: in.Name, Email: in.Email, Purpose: x.Purpose, EraseAt: time.Now().AddDate(0, 0, x.KeepDays).UTC()}
			if err := s.contacts.Insert(tx, &c); err != nil {
				return err
			}
		}
		actor := in.Interviewer
		if actor == "" {
			actor = "participant"
		}
		return s.log.Add(tx, actor, "answered", "response", r.ID, r.Status)
	})
	if err != nil {
		return Response{}, false, err // nothing was stored
	}
	return r, known, nil
}

// place decides whether a person belongs to the target group.
func (s *Service) place(tx *store.Tx, x Survey, r Response) (string, error) {
	list := s.questionsOf(tx, x.ID)
	for _, q := range list {
		a, ok := r.Get(q.ID)
		if q.Kind == Single && ok && len(a.N) == 1 && a.N[0] >= 1 && a.N[0] <= len(q.Options) && q.Options[a.N[0]-1].Out {
			return Screened, nil
		}
	}
	for _, q := range list {
		a, ok := r.Get(q.ID)
		if q.Kind != Single || !ok || len(a.N) != 1 || q.Options[a.N[0]-1].Quota == 0 {
			continue
		}
		if s.inGroup(tx, x.ID, q.ID, a.N[0]) >= q.Options[a.N[0]-1].Quota {
			return Full, nil
		}
	}
	return Complete, nil
}

// inGroup counts the valid responses with one answer.
func (s *Service) inGroup(tx *store.Tx, surveyID, questionID int64, n int) int {
	return s.responses.Count(tx, func(r Response) bool {
		if r.SurveyID != surveyID || !r.Counts() {
			return false
		}
		a, ok := r.Get(questionID)
		return ok && slices.Contains(a.N, n)
	})
}

// NextSample is the code that was used least, so that all samples are tested
// equally often. It is empty without samples.
func (s *Service) NextSample(x Survey) (code string, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		best := -1
		for _, c := range x.Codes() {
			n := s.responses.Count(tx, func(r Response) bool { return r.SurveyID == x.ID && r.Counts() && r.Sample == c })
			if best < 0 || n < best {
				best, code = n, c
			}
		}
		return nil
	})
	return code, err
}

// ByCode finds a response for the page of a participant.
func (s *Service) ByCode(code string) (r Response, x Survey, contact bool, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		var ok bool
		if r, ok = s.responses.First(tx, func(r Response) bool {
			return r.Code != "" && subtle.ConstantTimeCompare([]byte(r.Code), []byte(code)) == 1
		}); !ok {
			return store.ErrNotFound
		}
		_, contact = s.contacts.First(tx, func(c Contact) bool { return c.ResponseID == r.ID })
		x, err = s.surveys.Get(tx, r.SurveyID)
		return err
	})
	return r, x, contact, err
}

// eraseOne removes everything a person said. An empty record stays, so that
// the number of interviews remains correct.
func (s *Service) eraseOne(tx *store.Tx, actor string, r Response) error {
	for _, c := range s.contacts.List(tx, func(c Contact) bool { return c.ResponseID == r.ID }) {
		if err := s.contacts.Delete(tx, c.ID); err != nil {
			return err
		}
	}
	empty := Response{Meta: r.Meta, SurveyID: r.SurveyID, Status: Erased, Interviewer: r.Interviewer}
	if err := s.responses.Update(tx, &empty); err != nil {
		return err
	}
	return s.log.Add(tx, actor, "erased", "response", r.ID, "")
}

// EraseByCode erases the answers of the person who has the code.
func (s *Service) EraseByCode(code string) error {
	err := s.db.Update(func(tx *store.Tx) error {
		r, ok := s.responses.First(tx, func(r Response) bool { return r.Code != "" && r.Code == code })
		if !ok {
			return store.ErrNotFound
		}
		return s.eraseOne(tx, "participant", r)
	})
	if err != nil {
		return err
	}
	return s.db.Purge()
}

// Erase erases one response for a person who asked the team.
func (s *Service) Erase(actor string, id int64) error {
	err := s.db.Update(func(tx *store.Tx) error {
		r, err := s.responses.Get(tx, id)
		if err != nil {
			return err
		}
		if r.Status == Erased {
			return fault.Invalid("", "These answers were already erased.")
		}
		return s.eraseOne(tx, actor, r)
	})
	if err != nil {
		return err
	}
	return s.db.Purge()
}

// EraseContact deletes a contact and keeps the answers.
func (s *Service) EraseContact(actor string, id int64) error {
	err := s.db.Update(func(tx *store.Tx) error {
		c, err := s.contacts.Get(tx, id)
		if err != nil {
			return err
		}
		if err := s.contacts.Delete(tx, id); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "contact erased", "response", c.ResponseID, "")
	})
	if err != nil {
		return err
	}
	return s.db.Purge()
}

// EraseAnswers empties all responses of a closed survey.
func (s *Service) EraseAnswers(actor string, surveyID int64) (n int, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		x, err := s.surveys.Get(tx, surveyID)
		if err != nil {
			return err
		}
		if x.Status != Closed {
			return fault.Invalid("", "Close the survey first.")
		}
		for _, r := range s.responses.List(tx, func(r Response) bool { return r.SurveyID == surveyID && r.Status != Erased }) {
			if err := s.eraseOne(tx, actor, r); err != nil {
				return err
			}
			n++
		}
		return s.log.Add(tx, actor, "answers erased", "survey", surveyID, plural(n, "response"))
	})
	if err != nil {
		return 0, err
	}
	return n, s.db.Purge()
}

// EraseOldContacts deletes contacts whose time is over.
func (s *Service) EraseOldContacts(now time.Time) (n int, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		for _, c := range s.contacts.List(tx, func(c Contact) bool { return !c.EraseAt.After(now) }) {
			if err := s.contacts.Delete(tx, c.ID); err != nil {
				return err
			}
			n++
		}
		if n == 0 {
			return nil
		}
		return s.log.Add(tx, "system", "contacts erased", "survey", 0, plural(n, "contact")+" after the promised time")
	})
	if err != nil || n == 0 {
		return n, err
	}
	return n, s.db.Purge()
}

// KeepErasing erases old contacts at the start and then every hour.
func (s *Service) KeepErasing(log *slog.Logger) func(context.Context) error {
	return func(ctx context.Context) error {
		if _, err := s.EraseOldContacts(time.Now()); err != nil {
			return err
		}
		go func() {
			t := time.NewTicker(time.Hour)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case now := <-t.C:
					if _, err := s.EraseOldContacts(now); err != nil {
						log.Error("erase old contacts", "error", err)
					}
				}
			}
		}()
		return nil
	}
}

// Exclude takes a response out of the results, or puts it back.
func (s *Service) Exclude(actor string, id int64, why string) error {
	return s.db.Update(func(tx *store.Tx) error {
		r, err := s.responses.Get(tx, id)
		if err != nil {
			return err
		}
		if r.Status != Complete {
			return fault.Invalid("", "Only complete answers can be taken out.")
		}
		if !r.Excluded && why == "" {
			return fault.Invalid("why", "Write why these answers do not count.")
		}
		r.Excluded, r.Why = !r.Excluded, why
		if err := s.responses.Update(tx, &r); err != nil {
			return err
		}
		return s.log.Add(tx, actor, map[bool]string{true: "taken out", false: "put back"}[r.Excluded], "response", id, why)
	})
}

// ContactRow is a contact with its survey.
type ContactRow struct {
	Contact Contact
	Survey  Survey
}

// Contacts lists contacts, newest first.
func (s *Service) Contacts(q string) (out []ContactRow, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		for _, c := range s.contacts.List(tx, nil) {
			x, err := s.surveys.Get(tx, c.SurveyID)
			if err != nil {
				return err
			}
			if has(q, c.Name, c.Email, x.Title) {
				out = append(out, ContactRow{c, x})
			}
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Contact.ID > out[j].Contact.ID })
	return out, err
}

// ContactsLeft records that a list of contacts was downloaded.
func (s *Service) ContactsLeft(actor string, n int) error {
	return s.db.Update(func(tx *store.Tx) error {
		return s.log.Add(tx, actor, "exported contacts", "survey", 0, fmt.Sprintf("%d lines", n))
	})
}

// AnswerText writes an answer for people.
func AnswerText(q Question, a Answer, number func(float64) string) string {
	switch {
	case q.Kind == Text:
		return a.T
	case q.Kind == Number:
		return number(a.V)
	}
	words := make([]string, 0, len(a.N))
	for _, n := range a.N {
		if label := q.Label(n); q.Scale() && q.Kind != NPS {
			words = append(words, fmt.Sprintf("%d %s", n, label))
		} else {
			words = append(words, label)
		}
	}
	return strings.Join(words, "; ")
}
