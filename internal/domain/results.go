package domain

import (
	"math"
	"slices"
	"sort"
	"time"

	"zenvosoft.com/consumer-survey-app/internal/platform/store"
)

// SmallBase is the number of answers under which a share says very little.
const SmallBase = 30

// Filter picks responses.
type Filter struct {
	Status, Sample, Place, Interviewer string
	Way                                string // interview or public
	QuestionID                         int64  // only people who gave answer N
	N                                  int
}

func (f Filter) match(r Response) bool {
	if f.QuestionID != 0 {
		if a, ok := r.Get(f.QuestionID); !ok || !slices.Contains(a.N, f.N) {
			return false
		}
	}
	status := r.Status
	if r.Excluded {
		status = "excluded"
	}
	return (f.Status == "" || f.Status == status) &&
		(f.Sample == "" || f.Sample == r.Sample) &&
		(f.Place == "" || f.Place == r.Place) &&
		(f.Interviewer == "" || f.Interviewer == r.Interviewer) &&
		(f.Way == "" || (f.Way == "public") == (r.Interviewer == ""))
}

// Count is how often one answer was given.
type Count struct {
	N     int
	Label string
	Count int
	Share float64
	Quota int
}

// Stat is the result of one question.
type Stat struct {
	Question Question
	Base     int // people who answered it
	Counts   []Count
	Mean, SD float64
	Median   float64
	Min, Max float64
	Top      float64 // share of the two highest points
	Low      float64 // share of the two lowest points
	Little   float64 // just about right: share that finds it too little
	Right    float64
	Much     float64
	Score    float64 // promoters minus detractors
	Drops    []Drop
	Texts    []TextLine
	More     int // texts that are not shown
}

// TextLine is one free answer.
type TextLine struct {
	ResponseID int64
	Text       string
}

// Drop is the loss of liking among people who find a property not right.
type Drop struct {
	Label string
	Share float64
	Mean  float64 // liking in this group
	Loss  float64 // liking of the people who find it right, minus Mean
	Heavy bool    // at least 20 % of the people and at least one point
}

// Small reports whether the base is too small to rely on.
func (s Stat) Small() bool { return s.Base < SmallBase }

// Numbers returns the values of a scale or number question.
func numbers(q Question, list []Response) (out []float64) {
	for _, r := range list {
		if a, ok := r.Get(q.ID); ok {
			if q.Kind == Number {
				out = append(out, a.V)
			} else if q.Scale() && len(a.N) == 1 {
				out = append(out, float64(a.N[0]))
			}
		}
	}
	return out
}

func mean(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	sum := 0.0
	for _, x := range v {
		sum += x
	}
	return sum / float64(len(v))
}

func deviation(v []float64) float64 {
	if len(v) < 2 {
		return 0
	}
	m, sum := mean(v), 0.0
	for _, x := range v {
		sum += (x - m) * (x - m)
	}
	return math.Sqrt(sum / float64(len(v)-1))
}

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := slices.Clone(v)
	sort.Float64s(s)
	if n := len(s); n%2 == 0 {
		return (s[n/2-1] + s[n/2]) / 2
	}
	return s[len(s)/2]
}

// Work calculates the result of one question from valid responses.
func Work(q Question, all []Question, list []Response) Stat {
	s := Stat{Question: q}
	count := map[int]int{}
	for _, r := range list {
		a, ok := r.Get(q.ID)
		if !ok {
			continue
		}
		s.Base++
		for _, n := range a.N {
			count[n]++
		}
		if a.T != "" {
			s.Texts = append(s.Texts, TextLine{r.ID, a.T})
		}
	}
	slices.Reverse(s.Texts)
	if len(s.Texts) > 50 {
		s.More, s.Texts = len(s.Texts)-50, s.Texts[:50]
	}
	for _, c := range q.Choices() {
		x := Count{N: c.N, Label: c.Label, Count: count[c.N], Share: percent(count[c.N], s.Base)}
		if len(q.Options) >= c.N && c.N > 0 && q.List() {
			x.Quota = q.Options[c.N-1].Quota
		}
		s.Counts = append(s.Counts, x)
	}
	if v := numbers(q, list); len(v) > 0 {
		s.Mean, s.SD, s.Median, s.Min, s.Max = mean(v), deviation(v), median(v), slices.Min(v), slices.Max(v)
	}
	if n := len(s.Counts); q.Scale() && n > 1 {
		s.Low = percent(s.Counts[0].Count+s.Counts[1].Count, s.Base)
		s.Top = percent(s.Counts[n-1].Count+s.Counts[n-2].Count, s.Base)
	}
	switch q.Kind {
	case NPS:
		detractors := 0
		for _, c := range s.Counts[:7] {
			detractors += c.Count
		}
		s.Score = percent(count[9]+count[10]-detractors, s.Base)
	case JAR:
		s.Little, s.Right, s.Much = s.Low, percent(count[3], s.Base), s.Top
		if i := slices.IndexFunc(all, func(x Question) bool { return x.Kind == Liking }); i >= 0 {
			s.Drops = drops(q, all[i], list)
		}
	}
	return s
}

