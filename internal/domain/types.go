// Package domain holds surveys, their questions, the answers of consumers and
// the calculations that turn answers into results.
package domain

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"zenvosoft.com/consumer-survey-app/internal/platform/store"
)

// States of a survey.
const (
	Draft  = "draft"
	Open   = "open"
	Closed = "closed"
)

// Survey is one questionnaire about a product.
type Survey struct {
	store.Meta
	Title   string    `json:"title"`
	Product string    `json:"product"`
	Intro   string    `json:"intro"`
	Thanks  string    `json:"thanks"`
	Status  string    `json:"status"`
	Goal    int       `json:"goal"`    // complete answers wanted
	Until   time.Time `json:"until"`   // last day, zero = no end
	Places  []string  `json:"places"`  // where interviewers work
	Samples []string  `json:"samples"` // "412 Recipe A": the blind code, then what it is
	By      string    `json:"by"`

	// Public page
	Public    bool   `json:"public"`
	Token     string `json:"token"` // 12 random digits
	PerHour   int    `json:"per_hour"`
	OneDevice bool   `json:"one_device"`

	// Personal data
	Owner    string `json:"owner"`     // who is responsible, with address
	Contact  bool   `json:"contact"`   // ask for name and email
	Purpose  string `json:"purpose"`   // what the contact is used for
	KeepDays int    `json:"keep_days"` // contacts are erased after this many days
}

// StateText is the state for people.
func (s Survey) StateText() string {
	if s.Status == Open && s.Over() {
		return "Ended"
	}
	return strings.ToUpper(s.Status[:1]) + s.Status[1:]
}

// StateKind is the colour of the state.
func (s Survey) StateKind() string {
	switch s.StateText() {
	case "Open":
		return "good"
	case "Draft":
		return "warn"
	}
	return "muted"
}

// Over reports whether the last day has passed.
func (s Survey) Over() bool {
	return !s.Until.IsZero() && !time.Now().Before(s.Until.Local().AddDate(0, 0, 1))
}

// Running reports whether answers are accepted now.
func (s Survey) Running() bool { return s.Status == Open && !s.Over() }

// Codes are the sample codes as participants see them, without the meaning.
func (s Survey) Codes() (out []string) {
	for _, x := range s.Samples {
		code, _, _ := strings.Cut(x, " ")
		out = append(out, code)
	}
	return out
}

// SampleLabel is the code with its meaning.
func (s Survey) SampleLabel(code string) string {
	if i := slices.Index(s.Codes(), code); i >= 0 {
		return s.Samples[i]
	}
	return code
}

// Kinds of a question.
const (
	Single = "single"
	Multi  = "multi"
	Liking = "liking"
	Rating = "rating"
	Agree  = "agree"
	Intent = "intent"
	JAR    = "jar"
	NPS    = "nps"
	Number = "number"
	Text   = "text"
)

// Kind describes a type of question.
type Kind struct {
	Key    string
	Label  string
	Points []string // names of the points of a scale, lowest first
	First  int      // value of the first point
}

