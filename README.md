# work-bot

메신저 업무 봇과 현황판을 담는 저장소다.

- 업무 봇: 메신저 방의 질문을 받아 읽기 전용 도구로 확인한 답 카드를 돌려준다
- 현황판: 이벤트 기록에서 사실을 뽑아 평일 아침 게시한다
- 봇은 변경 권한이 없다. 카드 버튼의 변경은 `bot-approval`이 승인하고 `bot-guard`가 실행한다

`bot-record` 6단계(메신저 업무 봇)와 8단계(현황판)를 구현한다. 설계 원본은 `ai-workkit/bot-record`의 `areas/06-messenger/README.md`, `areas/08-status-board/README.md`.

## 구조와 기술

<!-- archdeck:figure -->
<a href="README-diagrams/work-bot-tech.svg#gh-light-mode-only"><img alt="work-bot의 구조와 기술" src="README-diagrams/work-bot-tech.svg"></a><a href="README-diagrams/work-bot-tech.dark.svg#gh-dark-mode-only" style="display:none"><img alt="work-bot의 구조와 기술" src="README-diagrams/work-bot-tech.dark.svg"></a>

<details><summary>dg</summary>

```dg
fig work-bot-tech "work-bot의 구조와 기술" box=row
cols a b c d
rows r1 r2 r3 r4
zone wb "work-bot" kind=ours : bot classify wiki agent record report status
node runtime "수신과 게시" "bot-runtime, Slack" icon=gateway col=a row=r2
node bot "분기와 답 카드" "YAML 규칙, Block Kit JSON" icon=server col=b row=r2
node classify "분류 요청과 검사" "Go, JSON Schema 형식" icon=contract col=c row=r2
node wiki "지식 검색" "Go os/exec" icon=graph col=c row=r3
node agent "코드 질문 맡기기" "Go 인터페이스" icon=agent col=c row=r4
node record "실행 기록" "record.Span, JSON Lines" icon=file col=c row=r1
node report "판정과 주간 보고" "JSON Lines, Markdown" icon=metrics col=d row=r1
node model "분류 모델" "제공자를 정하지 않음" icon=model st=plan col=d row=r2
node llmwiki "위키 체크아웃" "llm-wiki, Python" icon=standard col=d row=r3
node sandbox "샌드박스 에이전트" "bot-guard" icon=key st=plan col=d row=r4
node onto "저장된 질의" "ontology API" icon=storage col=a row=r1
node status "현황판 파일" "net/http, html/template" icon=screen col=b row=r1
runtime -> bot "Go 호출" k=ctrl
bot -> classify
bot -> wiki
bot -> agent
bot -> record "실행 결과"
classify -> model "JSON"
wiki -> llmwiki "프로세스 실행"
agent -> sandbox "JSON"
record -> report "파일"
onto -> status "HTTP, JSON"
legend line data "데이터"
legend line ctrl "운영 전"
legend st plan "계획"
```

</details>
<!-- /archdeck:figure -->

「운영 전」은 bot-runtime에 처리기가 있지만 운영 워커에 아직 등록하지 않은 연결이다. 모델과 샌드박스는 고정 응답 파일로만 재현한다.

| 무엇 | 기술 | 쓰는 곳 |
|---|---|---|
| 언어 | Go. 직접 의존성은 `bot-record`와 YAML 해석기 둘 | 전체 |
| 분기 규칙과 문턱 | YAML, 정규식 | `route/` |
| 답 카드와 재채점 목록 | Slack Block Kit JSON | `card/`, `recheck/` |
| 지식 검색 | llm-wiki의 Python 스크립트를 프로세스로 실행 | `wiki/` |
| 실행 기록과 판정 | `bot-record`의 `record.Span`, JSON Lines 파일 | `runrecord/`, `feedback/` |
| 현황판 수집 | `net/http`로 ontology의 저장된 질의 호출 | `status/` |
| 현황판 화면 | `html/template`으로 만든 정적 HTML | `status/` |
| 재현 도구 | Go CLI `workbot`, 고정 JSON 파일 | `cmd/workbot/` |

## 하는 일

