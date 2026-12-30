package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

type Scores map[string]float64

func validRubric(r Scores) bool {
	total := 0.0
	for k, w := range r {
		if !nonempty(k) || w <= 0 {
			return false
		}
		total += w
	}
	return math.Abs(total-100) < 1e-8
}
func weighted(w, s Scores) (float64, bool) {
	if len(s) != len(w) || !validRubric(w) {
		return 0, false
	}
	total := 0.0
	for k, weight := range w {
		v, ok := s[k]
		if !ok || v < 0 || v > 100 || math.IsNaN(v) {
			return 0, false
		}
		total += v * weight / 100
	}
	return total, true
}

// Find the one JSON object in an answer. Models often add a sentence or a code
// fence around it. Two objects are ambiguous, so accept neither.
func jsonBody(body string) []byte {
	body = strings.TrimSpace(body)
	if strings.HasPrefix(body, "```") && strings.HasSuffix(body, "```") {
		_, body, _ = strings.Cut(body, "\n")
		body = strings.TrimSpace(strings.TrimSuffix(body, "```"))
	}
	if json.Valid([]byte(body)) {
		return []byte(body)
	}
	var found []byte
	// Bound the attempts, since every brace can start a new scan.
	for range 64 {
		start := strings.IndexByte(body, '{')
		if start < 0 {
			return found
		}
		body = body[start:]
		var object json.RawMessage
		decoder := json.NewDecoder(strings.NewReader(body))
		if decoder.Decode(&object) != nil {
			body = body[1:]
			continue
		}
		body = body[decoder.InputOffset():]
		if string(object) == "{}" {
			continue
		}
		if found != nil {
			return nil
		}
		found = object
	}
	return nil
}

// A null decodes to zero, which would look like a real score.
type rawScores map[string]*float64

func (raw rawScores) values() Scores {
	scores := Scores{}
	for k, v := range raw {
		if v == nil {
			return nil
		}
		scores[k] = *v
	}
	return scores
}

type Assessment struct {
	Findings   string   `json:"findings,omitempty"`
	Plan       string   `json:"plan,omitempty"`
	Scores     Scores   `json:"scores,omitempty"`
	Weighted   *float64 `json:"weighted,omitempty"`
	ScoreError string   `json:"score_error,omitempty"`
	PlanError  string   `json:"plan_error,omitempty"`
}

func assess(body string, weights Scores) Assessment {
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(jsonBody(body), &fields)
	var a Assessment
	_ = json.Unmarshal(fields["findings"], &a.Findings)
	_ = json.Unmarshal(fields["plan"], &a.Plan)
	if !nonempty(a.Plan) {
		a.PlanError = "Missing remediation plan"
	}
	var raw rawScores
	if json.Unmarshal(fields["scores"], &raw) == nil {
		scores := raw.values()
		if n, ok := weighted(weights, scores); ok {
			a.Scores = scores
			a.Weighted = &n
		}
	}
	if !nonempty(a.Findings) || a.Weighted == nil {
		a.ScoreError = "Missing findings or valid work ratings"
	}
	return a
}
func (r *Run) plans(final bool) ([]string, map[string]string) {
	labels := []string{r.Host}
	original := r.Draft.HostDraft
	if r.Mode == "review" {
		original = r.Draft.HostPlan
	}
	plans := map[string]string{r.Host: original}
	for _, a := range r.Stages["first"].Attempts {
		if a.Status != "received" {
			continue
		}
		body := a.Answer
		if r.Mode == "review" {
			body = a.Plan
		}
		if !nonempty(body) {
			continue
		}
		labels = append(labels, a.Family)
		plans[a.Family] = body
	}
	if final {
		labels = append(labels, "combined")
		plans["combined"] = r.Stages["score"].Input.Combined
	}
	return labels, plans
}
func shuffle(labels []string) {
	for i := len(labels) - 1; i > 0; i-- {
		j, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			panic(err)
		}
		labels[i], labels[j.Int64()] = labels[j.Int64()], labels[i]
	}
}

// A ballot repeats the material and adds every plan. Real plans took about
// 11,000 bytes each and up to 20,000. Short ones leave room for long ones.
const planRoom = 12000

func ballotRoom(packet string, rubric Scores) int {
	return limit - len(packet) - len(encode(rubric)) - 8
}

// The originals plus the combined plan.
func (c Command) ballotPlans() int { return len(c.Peers) + 2 }

// Refuse a table that could only fail after its first calls are paid for.
func (c Command) checkTable(packet string, rubric Scores) error {
	if spare := ballotRoom(packet, rubric) - c.ballotPlans()*planRoom; c.has("table") && spare < 0 {
		return fmt.Errorf("too much material for a table: %d bytes, at most %d fit because every ballot also contains all plans. Select less or leave out table", len(packet), len(packet)+spare)
	}
	return nil
}

func (r *Run) planName(label string) string {
	switch label {
	case r.Host:
		return "host plan"
	case "combined":
		return "combined plan"
	}
	return "plan from " + label
}

