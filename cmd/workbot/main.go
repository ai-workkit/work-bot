// Command workbot은 고정 이벤트 파일로 업무 봇의 실행 한 번을 재현하고 실행에 판정을 붙인다. 아침 재채점 목록, 주간 보고, 현황판도 만든다.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
)

const usage = `사용법:
  workbot replay --event 파일 --thread 파일 [--lookup 파일] [--classifier 파일] [--wiki 폴더 --wiki-rev 커밋 --python 파일] [--agent 파일] --bot-version 판 --data-scope 범위 [--out 폴더]
  workbot label --runs 파일 --scores 파일 --run 실행id --route 분기 --evidence 출처/식별자
  workbot recheck --runs 파일 --room 방 --date 날짜 [--links 파일] [--out 폴더]
  workbot score --runs 파일 --scores 파일 --event 파일 [--posts 파일 --bot-user 사용자id]
  workbot report --runs 파일 --scores 파일 --week 주 [--as-of 시각] [--out 폴더]
  workbot status-collect --ontology 주소 --token-file 파일 --teams slug[,slug] [--out 폴더] [--timeout 5m] [--failure-page]
  workbot status --answers 파일 --data-scope 범위 [--summarizer 파일] [--out 폴더] [--failure-page]
  workbot status-eval --answers 파일 --labels 파일`

// 종료 코드.
const (
	exitOK     = 0 // 카드나 목록, 판정, 보고를 만들었거나 할 것이 없음
	exitHandle = 1 // 실행 실패. span은 failure나 timeout으로 남음
	exitUsage  = 2 // 인자나 입력 파일 오류. 실행하지 않음
	exitRecord = 3 // 기록 검사 실패, 파일 저장 실패. 목록이나 보고가 이미 있을 때도 씀
)

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "replay":
			return replay(ctx, args[1:], stdout, stderr)
		case "label":
			return label(args[1:], stdout, stderr)
		case "recheck":
			return recheckList(args[1:], stdout, stderr)
		case "score":
			return scoreEvent(args[1:], stdout, stderr)
		case "report":
			return weeklyReport(args[1:], stdout, stderr)
		case "status-collect":
			return statusCollect(ctx, args[1:], stdout, stderr)
		case "status":
			return statusBoard(ctx, args[1:], stdout, stderr)
		case "status-eval":
			return statusEval(args[1:], stdout, stderr)
		}
	}
	_, _ = fmt.Fprintln(stderr, usage)
	return exitUsage
}