// drops compares the liking of people who find a property too little or too
// much with the liking of those who find it just about right.
func drops(q, liking Question, list []Response) (out []Drop) {
	groups := map[int][]Response{}
	n := 0
	for _, r := range list {
		a, ok := r.Get(q.ID)
		if _, liked := r.Get(liking.ID); !ok || !liked || len(a.N) != 1 {
			continue
		}
		n++
		g := 0
		if a.N[0] < 3 {
			g = -1
		} else if a.N[0] > 3 {
			g = 1
		}
		groups[g] = append(groups[g], r)
	}
	if len(groups[0]) == 0 {
		return nil
	}
	right := mean(numbers(liking, groups[0]))
	for _, x := range []struct {
		g     int
		label string
	}{{-1, "Too little"}, {1, "Too much"}} {
		if len(groups[x.g]) == 0 {
			continue
		}
		d := Drop{Label: x.label, Share: percent(len(groups[x.g]), n), Mean: mean(numbers(liking, groups[x.g]))}
		d.Loss = right - d.Mean
		d.Heavy = d.Share >= 20 && d.Loss >= 1
		out = append(out, d)
	}
	return out
}

// SampleRow compares the samples on one scale question.
type SampleRow struct {
	Question Question
	Cells    []SampleCell
}

// SampleCell is the mean of one sample.
type SampleCell struct {
	Base int
	Mean float64
	Best bool
}

// Results is the page with all results of a survey.
type Results struct {
	Survey    Survey
	Questions []Question
	Total     int // valid responses that match the filter
	Complete  int // valid responses without a filter
	Screened  int
	Full      int
	Excluded  int
	Erased    int
	Minutes   float64
	Stats     []Stat
	Samples   []SampleRow
	Days      []Day
}

// Day is the number of responses of a day.
type Day struct {
	Date  time.Time
	Count int
}

