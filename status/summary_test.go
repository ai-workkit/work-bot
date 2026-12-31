package status

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/ai-workkit/work-bot/classify"
	"github.com/ai-workkit/work-bot/model"
)

type fakeModel struct {
	text string
	err  error
	got  []classify.Request
}

func (*fakeModel) Model() model.Ref {
	return model.Ref{Provider: "example-provider", Name: "example-model"}
}

func (f *fakeModel) Complete(_ context.Context, r classify.Request) (classify.Response, error) {
	f.got = append(f.got, r)
	return classify.Response{Text: f.text, Model: "example-model-1", InputTokens: 7, OutputTokens: 3}, f.err
}

func summarizer(f *fakeModel) Summarizer {
	return Summarizer{Completer: f, Scope: model.Scope{DataScope: "internal"}, Checker: CitationRule{}}
}

func fixtureSection(t *testing.T) Section {
	t.Helper()
	p, err := DefaultPriority()
	if err != nil {
		t.Fatal(err)
	}
	s := read(t, fixture(t))
	return p.Arrange(s.Teams[0], s.AsOf)
}

func TestSummarizeRequest(t *testing.T) {
	f := &fakeModel{text: `{"sentences":[]}`}
	summary, calls, err := summarizer(f).Summarize(context.Background(), fixtureSection(t))
	if err != nil || !reflect.DeepEqual(summary, Summary{}) {
		t.Fatalf("요약 = %+v, 오류 = %v", summary, err)
	}
	if len(f.got) != 1 {
		t.Fatalf("부른 수 = %d", len(f.got))
	}
	const user = `{"facts":[` +
		`{"id":"f1","text":"acme/api#2 정산 파일 \u003cb\u003e누락\u003c/b\u003e: 상태 open"},` +
		`{"id":"f2","text":"acme/api#2: 마감 2026-12-23"},` +
		`{"id":"f3","text":"acme/api#2: 담당자가 비어 있음"},` +
		`{"id":"f4","text":"acme/api#2: PR #14 초안: 누락 재현"},` +
		`{"id":"f5","text":"acme/api#2: PR #15 병합 없이 닫힘: 다른 방법"},` +
		`{"id":"f6","text":"acme/api#2: PR #16 상태를 모름: 옮긴 PR"},` +
		`{"id":"f7","text":"acme/api#1 결제 재시도: 상태 open"},` +
		`{"id":"f8","text":"acme/api#1: PR #12 병합: 재시도 추가"},` +
		`{"id":"f9","text":"acme/api#1: PR #13 열림: 재시도 간격"},` +
		`{"id":"f10","text":"acme/api#1: 점검 lint 실패(timed_out)"},` +
		`{"id":"f11","text":"acme/api#3 문서 정리: 상태 closed"},` +
		`{"id":"f12","text":"팀 방에 해결 표시가 없는 스레드"}]}`
	r := f.got[0]
	if r.User != user {
		t.Errorf("User = %s", r.User)
	}
	if r.System != summaryInstructions || string(r.Schema) != summarySchema || r.MaxOutputTokens != 1000 {
		t.Errorf("요청 = %+v", r)
	}
	if len(calls) != 1 || calls[0].End.Before(calls[0].Start) || calls[0].Start.IsZero() {
		t.Fatalf("호출 = %+v", calls)
	}
	want := model.Call{
		Step: "status_summary", Ref: f.Model(), ResponseModel: "example-model-1",
		Start: calls[0].Start, End: calls[0].End, InputTokens: 7, OutputTokens: 3,
	}
	if calls[0] != want {
		t.Errorf("호출 = %+v", calls[0])
	}
}

func TestSummarizeRemovesUnsupported(t *testing.T) {
	section := fixtureSection(t)
	f := &fakeModel{text: `{"sentences":[` +
		`{"facts":["f8","f9"],"text":"재시도 PR이 병합됐고 간격 PR이 열려 있다."},` +
		`{"facts":[],"text":"리뷰를 마쳤다."},` +
		`{"facts":["f99"],"text":"배포했다."},` +
		`{"facts":["f8","f99"],"text":"병합하고 배포했다."},` +
		`{"facts":null,"text":"모두 끝났다."}]}`}
	summary, _, err := summarizer(f).Summarize(context.Background(), section)
	if err != nil {
		t.Fatal(err)
	}
	facts := section.Rows[1].Facts
	want := Summary{
		Sentences: []Sentence{{"재시도 PR이 병합됐고 간격 PR이 열려 있다.", []Fact{facts[1], facts[2]}}},
		Removed:   4,
	}
	if !reflect.DeepEqual(summary, want) {
		t.Errorf("요약 = %+v", summary)
	}
}