// Kinds in the order of the forms.
var Kinds = []Kind{
	{Key: Single, Label: "One answer from a list"},
	{Key: Multi, Label: "Several answers from a list"},
	{Liking, "Overall liking, 9 points", []string{"Dislike extremely", "Dislike very much", "Dislike moderately", "Dislike slightly", "Neither like nor dislike", "Like slightly", "Like moderately", "Like very much", "Like extremely"}, 1},
	{Rating, "Rating, 5 points", []string{"Very poor", "Poor", "Fair", "Good", "Very good"}, 1},
	{Agree, "Agreement, 5 points", []string{"Strongly disagree", "Disagree", "Neither", "Agree", "Strongly agree"}, 1},
	{Intent, "Purchase intent, 5 points", []string{"Definitely would not buy", "Probably would not buy", "Might or might not", "Probably would buy", "Definitely would buy"}, 1},
	{JAR, "Just about right, 5 points", []string{"Much too little", "Too little", "Just about right", "Too much", "Much too much"}, 1},
	{NPS, "Recommend, 0 to 10", []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10"}, 0},
	{Key: Number, Label: "Number"},
	{Key: Text, Label: "Free text"},
}

func kindOf(key string) Kind {
	for _, k := range Kinds {
		if k.Key == key {
			return k
		}
	}
	return Kind{Key: key, Label: key}
}

// Option is one answer of a list.
type Option struct {
	Text  string `json:"text"`
	Quota int    `json:"quota"` // complete answers wanted, 0 = no limit
	Out   bool   `json:"out"`   // ends the survey for this person
}

// Question is one question of a survey.
type Question struct {
	store.Meta
	SurveyID int64    `json:"survey_id"`
	Pos      int      `json:"pos"`
	Text     string   `json:"text"`
	Hint     string   `json:"hint"`
	Kind     string   `json:"kind"`
	Options  []Option `json:"options"`
	Required bool     `json:"required"`
	IfID     int64    `json:"if_id"` // ask only when this earlier question
	IfIs     []int    `json:"if_is"` // has one of these answers
}

// KindText is the type for people.
func (q Question) KindText() string { return kindOf(q.Kind).Label }

// List reports whether the question has its own options.
func (q Question) List() bool { return q.Kind == Single || q.Kind == Multi }

// Scale reports whether the answer is a point of a scale.
func (q Question) Scale() bool { return kindOf(q.Kind).Points != nil }

// Choice is one possible answer.
type Choice struct {
	N     int
	Label string
}

// Choices lists the possible answers with their numbers.
func (q Question) Choices() (out []Choice) {
	for i, o := range q.Options {
		out = append(out, Choice{i + 1, o.Text})
	}
	k := kindOf(q.Kind)
	for i, p := range k.Points {
		out = append(out, Choice{k.First + i, p})
	}
	return out
}

// Label is the text of an answer number.
func (q Question) Label(n int) string {
	for _, c := range q.Choices() {
		if c.N == n {
			return c.Label
		}
	}
	return strconv.Itoa(n)
}

// OptionLines writes the options the way the form reads them.
func (q Question) OptionLines() string {
	lines := make([]string, 0, len(q.Options))
	for _, o := range q.Options {
		switch {
		case o.Out:
			lines = append(lines, o.Text+" | out")
		case o.Quota > 0:
			lines = append(lines, fmt.Sprintf("%s | %d", o.Text, o.Quota))
		default:
			lines = append(lines, o.Text)
		}
	}
	return strings.Join(lines, "\n")
}

// Answer is what a person said to one question.
type Answer struct {
	Q int64   `json:"q"`
	N []int   `json:"n,omitempty"` // chosen numbers
	V float64 `json:"v,omitempty"` // number
	T string  `json:"t,omitempty"` // text
}

// States of a response.
const (
	Complete = "complete"
	Screened = "screened" // an answer ended the survey
	Full     = "full"     // the quota was full
	Erased   = "erased"
)

// Response is one filled questionnaire. It holds no address of the device.
type Response struct {
	store.Meta
	SurveyID    int64    `json:"survey_id"`
	Status      string   `json:"status"`
	Code        string   `json:"code"` // 20 digits; opens the page to erase the answers
	Ref         string   `json:"ref"`  // number from another device
	Interviewer string   `json:"interviewer"`
	Place       string   `json:"place"`
	Sample      string   `json:"sample"`
	Seconds     int      `json:"seconds"` // 0 = not known
	Answers     []Answer `json:"answers"`
	Excluded    bool     `json:"excluded"`
	Why         string   `json:"why"`
}

// Get returns the answer to a question.
func (r Response) Get(q int64) (Answer, bool) {
	for _, a := range r.Answers {
		if a.Q == q {
			return a, true
		}
	}
	return Answer{}, false
}

// Counts reports whether the response is part of the results.
func (r Response) Counts() bool { return r.Status == Complete && !r.Excluded }

// Way says how the answers came in.
func (r Response) Way() string {
	if r.Interviewer == "" {
		return "Public page"
	}
	return "Interview"
}

// Contact is the name and address of a person who agreed to be contacted. It
// is kept apart from the answers and erased by date.
type Contact struct {
	store.Meta
	SurveyID   int64     `json:"survey_id"`
	ResponseID int64     `json:"response_id"`
	Name       string    `json:"name"`
	Email      string    `json:"email"`
	Purpose    string    `json:"purpose"` // the text the person agreed to
	EraseAt    time.Time `json:"erase_at"`
}

func same(a, b string) bool { return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) }

func has(q string, fields ...string) bool {
	all := strings.ToLower(strings.Join(fields, " "))
	for _, w := range strings.Fields(strings.ToLower(q)) {
		if !strings.Contains(all, w) {
			return false
		}
	}
	return true
}

func percent(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b) * 100
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
