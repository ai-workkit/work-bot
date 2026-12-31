package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ai-workkit/bot-record/langfuse/langfusetest"
	"github.com/ai-workkit/bot-record/schema"

	"github.com/ai-workkit/work-bot/feedback"
	"github.com/ai-workkit/work-bot/route"
)

// tool은 go.mod에 고정한 bot-record의 명령을 돌린다.
func tool(t *testing.T, stdin string, env []string, name string, args ...string) string {
	t.Helper()
	in, err := os.Open(stdin)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	cmd := exec.CommandContext(t.Context(), "go", append([]string{"tool", name}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, &stdout, &stderr
	cmd.Env = append(os.Environ(), env...)
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s: %v\n%s", name, err, stderr.String())
	}
	return stdout.String()
}

func workbot(t *testing.T, args ...string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), args, &stdout, &stderr); code != exitOK {
		t.Fatalf("%v: 종료 코드 %d\n%s", args[:1], code, stderr.String())
	}
}

// README의 「Langfuse로 보내기」를 그대로 돌린다. 판정 파일은 이 저장소의 명령으로 만든다.
func TestSendToLangfuse(t *testing.T) {
	const runs = "../../feedback/testdata/runs.jsonl"
	data, err := os.ReadFile("../../report/testdata/scores.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	scores := filepath.Join(t.TempDir(), "scores.jsonl")
	if err := os.WriteFile(scores, data, 0o600); err != nil {
		t.Fatal(err)
	}
	workbot(t, "label", "--runs", runs, "--scores", scores, "--run", "Ev04", "--route", "code_agent", "--evidence", "manual/check")
	workbot(t, "score", "--runs", runs, "--scores", scores, "--event", "testdata/block_actions.json")

	srv := langfusetest.New(t)
	env := []string{"LANGFUSE_BASE_URL=" + srv.URL, "LANGFUSE_PUBLIC_KEY=pk", "LANGFUSE_SECRET_KEY=sk"}
	send := func() {
		tool(t, runs, nil, "botrecord-emit", "-endpoint", srv.Traces(), "-service", "work-bot", "-batch")
		tool(t, scores, env, "botrecord-score", "-runs", runs, "-bot", "work-bot")
	}
	send()
	send()

	traces := map[string]string{} // trace id → 시작 시각
	for _, o := range srv.Observations() {
		traces[o.TraceID] = o.StartTime.Format("2006-01-02T15:04:05Z")
	}
	if len(traces) != 13 {
		t.Errorf("trace 수 = %d, 기대 13", len(traces))
	}
	var got []string
	for _, s := range srv.Scores() {
		got = append(got, fmt.Sprintf("%s %s %v", traces[s["traceId"].(string)], s["name"], s["value"]))
		if text := fmt.Sprint(s); strings.Contains(text, "manual/") || strings.Contains(text, "block_actions") || strings.Contains(text, "evidence") {
			t.Errorf("근거가 나감: %s", text)
		}
	}
	slices.Sort(got)
	want := []string{
		"2026-12-17T01:00:00Z answer_resolved 1",
		"2026-12-17T01:00:00Z route_label issue_lookup",
		"2026-12-18T00:05:00Z answer_resolved 1", // Ev02는 두 번 돌았고 늦은 실행에 붙는다
		"2026-12-18T01:00:00Z answer_resolved 0", // Ev03은 버튼(00:11)보다 늦은 판정(00:12)이 남는다
		"2026-12-18T01:00:00Z route_label wiki_lookup",
		"2026-12-18T02:00:00Z route_label code_agent", // Ev04는 다시 붙인 분기
		"2026-12-20T04:00:00Z intervention_should_not_have 1",
	}
	if !slices.Equal(got, want) {
		t.Errorf("Score:\n%s\n기대:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// bot-record 스키마에 없는 이름이나 분기는 보낼 때 거부된다.
func TestScoresInSchema(t *testing.T) {
	names, err := schema.Scores()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{feedback.Helpful, feedback.ShouldNotRun, feedback.Resolved} {
		if names[name].Kind != schema.Bool {
			t.Errorf("%s = %+v", name, names[name])
		}
	}
	got := slices.Sorted(slices.Values(names[feedback.RouteLabel].Categories))
	want := []string{string(route.Clarify), string(route.CodeAgent), string(route.IssueLookup), string(route.WikiLookup)}
	if !slices.Equal(got, want) {
		t.Errorf("%s의 값 = %v, 기대 %v", feedback.RouteLabel, got, want)
	}
}
