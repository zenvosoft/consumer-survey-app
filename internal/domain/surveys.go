package domain

import (
	"crypto/rand"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"zenvosoft.com/consumer-survey-app/internal/platform/audit"
	"zenvosoft.com/consumer-survey-app/internal/platform/fault"
	"zenvosoft.com/consumer-survey-app/internal/platform/store"
)

// Service is the entry point to all operations.
type Service struct {
	db        *store.DB
	log       *audit.Log
	surveys   *store.Table[Survey, *Survey]
	questions *store.Table[Question, *Question]
	responses *store.Table[Response, *Response]
	contacts  *store.Table[Contact, *Contact]
}

// New registers the tables.
func New(db *store.DB, log *audit.Log) *Service {
	return &Service{
		db: db, log: log,
		surveys:   store.NewTable[Survey](db, "surveys"),
		questions: store.NewTable[Question](db, "questions"),
		responses: store.NewTable[Response](db, "responses"),
		contacts:  store.NewTable[Contact](db, "contacts"),
	}
}

// digits makes a random number with n digits. Bytes of 250 and more are
// skipped, so that every digit is equally likely.
func digits(n int) (string, error) {
	out, buf := make([]byte, 0, n), make([]byte, 64)
	for len(out) < n {
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		for _, b := range buf {
			if b < 250 && len(out) < n {
				out = append(out, '0'+b%10)
			}
		}
	}
	return string(out), nil
}

// SaveSurvey adds a survey when x.ID is zero and changes it otherwise. While
// it is open, only the goal, the last day and the places can change.
func (s *Service) SaveSurvey(actor string, x Survey) (int64, error) {
	if codes := x.Codes(); len(codes) > 0 {
		if len(codes) < 2 {
			return 0, fault.Invalid("samples", "Enter at least two samples, or none.")
		}
		for i, c := range codes {
			if slices.Index(codes, c) != i {
				return 0, fault.Invalid("samples", "The sample code %s is there twice.", c)
			}
		}
	}
	if x.Contact && x.Purpose == "" {
		return 0, fault.Invalid("purpose", "Write what you use the contact for. People agree to exactly this text.")
	}
	if (x.Public || x.Contact) && x.Owner == "" {
		return 0, fault.Invalid("owner", "Enter who is responsible for the data, with an address.")
	}
	token, err := digits(12)
	if err != nil {
		return 0, err
	}
	err = s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.surveys.First(tx, func(o Survey) bool { return o.ID != x.ID && same(o.Title, x.Title) }); dup {
			return fault.Invalid("title", "Another survey has this title.")
		}
		if x.ID == 0 {
			x.Status, x.By, x.Token = Draft, actor, token
			if err := s.surveys.Insert(tx, &x); err != nil {
				return err
			}
			return s.log.Add(tx, actor, "created", "survey", x.ID, x.Title)
		}
		old, err := s.surveys.Get(tx, x.ID)
		if err != nil {
			return err
		}
		if old.Status != Draft {
			old.Goal, old.Until, old.Places = x.Goal, x.Until, x.Places
			x = old
		}
		x.Meta, x.Status, x.By, x.Token = old.Meta, old.Status, old.By, old.Token
		if err := s.surveys.Update(tx, &x); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "changed", "survey", x.ID, x.Title)
	})
	return x.ID, err
}

func (s *Service) questionsOf(tx *store.Tx, surveyID int64) []Question {
	list := s.questions.List(tx, func(q Question) bool { return q.SurveyID == surveyID })
	sort.SliceStable(list, func(i, j int) bool { return list[i].Pos < list[j].Pos })
	return list
}

func (s *Service) draft(tx *store.Tx, id int64) (Survey, error) {
	x, err := s.surveys.Get(tx, id)
	if err == nil && x.Status != Draft {
		err = fault.Invalid("", "The questions are fixed, because people have already seen them. Copy the survey to change them.")
	}
	return x, err
}

// ParseOptions reads one option per line. After a bar stands the number of
// answers wanted, or the word out for people who do not belong to the group.
func ParseOptions(text string) (out []Option, err error) {
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		o := Option{Text: line}
		if left, right, ok := strings.Cut(line, "|"); ok {
			o.Text, right = strings.TrimSpace(left), strings.TrimSpace(right)
			if o.Out = same(right, "out"); !o.Out {
				if o.Quota, err = strconv.Atoi(right); err != nil || o.Quota < 1 {
					return nil, fault.Invalid("options", "%q: write a number or the word out after the bar.", line)
				}
			}
		}
		if o.Text == "" || len(o.Text) > 200 {
			return nil, fault.Invalid("options", "Every option needs a text of at most 200 characters.")
		}
		if slices.ContainsFunc(out, func(x Option) bool { return same(x.Text, o.Text) }) {
			return nil, fault.Invalid("options", "The option %q is there twice.", o.Text)
		}
		out = append(out, o)
	}
	return out, nil
}

