package status

import (
	"bytes"
	"cmp"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/ai-workkit/work-bot/recheck"
)

// IssueBlocked는 우선순위 설정으로 정하는 사실이다.
const IssueBlocked Kind = "issue_blocked"

// Reason은 이슈를 위로 올린 까닭이다.
type Reason string

const (
	Blocked    Reason = "blocked"
	DueSoon    Reason = "due_soon"
	Unassigned Reason = "unassigned"
)

// Row는 현황판의 이슈 하나다. Reasons는 앞선 것부터 적는다.
type Row struct {
	Issue
	Reasons []Reason
}

// Section은 현황판의 팀 하나다.
type Section struct {
	ID      string
	Name    string
	Rows    []Row
	Facts   []Fact // 이슈에 이어지지 않는 팀의 사실
	Dropped int    // 근거가 없어 버린 행
}

// Priority는 검사를 통과한 우선순위 설정이다.
type Priority struct {
	labels, statuses []string
	dueWithin        int
}

type filePriority struct {
	Version int `yaml:"version"`
	Blocked struct {
		Labels   *[]string `yaml:"labels"`
		Statuses *[]string `yaml:"statuses"`
	} `yaml:"blocked"`
	DueWithinDays *int `yaml:"due_within_days"`
}

//go:embed priority.yaml
var defaultPriority []byte

// DefaultPriority는 바이너리에 든 priority.yaml을 읽는다.
func DefaultPriority() (*Priority, error) {
	return LoadPriority(defaultPriority)
}

// LoadPriority는 우선순위 설정을 읽고 검사한다. 항목의 문제는 모두 모아 돌려준다.
func LoadPriority(data []byte) (*Priority, error) {
	var file filePriority
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&file); err != nil {
		return nil, fmt.Errorf("우선순위 설정 읽기: %w", err)
	}
	var next yaml.Node
	if err := dec.Decode(&next); !errors.Is(err, io.EOF) {
		return nil, errors.New("우선순위 설정: 문서는 하나만 둠")
	}

	var errs []error
	if file.Version != 1 {
		errs = append(errs, fmt.Errorf("version은 1이어야 함: %d", file.Version))
	}
	names := func(field string, list *[]string) []string {
		if list == nil {
			errs = append(errs, fmt.Errorf("%s가 필요함. 없으면 빈 목록을 적음", field))
			return nil
		}
		for i, name := range *list {
			if strings.TrimSpace(name) == "" {
				errs = append(errs, fmt.Errorf("%s[%d]이 비어 있음", field, i))
			}
			if slices.Contains((*list)[:i], name) {
				errs = append(errs, fmt.Errorf("%s[%d] %q 중복", field, i, name))
			}
		}
		return *list
	}
	p := &Priority{labels: names("blocked.labels", file.Blocked.Labels), statuses: names("blocked.statuses", file.Blocked.Statuses)}
	switch days := file.DueWithinDays; {
	case days == nil:
		errs = append(errs, errors.New("due_within_days가 필요함"))
	case *days < 0:
		errs = append(errs, fmt.Errorf("due_within_days는 0 이상: %d", *days))
	default:
		p.dueWithin = *days
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return p, nil
}

// Arrange는 근거 없는 행을 버리고 이슈를 우선순위로 세운다. 마감은 asOf의 날짜(KST)에서 센다.
func (p *Priority) Arrange(team Team, asOf time.Time) Section {
	s := Section{ID: team.ID, Name: team.Name}
	s.Facts, s.Dropped = supported(team.Facts)
	for _, issue := range team.Issues {
		row := Row{Issue: issue}
		var blocked []Fact
		if !issue.Done {
			row.Reasons, blocked = p.reasons(issue, asOf)
		}
		var dropped int
		row.Facts, dropped = supported(slices.Concat(blocked, issue.Facts))
		s.Dropped += dropped
		s.Rows = append(s.Rows, row)
	}
	slices.SortStableFunc(s.Rows, func(a, b Row) int {
		return cmp.Or(cmp.Compare(a.rank(), b.rank()), compareDue(a.Due, b.Due), cmp.Compare(a.Key, b.Key))
	})
	return s
}

// reasons는 끝나지 않은 이슈를 올릴 까닭과, 막혔으면 그 사실이다.
func (p *Priority) reasons(issue Issue, asOf time.Time) (reasons []Reason, blocked []Fact) {
	var by []string
	for _, label := range p.labels {
		if slices.Contains(issue.Labels, label) {
			by = append(by, "라벨 "+label)
		}
	}
	if slices.Contains(p.statuses, issue.Status) {
		by = append(by, "상태 "+issue.Status)
	}
	if len(by) > 0 {
		reasons = append(reasons, Blocked)
		blocked = []Fact{{
			Subject: issue.ID, Kind: IssueBlocked, Text: "막힘: " + strings.Join(by, ", "),
			At: issue.ObservedAt, Evidence: issue.ID,
		}}
	}
	if !issue.Due.IsZero() {
		y, m, d := asOf.In(recheck.KST).Date()
		if limit := time.Date(y, m, d+p.dueWithin, 0, 0, 0, 0, recheck.KST); !issue.Due.After(limit) {
			reasons = append(reasons, DueSoon)
		}
	}
	if issue.Unassigned {
		reasons = append(reasons, Unassigned)
	}
	return reasons, blocked
}

func (r Row) rank() int {
	order := []Reason{Blocked, DueSoon, Unassigned}
	if len(r.Reasons) == 0 {
		return len(order)
	}
	return slices.Index(order, r.Reasons[0])
}

// compareDue는 마감이 이른 것을 앞에, 마감이 없는 것을 뒤에 둔다.
func compareDue(a, b time.Time) int {
	switch {
	case a.IsZero() == b.IsZero():
		return a.Compare(b)
	case a.IsZero():
		return 1
	}
	return -1
}

// evidenceOf는 종류마다 근거가 될 객체 id의 접두사와, 언제 했는지가 있어야 하는지다.
var evidenceOf = map[Kind]struct {
	prefix string
	event  bool
}{
	IssueState:      {"issue:", false},
	IssueDue:        {"issue:", false},
	IssueUnassigned: {"issue:", false},
	IssueBlocked:    {"issue:", false},
	PROpen:          {"pr:", false},
	PRUnknown:       {"pr:", false},
	PRMerged:        {"pr:", true},
	PRClosed:        {"pr:", true},
	CheckFailed:     {"check_run:", true},
	ThreadOpen:      {"thread:", true},
}

// supported는 근거가 있는 행만 남기고 버린 수를 센다.
func supported(facts []Fact) (kept []Fact, dropped int) {
	for _, f := range facts {
		want, known := evidenceOf[f.Kind]
		id, ok := strings.CutPrefix(f.Evidence, want.prefix)
		if !known || !ok || id == "" || (want.event && f.At.IsZero()) {
			dropped++
			continue
		}
		kept = append(kept, f)
	}
	return kept, dropped
}
