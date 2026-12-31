package status

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"os"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "status/testdata의 HTML 스냅샷을 다시 씀")

func fixtureBoard(t *testing.T) Board {
	t.Helper()
	s := read(t, fixture(t))
	section := fixtureSection(t)
	f := &fakeModel{text: `{"sentences":[{"facts":["f8","f9"],"text":"재시도 PR이 병합됐고 간격 PR이 열려 있다."},{"facts":[],"text":"리뷰를 마쳤다."}]}`}
	summary, _, err := summarizer(f).Summarize(context.Background(), section)
	if err != nil {
		t.Fatal(err)
	}
	return Board{AsOf: s.AsOf, Collection: s.Collection, Teams: []TeamBoard{{section, summary}}}
}

func TestPage(t *testing.T) {
	got, err := fixtureBoard(t).HTML()
	if err != nil {
		t.Fatal(err)
	}
	const path = "testdata/page.html"
	if *update {
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s와 다름:\n%s", path, got)
	}
}

func TestPageEscapes(t *testing.T) {
	const attack = `"><script>alert(1)</script>`
	at := utc(21, 1, 0)
	facts := []Fact{{attack, IssueState, "문장" + attack, at, "issue:" + attack}}
	row := func(url string) Row {
		return Row{Issue: Issue{Key: "k" + attack, Title: "t" + attack, URL: url, Facts: facts}}
	}
	board := Board{AsOf: at, Teams: []TeamBoard{{
		Section: Section{Name: "n" + attack, Facts: facts, Rows: []Row{
			row("javascript:alert(1)"), row("http://plain.example/1"), row("//no-scheme.example"), row("https:///no-host"),
			row(`https://ok.example/` + attack),
		}},
		Summary: Summary{Sentences: []Sentence{{"s" + attack, facts}}},
	}}}
	data, err := board.HTML()
	if err != nil {
		t.Fatal(err)
	}
	html := string(data)
	for _, bad := range []string{"<script", `"><`, "javascript:", "plain.example", "no-scheme", "no-host", "ZgotmplZ"} {
		if strings.Contains(html, bad) {
			t.Errorf("%q가 그대로 있음", bad)
		}
	}
	if n := strings.Count(html, "<a href="); n != 1 {
		t.Errorf("링크 = %d", n)
	}
	// 이름, 팀 사실 문장과 근거, 이슈 다섯의 키·제목·문장·근거, 요약 문장과 근거
	if n := strings.Count(html, "&lt;script&gt;"); n != 1+2+5*4+2 {
		t.Errorf("이스케이프한 곳 = %d", n)
	}
}

func TestPageStopsOnFailure(t *testing.T) {
	board := fixtureBoard(t)
	board.Collection.Failures = []Failure{{"teams[0]/issues", "query_timeout"}}
	if data, err := board.HTML(); !errors.Is(err, ErrCollection) || data != nil {
		t.Errorf("문서 %d바이트, 오류 = %v", len(data), err)
	}
}

func TestPageWithoutSummary(t *testing.T) {
	board := fixtureBoard(t)
	board.Teams[0].Summary = Summary{}
	board.Collection = Collection{}
	data, err := board.HTML()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<p>요약 없음</p>", "가장 오래된 확인 없음"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("%q가 없음", want)
		}
	}
}