// Name the plan that stops a ballot. Never repeat the text that matched.
func (r *Run) checkPlans(plans map[string]string) error {
	anon, sizes := map[string]string{}, []string{}
	for i, label := range slices.Sorted(maps.Keys(plans)) {
		if screen(plans[label]) != nil {
			return fmt.Errorf("no ballot sent: the %s contains a possible credential or binary data", r.planName(label))
		}
		anon[strconv.Itoa(i+1)] = plans[label]
		sizes = append(sizes, fmt.Sprintf("%s %d", r.planName(label), len(encode(plans[label]))))
	}
	if used, room := len(encode(anon)), ballotRoom(r.Packet, r.Evidence.Rubric); used > room {
		return fmt.Errorf("no ballot sent: the plans take %d bytes and only %d fit next to the material (%s)", used, room, strings.Join(sizes, ", "))
	}
	return nil
}

// Both ballots show the host plan to the reviewers. Check it while it can still
// be corrected, which is before the first call and before any answer is shown.
func (r *Run) checkHostPlan(input Submission) error {
	text := input.HostDraft
	if r.Mode == "review" {
		text = input.HostPlan
	}
	const retry = ". It is not frozen yet, so correct it and submit it again"
	if screen(text) != nil {
		return errors.New("the host plan contains a possible credential or binary data" + retry)
	}
	most := max(planRoom, ballotRoom(r.Packet, r.Evidence.Rubric)-(r.ballotPlans()-1)*planRoom)
	if size := len(encode(text)); size > most {
		return fmt.Errorf("the host plan takes %d bytes and at most %d fit in the ballots%s", size, most, retry)
	}
	return nil
}
func (r *Run) ballotPrompt(stage string, a *Attempt) (string, error) {
	labels, plans := r.plans(stage == "score")
	if a.Keys == nil {
		shuffle(labels)
		a.Keys = map[string]string{}
		for i, label := range labels {
			a.Keys[strconv.Itoa(i+1)] = label
		}
	}
	if err := r.checkPlans(plans); err != nil {
		return "", err
	}
	anon := map[string]string{}
	for id, label := range a.Keys {
		anon[id] = plans[label]
	}
	return "Score each anonymous plan independently against the frozen rubric. Return ONLY JSON mapping each ID to every criterion and its numeric 0–100 score. Plans: " + encode(anon), nil
}

type Mark struct {
	Scores   Scores  `json:"scores"`
	Weighted float64 `json:"weighted"`
}

func ballot(a *Attempt, rubric Scores) map[string]Mark {
	var rows map[string]rawScores
	if json.Unmarshal(jsonBody(a.Answer), &rows) != nil || len(rows) != len(a.Keys) {
		return nil
	}
	marks := map[string]Mark{}
	for id, label := range a.Keys {
		scores := rows[id].values()
		n, ok := weighted(rubric, scores)
		if !ok {
			return nil
		}
		marks[label] = Mark{scores, n}
	}
	return marks
}

type Row struct {
	Plan    string          `json:"plan"`
	Judges  map[string]Mark `json:"judges"`
	Scores  Scores          `json:"scores"`
	Average *float64        `json:"average"`
}
type Table struct {
	Rubric  Scores    `json:"rubric"`
	Rows    []Row     `json:"rows"`
	Judges  []Attempt `json:"judges"`
	Leaders []string  `json:"leaders,omitempty"`
	Base    string    `json:"base,omitempty"`
}

func (r *Run) table(stage string) Table {
	s := r.Stages[stage]
	out := Table{Rubric: r.Evidence.Rubric, Base: s.Input.Base}
	labels, _ := r.plans(stage == "score")
	for _, label := range labels {
		out.Rows = append(out.Rows, Row{Plan: label, Judges: map[string]Mark{}, Scores: Scores{}})
	}
	for _, a := range s.Attempts {
		judge := *a
		judge.Keys = nil
		judge.Answer = ""
		if a.Status == "received" {
			marks := ballot(a, out.Rubric)
			if marks == nil {
				judge.ScoreError = "invalid or incomplete ballot"
			} else {
				for i := range out.Rows {
					row := &out.Rows[i]
					row.Judges[a.Family] = marks[row.Plan]
				}
			}
		}
		out.Judges = append(out.Judges, judge)
	}
	best := -1.0
	for i := range out.Rows {
		row := &out.Rows[i]
		if len(row.Judges) == 0 {
			continue
		}
		for _, m := range row.Judges {
			for key, val := range m.Scores {
				row.Scores[key] += val / float64(len(row.Judges))
			}
		}
		n, _ := weighted(out.Rubric, row.Scores)
		row.Average = &n
		if n > best+1e-10 {
			best = n
			out.Leaders = nil
		}
		if math.Abs(n-best) < 1e-10 {
			out.Leaders = append(out.Leaders, row.Plan)
		}
	}
	if stage == "score" {
		out.Leaders = nil
	}
	return out
}
func (r *Run) judges(stage string) []Peer {
	if stage == "first" {
		return slices.Clone(r.Peers)
	}
	var peers []Peer
	for _, a := range r.Stages["first"].Attempts {
		if a.Status != "received" {
			continue
		}
		if stage == "score" {
			if _, ok := r.table("rank").Rows[0].Judges[a.Family]; !ok {
				continue
			}
		}
		peers = append(peers, a.Peer)
	}
	return peers
}
