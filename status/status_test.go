package status

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ai-workkit/work-bot/recheck"
)

func fixture(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/collection.json")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func read(t *testing.T, data string) Snapshot {
	t.Helper()
	s, err := Read(strings.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// replaced는 고정 응답에서 old가 처음 나온 곳을 바꾼다.
func replaced(t *testing.T, old, new string) string {
	t.Helper()
	data := fixture(t)
	if !strings.Contains(data, old) {
		t.Fatalf("고정 응답에 %q가 없음", old)
	}
	return strings.Replace(data, old, new, 1)
}

func utc(day, hour, minute int) time.Time {
	return time.Date(2026, 12, day, hour, minute, 0, 0, time.UTC)
}

// sameTimes는 시각의 시간대를 UTC로 맞춰 비교할 수 있게 한다.
func sameTimes(facts []Fact) []Fact {
	for i := range facts {
		facts[i].At = facts[i].At.UTC()
	}
	return facts
}

func TestRead(t *testing.T) {
	s := read(t, fixture(t))
	if !s.AsOf.Equal(utc(21, 23, 30)) || len(s.Teams) != 1 {
		t.Fatalf("as_of = %v, 팀 = %d", s.AsOf, len(s.Teams))
	}
	want := Collection{Objects: 16, Stale: 1, Oldest: utc(21, 19, 0)}
	if got := s.Collection; !reflect.DeepEqual(got, want) {
		t.Errorf("수집 상태 = %+v", got)
	}

	team := s.Teams[0]
	if team.ID != "team:payments" || team.Name != "결제" || len(team.Issues) != 3 {
		t.Fatalf("팀 = %q %q, 이슈 %d", team.ID, team.Name, len(team.Issues))
	}
	if want := []Fact{
		{"team:payments", ThreadOpen, "팀 방에 해결 표시가 없는 스레드", time.Date(2026, 12, 20, 3, 6, 40, 0, time.UTC), "thread:C00000001/1766200000.000100"},
	}; !reflect.DeepEqual(sameTimes(team.Facts), want) {
		t.Errorf("팀 사실 = %+v", team.Facts)
	}

	seen := utc(21, 23, 20)
	const one, two, three = "issue:I_example1", "issue:I_example2", "issue:I_example3"
	for i, want := range [][]Fact{
		{
			{one, IssueState, "상태 open", seen, one},
			{one, PRMerged, "PR #12 병합: 재시도 추가", utc(21, 6, 30), "pr:R_example#12"},
			{one, PROpen, "PR #13 열림: 재시도 간격", seen, "pr:R_example#13"},
			{one, CheckFailed, "점검 lint 실패(timed_out)", utc(21, 7, 5), "check_run:CR_4"},
		},
		{
			{two, IssueState, "상태 open", seen, two},
			{two, IssueDue, "마감 2026-12-23", seen, two},
			{two, IssueUnassigned, "담당자가 비어 있음", seen, two},
			{two, PROpen, "PR #14 초안: 누락 재현", seen, "pr:R_example#14"},
			{two, PRClosed, "PR #15 병합 없이 닫힘: 다른 방법", utc(20, 1, 0), "pr:R_example#15"},
			{two, PRUnknown, "PR #16 상태를 모름: 옮긴 PR", seen, "pr:R_example#16"},
		},
		{{three, IssueState, "상태 closed", utc(21, 19, 0), three}},
	} {
		if got := sameTimes(team.Issues[i].Facts); !reflect.DeepEqual(got, want) {
			t.Errorf("이슈 %d의 사실 = %+v", i+1, got)
		}
	}

	issue := team.Issues[1]
	issue.Facts = nil
	issue.ObservedAt = issue.ObservedAt.UTC()
	if want := (Issue{
		ID: two, Key: "acme/api#2", Title: "정산 파일 <b>누락</b>", URL: "https://tracker.example/acme/api/2", Status: "open",
		Labels: []string{"bug"}, Due: time.Date(2026, 12, 23, 0, 0, 0, 0, recheck.KST), Unassigned: true, ObservedAt: seen,
	}); !reflect.DeepEqual(issue, want) {
		t.Errorf("이슈 = %+v", issue)
	}
	if !team.Issues[2].Done || team.Issues[0].Unassigned {
		t.Errorf("끝남 = %v, 담당 없음 = %v", team.Issues[2].Done, team.Issues[0].Unassigned)
	}
}

func TestReadHasNoPeople(t *testing.T) {
	data := fixture(t)
	out, err := json.Marshal(read(t, data))
	if err != nil {
		t.Fatal(err)
	}
	for _, person := range []string{"person:assignee-1", "person:reporter-1", "author-login"} {
		if !strings.Contains(data, person) {
			t.Fatalf("고정 응답에 %q가 없음", person)
		}
		if strings.Contains(string(out), person) {
			t.Errorf("읽은 값에 %q가 있음", person)
		}
	}
}

func TestCollectionFailures(t *testing.T) {
	const empty = `{"objects": [], "next": ""}`
	minimal := func(team, issues, byIssue string) string {
		return `{"as_of":"2026-12-22T08:30:00+09:00","teams":[{"team":` + team + `,"issues":` + issues + `,"threads":` + empty + `,"by_issue":` + byIssue + `}]}`
	}
	const team = `{"objects":[{"type":"Team","id":"team:a","observed_at":"2026-12-21T20:00:00Z","stale":false,"properties":{"name":"a","slug":"a"}}],"next":""}`
	if s := read(t, minimal(team, empty, `{}`)); len(s.Collection.Failures) != 0 {
		t.Fatalf("빈 결과가 실패: %+v", s.Collection.Failures)
	}
	tests := map[string]struct {
		data string
		want []Failure
	}{
		"error_body": {minimal(team, `{"code":"query_timeout"}`, `{}`), []Failure{{"teams[0]/issues", "query_timeout"}}},
		"next_page":  {minimal(team, `{"objects":[],"next":"abc"}`, `{}`), []Failure{{"teams[0]/issues", "incomplete"}}},
		"no_next":    {minimal(team, `{"objects":[]}`, `{}`), []Failure{{"teams[0]/issues", "bad_answer"}}},
		"no_objects": {minimal(team, `{"next":""}`, `{}`), []Failure{{"teams[0]/issues", "bad_answer"}}},
		"counts":     {minimal(team, `{"counts":[]}`, `{}`), []Failure{{"teams[0]/issues", "bad_answer"}}},
		"null":       {minimal(team, `null`, `{}`), []Failure{{"teams[0]/issues", "missing"}}},
		"no_team":    {minimal(empty, empty, `{}`), []Failure{{"teams[0]/team", "bad_answer"}}},
		"other_type": {replaced(t, `"type": "PullRequest"`, `"type": "Commit"`), []Failure{{"teams[0]/issue:I_example1/pull_requests", "bad_answer"}}},
		"unknown_issue": {minimal(team, empty, `{"issue:x":{"pull_requests":`+empty+`,"check_runs":`+empty+`}}`),
			[]Failure{{"teams[0]/issue:x", "bad_answer"}}},
		"every_failure": {minimal(`{"code":"query_unavailable"}`, `{"code":"too_many_objects"}`, `{}`),
			[]Failure{{"teams[0]/team", "query_unavailable"}, {"teams[0]/issues", "too_many_objects"}}},
		"no_property":    {replaced(t, `"assignee"`, `"assignee_old"`), []Failure{{"teams[0]/issues", "bad_answer"}}},
		"wrong_property": {replaced(t, `"draft": false`, `"draft": "no"`), []Failure{{"teams[0]/issue:I_example1/pull_requests", "bad_answer"}}},
		"wrong_due":      {replaced(t, `"2026-12-23"`, `"12/23"`), []Failure{{"teams[0]/issues", "bad_answer"}}},
		"unknown_state":  {replaced(t, `"state": "merged"`, `"state": "queued"`), []Failure{{"teams[0]/issue:I_example1/pull_requests", "bad_answer"}}},
		"no_stale":       {replaced(t, `"stale": true`, `"stale_old": true`), []Failure{{"teams[0]/issues", "bad_answer"}}},
		"no_observed_at": {replaced(t, `"observed_at"`, `"observed"`), []Failure{{"teams[0]/team", "bad_answer"}}},
		"no_by_issue": {replaced(t, `"issue:I_example3": {`, `"issue:I_example3": {}, "issue:I_example4": {`), []Failure{
			{"teams[0]/issue:I_example3/pull_requests", "missing"}, {"teams[0]/issue:I_example3/check_runs", "missing"},
			{"teams[0]/issue:I_example4", "bad_answer"},
		}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := read(t, tt.data).Collection.Failures; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("실패 = %+v", got)
			}
		})
	}
}

func TestReadRejectsFile(t *testing.T) {
	for name, data := range map[string]string{
		"empty":         ``,
		"no_as_of":      `{"teams":[{}]}`,
		"no_teams":      `{"as_of":"2026-12-22T08:30:00+09:00","teams":[]}`,
		"unknown_field": `{"as_of":"2026-12-22T08:30:00+09:00","teams":[{}],"x":1}`,
		"extra_value":   `{"as_of":"2026-12-22T08:30:00+09:00","teams":[{}]} {}`,
	} {
		if _, err := Read(strings.NewReader(data)); err == nil {
			t.Errorf("%s: 오류 없음", name)
		}
	}
}