- ack, `event_id` 중복 제거, 읽기 전용 도구 등록부, 끼어들기 상한은 `bot-runtime`으로 옮겼다
- 부른 뒤에 다른 사람이 답한 스레드는 무시한다. 나머지는 `route/rules.yaml`로 이슈 조회, 위키 조회, 되묻기 중 하나를 고른다
- 규칙에 맞지 않은 글은 분류 모델이 분기와 확신을 낸다. 확신이 `route/classes.yaml`의 문턱 미만이면 되묻는다. 모델 오류와 데이터 범위 거부는 `undecidable`로 남긴다
- 지식 질문은 llm-wiki 체크아웃의 `tools/search.py`로 찾는다. 확인한 것은 「문서에 그 줄이 있음」까지다
- 코드 질문(`code_agent`, 분류 모델만 고름)은 읽기 전용 에이전트에 넘긴다. 근거는 도구 프록시가 돌려준 객체만 쓴다. `customer` 데이터는 사내 밖 제공자에게 보내지 않는다
- 사람이 고른 맞는 분기를 Score로 남기고 확신 구간별 정확도를 센다. 판정이 있는 실행만 분모다
- `bot/`은 분기, 조회, 답 카드 구성을 잇는다. 조회 오류는 `undecidable`, 결과 없음은 `success`로 남기고 카드의 「못 한 것」에 서로 다른 문장을 적는다
- `runrecord/`는 실행 한 번을 `record.Span`으로 만든다(아래 「실행 기록」)
- 분기는 규칙 → 소형 분류 모델 → 지식 모델·코딩 에이전트 순서로 한다. 신뢰도가 임계값 미만이면 되묻는다
- 도구는 읽기 전용만 등록한다
- 답 카드는 확인한 것 / 못 한 것 / 근거 3부분으로 구성한다. 허용 밖 링크·이미지·다른 방 참조 검사는 `bot-runtime` 게시기(ai-workkit/bot-runtime#28)가 한다
- 끼어들기는 사람이 동의한 방 하나에서만 켜고, 방 단위로 모든 봇의 발언을 합산해 상한을 둔다
- 봇끼리의 반론 스레드는 봇당 발언 상한과 진동 감지로 중단하고, 결론 대신 비교표와 남은 쟁점을 남긴다
- 평일 아침 앞 평일의 답과 끼어들기 목록을 방마다 한 번 만들고, 사람이 누른 버튼과 반응을 Score로 바꾼다. 분류 모델이 고른 분기와 확신은 목록에 적지 않고 누른 사람도 남기지 않는다
- 한 주의 분기 정확도, 답 채택률, 끼어들기 지표를 판정 수와 함께 적은 보고를 만든다. 봇은 저장소에 쓰지 않고 사람이 보고 파일을 PR로 올린다
- 현황판: 온톨로지 질의 응답에서 사실을 추출하고, 도구 없는 모델이 그 사실로만 요약을 쓴다. 문장마다 근거를 대조해 근거 없는 행을 삭제한 뒤 게시한다. 집계 단위는 이슈와 팀(유닛)이다

## 하지 않는 일

- 이슈 생성, 배포, 설정 변경 같은 쓰기. 카드 버튼은 `bot-approval`로 간다
- 개인 단위 활동 순위나 성과 집계
- 한 방의 내용을 다른 방으로 옮기는 일

## 폴더

| 경로 | 내용 | 상태 |
|---|---|---|
| `.github/workflows/ci.yml` | 이 저장소 CI | 있음 |
| `cmd/workbot/` | 고정 이벤트 재현(`replay`), 분기 판정(`label`), 재채점 목록(`recheck`), 버튼·반응 판정(`score`), 주간 보고(`report`), 현황판의 수집 파일(`status-collect`), 현황판 파일(`status`)과 표본 평가(`status-eval`). 수신 서버는 `bot-runtime`으로 옮김 | 있음 |
| `inbound/` | 이벤트 수신, ack, 중복 제거 | `bot-runtime`으로 옮김 |
| `slackevent/` | `app_mention` 이벤트 읽기 | 있음 |
| `route/` | 답한 스레드 무시와 규칙 분기, 분류 설정과 문턱 | 있음 |
| `model/` | 모델 신원, 호출 기록, 데이터 범위 검사 | 있음 |
| `classify/` | 분류 요청 구성과 응답 검사. 제공자 연결은 ai-workkit/bot-runtime#25 | 있음 |
| `feedback/` | 실행 기록 읽기, 판정(Score) 저장, 비율 계산 | 있음 |
| `recheck/` | 재채점 목록 구성, 버튼·반응 본문의 Score 변환. 게시는 ai-workkit/bot-runtime#28 | 있음 |
| `report/` | 주간 집계와 보고 글 | 있음 |
| `wiki/` | llm-wiki 검색을 답 카드 초안으로 바꿈 | 있음 |
| `agent/` | 코드 질문 위임과 답 검사. 샌드박스 실행은 bot-runtime의 에이전트 활동이 함. 처리기(`handler/workbot`)에는 이었고 봇 정의에는 아직 켜지 않음([모자란 것](docs/design/v0.2.md#이슈를-닫는-시점)) | 있음 |
| `tools/` | 읽기 전용 도구 등록부 | `bot-runtime`으로 옮김 |
| `card/` | 답 카드 구성. 출력 검사는 `bot-runtime` 게시기(ai-workkit/bot-runtime#28) | 있음 |
| `bot/` | 메시지 하나의 분기, 조회, 답 카드 구성 | 있음 |
| `runrecord/` | 실행 1회의 `record.Span` 생성과 JSON Lines 저장 | 있음 |
| `limits/` | 방 단위 상한, 반론 스레드 상한, 진동 감지 | `bot-runtime`으로 옮김 |
| `status/` | 온톨로지 질의 응답에서 현황판의 사실과 수집 상태를 뽑고, 근거 없는 행을 버리고, 이슈를 우선순위로 세움. 도구 없는 모델이 쓴 요약은 근거를 인용한 문장만 남김. 정적 HTML을 만들고 게시는 하지 않음. 표본 라벨로 재현율·정밀도를 셈 | 있음 |
| `docs/` | 설계 메모, 측정 결과. 실제 주간 보고는 `docs/reports/`에 두며 아직 없음 | 있음 |

## 권한 경계

원칙: 에이전트(LLM) 프로세스는 변경 권한 토큰을 갖지 않고 읽기 전용 도구만 쓴다. 쓰기 버튼은 bot-approval 승인 → bot-guard 실행으로만 처리한다.

| 프로세스 | 모델 | 갖는 토큰 | 들어오는 신뢰할 수 없는 입력 |
|---|---|---|---|
| 명령 `workbot` | 없음(규칙 코드). 모델과 에이전트의 답은 고정 파일로 받음 | 없음. `status-collect`만 아래 「현황판」의 토큰을 읽음 | 파일로 받은 메신저 이벤트와 스레드 |
| 분류 모델 | 있음. 요청을 만들고 답을 검사하는 코드만 있고 제공자에는 아직 잇지 않음 | 없음. 이으면 모델 자격 증명만 | 메시지 |
| 코딩 에이전트 | 있음. `bot-runtime`의 에이전트 활동이 실행하고 봇 정의에는 아직 켜지 않음 | 모델 자격 증명만. bot-guard 샌드박스, 도구는 bot-guard 읽기 전용 프록시이고 읽기 토큰은 프록시만 가짐 | 메시지, 도구 결과, 저장소 파일 |
| 읽기 전용 조회(이슈, 위키, 스레드) | 없음 | 없음. 위키는 로컬 체크아웃을 읽음. 이슈와 스레드를 읽는 토큰은 `bot-runtime`이 맡음 | 이슈의 제목과 라벨, 위키 문서, 스레드 답글의 작성자와 시각 |
| 현황판 수집·파일 만들기. 게시하지 않음 | 수집은 없음. 요약은 있음(도구 없음). 제공자에는 아직 잇지 않음 | 수집기 `status-collect`만 온톨로지의 `query` 범위 봇 토큰 | 이슈·PR의 제목과 라벨, 점검과 팀의 이름 |
| 쓰기 버튼. 아직 없음 | 없음 | 없음. 만들면 bot-approval → bot-guard | - |

- 메신저 수신과 게시는 `bot-runtime`이 하고 그 토큰은 [`bot-runtime`의 표](https://github.com/ai-workkit/bot-runtime/blob/main/README.md#권한-경계)에 있다. 답 카드는 게시기가 출력 검사(외부 링크·이미지·다른 방 참조 제거)를 거쳐 올리고 모델은 올리지 않는다

## 다른 저장소와 연결

- `bot-record`: 실행마다 `record.Span`(`bot.channel_id`, `bot.thread_id`, `bot.event_id`, `bot.trigger`)을 남긴다. 대사 기대 목록은 bot-runtime의 `reconcile-expect`가 `bots/work-bot/bot.yaml`에서 만든다. 방 단위 합산 상한은 모든 봇의 `bot.trigger=interject` 기록을 집계한다
- `bot-approval`: 쓰기가 필요한 버튼은 `record.ProposedAction`으로 넘긴다. 버튼 콜백은 `bot-runtime`의 관문이 받아 `bot-approval`에 넘긴다(ai-workkit/bot-runtime#33)
- `llm-wiki`: 지식 질문 분기의 읽기 전용 조회 대상
- `bot-guard`: 코딩 에이전트 샌드박스와 읽기 전용 도구 프록시, 승인된 버튼 동작의 실행기

## 사용법

Slack 계정과 토큰 없이 고정 이벤트 파일로 실행 한 번을 재현한다.

```sh
go run ./cmd/workbot replay --event cmd/workbot/testdata/event.json \
  --thread cmd/workbot/testdata/thread_open.json --lookup cmd/workbot/testdata/lookup.json \
  --bot-version 0.1.0 --data-scope internal --out out
```

- stdout: `success issue-ref answer`
- `out/card.json`: 게시기에 넘길 카드. `out/spans.jsonl`: 실행마다 한 줄
- 종료 코드: 0 성공(무시, `undecidable` 포함), 1 실행 실패, 2 인자·입력 파일 오류, 3 기록 검사·저장 실패

규칙에 맞지 않은 글은 고정 분류 응답 파일(`--classifier`)로 재현한다. 모델은 부르지 않는다.

```sh
go run ./cmd/workbot replay --event cmd/workbot/testdata/event_unmatched.json \
  --thread cmd/workbot/testdata/thread_open.json --classifier cmd/workbot/testdata/classifier_low.json \
  --bot-version 0.2.0 --data-scope internal --out out
```

- stdout: `success default-low-confidence clarify`
- 파일 형식: `{"provider", "name", "response": {"text", "model", "input_tokens", "output_tokens"}}` 또는 `{"provider", "name", "error"}`
- `--data-scope customer`는 사내 제공자 목록이 없어 모델을 부르지 않는다
- 테스트 자료의 id, 글, 모델 이름, 분류 응답은 모두 합성값이다. 실제 제공자 응답을 녹화한 것이 아니다

분기가 틀렸으면 맞는 분기를 붙인다. `--runs`는 bot-record `record.Run`을 한 줄에 하나씩 적은 파일이고 `bot.event_id`, `bot.channel_id`, `bot.thread_id`가 있어야 한다.

```sh
go run ./cmd/workbot label --runs feedback/testdata/runs.jsonl --scores out/scores.jsonl \
  --run Ev04 --route issue_lookup --evidence manual/check
```

- stdout: `wiki_lookup -> issue_lookup`

앞 평일의 재채점 목록을 만들고, 목록에서 누른 버튼을 판정으로 바꾼다. 게시는 하지 않는다.

```sh
go run ./cmd/workbot recheck --runs feedback/testdata/runs.jsonl --room C00000001 --date 2026-12-21 --out out
go run ./cmd/workbot score --runs feedback/testdata/runs.jsonl --scores out/scores.jsonl \
  --event cmd/workbot/testdata/block_actions.json
```

- stdout: `목록 5건, 생략 0건`, `Ev03 answer_resolved true`
- `--date`는 게시하는 날(KST). 월요일이면 금·토·일의 실행을 싣고 토·일이면 종료 코드 2
- `out/recheck-C00000001-2026-12-21.json`이 이미 있으면 그대로 두고 종료 코드 3. 대상이 없으면 `대상 없음`과 종료 코드 0
- `--links` 파일 형식: `{"<실행 id>": "<메시지 주소>"}`. `https` 주소만 링크로 넣는다
- 답에 단 반응(`reaction_added`)은 `--posts`와 `--bot-user`를 함께 넘긴다. `--posts` 파일 형식: `[{"run_id", "channel", "ts"}]`

한 주의 실행과 판정으로 주간 보고를 만든다. 모델은 부르지 않는다.

```sh
go run ./cmd/workbot report --runs feedback/testdata/runs.jsonl --scores report/testdata/scores.jsonl \
  --week 2026-W51 --as-of 2026-12-22T10:00:00+09:00 --out out
```

- stdout: `2026-W51 실행 10건`. 보고는 `out/2026-W51.md`
- `--out`의 기본값은 `docs/reports`. 합성 자료로 만든 보고는 `docs/reports`에 넣지 않는다
- `--week`는 ISO 8601 주(월요일 0시 KST에 시작). `--as-of`는 판정 마감이고 기본값은 지금이다. 주가 끝나기 전이면 종료 코드 2
- 금요일 답의 판정은 다음 월요일 아침 목록에서 생기므로 보고는 다음 주 화요일 이후에 만든다
- 같은 주의 파일이 있으면 그대로 두고 종료 코드 3. 다시 만들려면 사람이 파일을 지운다
- 비율의 분모는 판정이 있는 실행이고 끼어들기 반응률만 끼어들기 전체다. 분모가 0이면 `표본 없음`으로 적는다
- 방, 사람, 실행 id, 메시지, 링크는 보고에 싣지 않는다. 규칙 id가 `route/rules.yaml`의 id 형식이 아니면 종료 코드 2

실행과 판정은 bot-record의 명령으로 Langfuse에 보낸다. 두 명령의 판은 `go.mod`에 고정돼 있다.

```sh
# 1. 실행. 인증 헤더는 OTEL_EXPORTER_OTLP_TRACES_HEADERS로 준다
go tool botrecord-emit -endpoint http://127.0.0.1:4318/v1/traces -service work-bot -batch < runs.jsonl
# 2. 판정. LANGFUSE_BASE_URL, LANGFUSE_PUBLIC_KEY, LANGFUSE_SECRET_KEY가 필요하다
go tool botrecord-score -runs runs.jsonl -bot work-bot < out/scores.jsonl
```

- `runs.jsonl`은 `--runs`에 주는 것과 같은 파일이다. `out/spans.jsonl`은 시각이 없어 보낼 수 없다
- 두 명령 모두 다시 돌려도 trace와 Score가 늘지 않는다. 보내지 못한 줄이 있으면 줄 번호를 적고 종료 코드 1
- 같은 실행의 판정이 여럿이면 늦은 것만, 같은 메시지를 다시 처리했으면 늦게 끝난 실행에 붙인다. 주간 보고와 같은 규칙이다
- 판정의 근거(`evidence`)와 판정 시각은 Langfuse로 보내지 않는다
- 런타임이 이미 보낸 실행은 1을 돌리지 않는다. 그 trace의 id가 무작위면 2가 `trace가 없음`으로 거부한다. 런타임이 `otelrecord.Options.StableIDs`로 보내면 2만 돌리면 된다
- 이 저장소의 프로세스는 Langfuse 키를 받지 않는다. 키는 위 명령을 돌리는 쪽만 갖는다

지식 질문과 코드 질문은 다음과 같이 재현한다. 위키 검색은 `python3`(`--python`, 기본 `/usr/bin/python3`)를 실행하고 모델은 부르지 않는다.

```sh
git clone https://github.com/ai-workkit/llm-wiki.git out/llm-wiki
go run ./cmd/workbot replay --event cmd/workbot/testdata/event_wiki.json \
  --thread cmd/workbot/testdata/thread_open.json --wiki "$PWD/out/llm-wiki" \
  --wiki-rev "$(git -C out/llm-wiki rev-parse HEAD)" --bot-version 0.2.0 --data-scope internal --out out
go run ./cmd/workbot replay --event cmd/workbot/testdata/event_unmatched.json \
  --thread cmd/workbot/testdata/thread_open.json --classifier cmd/workbot/testdata/classifier_code.json \
  --agent cmd/workbot/testdata/agent.json --bot-version 0.2.0 --data-scope internal --out out
```

- stdout: `success wiki-topic answer`, `success default-model answer`
- `--agent` 파일 형식: `{"provider", "name", "exit_code", "refusal", "answer", "objects"}`. 프로세스를 띄우지 않는다
- `--wiki`와 `--lookup`의 `wiki_lookup`은 함께 쓰지 않는다

온톨로지의 저장된 질의(`GET /v1/queries/<이름>`)를 불러 현황판의 수집 파일을 만든다. 모델을 부르지 않는 명령이고 토큰은 이 명령만 읽는다.

```sh
go run ./cmd/workbot status-collect --ontology http://127.0.0.1:<포트> --token-file <토큰 파일> --teams payments --out out
```

- stdout: 만든 파일의 경로 `out/answers-<날짜>T<시각>.json`. 이 파일을 아래 `status --answers`에 준다
- 부르는 질의: `board-team`, `board-issues`, `board-issue-prs`, `board-issue-checks`. 토큰은 런타임이 `query` 범위로 발급한 봇 토큰이고 `queries`에 넷이 모두 있어야 한다
- 토큰 파일은 그룹 쓰기와 다른 사용자 권한이 없어야 한다. 주소는 `https`나 `http://127.0.0.1:<포트>`만 받고 리다이렉트를 따라가지 않는다
- 토큰이 틀리거나 만료됐거나 권한 밖이면(401, 403) 나머지를 부르지 않고 멈춘다. 종료 코드 1
- 오래된 객체(`stale`)가 든 응답, 오류, 다른 팀의 응답이 하나라도 있으면 `수집 실패`를 모두 적고 파일을 만들지 않는다. 종료 코드 1
- 팀 방의 스레드를 묻는 저장된 질의가 없다. 묻지 않았다고 파일과 현황판에 적는다

현황판은 온톨로지 질의 응답을 모은 파일로 만든다. 이 명령은 온톨로지와 모델을 부르지 않고 게시도 하지 않는다.

```sh
go run ./cmd/workbot status --answers status/testdata/collection.json --data-scope internal \
  --summarizer cmd/workbot/testdata/summaries.json --out out
```

- stdout: `2026-12-22 이슈 3건, 버린 행 0건, 지운 문장 1건`. 파일은 `out/status-2026-12-22.html`
- 수집 파일의 형식과 필요한 질의는 [v0.3 계약](docs/design/v0.3.md)에 있다. 테스트 자료는 모두 합성값이다
- 쓰지 못한 응답이 하나라도 있으면 파일을 만들지 않고 stderr에 `수집 실패`와 `게시 중단`을 적는다. 종료 코드 1
- 요약하지 못하면 `요약 없음`으로 두고 사실은 싣는다. `--summarizer`를 빼도 같다
- 같은 날의 파일이 있으면 그대로 두고 종료 코드 3
- `status-collect`와 `status`에 `--failure-page`를 주면 실패한 날에 게시할 알림 `out/status-<날짜>-failed.html`을 만든다. 수집 시각, 까닭, 쓰지 못한 응답의 자리와 코드(20개까지)만 있고 사실은 없다. 종료 코드는 그대로 1
- 게시할 파일은 하루에 하나다. 다시 해서 현황판이 나오면 `status`가 그날의 알림을 지우고, 이미 낸 현황판이 있으면 알림을 만들지 않는다. 두 명령의 `--out`이 같아야 한다
- 토큰 파일이나 인자가 틀린 실행(종료 코드 2)은 알림을 만들지 않는다
- 막힌 이슈로 볼 라벨과 상태, 마감 임박의 날수는 `status/priority.yaml`에서 사람이 정한다
- 결과 파일에는 이슈 제목이 들어간다. 저장소에 올리지 않는다

사람이 표본 이슈를 직접 보고 적은 라벨로 현황판 사실의 재현율과 정밀도를 센다.

```sh
go run ./cmd/workbot status-eval --answers status/testdata/collection.json --labels status/testdata/labels.json
```

- stdout: `재현율 0.67 (4/6), 정밀도 0.67 (4/6), 버린 행 0건`. 합성 라벨의 값이고 측정 결과가 아니다
- 라벨 파일의 형식은 [v0.3 계약](docs/design/v0.3.md)의 「라벨 파일」에 있다. `sampled`에 적은 이슈와 팀만 센다

## 실행 기록

| 속성 | 채우는 곳 | 값 |
|---|---|---|
| `bot.rule_id`, `bot.rule_version` | `runrecord.Attrs` | 분기 규칙 id와 규칙 파일 판 |
| `bot.work_bot.card_kind` | `runrecord.Attrs` | `answer`, `unconfirmed`, `clarify`, `none` |
| `bot.verified`, `bot.unverified` | `runrecord.Attrs` | 카드가 있을 때의 두 개수 |
| `bot.work_bot.route` | `runrecord.Attrs` | 봇이 고른 분기. 모델을 썼으면 모델이 고른 분기. 무시한 실행에는 없음 |
| `bot.confidence`, `bot.config_hash` | `runrecord.Attrs` | 모델의 확신과 분류 설정 판. 모델을 쓴 실행에만 |
| `bot.work_bot.refusal` | `runrecord.Attrs` | 모델을 부르지 않은 이유(`data_scope`, 런처의 거부 코드) |
| `gen_ai.*` | `runrecord.Steps` | 모델 호출마다 단계 하나. `spans.jsonl`에는 남지 않음 |
| `bot.id`, `bot.task_key`, `bot.execution_status` 등 필수 6개 | `runrecord.Span` | `work-bot`, `slack/<방>/<thread_ts>`, 실행 상태 |

- 런타임 안에서는 `Attrs`만 넘기고 필수 속성과 방·스레드·이벤트·요청자 속성은 런타임이 채운다
- 메시지 글, 카드 글, 조회 오류 문구는 span에 넣지 않는다

## 검증

```sh
gofmt -l .
go vet ./...
golangci-lint run ./...
go test -race ./...
```

## 확인한 것과 못 한 것

- `slackevent/`, `route/`: 합성 이벤트와 가짜 `ThreadReader`로 `go test -race ./...` 확인
- `card/`: 합성 입력과 `card/testdata`의 카드 JSON 스냅샷으로 `go test -race ./...` 확인
- `bot/`, `runrecord/`, `cmd/workbot/`: 가짜 조회와 합성 입력 파일로 `go test -race ./...`, `workbot replay` 실행 확인
- 못 함: 실제 Slack의 멘션이 관문 → 워커 → 게시기로 이어지는 실행(ai-workkit/bot-runtime#37), 실제 이슈·위키 조회 결과로 만든 카드. 가짜 Slack과 온톨로지로 inbox부터 게시까지는 bot-runtime의 `tests/e2e`가 확인함
- 못 함: 실제 실행의 기록 대사. bot-runtime에 정의(`bots/work-bot/bot.yaml`)와 처리기(`handler/workbot`)는 있으나, 정의가 `enabled: false`이고 처리기를 운영 워커에 등록하지 않아 아직 실행이 없음(ai-workkit/bot-runtime#37)
- 못 함: Slack 화면에 보이는 모양과 3000자를 세는 단위. 실제 게시는 ai-workkit/bot-runtime#28, ai-workkit/bot-runtime#37에서 확인
- 못 함: 근거가 문장 내용을 뒷받침하는지. 근거가 있는지만 봄
- 못 함: 실제 스레드 조회(`conversations.replies`). `ThreadReader`는 테스트용 가짜 구현만 있음
- 못 함: 확인한 직후부터 게시 전까지 달린 답은 거르지 못함
- 못 함: 규칙이 실제 질문을 맞게 나누는 비율. 이슈 #14의 첫 실제 보고에서 측정
- `model/`, `classify/`, `feedback/`: 고정 응답과 합성 실행 기록으로 `go test -race ./...`, `workbot replay --classifier`, `workbot label` 실행 확인
- `recheck/`: 합성 실행 기록과 Slack 문서 형식의 합성 본문으로 `go test -race ./...`, `workbot recheck`, `workbot score` 실행 확인
- `report/`: 합성 실행 기록과 합성 판정을 고정 보고와 바이트 단위로 비교하는 `go test -race ./...`, `workbot report` 실행 확인
- Langfuse로 보내기: 합성 실행 기록과 `workbot label`, `workbot score`로 만든 판정을 bot-record의 가짜 Langfuse에 두 번 보내 trace 수와 Score 값, 근거가 나가지 않는 것을 확인
- 못 함: 실제 Langfuse로 보내기. 실제 방의 실행 기록도 아직 없음
- 못 함: 실제 한 주의 보고. 실제 방의 실행과 판정이 있어야 함(이슈 #14)
- 못 함: 사람이 눈에 띄는 답만 판정해서 생기는 치우침. 보고는 판정 수를 함께 적을 뿐 보정하지 않음
- 못 함: 실제 방에 목록을 게시하고 버튼과 반응을 받는 것(ai-workkit/bot-runtime#28). Slack 화면에 보이는 모양과 피부색이 붙은 반응 이름의 실제 형식
- 못 함: 사람들이 도움됨과 채택을 구분해서 누르는지. 누르지 않으면 표본이 없음
- 못 함: 실제 분류 모델의 응답, 지연, 비용. 제공자와 모델은 ai-workkit/bot-runtime#25 뒤에 사람이 정함
- 못 함: 모델이 적은 확신이 실제 정답률과 맞는지. 문턱 0.8은 측정값이 아님
- 못 함: 분류 응답의 `evidence`가 글에 실제로 있는 말인지. 확인하지 않음
- 못 함: 워커 프로세스에 모델 키 말고 다른 토큰이 없는지. bot-runtime과 bot-deploy의 설정에 달림
- `wiki/`, `agent/`: 가짜 검색기와 가짜 실행기로 `go test -race ./...`, llm-wiki 5f191d5를 받은 `workbot replay --wiki`, `workbot replay --agent` 실행 확인
- 못 함: 실제 샌드박스와 도구 프록시를 거친 에이전트 실행. bot-runtime에 처리기가 에이전트에 일을 맡기는 길(`handler.Delegate`)은 있으나 work-bot에는 켜지 않았고, 도구가 돌려준 객체 목록은 받지 못함
- 못 함: 위키 검색 결과가 질문과 관련 있는지. 낱말 하나만 맞아도 결과가 나옴
- `status/`: ontology e39bdaf의 계약 문서를 따른 합성 응답으로 `go test -race ./...`, `workbot status`, `workbot status-eval` 실행 확인([계약](docs/design/v0.3.md))
- `status-collect`: ontology 5a5b5a8의 API와 임시 Postgres에 합성 객체를 넣고 실행해 이슈, PR, 점검이 현황판까지 나오는 것과 만료된 토큰, 권한 밖의 질의, 없는 팀, 오래된 이슈의 거부를 확인함. 토큰은 임시 키로 만듦
- 못 함: 운영 자료로 만든 사실. 봇 정의(ai-workkit/bot-runtime의 `bots/work-bot`)에 네 질의가 없어 런타임이 이 명령의 토큰을 발급하지 않음
- 못 함: 팀 방의 스레드. 저장된 질의가 없음
- 못 함: 현황판 사실의 실제 재현율·정밀도와 이어받기 가능 평가. 실제 게시와 사람이 적은 라벨이 있어야 함(이슈 #19)
- 못 함: 현황판의 게시와 평일 아침 예약. 게시 위치와 볼 수 있는 사람을 정하지 않음. 응답에는 질의한 사람이 볼 수 있는 객체가 들어 있어 게시할 곳의 사람이 모두 봐도 되는지 따로 확인해야 함
- 못 함: `workbot status`의 실행 기록(`record.Span`). 예약 실행을 bot-runtime에 이을 때 남김
- 못 함: 실제 모델의 요약. fake 모델로만 확인했고 지시를 지키는지, 비용, 지연은 모름
- 못 함: 요약 문장의 내용이 인용한 사실과 맞는지. 대조 규칙은 있는 사실을 인용했는지만 봄
- 못 함: 막힌 이슈 고르기. 무엇을 막힘으로 볼지 사람이 정하지 않아 `status/priority.yaml`의 라벨과 상태 목록이 비어 있음
- 못 함: GitHub 이슈의 「마감 임박」. 온톨로지의 GitHub 이슈는 `due`가 늘 비어 있음. 기준 3일은 측정값이 아님
- 못 함: 이슈에 이어진 메신저 스레드. 온톨로지에 그 링크가 없어 스레드는 팀의 사실로만 둠
- 못 함: 담당자가 없는 이슈와 담당자의 계정이 `Person`과 이어지지 않은 이슈의 구분
