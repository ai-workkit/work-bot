package status

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	testToken = "fake.token.value"
	noObjects = `{"objects":[],"next":""}`
)

// ontology는 고정 응답을 저장된 질의의 경로로 주는 가짜 온톨로지다. 열쇠는 <질의>?<쿼리>다.
type ontology struct {
	status  map[string]int
	answers map[string]string
	asked   []string
}

// newOntology의 응답은 저장된 질의의 정의처럼 끝나지 않은 이슈만 준다.
func newOntology(t *testing.T) *ontology {
	t.Helper()
	var f file
	if err := json.Unmarshal([]byte(fixture(t)), &f); err != nil {
		t.Fatal(err)
	}
	var issues struct {
		Objects []json.RawMessage `json:"objects"`
		Next    string            `json:"next"`
	}
	if err := json.Unmarshal(f.Teams[0].Issues, &issues); err != nil {
		t.Fatal(err)
	}
	issues.Objects = issues.Objects[:2]
	open, err := json.Marshal(issues)
	if err != nil {
		t.Fatal(err)
	}
	o := &ontology{status: map[string]int{}, answers: map[string]string{
		"board-team?team=payments":   string(f.Teams[0].Team),
		"board-issues?team=payments": string(open),
	}}
	for _, id := range []string{"I_example1", "I_example2"} {
		o.answers["board-issue-prs?issue="+id] = string(f.Teams[0].ByIssue["issue:"+id].PullRequests)
		o.answers["board-issue-checks?issue="+id] = string(f.Teams[0].ByIssue["issue:"+id].CheckRuns)
	}
	return o
}

func (o *ontology) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/v1/queries/") + "?" + r.URL.RawQuery
	o.asked = append(o.asked, name)
	answer, ok := o.answers[name]
	switch {
	case r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer "+testToken:
		w.WriteHeader(http.StatusUnauthorized)
		answer = `{"code":"unauthorized"}`
	case !ok:
		w.WriteHeader(http.StatusNotFound)
		answer = `{"code":"unknown_query"}`
	case o.status[name] != 0:
		w.Header().Set("Location", "/v1/queries/board-issue-prs?issue=I_example2") // 3xx일 때만 뜻이 있음
		w.WriteHeader(o.status[name])
	}
	_, _ = w.Write([]byte(answer))
}

func (o *ontology) collect(t *testing.T, token string) ([]byte, []Failure, error) {
	t.Helper()
	server := httptest.NewServer(o)
	defer server.Close()
	c, err := NewCollector(server.URL, token, []string{"payments"})
	if err != nil {
		t.Fatal(err)
	}
	return c.Collect(t.Context(), utc(21, 23, 30))
}

func TestCollect(t *testing.T) {
	o := newOntology(t)
	data, failures, err := o.collect(t, testToken)
	if err != nil || failures != nil {
		t.Fatalf("실패 = %+v, 오류 = %v", failures, err)
	}
	want := []string{
		"board-team?team=payments", "board-issues?team=payments",
		"board-issue-prs?issue=I_example1", "board-issue-checks?issue=I_example1",
		"board-issue-prs?issue=I_example2", "board-issue-checks?issue=I_example2",
	}
	if !slices.Equal(o.asked, want) {
		t.Errorf("부른 질의 = %q", o.asked)
	}
	got, full := read(t, string(data)), read(t, fixture(t))
	if !got.AsOf.Equal(full.AsOf) || !got.Collection.ThreadsUnasked || len(got.Teams) != 1 {
		t.Fatalf("%+v", got)
	}
	if want := full.Teams[0].Issues[:2]; !reflect.DeepEqual(got.Teams[0].Issues, want) || got.Teams[0].ID != "team:payments" || len(got.Teams[0].Facts) != 0 {
		t.Errorf("팀 = %+v", got.Teams[0])
	}
	if strings.Contains(string(data), testToken) {
		t.Error("수집 파일에 토큰이 있음")
	}
}

// 토큰이 틀리거나 권한 밖이면 나머지를 부르지 않는다.
func TestCollectDenied(t *testing.T) {
	const issues = "board-issues?team=payments"
	for name, tt := range map[string]struct {
		token, body string
		status      int
		want        string
		asked       int
	}{
		"token":       {"other", "", 0, "board-team unauthorized", 1},
		"not_allowed": {testToken, `{"code":"query_not_allowed"}`, 403, "board-issues query_not_allowed", 2},
		"subject":     {testToken, `{"code":"unknown_subject"}`, 403, "board-issues unknown_subject", 2},
		"proxy":       {testToken, `<html>planted</html>`, 403, "board-issues http_403", 2},
		"planted":     {testToken, `{"code":"planted text"}`, 401, "board-issues http_401", 2},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOntology(t)
			if tt.status != 0 {
				o.status[issues], o.answers[issues] = tt.status, tt.body
			}
			data, failures, err := o.collect(t, tt.token)
			if !errors.Is(err, ErrDenied) || !strings.HasSuffix(err.Error(), tt.want) || data != nil || failures != nil || len(o.asked) != tt.asked {
				t.Errorf("내용 = %q, 실패 = %+v, 오류 = %v, 부른 질의 = %q", data, failures, err, o.asked)
			}
		})
	}
}