// ParseNumbers reads answer numbers such as "1, 3".
func ParseNumbers(text string) (out []int, err error) {
	for _, w := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		n, err := strconv.Atoi(w)
		if err != nil {
			return nil, fault.Invalid("if_is", "Write the numbers of the answers, for example 1, 3.")
		}
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out, nil
}

// SaveQuestion adds or changes a question of a draft.
func (s *Service) SaveQuestion(actor string, q Question) error {
	if !slices.ContainsFunc(Kinds, func(k Kind) bool { return k.Key == q.Kind }) {
		return fault.Invalid("kind", "Choose a type from the list.")
	}
	if !q.List() {
		q.Options = nil
	} else if len(q.Options) < 2 || len(q.Options) > 40 {
		return fault.Invalid("options", "Enter between 2 and 40 options, one per line.")
	}
	limited := slices.ContainsFunc(q.Options, func(o Option) bool { return o.Quota > 0 || o.Out })
	if limited && q.Kind != Single {
		return fault.Invalid("options", "Quotas and out only work with one answer from a list.")
	}
	if limited {
		q.Required = true
	}
	return s.db.Update(func(tx *store.Tx) error {
		if q.ID != 0 {
			old, err := s.questions.Get(tx, q.ID)
			if err != nil {
				return err
			}
			q.Meta, q.SurveyID, q.Pos = old.Meta, old.SurveyID, old.Pos
		}
		if _, err := s.draft(tx, q.SurveyID); err != nil {
			return err
		}
		list := s.questionsOf(tx, q.SurveyID)
		if q.ID == 0 {
			if len(list) >= 60 {
				return fault.Invalid("", "A survey can have 60 questions at most. Nobody answers more.")
			}
			q.Pos = 1
			if n := len(list); n > 0 {
				q.Pos = list[n-1].Pos + 1
			}
		}
		if q.IfID == 0 {
			q.IfIs = nil
		} else if err := condition(q, list); err != nil {
			return err
		}
		for _, x := range list { // questions that depend on this one must stay valid
			if q.ID != 0 && x.IfID == q.ID {
				for _, n := range x.IfIs {
					if !slices.ContainsFunc(q.Choices(), func(c Choice) bool { return c.N == n }) {
						return fault.Invalid("options", "Question %d is asked only after answer %d of this question. Change it first.", x.Pos, n)
					}
				}
			}
		}
		if q.ID == 0 {
			if err := s.questions.Insert(tx, &q); err != nil {
				return err
			}
			return s.log.Add(tx, actor, "question added", "survey", q.SurveyID, q.Text)
		}
		if err := s.questions.Update(tx, &q); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "question changed", "survey", q.SurveyID, q.Text)
	})
}

func condition(q Question, list []Question) error {
	i := slices.IndexFunc(list, func(x Question) bool { return x.ID == q.IfID })
	if i < 0 || list[i].Pos >= q.Pos {
		return fault.Invalid("if_id", "Choose an earlier question.")
	}
	if len(q.IfIs) == 0 {
		return fault.Invalid("if_is", "Write after which answers this question is asked.")
	}
	for _, n := range q.IfIs {
		if !slices.ContainsFunc(list[i].Choices(), func(c Choice) bool { return c.N == n }) {
			return fault.Invalid("if_is", "Question %d has no answer number %d.", list[i].Pos, n)
		}
	}
	return nil
}

// MoveQuestion changes places with the question before or after.
func (s *Service) MoveQuestion(actor string, id int64, up bool) (surveyID int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		q, err := s.questions.Get(tx, id)
		if err != nil {
			return err
		}
		surveyID = q.SurveyID
		if _, err := s.draft(tx, surveyID); err != nil {
			return err
		}
		list := s.questionsOf(tx, surveyID)
		i := slices.IndexFunc(list, func(x Question) bool { return x.ID == id })
		j := i + 1
		if up {
			j = i - 1
		}
		if j < 0 || j >= len(list) {
			return fault.Invalid("", "The question is already at the end of the list.")
		}
		a, b := list[i], list[j]
		if a.IfID == b.ID || b.IfID == a.ID {
			return fault.Invalid("", "One of these questions depends on the other, so they must keep their order.")
		}
		a.Pos, b.Pos = b.Pos, a.Pos
		if err := s.questions.Update(tx, &a); err != nil {
			return err
		}
		if err := s.questions.Update(tx, &b); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "question moved", "survey", surveyID, a.Text)
	})
	return surveyID, err
}