// Results calculates all questions of a survey.
func (s *Service) Results(id int64, f Filter) (out Results, err error) {
	var valid []Response
	err = s.db.View(func(tx *store.Tx) error {
		if out.Survey, err = s.surveys.Get(tx, id); err != nil {
			return err
		}
		out.Questions = s.questionsOf(tx, id)
		for _, r := range s.responses.List(tx, func(r Response) bool { return r.SurveyID == id }) {
			switch {
			case r.Excluded:
				out.Excluded++
			case r.Status == Screened:
				out.Screened++
			case r.Status == Full:
				out.Full++
			case r.Status == Erased:
				out.Erased++
			default:
				out.Complete++
				if f.match(r) {
					valid = append(valid, r)
				}
			}
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	out.Total = len(valid)
	var minutes []float64
	days := map[time.Time]int{}
	for _, r := range valid {
		if r.Seconds > 0 {
			minutes = append(minutes, float64(r.Seconds)/60)
		}
		y, m, d := r.CreatedAt.Local().Date()
		days[time.Date(y, m, d, 0, 0, 0, 0, time.Local)]++
	}
	out.Minutes = median(minutes)
	for d, n := range days {
		out.Days = append(out.Days, Day{d, n})
	}
	sort.Slice(out.Days, func(i, j int) bool { return out.Days[i].Date.Before(out.Days[j].Date) })
	if n := len(out.Days); n > 14 {
		out.Days = out.Days[n-14:]
	}
	for _, q := range out.Questions {
		out.Stats = append(out.Stats, Work(q, out.Questions, valid))
	}
	out.Samples = compare(out.Survey, out.Questions, valid)
	return out, nil
}

func compare(x Survey, list []Question, valid []Response) (out []SampleRow) {
	codes := x.Codes()
	if len(codes) == 0 {
		return nil
	}
	for _, q := range list {
		if !q.Scale() || q.Kind == JAR {
			continue
		}
		row, best := SampleRow{Question: q}, math.Inf(-1)
		for _, code := range codes {
			var part []Response
			for _, r := range valid {
				if r.Sample == code {
					part = append(part, r)
				}
			}
			v := numbers(q, part)
			c := SampleCell{Base: len(v), Mean: mean(v)}
			if c.Base > 0 {
				best = max(best, c.Mean)
			}
			row.Cells = append(row.Cells, c)
		}
		for i, c := range row.Cells {
			row.Cells[i].Best = c.Base > 0 && c.Mean == best
		}
		out = append(out, row)
	}
	return out
}

// Cross is a table of one question by another.
type Cross struct {
	Row, Col Question
	Heads    []Count // answers of the column question with their base
	Lines    []CrossLine
	Means    []float64 // mean of a scale question in each column
}

// CrossLine is one answer of the row question.
type CrossLine struct {
	Label  string
	Shares []float64
}

// Table crosses two questions with choices.
func (s *Service) Table(id, rowID, colID int64) (out Cross, err error) {
	x, list, err := s.Survey(id)
	if err != nil {
		return out, err
	}
	find := func(id int64) (Question, bool) {
		i := slices.IndexFunc(list, func(q Question) bool { return q.ID == id && len(q.Choices()) > 0 })
		if i < 0 {
			return Question{}, false
		}
		return list[i], true
	}
	var ok1, ok2 bool
	out.Row, ok1 = find(rowID)
	out.Col, ok2 = find(colID)
	if !ok1 || !ok2 {
		return Cross{}, nil
	}
	all, err := s.Responses(x.ID, Filter{Status: Complete})
	if err != nil {
		return out, err
	}
	for _, c := range out.Col.Choices() {
		var part []Response
		for _, r := range all {
			if a, ok := r.Get(colID); ok && slices.Contains(a.N, c.N) {
				part = append(part, r)
			}
		}
		st := Work(out.Row, nil, part)
		if st.Base == 0 {
			continue
		}
		out.Heads = append(out.Heads, Count{N: c.N, Label: c.Label, Count: st.Base})
		if out.Row.Scale() {
			out.Means = append(out.Means, st.Mean)
		}
		for i, cell := range st.Counts {
			if len(out.Lines) <= i {
				out.Lines = append(out.Lines, CrossLine{Label: cell.Label})
			}
			out.Lines[i].Shares = append(out.Lines[i].Shares, cell.Share)
		}
	}
	return out, nil
}

// Responses lists the responses of a survey, newest first.
func (s *Service) Responses(id int64, f Filter) (out []Response, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		if _, err := s.surveys.Get(tx, id); err != nil {
			return err
		}
		out = s.responses.List(tx, func(r Response) bool { return r.SurveyID == id && f.match(r) })
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out, err
}

// Mine is an interview in the list of its interviewer.
type Mine struct {
	Response Response
	Survey   Survey
}

// Today lists the interviews that somebody did in the last 24 hours, newest
// first.
func (s *Service) Today(interviewer string) (out []Mine, err error) {
	since := time.Now().Add(-24 * time.Hour)
	err = s.db.View(func(tx *store.Tx) error {
		for _, r := range s.responses.List(tx, func(r Response) bool { return r.Interviewer == interviewer && r.CreatedAt.After(since) }) {
			x, err := s.surveys.Get(tx, r.SurveyID)
			if err != nil {
				return err
			}
			out = append(out, Mine{r, x})
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Response.ID > out[j].Response.ID })
	return out, err
}

// Line is one question with the answer of a person.
type Line struct {
	Question Question
	Answer   Answer
	Given    bool
}

// ResponseView is the page of one response.
type ResponseView struct {
	Response Response
	Survey   Survey
	Lines    []Line
	Contact  *Contact
	Fast     bool
	Flat     bool
	Median   int
}

// Response returns one response with its questions.
func (s *Service) Response(id int64) (v ResponseView, err error) {
	var all []Response
	err = s.db.View(func(tx *store.Tx) error {
		if v.Response, err = s.responses.Get(tx, id); err != nil {
			return err
		}
		if v.Survey, err = s.surveys.Get(tx, v.Response.SurveyID); err != nil {
			return err
		}
		for _, q := range s.questionsOf(tx, v.Survey.ID) {
			a, ok := v.Response.Get(q.ID)
			v.Lines = append(v.Lines, Line{q, a, ok})
		}
		if c, ok := s.contacts.First(tx, func(c Contact) bool { return c.ResponseID == id }); ok {
			v.Contact = &c
		}
		all = s.responses.List(tx, func(r Response) bool { return r.SurveyID == v.Survey.ID && r.Status == Complete })
		return nil
	})
	v.Median = typical(all)
	v.Fast, v.Flat = fast(v.Response, v.Median), flat(v.Response, questionsIn(v.Lines))
	return v, err
}

func questionsIn(lines []Line) (out []Question) {
	for _, l := range lines {
		out = append(out, l.Question)
	}
	return out
}

// typical is the median length of the interviews in seconds.
func typical(list []Response) int {
	var v []float64
	for _, r := range list {
		if r.Status == Complete && r.Seconds > 0 {
			v = append(v, float64(r.Seconds))
		}
	}
	return int(math.Round(median(v)))
}

// fast reports whether a response took less than a third of the usual time.
func fast(r Response, median int) bool { return r.Seconds > 0 && r.Seconds*3 < median }

// flat reports whether somebody gave the same point on every one of at least
// five rating or agreement questions.
func flat(r Response, list []Question) bool {
	n, first := 0, -1
	for _, q := range list {
		a, ok := r.Get(q.ID)
		if (q.Kind != Rating && q.Kind != Agree) || !ok || len(a.N) != 1 {
			continue
		}
		if first >= 0 && a.N[0] != first {
			return false
		}
		first = a.N[0]
		n++
	}
	return n >= 5
}

// Worker is the work of one interviewer in one survey.
type Worker struct {
	Name     string
	Survey   Survey
	Complete int
	Outside  int // screened or quota full
	Excluded int
	Fast     int
	Flat     int
	Seconds  int // median
	Usual    int // median of the survey
	Last     time.Time
	Look     bool // at least a fifth of the answers look odd
}

// Workers lists the interviewers of all surveys that are not drafts.
func (s *Service) Workers(surveyID int64) (out []Worker, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		for _, x := range s.surveys.List(tx, func(x Survey) bool { return x.Status != Draft && (surveyID == 0 || x.ID == surveyID) }) {
			list := s.responses.List(tx, func(r Response) bool { return r.SurveyID == x.ID && r.Status != Erased })
			usual, questions, by := typical(list), s.questionsOf(tx, x.ID), map[string][]Response{}
			for _, r := range list {
				if r.Interviewer != "" {
					by[r.Interviewer] = append(by[r.Interviewer], r)
				}
			}
			for name, part := range by {
				w := Worker{Name: name, Survey: x, Seconds: typical(part), Usual: usual}
				odd := 0
				for _, r := range part {
					if r.CreatedAt.After(w.Last) {
						w.Last = r.CreatedAt
					}
					switch {
					case r.Excluded:
						w.Excluded++
					case r.Status != Complete:
						w.Outside++
					default:
						w.Complete++
						a, b := fast(r, usual), flat(r, questions)
						if a {
							w.Fast++
						}
						if b {
							w.Flat++
						}
						if a || b {
							odd++
						}
					}
				}
				w.Look = odd > 0 && odd*5 >= w.Complete
				out = append(out, w)
			}
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Survey.ID != out[j].Survey.ID {
			return out[i].Survey.ID > out[j].Survey.ID
		}
		return out[i].Name < out[j].Name
	})
	return out, err
}

// SurveyRow is a survey with its progress.
type SurveyRow struct {
	Survey    Survey
	Questions int
	Complete  int
	Today     int
	Last      time.Time
}

// Percent is the progress towards the goal, at most 100.
func (r SurveyRow) Percent() int {
	if r.Survey.Goal == 0 {
		return 0
	}
	return min(100, r.Complete*100/r.Survey.Goal)
}

// Surveys lists surveys, newest first.
func (s *Service) Surveys(q, state string) (out []SurveyRow, err error) {
	y, m, d := time.Now().Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, time.Local)
	err = s.db.View(func(tx *store.Tx) error {
		at := map[int64]int{}
		for _, x := range s.surveys.List(tx, func(x Survey) bool { return has(q, x.Title, x.Product) && (state == "" || x.Status == state) }) {
			out = append(out, SurveyRow{Survey: x})
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].Survey.ID > out[j].Survey.ID })
		for i, r := range out {
			at[r.Survey.ID] = i
		}
		for _, x := range s.questions.List(tx, nil) {
			if i, ok := at[x.SurveyID]; ok {
				out[i].Questions++
			}
		}
		for _, r := range s.responses.List(tx, Response.Counts) {
			i, ok := at[r.SurveyID]
			if !ok {
				continue
			}
			out[i].Complete++
			if !r.CreatedAt.Before(today) {
				out[i].Today++
			}
			if r.CreatedAt.After(out[i].Last) {
				out[i].Last = r.CreatedAt
			}
		}
		return nil
	})
	return out, err
}
