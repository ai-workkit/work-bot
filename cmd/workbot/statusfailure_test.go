package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ai-workkit/work-bot/recheck"
)

func brokenAnswers(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(answersFile)
	if err != nil {
		t.Fatal(err)
	}
	return writeFile(t, strings.Replace(string(data), `"threads": {`, `"threads": {"code": "query_timeout",`, 1))
}

func names(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return strings.Join(out, " ")
}

// 실패한 날은 알림만, 다시 해서 성공하면 현황판만 남는다. 낸 현황판이 있으면 뒤의 실패가 알림을 더하지 않는다.
func TestStatusFailurePage(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	fail := []string{"--answers", brokenAnswers(t), "--data-scope", "internal", "--failure-page", "--out", out}
	const failed, board = "status-2026-12-22-failed.html", "status-2026-12-22.html"
	for range 2 { // 다시 실패해도 알림을 새로 쓴다
		code, stdout, stderr := runStatus(fail...)
		if code != exitHandle || stdout != "" || !strings.Contains(stderr, "게시 중단") || names(t, out) != failed {
			t.Fatalf("code = %d, stdout = %q, stderr = %q, 파일 = %s", code, stdout, stderr, names(t, out))
		}
	}
	data, err := os.ReadFile(filepath.Join(out, failed))
	if err != nil || !strings.Contains(string(data), "teams[0]/threads") || strings.Contains(string(data), "PR #") {
		t.Errorf("%v\n%s", err, data)
	}
	if info, err := os.Stat(filepath.Join(out, failed)); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("권한 = %v, %v", info.Mode(), err)
	}
	if code, _, stderr := runStatus("--answers", answersFile, "--data-scope", "internal", "--out", out); code != exitOK || names(t, out) != board {
		t.Errorf("code = %d, stderr = %q, 파일 = %s", code, stderr, names(t, out))
	}
	if code, _, _ := runStatus(fail...); code != exitHandle || names(t, out) != board {
		t.Errorf("code = %d, 파일 = %s", code, names(t, out))
	}
}

func TestStatusFailurePageNotSaved(t *testing.T) {
	out := writeFile(t, "폴더가 아님")
	code, _, stderr := runStatus("--answers", brokenAnswers(t), "--data-scope", "internal", "--failure-page", "--out", out)
	if code != exitRecord || !strings.Contains(stderr, "실패 알림 저장") {
		t.Errorf("code = %d, stderr = %q", code, stderr)
	}
}

func TestStatusCollectFailurePage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer slow" {
			<-r.Context().Done()
			return
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	for token, want := range map[string]string{"denied": "온톨로지가 수집을 거부함", "slow": "정한 시간 안에 수집하지 못함"} {
		t.Run(token, func(t *testing.T) {
			file := writeFile(t, token)
			if err := os.Chmod(file, 0o600); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(t.TempDir(), "out")
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), []string{"status-collect", "--ontology", server.URL, "--token-file", file, "--teams", "a",
				"--timeout", "200ms", "--failure-page", "--out", out}, &stdout, &stderr)
			name := "status-" + time.Now().In(recheck.KST).Format(time.DateOnly) + "-failed.html"
			data, err := os.ReadFile(filepath.Join(out, name))
			if code != exitHandle || stdout.Len() != 0 || err != nil || !strings.Contains(string(data), want) || names(t, out) != name {
				t.Errorf("code = %d, stderr = %q, %v\n%s", code, stderr.String(), err, data)
			}
		})
	}
}