type fakeChecker struct {
	ok  bool
	err error
}

func (c fakeChecker) Supported(context.Context, string, []Fact) (bool, error) { return c.ok, c.err }

func TestSummarizeUsesChecker(t *testing.T) {
	const text = `{"sentences":[{"facts":["f1"],"text":"문장"}]}`
	s := summarizer(&fakeModel{text: text})
	s.Checker = fakeChecker{ok: false}
	summary, _, err := s.Summarize(context.Background(), fixtureSection(t))
	if err != nil || len(summary.Sentences) != 0 || summary.Removed != 1 {
		t.Errorf("요약 = %+v, 오류 = %v", summary, err)
	}
	broken := errors.New("synthetic_down")
	s.Checker = fakeChecker{ok: true, err: broken}
	summary, calls, err := s.Summarize(context.Background(), fixtureSection(t))
	if !errors.Is(err, broken) || len(summary.Sentences) != 0 || len(calls) != 1 {
		t.Errorf("요약 = %+v, 호출 = %d, 오류 = %v", summary, len(calls), err)
	}
}

func TestSummarizeScope(t *testing.T) {
	f := &fakeModel{text: `{"sentences":[]}`}
	for _, scope := range []model.Scope{{}, {DataScope: "customer"}} {
		s := summarizer(f)
		s.Scope = scope
		if _, calls, err := s.Summarize(context.Background(), fixtureSection(t)); !errors.Is(err, model.ErrScope) || calls != nil {
			t.Errorf("%q: 호출 = %v, 오류 = %v", scope.DataScope, calls, err)
		}
	}
	if len(f.got) != 0 {
		t.Errorf("범위 밖에서 부른 수 = %d", len(f.got))
	}
}

func TestSummarizeNoFacts(t *testing.T) {
	f := &fakeModel{}
	if summary, calls, err := summarizer(f).Summarize(context.Background(), Section{}); err != nil || calls != nil || !reflect.DeepEqual(summary, Summary{}) {
		t.Errorf("요약 = %+v, 호출 = %v, 오류 = %v", summary, calls, err)
	}
	if len(f.got) != 0 {
		t.Errorf("부른 수 = %d", len(f.got))
	}
}

func TestSummarizeLimitsFacts(t *testing.T) {
	section := Section{Facts: make([]Fact, 203)}
	f := &fakeModel{text: `{"sentences":[{"facts":["f200"],"text":"있음"},{"facts":["f201"],"text":"없음"}]}`}
	summary, _, err := summarizer(f).Summarize(context.Background(), section)
	if err != nil || summary.Omitted != 3 || len(summary.Sentences) != 1 || summary.Removed != 1 {
		t.Errorf("요약 = %+v, 오류 = %v", summary, err)
	}
	if n := strings.Count(f.got[0].User, `"id"`); n != 200 {
		t.Errorf("보낸 사실 = %d", n)
	}
}

func TestSummarizeRejects(t *testing.T) {
	const secret = "비밀 제목"
	for name, text := range map[string]string{
		"empty":       ``,
		"not_object":  `["비밀 제목"]`,
		"no_key":      `{}`,
		"null":        `{"sentences":null}`,
		"unknown_key": `{"sentences":[],"note":"비밀 제목"}`,
		"unknown_in":  `{"sentences":[{"facts":["f1"],"text":"비밀 제목","x":1}]}`,
		"blank_text":  `{"sentences":[{"facts":["f1"],"text":" "}]}`,
		"number_id":   `{"sentences":[{"facts":[1],"text":"비밀 제목"}]}`,
		"trailing":    `{"sentences":[]} 비밀 제목`,
		"code_fence":  "```json\n{}\n```",
	} {
		t.Run(name, func(t *testing.T) {
			summary, calls, err := summarizer(&fakeModel{text: text}).Summarize(context.Background(), fixtureSection(t))
			if err == nil || !reflect.DeepEqual(summary, Summary{}) || len(calls) != 1 {
				t.Fatalf("요약 = %+v, 호출 = %d, 오류 = %v", summary, len(calls), err)
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("오류 문구에 응답 글: %v", err)
			}
		})
	}
	down := &fakeModel{err: fmt.Errorf("synthetic_down")}
	if _, calls, err := summarizer(down).Summarize(context.Background(), fixtureSection(t)); err == nil || len(calls) != 1 {
		t.Errorf("모델 오류: 호출 = %d, 오류 = %v", len(calls), err)
	}
}
