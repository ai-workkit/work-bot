package status

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestFailurePage(t *testing.T) {
	got, err := NewOutage(utc(21, 23, 30), []Failure{{"teams[0]/issues", "query_timeout"}, {"teams[1]/team", "stale"}}, nil).HTML()
	if err != nil {
		t.Fatal(err)
	}
	const path = "testdata/failed.html"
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

// 까닭은 정한 문구로만 적는다. 오류의 글을 옮기지 않는다.
func TestFailurePageCause(t *testing.T) {
	for name, tt := range map[string]struct {
		err  error
		want string
	}{
		"denied":  {fmt.Errorf("%w: planted", ErrDenied), "온톨로지가 수집을 거부함"},
		"timeout": {fmt.Errorf("planted: %w", context.DeadlineExceeded), "정한 시간 안에 수집하지 못함"},
		"other":   {errors.New("planted"), "수집하지 못함"},
	} {
		t.Run(name, func(t *testing.T) {
			data, err := NewOutage(utc(21, 23, 30), nil, tt.err).HTML()
			if err != nil || !strings.Contains(string(data), "<li>"+tt.want+"</li>") || strings.Contains(string(data), "planted") {
				t.Errorf("%v\n%s", err, data)
			}
		})
	}
}

func TestFailurePageEscapesAndCaps(t *testing.T) {
	failures := []Failure{{`teams[0]/issue:"><script>alert(1)</script>/pull_requests`, "stale"}}
	for i := range 30 {
		failures = append(failures, Failure{fmt.Sprintf("teams[%d]/team", i), "unreachable"})
	}
	data, err := NewOutage(utc(21, 23, 30), failures, nil).HTML()
	if err != nil {
		t.Fatal(err)
	}
	html := string(data)
	if strings.Contains(html, "<script") || !strings.Contains(html, "&lt;script&gt;") {
		t.Error("이스케이프하지 않음")
	}
	if n := strings.Count(html, "unreachable"); n != maxListed-1 || !strings.Contains(html, "쓰지 못한 응답 31개") || !strings.Contains(html, "11개는 적지 않음") {
		t.Errorf("적은 수 = %d\n%s", n, html)
	}
}
