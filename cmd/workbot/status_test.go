package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const answersFile = "../../status/testdata/collection.json"

func runStatus(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), append([]string{"status"}, args...), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestStatus(t *testing.T) {
	out := t.TempDir()
	args := []string{"--answers", answersFile, "--data-scope", "internal", "--summarizer", "testdata/summaries.json", "--out", out}
	code, stdout, stderr := runStatus(args...)
	if code != exitOK || stdout != "2026-12-22 이슈 3건, 버린 행 0건, 지운 문장 1건\n" || stderr != "" {
		t.Fatalf("code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}
	path := filepath.Join(out, "status-2026-12-22.html")
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(first), "재시도 PR이 병합됐다.") || strings.Contains(string(first), "리뷰를 마쳤다.") {
		t.Error("근거 있는 문장만 실리지 않음")
	}

	// 같은 날 파일은 덮어쓰지 않는다.
	code, stdout, _ = runStatus("--answers", answersFile, "--data-scope", "internal", "--out", out)
	if code != exitRecord || stdout != "" {
		t.Errorf("code = %d, stdout = %q", code, stdout)
	}
	if again, err := os.ReadFile(path); err != nil || !bytes.Equal(again, first) {
		t.Errorf("먼저 낸 파일이 바뀜: %v", err)
	}
}

func TestStatusStopsOnFailure(t *testing.T) {
	data, err := os.ReadFile(answersFile)
	if err != nil {
		t.Fatal(err)
	}
	broken := strings.Replace(string(data), `"threads": {`, `"threads": {"code": "query_timeout",`, 1)
	out := filepath.Join(t.TempDir(), "out")
	code, stdout, stderr := runStatus("--answers", writeFile(t, broken), "--data-scope", "internal", "--summarizer", "testdata/summaries.json", "--out", out)
	want := "수집 실패: teams[0]/threads query_timeout\n게시 중단: 쓰지 못한 온톨로지 응답이 있어 게시하지 않음\n"
	if code != exitHandle || stdout != "" || stderr != want {
		t.Errorf("code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}
	assertNoFile(t, out)
}

func TestStatusWithoutSummary(t *testing.T) {
	for name, tt := range map[string]struct {
		scope, summaries, stderr string
	}{
		"no_model":  {"internal", "", ""},
		"scope":     {"customer", "testdata/summaries.json", "team:payments 요약 없음: 데이터 범위 때문에"},
		"no_answer": {"internal", writeFile(t, `{"provider":"p","name":"m","teams":{}}`), "team:payments 요약 없음: 요약 모델 호출: 고정 응답이 없는 팀"},
	} {
		t.Run(name, func(t *testing.T) {
			out := t.TempDir()
			code, stdout, stderr := runStatus("--answers", answersFile, "--data-scope", tt.scope, "--summarizer", tt.summaries, "--out", out)
			if code != exitOK || stdout != "2026-12-22 이슈 3건, 버린 행 0건, 지운 문장 0건\n" || !strings.HasPrefix(stderr, tt.stderr) || (tt.stderr == "" && stderr != "") {
				t.Fatalf("code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
			}
			data, err := os.ReadFile(filepath.Join(out, "status-2026-12-22.html"))
			if err != nil || !strings.Contains(string(data), "요약 없음") {
				t.Errorf("요약 없음이 보이지 않음: %v", err)
			}
		})
	}
}

func TestStatusUsage(t *testing.T) {
	for name, args := range map[string][]string{
		"no_answers":    {"--data-scope", "internal"},
		"no_scope":      {"--answers", answersFile},
		"no_file":       {"--answers", "testdata/none.json", "--data-scope", "internal"},
		"not_answers":   {"--answers", "testdata/event.json", "--data-scope", "internal"},
		"bad_summaries": {"--answers", answersFile, "--data-scope", "internal", "--summarizer", "testdata/event.json"},
	} {
		out := filepath.Join(t.TempDir(), "out")
		if code, stdout, stderr := runStatus(append(args, "--out", out)...); code != exitUsage || stdout != "" || stderr == "" {
			t.Errorf("%s: code = %d, stdout = %q, stderr = %q", name, code, stdout, stderr)
		}
		assertNoFile(t, out)
	}
}

func TestStatusEval(t *testing.T) {
	const labels = "../../status/testdata/labels.json"
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"status-eval", "--answers", answersFile, "--labels", labels}, &stdout, &stderr)
	if code != exitOK || stdout.String() != "재현율 0.67 (4/6), 정밀도 0.67 (4/6), 버린 행 0건\n" || stderr.Len() != 0 {
		t.Errorf("code = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
	other := writeFile(t, `{"as_of":"2026-12-22T08:30:00+09:00","sampled":["issue:none"],"facts":[]}`)
	for name, args := range map[string][]string{
		"no_labels":    {"--answers", answersFile},
		"not_labels":   {"--answers", answersFile, "--labels", answersFile},
		"other_sample": {"--answers", answersFile, "--labels", other},
	} {
		stdout.Reset()
		if code := run(context.Background(), append([]string{"status-eval"}, args...), &stdout, &stderr); code != exitUsage || stdout.Len() != 0 {
			t.Errorf("%s: code = %d, stdout = %q", name, code, stdout.String())
		}
	}
}
