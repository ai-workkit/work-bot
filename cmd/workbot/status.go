package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ai-workkit/work-bot/classify"
	"github.com/ai-workkit/work-bot/model"
	"github.com/ai-workkit/work-bot/recheck"
	"github.com/ai-workkit/work-bot/status"
)

// fixedSummaries는 팀 id마다 요약 응답을 적은 파일이다. 모델을 부르지 않는다.
type fixedSummaries struct {
	Provider string                       `json:"provider"`
	Name     string                       `json:"name"`
	Teams    map[string]classify.Response `json:"teams"`
}

func (f fixedSummaries) completer(team string) classify.Completer {
	c := fixedCompleter{Provider: f.Provider, Name: f.Name, Error: "고정 응답이 없는 팀"}
	if res, ok := f.Teams[team]; ok {
		c.Response = &res
	}
	return c
}

func readSnapshot(path string) (s status.Snapshot, err error) {
	f, err := os.Open(path)
	if err != nil {
		return s, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	return status.Read(f)
}

// readToken은 토큰 파일을 읽는다. 그룹 쓰기나 다른 사용자 권한이 있으면 거부한다.
func readToken(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o027 != 0 {
		return "", errors.New("그룹 쓰기와 다른 사용자 권한이 없는 일반 파일이어야 함")
	}
	data, err := os.ReadFile(path)
	return strings.TrimSuffix(string(data), "\n"), err
}

// statusCollect는 온톨로지의 저장된 질의를 불러 status가 읽을 수집 파일을 만든다. 모델을 부르지 않는다.
func statusCollect(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fail := failTo(stderr)

	var base, tokenPath, teams, out string
	var timeout time.Duration
	var failurePage bool
	flags := flag.NewFlagSet("status-collect", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&base, "ontology", "", "온톨로지 API의 주소")
	flags.StringVar(&tokenPath, "token-file", "", "query 범위의 봇 토큰 파일")
	flags.StringVar(&teams, "teams", "", "팀의 slug. 쉼표로 여럿")
	flags.StringVar(&out, "out", "out", "수집 파일을 쓸 폴더")
	flags.DurationVar(&timeout, "timeout", 5*time.Minute, "모든 질의의 기한")
	flags.BoolVar(&failurePage, "failure-page", false, "수집하지 못하면 게시할 실패 알림을 --out에 쓴다")
	if err := parseFlags(flags, args, "ontology", "token-file", "teams", "out"); err != nil {
		return fail(exitUsage, err)
	}
	token, err := readToken(tokenPath)
	if err != nil {
		return fail(exitUsage, fmt.Errorf("--token-file: %w", err))
	}
	collector, err := status.NewCollector(base, token, strings.Split(teams, ","))
	if err != nil {
		return fail(exitUsage, err)
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	now := time.Now().Truncate(time.Second)
	data, failures, err := collector.Collect(ctx, now)
	if len(failures) > 0 {
		printFailures(stderr, failures)
		err = status.ErrCollection
	}
	if err != nil {
		code := fail(exitHandle, fmt.Errorf("수집 중단: %w", err))
		if failurePage {
			return saveOutage(out, status.NewOutage(now, failures, err), code, fail)
		}
		return code
	}
	path := filepath.Join(out, "answers-"+now.In(recheck.KST).Format("2006-01-02T150405")+".json")
	if err := createFile(path, data); err != nil {
		return fail(exitRecord, fmt.Errorf("수집 파일 저장: %w", err))
	}
	_, _ = fmt.Fprintln(stdout, path)
	return exitOK
}

// saveOutage는 실패 알림을 쓰고 code를 돌려준다. 쓰지 못하면 exitRecord다.
func saveOutage(out string, o status.Outage, code int, fail func(int, error) int) int {
	if err := writeOutage(out, o); err != nil {
		return fail(exitRecord, fmt.Errorf("실패 알림 저장: %w", err))
	}
	return code
}

func printFailures(w io.Writer, failures []status.Failure) {
	for _, f := range failures {
		_, _ = fmt.Fprintln(w, "수집 실패:", f.Query, f.Code)
	}
}

// statusBoard는 현황판이나 실패 알림의 HTML 파일을 만든다. 게시는 하지 않는다.
func statusBoard(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fail := failTo(stderr)

	var answersPath, summariesPath, out string
	var scope model.Scope
	var failurePage bool
	flags := flag.NewFlagSet("status", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&answersPath, "answers", "", "온톨로지 질의 응답을 모은 수집 파일")
	flags.StringVar(&scope.DataScope, "data-scope", "", "데이터 범위. internal이나 customer")
	flags.StringVar(&summariesPath, "summarizer", "", "팀마다 고정 요약 응답을 적은 JSON 파일")
	flags.StringVar(&out, "out", "out", "HTML을 쓸 폴더")
	flags.BoolVar(&failurePage, "failure-page", false, "쓰지 못한 응답이 있으면 게시할 실패 알림을 --out에 쓴다")
	if err := parseFlags(flags, args, "answers", "data-scope", "out"); err != nil {
		return fail(exitUsage, err)
	}

	snapshot, err := readSnapshot(answersPath)
	if err != nil {
		return fail(exitUsage, fmt.Errorf("--answers: %w", err))
	}
	var summaries *fixedSummaries
	if summariesPath != "" {
		if err := decodeFile(summariesPath, &summaries); err != nil {
			return fail(exitUsage, fmt.Errorf("--summarizer: %w", err))
		}
	}
	priority, err := status.DefaultPriority()
	if err != nil {
		return fail(exitUsage, err)
	}
	if failures := snapshot.Collection.Failures; len(failures) > 0 {
		printFailures(stderr, failures)
		code := fail(exitHandle, fmt.Errorf("게시 중단: %w", status.ErrCollection))
		if failurePage {
			return saveOutage(out, status.NewOutage(snapshot.AsOf, failures, nil), code, fail)
		}
		return code
	}

	board := status.Board{AsOf: snapshot.AsOf, Collection: snapshot.Collection}
	issues, removed := 0, 0
	for _, team := range snapshot.Teams {
		t := status.TeamBoard{Section: priority.Arrange(team, snapshot.AsOf)}
		if summaries != nil {
			s := status.Summarizer{Completer: summaries.completer(team.ID), Scope: scope, Checker: status.CitationRule{}}
			// 요약하지 못해도 사실은 게시한다.
			if t.Summary, _, err = s.Summarize(ctx, t.Section); err != nil {
				_, _ = fmt.Fprintf(stderr, "%s 요약 없음: %v\n", team.ID, err)
			}
		}
		issues += len(t.Rows)
		removed += t.Summary.Removed
		board.Teams = append(board.Teams, t)
	}
	data, err := board.HTML()
	if err != nil {
		return fail(exitHandle, err)
	}
	if err := createFile(boardPath(out, snapshot.AsOf), data); err != nil {
		return fail(exitRecord, fmt.Errorf("현황판 저장: %w", err))
	}
	if err := removeOutage(out, snapshot.AsOf); err != nil {
		return fail(exitRecord, fmt.Errorf("실패 알림 지우기: %w", err))
	}
	day := snapshot.AsOf.In(recheck.KST).Format(time.DateOnly)
	_, _ = fmt.Fprintf(stdout, "%s 이슈 %d건, 버린 행 %d건, 지운 문장 %d건\n", day, issues, board.Dropped(), removed)
	return exitOK
}

// statusEval은 사람이 적은 표본 라벨로 현황판 사실의 재현율과 정밀도를 센다.
func statusEval(args []string, stdout, stderr io.Writer) int {
	fail := failTo(stderr)

	var answersPath, labelsPath string
	flags := flag.NewFlagSet("status-eval", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&answersPath, "answers", "", "현황판을 만든 수집 파일")
	flags.StringVar(&labelsPath, "labels", "", "표본 라벨 JSON 파일")
	if err := parseFlags(flags, args, "answers", "labels"); err != nil {
		return fail(exitUsage, err)
	}

	snapshot, err := readSnapshot(answersPath)
	if err != nil {
		return fail(exitUsage, fmt.Errorf("--answers: %w", err))
	}
	data, err := os.ReadFile(labelsPath)
	if err != nil {
		return fail(exitUsage, fmt.Errorf("--labels: %w", err))
	}
	labels, err := status.ReadLabels(bytes.NewReader(data))
	if err != nil {
		return fail(exitUsage, fmt.Errorf("--labels: %w", err))
	}
	priority, err := status.DefaultPriority()
	if err != nil {
		return fail(exitUsage, err)
	}
	board := status.Board{AsOf: snapshot.AsOf, Collection: snapshot.Collection}
	for _, team := range snapshot.Teams {
		board.Teams = append(board.Teams, status.TeamBoard{Section: priority.Arrange(team, snapshot.AsOf)})
	}
	recall, precision, err := labels.Score(board)
	if err != nil {
		return fail(exitUsage, fmt.Errorf("표본 평가: %w", err))
	}
	_, _ = fmt.Fprintf(stdout, "재현율 %v, 정밀도 %v, 버린 행 %d건\n", recall, precision, board.Dropped())
	return exitOK
}
