# 머지 필요 안내 (MERGE_NOTE)

> **주의:** 이 저장소(`qazx2675/myrepo_agy`)의 `srv_handover` 브랜치 작업 내용은 **기존 저장소 `qazx2675/myrepo`의 `srv_handover` 브랜치에 머지(merge)가 필요합니다.**

## 작업 요약 (`srv_handover` v1.3.0)

- **목록 10열 `VM여부` 추가** (`src/list.go`, `src/check.go`, `servers.txt.sample`):
  - 형식: `서비스일자	모델	벤더	hostname	업무	사업부	HT	투입여부	비고	VM여부`
  - 8~10열 허용(기존 8~9열 파일 하위 호환). `VM여부`: `O`/`o`(VM), `X`/`N`/빈칸(일반), 그 외 오류.
- **HW장애 / 접속불가 분리 및 VM 제외 전체 점검** (`src/model.go`, `src/check.go`, `src/tui_keys.go`):
  - `VM여부=O` 제외 **전체 서버**(투입 완료 `Y` 포함)를 `gossh` 로 점검해 접속 여부·HT 갱신.
  - `HW장애(불가)` / `HW장애(가능)` / `인시던트 대기` 와 투입 완료 후 미접속인 `접속불가`를 별도 상태·집계로 분리.
  - `VM여부=O` + `투입여부=Y`(또는 이관 기록) → `VM(점검제외)` (보라색, `전 접속불가` 회색과 구분).
  - `VM여부=O` + `투입여부=N` → 서비스일자에 따라 `HW장애` / `서비스 전` 분류 (점검·HT 제외 유지).
- **시작 자동 조사 + `r` 수동 새로고침 & 목록 필터** (`src/tui.go`, `src/tui_keys.go`, `src/tui_dialog.go`, `src/tui_panels.go`):
  - TUI 실행 시 초기 1회 자동 조사, 1초 자동 감시 해제, `r`(새로고침) 시 `servers.txt` 재로드 + `gossh` 재조사.
  - `f`(상태 필터 순환), `/`(키워드 검색), `Esc`(일자·상태·검색 필터 해제).
- **HT 파싱·`gossh` 보강** (`src/check.go`, `src/config.go`):
  - 원격 명령 `env LC_ALL=C LANG=C lscpu`, ANSI 코드 제거, 한글 `코어당 스레드:` fallback, `GOSSH` 미지정 시 `PATH` fallback, 실패 시 첫 stderr 줄 표시.
- **문서·바이너리 갱신**:
  - 버전 `1.3.0` 반영 (`src/main.go`, `build.sh`, `demo/demo.sh`, `README.md`, `ARCHITECTURE.md`, `CHANGELOG.md`, `계획서.md`).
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
