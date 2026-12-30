# 머지 필요 안내 (MERGE_NOTE)

> **주의:** 이 저장소(`qazx2675/myrepo_agy`)의 `srv_handover` 브랜치 작업 내용은 **기존 저장소 `qazx2675/myrepo`의 `srv_handover` 브랜치에 머지(merge)가 필요합니다.**

## 작업 요약 (`srv_handover` v1.5.0)

- **`gossh -J` 2단계 경유 조사** (`src/check.go`):
  - 전체 점검(시작·`r`·`--auto`·`check`) 및 `i` HT 조사에서 1단계 직접 접속 → `JUMP`/`GOSH_SSH_JUMP` 설정 시 미응답 서버만 2단계 `gossh -J <jump>` 재시도.
- **VM(ESXi 8.0.3+) HT 조회** (`src/check.go`, `src/model.go`, `src/tui_keys.go`, `src/tui_panels.go`):
  - 일반 점검은 VM 제외 유지. `i` 이관 완료 기록 시 VM 서버도 `esxcli hardware cpu global get` (`Hyperthreading Active`)로 ESXi HT 를 조회·저장하고 `p` 결과·상세에 표시(HPC 가동 요청 코멘트 제외).
- **주간 월요일 메일 공유 화면 (`w` / 한글 `ㅈ`)** (`src/texts.go`, `src/tui_dialog.go`, `src/tui_keys.go`, `src/tui_panels.go`):
  - `IDate` 기준(목록 삭제 서버 포함)으로 `* HPC` / `* VM` 섹션별 탭(`\t`) 구분 표 출력, 0대 섹션 생략, `[`/`]` 주간 이동, 복사 및 `out/` 저장.
- **이전 v1.4.0 변경 포함**: 7개 상태(`HW장애(오늘가능)` 포함), `--auto` 2시간 HW장애 전용 재조사, `--reset` 점검 상태 초기화, `servers.txt` 중복 하단 행 정리, `96×26` TUI 개편, 통일 로그.
- **문서·바이너리 갱신**: 버전 `1.5.0` 반영 (`src/main.go`, `build.sh`, `README.md`, `CHANGELOG.md`, `MERGE_NOTE.md`), `srv_handover_os8` 재빌드 및 `gofmt`/`go vet`/`go test -race ./...` 통과.

## 기존 저장소(`qazx2675/myrepo`)로 머지 방법

```bash
git clone -b srv_handover https://github.com/qazx2675/myrepo.git
cd myrepo
git remote add agy https://github.com/qazx2675/myrepo_agy.git
git fetch agy srv_handover
git merge --no-ff agy/srv_handover
git push origin srv_handover
```
