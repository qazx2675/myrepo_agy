# 머지 필요 안내 (MERGE_NOTE)

> **주의:** 이 저장소(`qazx2675/myrepo_agy`)의 `srv_handover` 브랜치 작업 내용은 **기존 저장소 `qazx2675/myrepo`의 `srv_handover` 브랜치에 머지(merge)가 필요합니다.**

## 작업 요약 (`srv_handover` v1.4.0)

- **7개 상태 단순화 및 `HW장애(오늘가능)` 추가** (`src/model.go`, `src/check.go`, `src/ops.go`, `src/texts.go`):
  - `완료(기록필요)`, `접속불가`, `인시던트 대기` 제거 → `HW장애(불가)`, `HW장애(오늘가능)`, `HW장애(가능)`, `전 접속불가`, `전 접속가능`, `VM(점검제외)`, `완료`.
  - 일자 롤오버(`LastDay`, `PrevDay`, `PrevReach`, `RecoveredOn`)로 전일 불가 → 오늘 가능 서버를 `HW장애(오늘가능)` 로 분류.
- **점검 대상 축소 및 `--auto` / `--reset` CLI 옵션 추가** (`src/main.go`, `src/model.go`, `src/check.go`, `src/ops.go`, `src/tui.go`):
  - 기본 점검(시작·`r`)은 `VM여부=O`, `투입여부=Y`, 이관 완료(`IDate != ""`) 서버 제외.
  - `--auto`: 2시간마다 `HW장애` 서버만 자동 재조사(`FaultTargets()`). 수동 `r` 은 타이머(`nextAutoAt`)를 초기화하지 않고 즉시 실행.
  - `--reset`: 점검 상태 필드만 초기화하고 비고·메모·이관 기록·작업 이력 보존.
- **`servers.txt` 중복 호스트 자동 정리** (`src/list.go`, `src/engine.go`, `src/store.go`):
  - 중복 hostname 은 가장 아래(최신) 행을 유지하고 이전 중복 행을 원자적으로 제거(심볼릭 링크 대상·권한·BOM·주석·헤더 보존).
- **통일 작업 이력 포맷**: `[점검]`, `[이관]`, `[메모]`, `[초기화]`, `[목록]`.
- **TUI 개선 (`96×26` 최소 지원)** (`src/tui*.go`):
  - 상시 인라인 검색창(`/` 또는 클릭), `f` 필터 모드 바(`1`–`6`, `Esc`), `h`·`b` 제거 및 Braille 반원 고정.
  - 상태별 대수 행 클릭, 달력 색칸(서비스일)·`•`(이관일) 클릭 필터.
  - 백그라운드 `r` 점검·HT 조사(강제 완료 모달 없음) 및 `p` 진행률·결과 창.
  - 좁은 창 자동 열 숨김(`HT` → `사업부` → `job`), 종료 시 마우스 해제(`DisableMouse`), 복사 후 잔여 이벤트 비움.
- **문서·바이너리 갱신**:
  - 버전 `1.4.0` 반영 (`src/main.go`, `build.sh`, `README.md`, `CHANGELOG.md`, `MERGE_NOTE.md`).
  - `srv_handover_os8` 정적 바이너리 재빌드 및 코드 리뷰·검증(`gofmt`, `go vet`, `go test -race ./...`) 통과.

## 기존 저장소(`qazx2675/myrepo`)로 머지 방법

```bash
git clone -b srv_handover https://github.com/qazx2675/myrepo.git
cd myrepo
git remote add agy https://github.com/qazx2675/myrepo_agy.git
git fetch agy srv_handover
git merge --no-ff agy/srv_handover
git push origin srv_handover
```
