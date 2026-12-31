package status

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	callTimeout = 15 * time.Second // 온톨로지의 기한은 길어야 10초다
	maxAnswer   = 32 << 20
)

// 온톨로지가 code를 주지 않은 실패의 까닭이다.
const (
	codeUnreachable = "unreachable"
	codeTooLarge    = "too_large"
	codeBadID       = "bad_id" // 질의의 파라미터로 보낼 수 없는 id
	codeStale       = "stale"  // 출처와 맞춘 지 오래된 객체가 든 응답
)

// ErrDenied는 토큰이 틀리거나 만료됐거나 권한 밖의 질의라는 뜻이다. 나머지 질의를 부르지 않는다.
var ErrDenied = errors.New("온톨로지가 거부함")

var (
	teamSlug = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`) // 저장된 질의의 string 파라미터
	issueID  = regexp.MustCompile(`^issue:([A-Za-z0-9._-]{1,128})$`)
)

// Collector는 저장된 질의로 수집 파일을 만든다. 모델을 부르는 프로세스에서 쓰지 않는다.
type Collector struct {
	base  string
	token string
	teams []string // slug
	http  *http.Client
}

// NewCollector의 base는 https://<호스트>나 http://127.0.0.1:<포트>다. token은 query 범위의 wltoken.v1이다.
func NewCollector(base, token string, teams []string) (Collector, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" ||
		(u.Scheme != "https" && (u.Scheme != "http" || u.Hostname() != "127.0.0.1")) {
		return Collector{}, errors.New("온톨로지 주소는 https://<호스트>나 http://127.0.0.1:<포트>여야 함")
	}
	if token == "" || strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return Collector{}, errors.New("토큰이 비었거나 형식이 틀림")
	}
	for i, slug := range teams {
		if !teamSlug.MatchString(slug) || slices.Contains(teams[:i], slug) {
			return Collector{}, fmt.Errorf("팀의 slug가 아니거나 두 번 적음: %q", slug)
		}
	}
	return Collector{u.Scheme + "://" + u.Host, token, teams, &http.Client{
		Timeout:       callTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// Collect는 팀마다 묻고 Read가 읽을 파일의 내용을 돌려준다. 쓰지 못한 응답이 있으면 내용 없이 실패만 돌려준다.
// 방의 스레드를 묻는 저장된 질의가 없어 묻지 않았다고 적는다.
func (c Collector) Collect(ctx context.Context, now time.Time) ([]byte, []Failure, error) {
	f := file{AsOf: now, ThreadsUnasked: true}
	for _, slug := range c.teams {
		t, err := c.team(ctx, slug)
		if err != nil {
			return nil, nil, err
		}
		f.Teams = append(f.Teams, t)
	}
	data, err := json.Marshal(f)
	if err != nil {
		return nil, nil, err
	}
	s, err := Read(bytes.NewReader(data))
	if err != nil {
		return nil, nil, err
	}
	failures := s.Collection.Failures
	for i, t := range s.Teams {
		if t.ID != "" && t.slug != c.teams[i] {
			failures = append(failures, Failure{fmt.Sprintf("teams[%d]/team", i), codeBadAnswer})
		}
	}
	if len(failures) > 0 {
		return nil, failures, nil
	}
	return data, nil, nil
}

func (c Collector) team(ctx context.Context, slug string) (teamFile, error) {
	t := teamFile{ByIssue: map[string]issueFile{}}
	var err error
	if t.Team, err = c.ask(ctx, "board-team", "team", slug); err != nil {
		return t, err
	}
	if t.Issues, err = c.ask(ctx, "board-issues", "team", slug); err != nil {
		return t, err
	}
	// 읽지 못한 응답이면 이슈가 없다. 실패는 다 모은 뒤 Read가 적는다.
	issues, _ := parse[issueProperties]("Issue", t.Issues)
	for _, issue := range issues {
		var f issueFile
		if id := issueID.FindStringSubmatch(issue.ID); id == nil {
			f = issueFile{failed(codeBadID), failed(codeBadID)}
		} else {
			if f.PullRequests, err = c.ask(ctx, "board-issue-prs", "issue", id[1]); err != nil {
				return t, err
			}
			if f.CheckRuns, err = c.ask(ctx, "board-issue-checks", "issue", id[1]); err != nil {
				return t, err
			}
		}
		t.ByIssue[issue.ID] = f
	}
	return t, nil
}

func failed(code string) json.RawMessage {
	body, _ := json.Marshal(map[string]string{"code": code}) // 글자의 map이라 실패하지 않는다
	return body
}

// ask는 저장된 질의 하나를 부른다. 쓰지 못한 응답은 {"code": ...}로 바꾸고, 더 부를 수 없을 때만 오류를 돌려준다.
func (c Collector) ask(ctx context.Context, query, param, value string) (json.RawMessage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/v1/queries/"+query+"?"+url.Values{param: {value}}.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%s: %w", query, ctx.Err())
		}
		return failed(codeUnreachable), nil
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	switch {
	case err != nil && ctx.Err() != nil:
		return nil, fmt.Errorf("%s: %w", query, ctx.Err())
	case err != nil:
		return failed(codeUnreachable), nil
	case len(body) > maxAnswer:
		return failed(codeTooLarge), nil
	}
	var answer struct {
		Code    string `json:"code"`
		Objects []struct {
			Stale *bool `json:"stale"`
		} `json:"objects"`
	}
	valid := json.Unmarshal(body, &answer) == nil
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("%w: %s %s", ErrDenied, query, knownCode(answer.Code, resp.StatusCode))
	case resp.StatusCode != http.StatusOK:
		return failed(knownCode(answer.Code, resp.StatusCode)), nil
	case !valid:
		return failed(codeBadAnswer), nil
	}
	for _, o := range answer.Objects {
		if o.Stale != nil && *o.Stale {
			return failed(codeStale), nil
		}
	}
	return body, nil
}

var codeText = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// knownCode는 응답의 code가 코드의 모양일 때만 쓴다. 중간의 프록시가 보낸 글을 그대로 옮기지 않는다.
func knownCode(code string, status int) string {
	if codeText.MatchString(code) {
		return code
	}
	return fmt.Sprintf("http_%d", status)
}
