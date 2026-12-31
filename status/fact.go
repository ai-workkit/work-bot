package status

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"time"

	"github.com/ai-workkit/work-bot/recheck"
)

// Kind는 사실의 종류다.
type Kind string

// 온톨로지 응답에서 뽑는 사실이다.
const (
	IssueState      Kind = "issue_state"
	IssueDue        Kind = "issue_due"
	IssueUnassigned Kind = "issue_unassigned"
	PROpen          Kind = "pr_open"
	PRMerged        Kind = "pr_merged"
	PRClosed        Kind = "pr_closed"
	PRUnknown       Kind = "pr_unknown"
	CheckFailed     Kind = "check_failed"
	ThreadOpen      Kind = "thread_open"
)

// Fact는 근거가 있는 사실 한 행이다. 사람을 적을 자리가 없다.
type Fact struct {
	Subject  string // 이슈나 팀의 객체 id
	Kind     Kind
	Text     string    // 규칙 코드가 쓴 문장
	At       time.Time // 한 일은 일어난 때, 상태는 출처와 맞춘 때
	Evidence string    // 근거 객체 id
}

// Issue는 이슈 하나와 그 사실이다.
type Issue struct {
	ID         string
	Key        string
	Title      string
	URL        string
	Status     string
	Labels     []string
	Due        time.Time // KST 0시. 없으면 0
	Done       bool
	Unassigned bool // 담당자가 없거나 온톨로지의 Person과 이어지지 않음
	ObservedAt time.Time
	Facts      []Fact
}

// Team은 팀 하나의 이슈와, 이슈에 이어지지 않는 팀의 사실이다.
type Team struct {
	ID     string
	Name   string
	Issues []Issue
	Facts  []Fact
	slug   string
}

// Snapshot은 수집 파일 하나에서 읽은 것 전부다.
type Snapshot struct {
	AsOf       time.Time
	Collection Collection
	Teams      []Team
}

// date는 온톨로지의 date 속성이다.
type date struct{ time.Time }

func (d *date) UnmarshalJSON(data []byte) error {
	var text *string
	if err := json.Unmarshal(data, &text); err != nil || text == nil {
		return err
	}
	var err error
	d.Time, err = time.ParseInLocation(time.DateOnly, *text, recheck.KST)
	return err
}

type teamProperties struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type issueProperties struct {
	Key            string   `json:"key"`
	Title          string   `json:"title"`
	Status         string   `json:"status"`
	StatusCategory string   `json:"status_category"`
	Assignee       string   `json:"assignee"` // 비었는지만 본다
	Labels         []string `json:"labels"`
	Due            date     `json:"due"`
	URL            string   `json:"url"`
}

type pullRequestProperties struct {
	Number   int       `json:"number"`
	Title    string    `json:"title"`
	State    string    `json:"state"`
	Draft    bool      `json:"draft"`
	HeadSHA  string    `json:"head_sha"`
	MergedAt time.Time `json:"merged_at"`
	ClosedAt time.Time `json:"closed_at"`
}

type checkRunProperties struct {
	Name        string    `json:"name"`
	HeadSHA     string    `json:"head_sha"`
	Conclusion  string    `json:"conclusion"`
	StartedAt   time.Time `json:"started_at"`
	CompletedAt time.Time `json:"completed_at"`
	Attempt     int       `json:"attempt"`
	WorkflowRef string    `json:"workflow_ref"`
}

type threadProperties struct {
	StartedAt time.Time `json:"started_at"`
	Resolved  bool      `json:"resolved"`
}

// Read는 수집 파일을 읽어 사실을 뽑는다. 쓰지 못한 응답은 비우고 Collection.Failures에 모두 적는다.
func Read(r io.Reader) (Snapshot, error) {
	f, err := readFile(r)
	if err != nil {
		return Snapshot{}, err
	}
	s := Snapshot{AsOf: f.AsOf, Collection: Collection{ThreadsUnasked: f.ThreadsUnasked}}
	for i, t := range f.Teams {
		s.Teams = append(s.Teams, readTeam(&s.Collection, fmt.Sprintf("teams[%d]", i), t))
	}
	return s, nil
}

