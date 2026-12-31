package status

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// OtherFact는 현황판이 다루지 않는 사실의 라벨이다. 재현율의 분모에만 든다.
const OtherFact Kind = "other"

// FactKey는 사실 하나를 가르는 값이다. 문장의 표현과 시각은 견주지 않는다.
type FactKey struct {
	Subject  string `json:"subject"`
	Kind     Kind   `json:"kind"`
	Evidence string `json:"evidence"`
}

// Labels는 사람이 표본 이슈와 팀을 직접 보고 적은 맞는 사실이다.
type Labels struct {
	AsOf    time.Time `json:"as_of"`
	Sampled []string  `json:"sampled"`
	Facts   []FactKey `json:"facts"`
}

// Ratio는 맞힌 수와 분모다.
type Ratio struct{ Hit, Of int }

func (r Ratio) String() string {
	if r.Of == 0 {
		return "표본 없음"
	}
	return fmt.Sprintf("%.2f (%d/%d)", float64(r.Hit)/float64(r.Of), r.Hit, r.Of)
}

// ReadLabels는 라벨 파일을 읽고 검사한다. 항목의 문제는 모두 모아 돌려준다.
func ReadLabels(r io.Reader) (Labels, error) {
	var l Labels
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		return Labels{}, fmt.Errorf("라벨 파일 읽기: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Labels{}, errors.New("라벨 파일: 값이 더 있음")
	}
	var errs []error
	if l.AsOf.IsZero() {
		errs = append(errs, errors.New("as_of가 필요함"))
	}
	if len(l.Sampled) == 0 {
		errs = append(errs, errors.New("sampled가 비어 있음"))
	}
	for i, id := range l.Sampled {
		if slices.Contains(l.Sampled[:i], id) {
			errs = append(errs, fmt.Errorf("sampled[%d] %q 중복", i, id))
		}
	}
	for i, f := range l.Facts {
		want, known := evidenceOf[f.Kind]
		switch {
		case !known && f.Kind != OtherFact:
			errs = append(errs, fmt.Errorf("facts[%d]: 모르는 kind %q", i, f.Kind))
		case f.Evidence == want.prefix || !strings.HasPrefix(f.Evidence, want.prefix):
			errs = append(errs, fmt.Errorf("facts[%d]: %s의 evidence가 아님: %q", i, f.Kind, f.Evidence))
		}
		if !slices.Contains(l.Sampled, f.Subject) {
			errs = append(errs, fmt.Errorf("facts[%d]: sampled에 없는 subject %q", i, f.Subject))
		}
		if slices.Contains(l.Facts[:i], f) {
			errs = append(errs, fmt.Errorf("facts[%d] 중복", i))
		}
	}
	if len(errs) > 0 {
		return Labels{}, errors.Join(errs...)
	}
	return l, nil
}

// Score는 현황판에 실린 사실을 라벨과 견준다. 표본에 든 이슈와 팀만 센다.
func (l Labels) Score(b Board) (recall, precision Ratio, err error) {
	if len(b.Collection.Failures) > 0 {
		return Ratio{}, Ratio{}, ErrCollection
	}
	if !l.AsOf.Equal(b.AsOf) {
		return Ratio{}, Ratio{}, fmt.Errorf("라벨의 as_of %s가 수집 파일의 %s와 다름", l.AsOf.Format(time.RFC3339), b.AsOf.Format(time.RFC3339))
	}
	onBoard := map[string]bool{}
	shown := map[FactKey]bool{}
	add := func(id string, facts []Fact) {
		onBoard[id] = true
		if !slices.Contains(l.Sampled, id) {
			return
		}
		for _, f := range facts {
			shown[FactKey{f.Subject, f.Kind, f.Evidence}] = true
		}
	}
	for _, t := range b.Teams {
		add(t.ID, t.Facts)
		for _, row := range t.Rows {
			add(row.ID, row.Facts)
		}
	}
	for _, id := range l.Sampled {
		if !onBoard[id] {
			return Ratio{}, Ratio{}, fmt.Errorf("수집 파일에 없는 표본: %q", id)
		}
	}
	hit := 0
	for _, f := range l.Facts {
		if shown[f] {
			hit++
		}
	}
	return Ratio{hit, len(l.Facts)}, Ratio{hit, len(shown)}, nil
}
