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

// statusBoard는 현황판 HTML 파일을 만든다. 게시는 하지 않는다.
func statusBoard(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fail := failTo(stderr)

	var answersPath, summariesPath, out string
	var scope model.Scope
	flags := flag.NewFlagSet("status", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&answersPath, "answers", "", "온톨로지 질의 응답을 모은 수집 파일")
	flags.StringVar(&scope.DataScope, "data-scope", "", "데이터 범위. internal이나 customer")
	flags.StringVar(&summariesPath, "summarizer", "", "팀마다 고정 요약 응답을 적은 JSON 파일")
	flags.StringVar(&out, "out", "out", "HTML을 쓸 폴더")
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
		for _, f := range failures {
			_, _ = fmt.Fprintln(stderr, "수집 실패:", f.Query, f.Code)
		}
		return fail(exitHandle, fmt.Errorf("게시 중단: %w", status.ErrCollection))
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
	day := snapshot.AsOf.In(recheck.KST).Format(time.DateOnly)
	if err := createFile(filepath.Join(out, "status-"+day+".html"), data); err != nil {
		return fail(exitRecord, fmt.Errorf("현황판 저장: %w", err))
	}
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
