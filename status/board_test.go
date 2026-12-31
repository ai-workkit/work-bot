package status

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ai-workkit/work-bot/recheck"
)

func priority(t *testing.T, labels, statuses, days string) *Priority {
	t.Helper()
	p, err := LoadPriority([]byte("version: 1\nblocked:\n  labels: " + labels + "\n  statuses: " + statuses + "\ndue_within_days: " + days + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func due(day int) time.Time { return time.Date(2026, 12, day, 0, 0, 0, 0, recheck.KST) }

func TestArrangeDropsUnsupported(t *testing.T) {
	at := utc(21, 1, 0)
	kept := []Fact{
		{"issue:a", PRMerged, "근거 있음", at, "pr:R#1"},
		{"issue:a", PROpen, "상태는 때가 없어도 됨", time.Time{}, "pr:R#2"},
	}
	unsupported := []Fact{
		{"issue:a", PRMerged, "id 없음", at, ""},
		{"issue:a", PRMerged, "접두사뿐", at, "pr:"},
		{"issue:a", PRMerged, "다른 유형", at, "issue:a"},
		{"issue:a", PRMerged, "때를 모름", time.Time{}, "pr:R#3"},
		{"issue:a", CheckFailed, "때를 모름", time.Time{}, "check_run:1"},
		{"issue:a", "reviewed", "모르는 종류", at, "pr:R#1"},
	}
	team := Team{
		ID: "team:a", Name: "a",
		Issues: []Issue{{ID: "issue:a", Facts: append(append([]Fact{}, unsupported...), kept...)}},
		Facts:  []Fact{{"team:a", ThreadOpen, "id 없음", at, ""}, {"team:a", ThreadOpen, "근거 있음", at, "thread:C/1"}},
	}
	s := priority(t, "[]", "[]", "0").Arrange(team, at)
	if !reflect.DeepEqual(s.Rows[0].Facts, kept) {
		t.Errorf("이슈 사실 = %+v", s.Rows[0].Facts)
	}
	if len(s.Facts) != 1 || s.Facts[0].Evidence != "thread:C/1" {
		t.Errorf("팀 사실 = %+v", s.Facts)
	}
	if s.Dropped != len(unsupported)+1 {
		t.Errorf("버린 행 = %d", s.Dropped)
	}
}

func TestArrangeDropsMergeWithoutTime(t *testing.T) {
	p, err := DefaultPriority()
	if err != nil {
		t.Fatal(err)
	}
	whole := read(t, fixture(t))
	if s := p.Arrange(whole.Teams[0], whole.AsOf); s.Dropped != 0 {
		t.Fatalf("고정 응답에서 버린 행 = %d", s.Dropped)
	}
	cut := read(t, replaced(t, `"merged_at": "2026-12-21T06:30:00+00:00"`, `"merged_at": null`))
	s := p.Arrange(cut.Teams[0], cut.AsOf)
	if s.Dropped != 1 {
		t.Errorf("버린 행 = %d", s.Dropped)
	}
	for _, row := range s.Rows {
		for _, f := range row.Facts {
			if f.Kind == PRMerged {
				t.Errorf("때를 모르는 병합이 남음: %+v", f)
			}
		}
	}
}

func TestArrangeOrder(t *testing.T) {
	issues := []Issue{
		{Key: "a#1"},
		{Key: "a#2", Unassigned: true},
		{Key: "a#3", Due: due(25)},
		{Key: "a#4", Due: due(24), Unassigned: true},
		{Key: "a#5", Due: due(26)},
		{Key: "a#6", Due: due(1)},
		{Key: "a#7", Labels: []string{"x", "blocked"}},
		{Key: "a#8", Status: "waiting", Due: due(23)},
		{Key: "a#9", Labels: []string{"blocked"}, Status: "waiting", Due: due(1), Unassigned: true, Done: true},
		{Key: "a#0", Unassigned: true},
		{Key: "a#10", Labels: []string{"Blocked"}},
	}
	for i := range issues {
		issues[i].ID = "issue:" + issues[i].Key
	}
	// 12월 22일 00:30 KST. UTC로는 21일이다.
	asOf := utc(21, 15, 30)
	s := priority(t, "[blocked]", "[waiting]", "3").Arrange(Team{Issues: issues}, asOf)

	type line struct {
		key     string
		reasons []Reason
	}
	var got []line
	for _, row := range s.Rows {
		got = append(got, line{row.Key, row.Reasons})
	}
	want := []line{
		{"a#8", []Reason{Blocked, DueSoon}},
		{"a#7", []Reason{Blocked}},
		{"a#6", []Reason{DueSoon}},
		{"a#4", []Reason{DueSoon, Unassigned}},
		{"a#3", []Reason{DueSoon}},
		{"a#0", []Reason{Unassigned}},
		{"a#2", []Reason{Unassigned}},
		{"a#9", nil}, // 끝난 이슈
		{"a#5", nil}, // 나흘 뒤
		{"a#1", nil},
		{"a#10", nil}, // 글자가 다른 라벨
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("순서 = %v", got)
	}
	if s.Dropped != 0 {
		t.Errorf("버린 행 = %d", s.Dropped)
	}
}

func TestArrangeBlockedFact(t *testing.T) {
	seen := utc(21, 1, 0)
	issue := Issue{ID: "issue:a", Status: "waiting", Labels: []string{"blocked"}, ObservedAt: seen}
	s := priority(t, "[blocked, stuck]", "[waiting]", "3").Arrange(Team{Issues: []Issue{issue}}, seen)
	want := []Fact{{"issue:a", IssueBlocked, "막힘: 라벨 blocked, 상태 waiting", seen, "issue:a"}}
	if !reflect.DeepEqual(s.Rows[0].Facts, want) {
		t.Errorf("사실 = %+v", s.Rows[0].Facts)
	}
}

func TestDefaultPriority(t *testing.T) {
	p, err := DefaultPriority()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.labels) != 0 || len(p.statuses) != 0 || p.dueWithin != 3 {
		t.Errorf("기본 설정 = %+v", p)
	}
}

func TestLoadPriorityRejects(t *testing.T) {
	const ok = "version: 1\nblocked:\n  labels: [a]\n  statuses: [b]\ndue_within_days: 0\n"
	if _, err := LoadPriority([]byte(ok)); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string][2]string{
		"version":       {"version: 1", "version: 2"},
		"unknown_field": {"version: 1", "version: 1\nx: 1"},
		"two_documents": {"due_within_days: 0\n", "due_within_days: 0\n---\nversion: 1\n"},
		"no_labels":     {"  labels: [a]\n", ""},
		"no_statuses":   {"  statuses: [b]\n", ""},
		"no_days":       {"due_within_days: 0\n", ""},
		"minus_days":    {"due_within_days: 0", "due_within_days: -1"},
		"blank_name":    {"[a]", "[' ']"},
		"twice":         {"[b]", "[b, b]"},
	} {
		if _, err := LoadPriority([]byte(strings.Replace(ok, change[0], change[1], 1))); err == nil {
			t.Errorf("%s: 오류 없음", name)
		}
	}
}