func readTeam(c *Collection, at string, f teamFile) Team {
	var team Team
	found := decode[teamProperties](c, at+"/team", "Team", f.Team)
	switch {
	case len(found) == 1:
		p := found[0].Properties
		team.ID, team.Name, team.slug = found[0].ID, cmp.Or(p.Name, p.Slug), p.Slug
	case found != nil:
		c.fail(at+"/team", codeBadAnswer)
	}

	var threads []object[threadProperties]
	switch {
	case !c.ThreadsUnasked:
		threads = decode[threadProperties](c, at+"/threads", "Thread", f.Threads)
	case len(f.Threads) > 0:
		c.fail(at+"/threads", codeBadAnswer)
	}
	for _, o := range threads {
		if !o.Properties.Resolved {
			team.Facts = append(team.Facts, Fact{
				Subject: team.ID, Kind: ThreadOpen, Text: "팀 방에 해결 표시가 없는 스레드",
				At: o.Properties.StartedAt, Evidence: o.ID,
			})
		}
	}

	left := maps.Clone(f.ByIssue)
	issues := decode[issueProperties](c, at+"/issues", "Issue", f.Issues)
	for _, o := range issues {
		team.Issues = append(team.Issues, readIssue(c, at+"/"+o.ID, o, f.ByIssue[o.ID]))
		delete(left, o.ID)
	}
	if issues != nil {
		for _, id := range slices.Sorted(maps.Keys(left)) {
			c.fail(at+"/"+id, codeBadAnswer) // issues 응답에 없는 이슈
		}
	}
	return team
}

func readIssue(c *Collection, at string, o object[issueProperties], f issueFile) Issue {
	p := o.Properties
	issue := Issue{
		ID: o.ID, Key: p.Key, Title: p.Title, URL: p.URL, Status: p.Status, Labels: p.Labels,
		Due: p.Due.Time, Done: p.StatusCategory == "done", Unassigned: p.Assignee == "", ObservedAt: o.ObservedAt,
	}
	add := func(kind Kind, text string, at time.Time, evidence string) {
		issue.Facts = append(issue.Facts, Fact{Subject: o.ID, Kind: kind, Text: text, At: at, Evidence: evidence})
	}
	add(IssueState, "상태 "+p.Status, o.ObservedAt, o.ID)
	if !issue.Done {
		if !issue.Due.IsZero() {
			add(IssueDue, "마감 "+issue.Due.Format(time.DateOnly), o.ObservedAt, o.ID)
		}
		if issue.Unassigned {
			add(IssueUnassigned, "담당자가 비어 있음", o.ObservedAt, o.ID)
		}
	}

	heads := map[string]bool{} // 열린 PR의 마지막 커밋
	for _, pr := range decode[pullRequestProperties](c, at+"/pull_requests", "PullRequest", f.PullRequests) {
		p := pr.Properties
		text := func(state string) string { return fmt.Sprintf("PR #%d %s: %s", p.Number, state, p.Title) }
		switch p.State {
		case "open":
			heads[p.HeadSHA] = true
			state := "열림"
			if p.Draft {
				state = "초안"
			}
			add(PROpen, text(state), pr.ObservedAt, pr.ID)
		case "merged":
			add(PRMerged, text("병합"), p.MergedAt, pr.ID)
		case "closed":
			add(PRClosed, text("병합 없이 닫힘"), p.ClosedAt, pr.ID)
		case "":
			add(PRUnknown, text("상태를 모름"), pr.ObservedAt, pr.ID)
		default:
			c.fail(at+"/pull_requests", codeBadAnswer)
		}
	}
	for _, check := range lastChecks(decode[checkRunProperties](c, at+"/check_runs", "CheckRun", f.CheckRuns), heads) {
		p := check.Properties
		switch p.Conclusion {
		case "failure", "timed_out", "startup_failure", "action_required":
			add(CheckFailed, fmt.Sprintf("점검 %s 실패(%s)", p.Name, p.Conclusion), p.CompletedAt, check.ID)
		}
	}
	return issue
}

// lastChecks는 heads에서 돈 점검을 이름마다 마지막 시도만 남긴다. 순서는 응답에서 처음 나온 순서다.
func lastChecks(checks []object[checkRunProperties], heads map[string]bool) []object[checkRunProperties] {
	type key struct{ sha, workflow, name string }
	index := map[key]int{}
	var last []object[checkRunProperties]
	for _, check := range checks {
		p := check.Properties
		if !heads[p.HeadSHA] {
			continue
		}
		k := key{p.HeadSHA, p.WorkflowRef, p.Name}
		i, ok := index[k]
		if !ok {
			index[k] = len(last)
			last = append(last, check)
			continue
		}
		old := last[i].Properties
		if cmp.Or(cmp.Compare(p.Attempt, old.Attempt), p.StartedAt.Compare(old.StartedAt)) > 0 {
			last[i] = check
		}
	}
	return last
}
