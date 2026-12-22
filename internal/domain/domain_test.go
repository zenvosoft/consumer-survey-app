package domain

import (
	"math"
	"strings"
	"testing"

	"zenvosoft.com/consumer-survey-app/internal/platform/store"
)

func ask(id int64, kind string, opts ...string) Question {
	q := Question{Meta: store.Meta{ID: id}, Pos: int(id), Kind: kind, Required: true}
	for _, o := range opts {
		q.Options = append(q.Options, Option{Text: o})
	}
	return q
}

func one(q int64, n ...int) Answer { return Answer{Q: q, N: n} }

func near(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 0.001 {
		t.Errorf("%s: got %v, want %v", name, got, want)
	}
}

func TestCheckAnswers(t *testing.T) {
	first, second, third := ask(1, Single, "Yes", "No"), ask(2, Rating), ask(3, Text)
	second.IfID, second.IfIs = 1, []int{1}
	third.IfID, third.IfIs = 2, []int{1, 2}
	list := []Question{first, second, third}
	out, wrong := CheckAnswers(list, map[int64]Answer{1: one(1, 2), 2: one(2, 1), 3: {Q: 3, T: "hidden"}})
	if len(out) != 1 || len(wrong) != 0 {
		t.Errorf("answers to questions that were not asked must go: %v %v", out, wrong)
	}
	_, wrong = CheckAnswers(list, map[int64]Answer{1: one(1, 1), 2: one(2, 2)})
	if len(wrong) != 1 || wrong[3] == "" {
		t.Errorf("question 3 is missing: %v", wrong)
	}
	for _, a := range []Answer{one(1, 3), one(1, 0), one(1, 1, 2)} {
		if _, wrong = CheckAnswers(list[:1], map[int64]Answer{1: a}); wrong[1] == "" {
			t.Errorf("accepted %v", a)
		}
	}
}

func TestParseOptions(t *testing.T) {
	list, err := ParseOptions("Up to 24 years | 50\r\n25 and older|75\rI work in the food industry | OUT\n\nOther")
	if err != nil || len(list) != 4 || list[0].Quota != 50 || list[1].Quota != 75 || !list[2].Out || list[3].Text != "Other" {
		t.Fatalf("got %+v, %v", list, err)
	}
	for _, bad := range []string{"A | x", "A | 0", "A\na", "| 5"} {
		if _, err := ParseOptions(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestWork(t *testing.T) {
	nps := ask(1, NPS)
	var list []Response
	for _, n := range []int{10, 9, 9, 8, 7, 6, 0, 10} {
		list = append(list, Response{Answers: []Answer{one(1, n)}})
	}
	s := Work(nps, nil, list)
	near(t, "promoters minus detractors", s.Score, 25) // (4-2)/8
	near(t, "mean", s.Mean, 59.0/8)
	near(t, "median", s.Median, 8.5)

	liking, sweet := ask(1, Liking), ask(2, JAR)
	list = nil
	for _, x := range [][2]int{{8, 3}, {8, 3}, {7, 3}, {9, 3}, {5, 4}, {6, 5}, {7, 1}, {8, 3}, {7, 3}, {9, 3}} {
		list = append(list, Response{Answers: []Answer{one(1, x[0]), one(2, x[1])}})
	}
	s = Work(sweet, []Question{liking, sweet}, list)
	near(t, "right", s.Right, 70)
	near(t, "too much", s.Much, 20)
	if len(s.Drops) != 2 || s.Drops[0].Heavy || !s.Drops[1].Heavy {
		t.Fatalf("got %+v", s.Drops)
	}
	near(t, "loss of too much", s.Drops[1].Loss, 2.5) // 8.0 - 5.5
	s = Work(liking, nil, list)
	near(t, "top two", s.Top, 50)
	near(t, "deviation", s.SD, math.Sqrt((3*0.36+2*0+0)/9+(1.6*1.6*2+2.4*2.4+1.4*1.4+0.6*0.6*2+0.4*0.4*3-3*0.36+0.6*0.6)/9))
}

func TestOddResponses(t *testing.T) {
	if !fast(Response{Seconds: 59}, 180) || fast(Response{Seconds: 60}, 180) || fast(Response{}, 180) {
		t.Error("less than a third of the median is fast")
	}
	var list []Question
	var r Response
	for i := range int64(5) {
		list = append(list, ask(i+1, Agree))
		r.Answers = append(r.Answers, one(i+1, 4))
	}
	if !flat(r, list) || flat(r, list[:4]) {
		t.Error("five equal answers are flat, four are not")
	}
	r.Answers[4].N = []int{5}
	if flat(r, list) {
		t.Error("one different answer is not flat")
	}
}

func TestDigits(t *testing.T) {
	x, err := digits(20)
	if err != nil || len(x) != 20 || strings.Trim(x, "0123456789") != "" {
		t.Errorf("got %q, %v", x, err)
	}
}
