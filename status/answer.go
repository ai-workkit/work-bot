// Package status는 온톨로지 질의 응답에서 현황판의 사실을 뽑고 요약, 순서, 게시할 파일을 만든다.
// 질의는 Collector만 부른다. 예약 실행과 게시는 하지 않는다. 형식과 정한 이유는 docs/design/v0.3.md에 있다.
package status

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"time"
)

// 응답을 쓰지 못한 까닭이다. 온톨로지가 오류를 주면 그 code를 그대로 쓴다.
const (
	codeMissing    = "missing"    // 수집 파일에 응답이 없음
	codeBadAnswer  = "bad_answer" // 계약과 다른 응답
	codeIncomplete = "incomplete" // 다음 쪽이 남은 응답
)

// Failure는 쓰지 못한 응답 하나다. 응답의 글은 담지 않는다.
type Failure struct {
	Query string // <팀 순서>/<자리>. 이슈마다 묻는 응답은 <팀 순서>/<이슈 id>/<자리>
	Code  string
}

// Collection은 맨 위에 적을 수집 상태다.
type Collection struct {
	Objects  int
	Stale    int       // 출처와 맞춘 지 오래된 객체
	Oldest   time.Time // 온톨로지가 다시 읽는 객체 가운데 가장 오래된 확인 시각. 없으면 0
	Failures []Failure
	// ThreadsUnasked는 팀 방의 스레드를 묻지 않았다는 뜻이다. 스레드가 없는 것과 다르다.
	ThreadsUnasked bool
}

// file은 수집 파일이다. 응답 자리에는 온톨로지가 준 본문을 받은 그대로 둔다.
type file struct {
	AsOf           time.Time  `json:"as_of"`
	ThreadsUnasked bool       `json:"threads_unasked,omitzero"` // 참이면 threads가 없어야 함
	Teams          []teamFile `json:"teams"`
}

type teamFile struct {
	Team    json.RawMessage      `json:"team"`
	Issues  json.RawMessage      `json:"issues"`
	Threads json.RawMessage      `json:"threads,omitempty"`
	ByIssue map[string]issueFile `json:"by_issue"`
}

type issueFile struct {
	PullRequests json.RawMessage `json:"pull_requests"`
	CheckRuns    json.RawMessage `json:"check_runs"`
}

func readFile(r io.Reader) (file, error) {
	var f file
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return file{}, fmt.Errorf("수집 파일 읽기: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return file{}, errors.New("수집 파일: 값이 더 있음")
	}
	if f.AsOf.IsZero() || len(f.Teams) == 0 {
		return file{}, errors.New("수집 파일: as_of와 teams가 필요함")
	}
	return f, nil
}

// object는 응답의 객체 하나다. P는 쓰는 속성만 가진다.
type object[P any] struct {
	ID         string
	ObservedAt time.Time
	Stale      *bool // 온톨로지가 다시 읽지 않는 객체는 nil
	Properties P
}

// decode는 응답 하나를 읽고 수집 상태에 더한다. 쓰지 못하면 Failures에 적고 nil을 돌려준다.
func decode[P any](c *Collection, query, objectType string, body json.RawMessage) []object[P] {
	objects, code := parse[P](objectType, body)
	if code != "" {
		c.fail(query, code)
		return nil
	}
	c.Objects += len(objects)
	for _, o := range objects {
		if o.Stale == nil {
			continue // 확인 시각이 오래된 것이 정상이다
		}
		if *o.Stale {
			c.Stale++
		}
		if c.Oldest.IsZero() || o.ObservedAt.Before(c.Oldest) {
			c.Oldest = o.ObservedAt
		}
	}
	return objects
}

func (c *Collection) fail(query, code string) {
	c.Failures = append(c.Failures, Failure{query, code})
}

// parse는 응답 본문을 읽는다. 모르는 필드는 무시하고 없는 필드는 거부한다. 쓰지 못하면 code가 있다.
func parse[P any](objectType string, body json.RawMessage) (objects []object[P], code string) {
	if len(body) == 0 || string(body) == "null" {
		return nil, codeMissing
	}
	var answer struct {
		Code    string             `json:"code"`
		Objects *[]json.RawMessage `json:"objects"`
		Next    *string            `json:"next"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return nil, codeBadAnswer
	}
	switch {
	case answer.Code != "":
		return nil, answer.Code
	case answer.Objects == nil || answer.Next == nil:
		return nil, codeBadAnswer
	case *answer.Next != "":
		return nil, codeIncomplete
	}
	objects = make([]object[P], 0, len(*answer.Objects)) // 빈 응답은 실패의 nil과 다르다
	for _, raw := range *answer.Objects {
		o, err := parseObject[P](objectType, raw)
		if err != nil {
			return nil, codeBadAnswer
		}
		objects = append(objects, o)
	}
	return objects, ""
}

var errObject = errors.New("계약과 다른 객체")

func parseObject[P any](objectType string, raw json.RawMessage) (object[P], error) {
	var o struct {
		Type       string                     `json:"type"`
		ID         *string                    `json:"id"`
		ObservedAt time.Time                  `json:"observed_at"`
		Stale      json.RawMessage            `json:"stale"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(raw, &o); err != nil {
		return object[P]{}, err
	}
	if o.Type != objectType || o.ID == nil || o.ObservedAt.IsZero() || len(o.Stale) == 0 {
		return object[P]{}, errObject
	}
	out := object[P]{ID: *o.ID, ObservedAt: o.ObservedAt}
	if err := json.Unmarshal(o.Stale, &out.Stale); err != nil {
		return object[P]{}, err
	}
	// 없는 키를 빈 값으로 읽으면 없는 사실이 생긴다. 값이 없는 속성은 null로 온다.
	for _, f := range reflect.VisibleFields(reflect.TypeFor[P]()) {
		if _, ok := o.Properties[f.Tag.Get("json")]; !ok {
			return object[P]{}, errObject
		}
	}
	var whole struct {
		Properties P `json:"properties"`
	}
	if err := json.Unmarshal(raw, &whole); err != nil {
		return object[P]{}, err
	}
	out.Properties = whole.Properties
	return out, nil
}
