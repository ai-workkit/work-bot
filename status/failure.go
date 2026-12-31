package status

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"time"
)

// maxListed는 실패 알림에 적는 응답 수의 상한이다. 온톨로지가 내려가면 이슈마다 실패가 생긴다.
const maxListed = 20

//go:embed failed.html
var failedHTML string

var failedPage = template.Must(template.New("failed").Funcs(clocks).Parse(failedHTML))

// Outage는 현황판을 내지 못한 날의 알림이다. 사실은 싣지 않는다.
type Outage struct {
	At       time.Time // 수집을 시작한 시각
	Cause    string
	Failures []Failure
	Omitted  int
}

// NewOutage는 쓰지 못한 응답이나 수집을 멈춘 오류로 알림을 만든다. 오류의 글은 옮기지 않는다.
func NewOutage(at time.Time, failures []Failure, err error) Outage {
	o := Outage{At: at, Cause: "수집하지 못함", Failures: failures[:min(len(failures), maxListed)]}
	o.Omitted = len(failures) - len(o.Failures)
	switch {
	case len(failures) > 0:
		o.Cause = fmt.Sprintf("쓰지 못한 응답 %d개", len(failures))
	case errors.Is(err, ErrDenied):
		o.Cause = "온톨로지가 수집을 거부함"
	case errors.Is(err, context.DeadlineExceeded):
		o.Cause = "정한 시간 안에 수집하지 못함"
	}
	return o
}

// HTML은 현황판과 같은 규칙의 한 장짜리 문서를 만든다.
func (o Outage) HTML() ([]byte, error) {
	var buf bytes.Buffer
	if err := failedPage.Execute(&buf, o); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
