# 머지 필요 안내 (MERGE_NOTE)

> **주의:** 이 저장소(`qazx2675/myrepo_agy`)의 `srv_handover` 브랜치 작업 내용은 **기존 저장소 `qazx2675/myrepo`의 `srv_handover` 브랜치에 머지(merge)가 필요합니다.**

## 작업 요약 (`srv_handover` v1.2.0)

- **목록 10열 `VM여부` 추가** (`src/list.go`, `src/check.go`, `servers.txt.sample`):
  - 형식: `서비스일자	모델	벤더	hostname	업무	사업부	HT	투입여부	비고	VM여부`
  - 8~10열 허용(기존 8~9열 파일 하위 호환). `VM여부`: `O`/`o`(VM), `X`/`N`/빈칸(일반), 그 외 오류.
- **VM 전용 상태 분리 및 접속·HT 점검 제외** (`src/model.go`, `src/check.go`, `src/tui_keys.go`):
  - `VM여부`가 `O`인 서버는 목록·상세 정보를 그대로 출력하되 `gossh` 접속 점검(`r`, `check`)과 HT 조사(`i`, 가동 요청)에서 제외.
  - `VM여부=O` + `투입여부=Y`(또는 이관 기록 있음) → `VM(점검제외)` (`- VM(제외)`, 완료 집계 제외).
  - `VM여부=O` + `투입여부=N`(미이관) → 서비스일자에 따라 `HW장애` / 서비스 전으로 분류 (점검·HT 조사는 계속 제외).
  - `i` 이관 기록 시 VM만 있으면 `gossh` 호출 없이 즉시 기록되고 상태는 `VM(점검제외)` 유지.
- **TUI·요약·문서·바이너리 갱신**:
  - `src/texts.go`, `src/tui_draw.go`, `src/tui_panels.go` (`VM여부`, `점검 제외 (VM)` 표시, 120×30 최소 크기 호환).
  - 버전 `1.2.0` 반영 (`src/main.go`, `build.sh`, `demo/demo.sh`, `README.md`, `ARCHITECTURE.md`, `CHANGELOG.md`, `계획서.md`).
  - `srv_handover_os8` 정적 바이너리 재빌드 및 `go test ./...` / `go vet ./...` / `gofmt` 통과.

## 기존 저장소(`qazx2675/myrepo`)로 머지 방법

```bash
git clone -b srv_handover https://github.com/qazx2675/myrepo.git
cd myrepo
git remote add agy https://github.com/qazx2675/myrepo_agy.git
git fetch agy srv_handover
git merge --no-ff agy/srv_handover
git push origin srv_handover
```