// DeleteQuestion removes a question from a draft.
func (s *Service) DeleteQuestion(actor string, id int64) (surveyID int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		q, err := s.questions.Get(tx, id)
		if err != nil {
			return err
		}
		surveyID = q.SurveyID
		if _, err := s.draft(tx, surveyID); err != nil {
			return err
		}
		if x, ok := s.questions.First(tx, func(x Question) bool { return x.IfID == id }); ok {
			return fault.Invalid("", "Question %d depends on this one. Change it first.", x.Pos)
		}
		if err := s.questions.Delete(tx, id); err != nil {
			return err
		}
		for i, x := range s.questionsOf(tx, surveyID) {
			if x.Pos != i+1 {
				x.Pos = i + 1
				if err := s.questions.Update(tx, &x); err != nil {
					return err
				}
			}
		}
		return s.log.Add(tx, actor, "question removed", "survey", surveyID, q.Text)
	})
	return surveyID, err
}

// SetStatus opens, closes or reopens a survey.
func (s *Service) SetStatus(actor string, id int64, status string) error {
	return s.db.Update(func(tx *store.Tx) error {
		x, err := s.surveys.Get(tx, id)
		if err != nil {
			return err
		}
		switch {
		case status == Open && x.Status == Open, status == Closed && x.Status != Open, status != Open && status != Closed:
			return fault.Invalid("", "This is not possible. The survey is %s.", x.Status)
		case status == Open && len(s.questionsOf(tx, id)) == 0:
			return fault.Invalid("", "Add questions first.")
		case status == Open && x.Over():
			return fault.Invalid("", "The last day has passed. Change it first.")
		}
		action := map[string]string{Draft + Open: "opened", Open + Closed: "closed", Closed + Open: "opened again"}[x.Status+status]
		x.Status = status
		if err := s.surveys.Update(tx, &x); err != nil {
			return err
		}
		return s.log.Add(tx, actor, action, "survey", id, x.Title)
	})
}

// CopySurvey makes a new draft with the same questions and no answers.
func (s *Service) CopySurvey(actor string, id int64) (copyID int64, err error) {
	token, err := digits(12)
	if err != nil {
		return 0, err
	}
	err = s.db.Update(func(tx *store.Tx) error {
		x, err := s.surveys.Get(tx, id)
		if err != nil {
			return err
		}
		title := x.Title
		for n := 2; ; n++ {
			x.Title = fmt.Sprintf("%s (%d)", title, n)
			if _, dup := s.surveys.First(tx, func(o Survey) bool { return same(o.Title, x.Title) }); !dup {
				break
			}
		}
		x.Status, x.By, x.Token = Draft, actor, token
		if x.Over() {
			x.Until = Survey{}.Until
		}
		if err := s.surveys.Insert(tx, &x); err != nil {
			return err
		}
		copyID = x.ID
		ids := map[int64]int64{}
		for _, q := range s.questionsOf(tx, id) {
			old := q.ID
			q.SurveyID, q.IfID = copyID, ids[q.IfID]
			if err := s.questions.Insert(tx, &q); err != nil {
				return err
			}
			ids[old] = q.ID
		}
		return s.log.Add(tx, actor, "copied", "survey", copyID, "from "+title)
	})
	return copyID, err
}

// Survey returns a survey with its questions.
func (s *Service) Survey(id int64) (x Survey, list []Question, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		if x, err = s.surveys.Get(tx, id); err != nil {
			return err
		}
		list = s.questionsOf(tx, id)
		return nil
	})
	return x, list, err
}

// Question returns one question.
func (s *Service) Question(id int64) (q Question, err error) {
	err = s.db.View(func(tx *store.Tx) error { q, err = s.questions.Get(tx, id); return err })
	return q, err
}

// SurveyByToken finds a survey with a public page.
func (s *Service) SurveyByToken(token string) (x Survey, list []Question, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		var ok bool
		if x, ok = s.surveys.First(tx, func(x Survey) bool { return x.Public && x.Token == token && x.Status != Draft }); !ok {
			return store.ErrNotFound
		}
		list = s.questionsOf(tx, x.ID)
		return nil
	})
	return x, list, err
}
