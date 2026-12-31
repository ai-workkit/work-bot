package status

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func readLabels(t *testing.T, data string) Labels {
	t.Helper()
	l, err := ReadLabels(strings.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func fixtureLabels(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/labels.json")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestScore(t *testing.T) {
	recall, precision, err := readLabels(t, fixtureLabels(t)).Score(fixtureBoard(t))
	if err != nil {
		t.Fatal(err)
	}
	// 라벨 여섯 가운데 넷을 실음. 없는 PR 하나와 현황판이 다루지 않는 사실 하나를 놓침.
	if recall != (Ratio{4, 6}) || recall.String() != "0.67 (4/6)" {
		t.Errorf("재현율 = %v", recall)
	}
	// 실린 여섯은 이슈 1의 넷, 이슈 3의 하나, 팀의 하나. 점검 실패와 스레드는 라벨에 없음. 표본이 아닌 이슈 2는 세지 않음.
	if precision != (Ratio{4, 6}) {
		t.Errorf("정밀도 = %v", precision)
	}
}

func TestScoreDenominators(t *testing.T) {
	const head = `{"as_of":"2026-12-22T08:30:00+09:00","sampled":["issue:I_example1"],"facts":[`
	board := fixtureBoard(t)
	recall, precision, err := readLabels(t, head+`]}`).Score(board)
	if err != nil || recall.String() != "표본 없음" || precision != (Ratio{0, 4}) {
		t.Errorf("사실 없는 표본: 재현율 = %v, 정밀도 = %v, 오류 = %v", recall, precision, err)
	}

	only := `{"subject":"issue:I_example1","kind":"pr_merged","evidence":"pr:R_example#12"}]}`
	recall, precision, err = readLabels(t, head+only).Score(board)
	if err != nil || recall != (Ratio{1, 1}) || precision != (Ratio{1, 4}) {
		t.Errorf("재현율 = %v, 정밀도 = %v, 오류 = %v", recall, precision, err)
	}

	// 같은 이슈가 두 팀에 있어도 사실은 한 번 센다.
	twice := board
	twice.Teams = append(twice.Teams, board.Teams[0])
	if _, precision, err = readLabels(t, head+only).Score(twice); err != nil || precision != (Ratio{1, 4}) {
		t.Errorf("두 팀의 정밀도 = %v, 오류 = %v", precision, err)
	}
}

func TestScoreRejects(t *testing.T) {
	labels := fixtureLabels(t)
	board := fixtureBoard(t)
	late := readLabels(t, strings.Replace(labels, "08:30:00", "08:31:00", 1))
	if _, _, err := late.Score(board); err == nil {
		t.Error("다른 때의 라벨로 채점함")
	}
	stray := readLabels(t, strings.Replace(labels, `"team:payments"`, `"team:other"`, 1))
	if _, _, err := stray.Score(board); err == nil {
		t.Error("수집 파일에 없는 표본으로 채점함")
	}
	board.Collection.Failures = []Failure{{"teams[0]/issues", "query_timeout"}}
	if _, _, err := readLabels(t, labels).Score(board); !errors.Is(err, ErrCollection) {
		t.Errorf("수집 실패 = %v", err)
	}
}

func TestReadLabelsRejects(t *testing.T) {
	labels := fixtureLabels(t)
	for name, change := range map[string][2]string{
		"no_as_of":      {`"as_of": "2026-12-22T08:30:00+09:00",`, ``},
		"no_sample":     {`["issue:I_example1", "issue:I_example3", "team:payments"]`, `[]`},
		"sample_twice":  {`"issue:I_example3", `, `"issue:I_example1", "issue:I_example3", `},
		"not_sampled":   {`"issue:I_example3", `, ``},
		"unknown_kind":  {`"pr_merged"`, `"reviewed"`},
		"no_evidence":   {`"manual/1"`, `""`},
		"only_prefix":   {`"pr:R_example#12"`, `"pr:"`},
		"other_prefix":  {`"pr:R_example#12"`, `"issue:I_example1"`},
		"fact_twice":    {`"pr:R_example#17"`, `"pr:R_example#13"`},
		"unknown_field": {`"as_of"`, `"by": "x", "as_of"`},
	} {
		data := strings.Replace(labels, change[0], change[1], 1)
		if data == labels {
			t.Fatalf("%s: 바뀐 것이 없음", name)
		}
		if _, err := ReadLabels(strings.NewReader(data)); err == nil {
			t.Errorf("%s: 오류 없음", name)
		}
	}
	if _, err := ReadLabels(strings.NewReader(labels + "{}")); err == nil {
		t.Error("뒤에 붙은 값: 오류 없음")
	}
}
