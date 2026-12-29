package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 목록에 오류가 있으면 이전 목록을 점검하지 않는다.
func TestCheckStopsOnListError(t *testing.T) {
	v := newEnv(t)
	runCheck(t, v.e)
	before := v.read("data/state.json")
	must(t, os.Remove(filepath.Join(v.dir, "args")))
	v.write("servers.txt", strings.Replace(testList, "OFF", "OF", 1))
	r := runCheck(t, v.e)
	if r.Err == nil {
		t.Fatal(r.Text())
	}
	for _, want := range []string{"점검 중단", "4번째 줄", listFormat, "UTF-8"} {
		if !strings.Contains(r.Text(), want) {
			t.Fatal(want, r.Text())
		}
	}
	if _, err := os.Stat(filepath.Join(v.dir, "args")); !os.IsNotExist(err) {
		t.Fatal("gossh 를 실행함")
	}
	if v.read("data/state.json") != before {
		t.Fatal("상태가 바뀜")
	}
	if log, _ := os.ReadFile(v.cfg.logPath()); !strings.Contains(string(log), "점검 중단: 4번째 줄") {
		t.Fatal(string(log))
	}
}

// servers.txt 에 중복 hostname 이 있으면 하단 최신 행만 남기고 파일을 원자적으로 정리한다.
func TestDedupFileSync(t *testing.T) {
	v := newEnv(t)
	dup := testList + "2026-12-12\t2026005\tDELL\tweb1\tweb\tA사업부\tOFF\tN\t하단최신행\n"
	target := filepath.Join(v.dir, "real_servers.txt")
	link := filepath.Join(v.dir, "servers.txt")
	must(t, os.Remove(link))
	must(t, os.WriteFile(target, []byte(dup), 0o640))
	must(t, os.Symlink(target, link))

	v.e.Refresh()
	h := host(t, v.e, "web1")
	if h.Note != "하단최신행" || h.HT != "OFF" {
		t.Fatalf("latest row not applied: %+v", h.Row)
	}
	fi, err := os.Lstat(link)
	must(t, err)
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink was replaced by regular file")
	}
	cleaned, err := os.ReadFile(target)
	must(t, err)
	if strings.Count(string(cleaned), "\tweb1\t") != 1 || !strings.Contains(string(cleaned), "하단최신행") {
		t.Fatalf("file not deduplicated:\n%s", cleaned)
	}
	log := v.e.Snapshot().Log
	found := false
	for _, l := range log {
		if strings.Contains(l, "[목록] 중복 호스트 1건 정리 · 최신(하단) 행 유지 (web1)") {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing dedup log: %v", log)
	}
}

func TestDedupErrorsAndTOCTOU(t *testing.T) {
	// 1) TOCTOU: 외부 수정이 발생하면 덮어쓰지 않고 errListChanged 반환
	v := newEnv(t)
	orig := []byte(testList + "2026-12-12\t2026005\tDELL\tweb1\tweb\tA사업부\tOFF\tN\tdup\n")
	v.write("servers.txt", string(orig))
	external := testList + "2026-12-12\t2026005\tDELL\text1\tweb\tA사업부\tOFF\tN\texternal\n"
	v.write("servers.txt", external)
	cl := &listCleanup{deduped: []string{"web1"}, cleaned: testList, orig: orig}
	if err := v.e.applyListCleanup(cl); err != errListChanged {
		t.Fatalf("expected errListChanged, got %v", err)
	}
	if got := v.read("servers.txt"); got != external {
		t.Fatalf("external edit overwritten:\n%s", got)
	}

	// 2) 깨진 심볼릭 링크는 일반 파일로 대체하지 않는다
	broken := filepath.Join(v.dir, "broken.txt")
	v.e.Cfg.List = broken
	must(t, os.Symlink(filepath.Join(v.dir, "missing-target.txt"), broken))
	if err := v.e.applyListCleanup(cl); err == nil {
		t.Fatal("expected error for broken symlink")
	}
	fi, err := os.Lstat(broken)
	must(t, err)
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("broken symlink replaced by regular file")
	}

	// 3) 정리 실패가 반복돼도 동일 listStamp 에서는 실패 로그를 한 번만 남긴다
	roDir := filepath.Join(v.dir, "ro")
	must(t, os.Mkdir(roDir, 0o755))
	roFile := filepath.Join(roDir, "servers.txt")
	must(t, os.WriteFile(roFile, orig, 0o644))
	v.e.Cfg.List = roFile
	v.e.listStamp = stamp{}
	must(t, os.Chmod(roDir, 0o555))
	defer os.Chmod(roDir, 0o755)
	if os.Geteuid() != 0 {
		v.e.Refresh()
		memo(t, v.e, "web1", "m1")
		memo(t, v.e, "web1", "m2")
		fails := 0
		for _, l := range v.e.Snapshot().Log {
			if strings.Contains(l, "[목록] 중복 호스트 1건 파일 정리 실패") {
				fails++
			}
		}
		if fails != 1 {
			t.Fatalf("expected 1 cleanup fail log, got %d: %v", fails, v.e.Snapshot().Log)
		}
	}
}

func TestHostLines(t *testing.T) {
	var hosts []string
	for i := range 50 {
		hosts = append(hosts, fmt.Sprintf("server-%02d", i))
	}
	got := hostLines(hosts, 40)
	for _, l := range got {
		if width(l) > 41 {
			t.Fatal(l)
		}
	}
	if j := strings.Join(got, " "); j != strings.Join(hosts, ", ") {
		t.Fatal(j)
	}
}

// 대상 조사 명령은 csh/tcsh 에서도 돌아야 한다.
func TestRemoteCmdNoShAssign(t *testing.T) {
	if !strings.Contains(remoteCmd, "; env LC_ALL=C LANG=C lscpu") {
		t.Fatal(remoteCmd)
	}
}