func TestCollectFailures(t *testing.T) {
	const team, issues = "board-team?team=payments", "board-issues?team=payments"
	const prs, checks = "board-issue-prs?issue=I_example1", "board-issue-checks?issue=I_example2"
	const atPRs, atChecks = "teams[0]/issue:I_example1/pull_requests", "teams[0]/issue:I_example2/check_runs"
	stale := func(s string) string { return strings.Replace(s, `"stale": false`, `"stale": true`, 1) }
	for name, tt := range map[string]struct {
		edit func(o *ontology)
		want []Failure
	}{
		"stale_team": {func(o *ontology) { o.answers[team] = stale(o.answers[team]) }, []Failure{{"teams[0]/team", "stale"}}},
		"stale_pr":   {func(o *ontology) { o.answers[prs] = stale(o.answers[prs]) }, []Failure{{atPRs, "stale"}}},
		"timeout":    {func(o *ontology) { o.status[checks], o.answers[checks] = 504, `{"code":"query_timeout"}` }, []Failure{{atChecks, "query_timeout"}}},
		"too_many":   {func(o *ontology) { o.status[issues], o.answers[issues] = 422, `{"code":"too_many_objects"}` }, []Failure{{"teams[0]/issues", "too_many_objects"}}},
		"html":       {func(o *ontology) { o.status[prs], o.answers[prs] = 502, `<html>planted</html>` }, []Failure{{atPRs, "http_502"}}},
		"not_json":   {func(o *ontology) { o.answers[prs] = `planted` }, []Failure{{atPRs, "bad_answer"}}},
		"redirect":   {func(o *ontology) { o.status[prs] = 302 }, []Failure{{atPRs, "http_302"}}},
		"no_team":    {func(o *ontology) { o.answers[team] = noObjects }, []Failure{{"teams[0]/team", "bad_answer"}}},
		"other_team": {func(o *ontology) {
			o.answers[team] = strings.Replace(o.answers[team], `"slug": "payments"`, `"slug": "other"`, 1)
		}, []Failure{{"teams[0]/team", "bad_answer"}}},
		"old_id": {func(o *ontology) {
			o.answers[issues] = strings.ReplaceAll(o.answers[issues], "I_example1", "I_example1==")
		},
			[]Failure{{"teams[0]/issue:I_example1==/pull_requests", "bad_id"}, {"teams[0]/issue:I_example1==/check_runs", "bad_id"}}},
		"every_failure": {func(o *ontology) { delete(o.answers, prs); o.answers[checks] = `{}` }, []Failure{{atPRs, "unknown_query"}, {atChecks, "bad_answer"}}},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOntology(t)
			tt.edit(o)
			data, failures, err := o.collect(t, testToken)
			if err != nil || data != nil || !reflect.DeepEqual(failures, tt.want) {
				t.Errorf("내용 = %.60q, 실패 = %+v, 오류 = %v", data, failures, err)
			}
		})
	}
}

func TestCollectUnreachable(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	c, err := NewCollector(server.URL, testToken, []string{"payments"})
	if err != nil {
		t.Fatal(err)
	}
	want := []Failure{{"teams[0]/team", "unreachable"}, {"teams[0]/issues", "unreachable"}}
	if data, failures, err := c.Collect(t.Context(), time.Now()); err != nil || data != nil || !reflect.DeepEqual(failures, want) {
		t.Errorf("내용 = %q, 실패 = %+v, 오류 = %v", data, failures, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if data, _, err := c.Collect(ctx, time.Now()); !errors.Is(err, context.Canceled) || data != nil {
		t.Errorf("내용 = %q, 오류 = %v", data, err)
	}
}

func TestNewCollectorRejects(t *testing.T) {
	const base = "https://ontology.example"
	for name, tt := range map[string]struct {
		base, token string
		teams       []string
	}{
		"plain_http":    {"http://ontology.example", testToken, []string{"a"}},
		"localhost":     {"http://localhost:20000", testToken, []string{"a"}},
		"user":          {"https://user@ontology.example", testToken, []string{"a"}},
		"path":          {base + "/v1", testToken, []string{"a"}},
		"query":         {base + "?a=b", testToken, []string{"a"}},
		"no_host":       {"https://", testToken, []string{"a"}},
		"no_token":      {base, "", []string{"a"}},
		"token_newline": {base, "a\nb", []string{"a"}},
		"empty_team":    {base, testToken, []string{"a", ""}},
		"team_id":       {base, testToken, []string{"team:a"}},
		"same_team":     {base, testToken, []string{"a", "a"}},
	} {
		if _, err := NewCollector(tt.base, tt.token, tt.teams); err == nil || (tt.token != "" && strings.Contains(err.Error(), tt.token)) {
			t.Errorf("%s: 오류 = %v", name, err)
		}
	}
	if _, err := NewCollector(base+"/", testToken, []string{"a", "b"}); err != nil {
		t.Error(err)
	}
}

// 묻지 않았다고 적은 파일에 응답이 있으면 어느 쪽이 맞는지 모른다.
func TestReadThreadsUnasked(t *testing.T) {
	data := replaced(t, `"teams": [`, `"threads_unasked": true, "teams": [`)
	if got := read(t, data).Collection.Failures; !reflect.DeepEqual(got, []Failure{{"teams[0]/threads", "bad_answer"}}) {
		t.Errorf("실패 = %+v", got)
	}
}

func TestPageThreadsUnasked(t *testing.T) {
	for _, unasked := range []bool{false, true} {
		html, err := Board{Collection: Collection{ThreadsUnasked: unasked}}.HTML()
		if err != nil || strings.Contains(string(html), "팀 방의 스레드는 묻지 않음") != unasked {
			t.Errorf("%v: %v\n%s", unasked, err, html)
		}
	}
}
