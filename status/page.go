package status

import (
	"bytes"
	_ "embed"
	"errors"
	"html/template"
	"net/url"
	"time"

	"github.com/ai-workkit/work-bot/recheck"
)

// ErrCollection은 쓰지 못한 응답이 있어 게시할 파일을 만들지 않았다는 뜻이다.
var ErrCollection = errors.New("쓰지 못한 온톨로지 응답이 있어 게시하지 않음")

// Board는 게시할 현황판 한 장이다.
type Board struct {
	AsOf       time.Time
	Collection Collection
	Teams      []TeamBoard
}

// TeamBoard는 팀 하나의 사실과 요약이다. 요약하지 못했으면 Summary가 비어 있다.
type TeamBoard struct {
	Section
	Summary Summary
}

// Dropped는 근거가 없어 버린 행의 합이다.
func (b Board) Dropped() int {
	total := 0
	for _, t := range b.Teams {
		total += t.Dropped
	}
	return total
}

//go:embed page.html
var pageHTML string

var reasonLabels = map[Reason]string{Blocked: "막힘", DueSoon: "마감 임박", Unassigned: "담당 비어 있음"}

var clocks = template.FuncMap{
	"day":   func(t time.Time) string { return t.In(recheck.KST).Format(time.DateOnly) },
	"clock": func(t time.Time) string { return t.In(recheck.KST).Format("2006-01-02 15:04") },
}

var page = template.Must(template.New("page").Funcs(clocks).Funcs(template.FuncMap{
	"stamp": func(t time.Time) string { return t.In(recheck.KST).Format(time.RFC3339) },
	"label": func(r Reason) string { return reasonLabels[r] },
	"event": func(k Kind) bool { return evidenceOf[k].event },
	"link": func(raw string) bool {
		u, err := url.Parse(raw)
		return err == nil && u.Scheme == "https" && u.Hostname() != ""
	},
}).Parse(pageHTML))

// HTML은 스크립트와 외부 자원이 없는 한 장짜리 문서를 만든다. 값은 모두 html/template이 이스케이프한다.
func (b Board) HTML() ([]byte, error) {
	if len(b.Collection.Failures) > 0 {
		return nil, ErrCollection
	}
	var buf bytes.Buffer
	if err := page.Execute(&buf, b); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
