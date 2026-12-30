package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func runCheck(t *testing.T, e *Engine) CheckReport {
	t.Helper()
	l, err := e.LockCheck()
	must(t, err)
	return e.RunCheck(context.Background(), l, "수동")
}

func TestCheck(t *testing.T) {
	v := newEnv(t)
	v.write("nothread.txt", "new1\n")
	r := runCheck(t, v.e)
	must(t, r.Err)
	// 대상: web1 web2 db1 (미투입 HW장애) + new1 (서비스 전). db2(Y)는 제외. 총 4대
	if r.Target != 4 || r.OK != 2 || len(r.On) != 2 || len(r.Off) != 0 || r.Same != 2 {
		t.Fatalf("%+v", r)
	}
	if h := host(t, v.e, "web1"); h.Status != Ready || h.HTReal != "ON" || h.SeenAt != "12-26 08:12" {
		t.Fatal(h)
	}
	if h := host(t, v.e, "new1"); h.Status != PlanOK || h.HTReal != "?" {
		t.Fatal(h)
	}
	if h := host(t, v.e, "web2"); h.Status != Down || h.HTReal != "" {
		t.Fatal(h)
	}
	if h := host(t, v.e, "db2"); h.Status != Done || h.Checked || h.Fault() {
		t.Fatal(h)
	}
	v.write("up.txt", "web2\n")
	r = runCheck(t, v.e)
	must(t, r.Err)
	want := "대상 4대 (미투입·비VM) · 접속 1대\n새로 접속됨 1대\n  web2  (2026-12-12, HW장애)\n접속 끊김 2대\n  web1  (2026-12-12, HW장애)\n  new1  (2026-12-28, 서비스 전)\n변화 없음 1대"
	if r.Text() != want {
		t.Fatal(r.Text())
	}
	log := v.read("data/check.log")
	if strings.Count(log, "\n") != 2 || !strings.HasPrefix(log, "2026-12-26 08:12:00 수동 완료 대상 4 접속 2") {
		t.Fatal(log)
	}
	if left, _ := os.ReadDir(v.cfg.tmpDir()); len(left) != 0 {
		t.Fatal("임시 폴더가 남음", left)
	}
	if lc := v.e.Snapshot().LastCheck; lc == nil || lc.Target != 4 || lc.OK != 1 {
		t.Fatal(lc)
	}
	if h := host(t, v.e, "web2"); h.Status != TodayReady {
		t.Fatalf("same-day recovery expected TodayReady, got %+v", h)
	}
}

// 접속은 됐는데 Thread 줄이 없으면 알고 있던 HT 를 "?" 로 바꾸지 않는다.
func TestCheckKeepsKnownHT(t *testing.T) {
	v := newEnv(t)
	must(t, runCheck(t, v.e).Err)
	v.write("nothread.txt", "web1\n")
	v.now = v.now.Add(time.Hour)
	must(t, runCheck(t, v.e).Err)
	if h := host(t, v.e, "web1"); h.HTReal != "ON" || !h.Reach || h.SeenAt != "12-26 09:12" {
		t.Fatalf("%+v", h.HostData)
	}
}

func TestCheckArgs(t *testing.T) {
	v := newEnv(t)
	t.Setenv("GOSH_SSH_JUMP", "envjump")
	must(t, runCheck(t, v.e).Err)
	args := v.read("args")
	if !strings.Contains(args, "-t\n10\n-J\nenvjump\necho __SH_OK__; env LC_ALL=C LANG=C lscpu | grep \"^Thread(s) per core\"\n") || strings.Contains(args, "-script") {
		t.Fatal(args)
	}
	v.write("srv_handover.conf", "JUMP=confjump\n")
	v.e.Cfg.User = "admin"
	must(t, runCheck(t, v.e).Err)
	if args = v.read("args"); !strings.Contains(args, "-J\nconfjump\n-u\nadmin\n") {
		t.Fatal(args)
	}
}

func TestCheckFailureKeepsState(t *testing.T) {
	v := newEnv(t)
	must(t, runCheck(t, v.e).Err)
	before := v.read("data/state.json")
	for name, gossh := range map[string]string{"없음": filepath.Join(v.dir, "nogossh"), "실패 종료": "/bin/false"} {
		v.e.Cfg.Gossh = gossh
		r := runCheck(t, v.e)
		if r.Err == nil || !strings.Contains(r.Text(), "상태는 바꾸지 않았습니다") {
			t.Fatal(name, r)
		}
		if v.read("data/state.json") != before {
			t.Fatal(name, "상태가 바뀜")
		}
	}
	if !strings.Contains(v.read("data/check.log"), "수동 실패 gossh") {
		t.Fatal(v.read("data/check.log"))
	}
}

func TestCheckTimeoutKillsGroup(t *testing.T) {
	v := newEnv(t)
	must(t, runCheck(t, v.e).Err) // web1, new1 접속
	v.write("gossh", hangGossh)
	v.e.Cfg.CheckTimeout = time.Second
	start := time.Now()
	r := runCheck(t, v.e)
	el := time.Since(start)
	must(t, r.Err)
	if el > 2500*time.Millisecond || !strings.Contains(r.Text(), "시간 제한으로 중단") || r.Unknown != 3 || len(r.Off) != 0 || r.OK != 2 {
		t.Fatalf("%v %+v", el, r)
	}
	if !host(t, v.e, "new1").Reach || !host(t, v.e, "web1").Reach {
		t.Fatal("끊긴 점검이 상태를 바꿈")
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(v.read("pid")))
	time.Sleep(200 * time.Millisecond)
	if err := syscall.Kill(pid, 0); err == nil {
		if b, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status"); !strings.Contains(string(b), "State:\tZ") {
			t.Fatal("자식 프로세스가 남음", pid)
		}
	}
}

func TestCheckCancel(t *testing.T) {
	v := newEnv(t)
	v.write("gossh", hangGossh)
	l, err := v.e.LockCheck()
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	go func() { time.Sleep(500 * time.Millisecond); cancel() }()
	r := v.e.RunCheck(ctx, l, "수동")
	if r.Err == nil || host(t, v.e, "web1").Reach {
		t.Fatal(r)
	}
}

// 점검 중: 다른 점검·요청 문구는 막히고, 사용자가 바꾼 값은 점검 결과가 덮지 않는다.
func TestDuringCheck(t *testing.T) {
	v := newEnv(t)
	b := v.open("userB")
	v.write("sleep", "1")
	l, err := v.e.LockCheck()
	must(t, err)
	done := make(chan CheckReport)
	go func() { done <- v.e.RunCheck(context.Background(), l, "수동") }()
	time.Sleep(300 * time.Millisecond)

	var busy *BusyError
	if _, err := b.LockCheck(); !errors.As(err, &busy) || err.Error() != "userA 점검 중" {
		t.Fatal(err)
	}
	if _, err := b.ConfirmRequest(); !errors.As(err, &busy) {
		t.Fatal(err)
	}
	b.Refresh()
	if c := b.Snapshot().Checking; c == nil || c.ID != "userA" {
		t.Fatal(c)
	}
	start := time.Now()
	memo(t, b, "web1", "점검 중 메모")
	_, err = b.Record(nil, ParseRecord("web2 INC-7"))
	must(t, err)
	v.e.Refresh() // 같은 프로세스의 화면도 막히지 않는다
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatal("점검이 저장을 막음", d)
	}
	must(t, (<-done).Err)
	if h := host(t, b, "web1"); h.Memo != "점검 중 메모" || !h.Reach {
		t.Fatal(h)
	}
	if h := host(t, b, "web2"); h.Inc != "INC-7" || h.Status != Done {
		t.Fatal(h)
	}
	if b.Snapshot().Checking != nil {
		t.Fatal("점검 표시가 남음")
	}
}

func TestHTAndTexts(t *testing.T) {
	v := newEnv(t)
	v.write("up.txt", "web1\nweb2\ndb1\n")
	ht := func(hosts ...string) HTReport {
		l, err := v.e.LockCheck()
		must(t, err)
		return v.e.RunHT(context.Background(), l, hosts)
	}
	if _, err := v.e.ConfirmRequest(); !errors.Is(err, ErrNoReady) {
		t.Fatal(err)
	}
	r := ht("web1", "web2")
	want := "안녕하세요. CF 담당자 님\n해당장비들 서비스일자에 hw 장애로인해 이관되지못한 장비들로 서비스 가동요청드립니다.\n서비스투입일 : 2026-12-26\nhostname|job종류|사업부\nweb1|web|A사업부\nweb2|web|A사업부"
	if r.Text != want || r.Message() != "" {
		t.Fatalf("%q %q", r.Text, r.Message())
	}
	if host(t, v.e, "web1").Reach {
		t.Fatal("HT 조사가 접속 상태를 바꿈")
	}
	v.write("ht_on.txt", "web1\ndb1\n")
	v.write("up.txt", "web1\ndb1\n")
	r = ht("web1", "web2", "db1")
	if r.Text != "" || r.Message() != "HT 가 일치하지 않아 코멘트를 만들지 않았습니다.\nweb2: HT ON · 확인 불가\ndb1: HT 목록 OFF ≠ 실제 ON" {
		t.Fatalf("%q", r.Message())
	}
	v.e.Refresh()
	if v.e.Snapshot().HTMismatch() != 1 {
		t.Fatal("불일치 수")
	}
	v.e.Cfg.Gossh = "/nonexistent"
	if r = ht("web1"); r.Err == nil || r.Text != "" || host(t, v.e, "web1").HTReal != "ON" {
		t.Fatal(r)
	}
	v.e.Cfg.Gossh = filepath.Join(v.dir, "gossh")

	v.write("up.txt", "web1\n")
	must(t, runCheck(t, v.e).Err)
	got, err := v.e.ConfirmRequest()
	must(t, err)
	want = "아래서버 1대는 현재 접속가능한 것으로 확인됩니다. 해당장비들 서비스 가능여부 확인부탁드립니다.\n\n- web1 / DELL 2026005, A사업부 (web, HT ON) / 서비스일자 2026-12-12 / 접속 확인 12-26 08:12"
	if got != want {
		t.Fatalf("%q", got)
	}
	v.write("templates/confirm.txt", "\ufeff{today} {count}대\r\n{list}\r\n")
	if got, _ = v.e.ConfirmRequest(); !strings.HasPrefix(got, "2026-12-26 1대\n- web1 /") {
		t.Fatalf("%q", got)
	}

	_, err = v.e.Record(nil, ParseRecord("web1 INC-5\nweb2"))
	must(t, err)
	v.e.Refresh()
	s := v.e.Snapshot()
	one, today := s.ExcelChoice("web1")
	if one == nil || len(today) != 2 || ExcelText(today) != "Y\tINC-5\t2026-12-26\nY\t\t2026-12-26" {
		t.Fatalf("%q", ExcelText(today))
	}
	p1, err := v.e.SaveOut("excel", "a")
	must(t, err)
	p2, err := v.e.SaveOut("excel", "b")
	must(t, err)
	if p1 == p2 || v.read("out/"+filepath.Base(p2)) != "b\n" {
		t.Fatal(p1, p2)
	}
}

func TestCheckAndHTSkipVM(t *testing.T) {
	v := newEnv(t)
	v.write("servers.txt", testList+
		"2026-12-12\tVM\tVMWARE\tvm-past\tweb\tA사업부\tOFF\tN\tVM 서버\tO\n"+
		"2026-12-12\tVM\tVMWARE\tvm-done\tweb\tA사업부\tOFF\tY\tVM 투입\tO\n"+
		"2026-12-28\tVM\tVMWARE\tvm-future\tweb\tA사업부\tON\tN\t신규 VM\tO\n")
	v.write("up.txt", "web1\nnew1\ndb2\nvm-past\nvm-done\nvm-future\n")
	v.e.Refresh()

	r := runCheck(t, v.e)
	must(t, r.Err)
	if r.Target != 4 || r.OK != 2 {
		t.Fatalf("unexpected counts: %+v", r)
	}
	args := v.read("args")
	if strings.Contains(args, "vm-past") || strings.Contains(args, "vm-done") || strings.Contains(args, "vm-future") || strings.Contains(args, "db2") {
		t.Fatalf("excluded host included in args: %s", args)
	}
	if h := host(t, v.e, "vm-past"); h.Status != Down || h.Reach || h.HTReal != "" || !h.Fault() {
		t.Fatalf("vm-past: %+v", h)
	}
	if h := host(t, v.e, "vm-done"); h.Status != VM || h.Reach || h.HTReal != "" || h.Fault() || h.IsDone() {
		t.Fatalf("vm-done: %+v", h)
	}
	if h := host(t, v.e, "vm-future"); h.Status != Plan || h.Reach || h.HTReal != "" || h.Fault() {
		t.Fatalf("vm-future: %+v", h)
	}
	if h := host(t, v.e, "db2"); h.Status != Done || h.Checked || h.Fault() {
		t.Fatalf("db2: %+v", h)
	}
	if v.e.Snapshot().Faults() != 4 {
		t.Fatalf("faults=%d want 4", v.e.Snapshot().Faults())
	}
	req, err := v.e.ConfirmRequest()
	must(t, err)
	if strings.Contains(req, "vm-past") || strings.Contains(req, "vm-future") {
		t.Fatalf("VM in confirm request: %s", req)
	}

	// 혼합 HT 조사: web1 은 lscpu(코멘트 포함), vm-past 는 ESXi esxcli(HT 만 저장, 코멘트 제외)
	l, err := v.e.LockCheck()
	must(t, err)
	hr := v.e.RunHT(context.Background(), l, []string{"web1", "vm-past"})
	if hr.Err != nil || !strings.Contains(hr.Text, "web1|web") || strings.Contains(hr.Text, "vm-past") ||
		len(hr.VMHosts) != 1 || hr.VMHosts[0] != "vm-past" || !strings.Contains(hr.Note(), "vm-past: ESXi HT OFF · 일치") {
		t.Fatalf("mixed RunHT: %+v", hr)
	}
	if h := host(t, v.e, "vm-past"); h.HTReal != "OFF" || h.Reach {
		t.Fatalf("vm-past after RunHT: %+v", h)
	}

	// VM 만 HT 조사: ESXi HT 조회 후 코멘트는 만들지 않고 VM 결과만 반환
	v.write("ht_on.txt", "vm-past\n")
	l, err = v.e.LockCheck()
	must(t, err)
	hr = v.e.RunHT(context.Background(), l, []string{"vm-past"})
	if hr.Err != nil || hr.Text != "" || len(hr.VMHosts) != 1 || !strings.Contains(hr.Message(), "vm-past: ESXi HT 목록 OFF ≠ 실제 ON") {
		t.Fatalf("vm-only RunHT: %+v msg=%q", hr, hr.Message())
	}
	if h := host(t, v.e, "vm-past"); h.HTReal != "ON" || !h.HTBad() {
		t.Fatalf("vm-past mismatch not recorded: %+v", h)
	}

	// VM 만 있는 목록 일반 점검: gossh 를 부르지 않고 대상 0
	v.e.Cfg.Gossh = "/nonexistent"
	v.write("servers.txt", "2026-12-12\tVM\tVMWARE\tvm-only\tweb\tA사업부\tOFF\tN\t\tO\n")
	v.e.Refresh()
	r = runCheck(t, v.e)
	if r.Err != nil || r.Target != 0 || r.OK != 0 {
		t.Fatalf("vm-only RunCheck: %+v", r)
	}
}

func TestTwoStageJumpFallbackAndESXi(t *testing.T) {
	v := newEnv(t)
	v.write("srv_handover.conf", "JUMP=jump01\n")
	v.write("servers.txt", testList+
		"2026-12-20\tVM\tVMWARE\tvm1\tweb\tA사업부\tON\tN\tESXi\tO\n")
	v.write("up.txt", "web1\n")                // 직접 접속 가능
	v.write("jump_up.txt", "web2\ndb1\nvm1\n") // 경유(jump01)로만 접속 가능
	v.write("ht_on.txt", "web1\nweb2\nvm1\n")
	v.e.Refresh()

	// 1) 일반 점검: 1단계 직접(web1 성공) -> 2단계 -J jump01(미응답 web2,db1,new1 만 재시도, web1 미포함)
	r := runCheck(t, v.e)
	must(t, r.Err)
	if r.Target != 4 || r.OK != 3 {
		t.Fatalf("2-stage check counts: %+v", r)
	}
	if !host(t, v.e, "web1").Reach || !host(t, v.e, "web2").Reach || !host(t, v.e, "db1").Reach || host(t, v.e, "new1").Reach {
		t.Fatalf("reachability mismatch after 2-stage check")
	}
	calls := v.read("calls.log")
	if !strings.Contains(calls, "J= HOSTS=web1,web2,db1,new1,") || !strings.Contains(calls, "J=jump01 HOSTS=web2,db1,new1,") {
		t.Fatalf("unexpected 2-stage calls:\n%s", calls)
	}

	// 2) 전부 직접 접속 가능하면 2단계 -J 를 호출하지 않는다
	must(t, os.Remove(filepath.Join(v.dir, "calls.log")))
	v.write("up.txt", "web1\nweb2\ndb1\nnew1\n")
	must(t, runCheck(t, v.e).Err)
	if calls = v.read("calls.log"); strings.Contains(calls, "J=jump01") {
		t.Fatalf("jump should be skipped when all direct succeed:\n%s", calls)
	}

	// 3) i 이관 후 ESXi VM(vm1): 직접 실패 -> -J jump01 경유 ESXi HT=ON 조회
	must(t, os.Remove(filepath.Join(v.dir, "calls.log")))
	v.write("up.txt", "")
	_, err := v.e.Record(nil, ParseRecord("vm1 INC-ESXI"))
	must(t, err)
	l, err := v.e.LockCheck()
	must(t, err)
	hr := v.e.RunRecordHT(context.Background(), l, []string{"vm1"})
	if hr.Err != nil || hr.Text != "" || !strings.Contains(hr.Message(), "vm1: ESXi HT ON · 일치") {
		t.Fatalf("ESXi jump RunRecordHT: %+v msg=%q", hr, hr.Message())
	}
	if h := host(t, v.e, "vm1"); h.HTReal != "ON" || h.Reach {
		t.Fatalf("vm1 state: %+v", h)
	}
	if calls = v.read("calls.log"); !strings.Contains(calls, "J= HOSTS=vm1,") || !strings.Contains(calls, "J=jump01 HOSTS=vm1,") {
		t.Fatalf("expected 2-stage jump for vm1:\n%s", calls)
	}

	// 4) 1단계 신호 종료(p1.partial=true) 후 2단계 정상 완료 시 p1.partial/p1.why 잔류 금지
	sigThenClean := `#!/bin/bash
jump=""
while [ $# -gt 0 ]; do
  case "$1" in
    -w) f=$2; shift 2 ;;
    -J) jump=$2; shift 2 ;;
    *) shift ;;
  esac
done
if [ -z "$jump" ]; then
  echo "web1: __SH_OK__"
  echo "web1: Thread(s) per core:  2"
  kill -KILL $$
fi
echo "web2: __SH_OK__"
echo "web2: Thread(s) per core:  2"
exit 0
`
	v.write("gossh", sigThenClean)
	r = runCheck(t, v.e)
	must(t, r.Err)
	if r.Why != "" || r.Unknown != 0 || !host(t, v.e, "web1").Reach || !host(t, v.e, "web2").Reach || host(t, v.e, "db1").Reach {
		t.Fatalf("stale partial after clean stage 2: rep=%+v db1=%+v", r, host(t, v.e, "db1"))
	}

	// 5) 혼합(HPC 성공 + VM 실패): HPC 코멘트는 생성되면서 Note()에 VM 실패 이유(VMWhy)가 포함된다
	hpcOKVMFail := `#!/bin/bash
cmd=""
while [ $# -gt 0 ]; do cmd=$1; shift; done
if [[ "$cmd" == *"esxcli"* ]]; then
  echo "[점프] 점프 서버 접속 실패: vm jump down" >&2
  exit 1
fi
echo "web1: __SH_OK__"
echo "web1: Thread(s) per core:  2"
exit 0
`
	v.write("gossh", hpcOKVMFail)
	l, err = v.e.LockCheck()
	must(t, err)
	hr = v.e.RunHT(context.Background(), l, []string{"web1", "vm1"})
	if hr.Err != nil || !strings.Contains(hr.Text, "web1|web") || !strings.Contains(hr.Note(), "vm jump down") {
		t.Fatalf("mixed HPC-ok VM-fail lost VMWhy: rep=%+v note=%q", hr, hr.Note())
	}
}

func TestFaultOnlyAndDayRollover(t *testing.T) {
	v := newEnv(t)
	v.write("up.txt", "")
	// Day 1: web1, web2, db1 불가 (new1 은 서비스 전, db2 는 투입 Y)
	l, err := v.e.LockCheck()
	must(t, err)
	r := v.e.RunCheckMode(context.Background(), l, "자동", true, nil)
	must(t, r.Err)
	if r.Target != 3 || !r.FaultOnly || !strings.Contains(r.Text(), "(HW장애)") {
		t.Fatalf("faultOnly report: %+v %q", r, r.Text())
	}
	if args := v.read("args"); strings.Contains(args, "new1") || strings.Contains(args, "db2") {
		t.Fatalf("non-fault host probed in faultOnly mode: %s", args)
	}

	// Day 2: web2 접속됨 -> TodayReady (HW장애(오늘가능))
	v.now = v.now.AddDate(0, 0, 1)
	v.write("up.txt", "web2\n")
	var marks int
	l, err = v.e.LockCheck()
	must(t, err)
	r = v.e.RunCheckMode(context.Background(), l, "자동", true, func(done, total int, host string) {
		if done == 1 && total == 3 && host == "web2" {
			marks++
		}
	})
	must(t, r.Err)
	if marks != 1 || host(t, v.e, "web2").Status != TodayReady {
		t.Fatalf("day2: marks=%d web2=%+v", marks, host(t, v.e, "web2"))
	}
	// 같은 날 재점검해도 TodayReady 유지
	l, err = v.e.LockCheck()
	must(t, err)
	must(t, v.e.RunCheckMode(context.Background(), l, "수동", false, nil).Err)
	if host(t, v.e, "web2").Status != TodayReady {
		t.Fatalf("day2 recheck should stay TodayReady: %+v", host(t, v.e, "web2"))
	}
	// Day 3: 계속 접속 가능 -> Ready (HW장애(가능))
	v.now = v.now.AddDate(0, 0, 1)
	l, err = v.e.LockCheck()
	must(t, err)
	must(t, v.e.RunCheckMode(context.Background(), l, "자동", true, nil).Err)
	if host(t, v.e, "web2").Status != Ready {
		t.Fatalf("day3 should become Ready: %+v", host(t, v.e, "web2"))
	}
	if sum := v.e.Snapshot().Summary(v.now); !strings.Contains(sum, "(HW장애 접속 ") {
		t.Fatalf("Summary missing HW장애 scope:\n%s", sum)
	}
	if log := v.read("data/check.log"); !strings.Contains(log, "자동(HW장애) 완료") {
		t.Fatalf("check.log missing scope: %s", log)
	}
}

func TestRolloverEdgeCasesAndLegacyState(t *testing.T) {
	v := newEnv(t)
	// legacy v1.3.0 state.json ("confirmed": true, 롤오버 필드 없음) 호환성
	legacy := `{"version":1,"created":"2026-12-01T00:00:00Z","rows":[],"hosts":{"web1":{"info":{"date":"2026-12-12","model":"2026005","vendor":"DELL","host":"web1","job":"web","bu":"A사업부","ht":"ON","yn":"N","note":""},"confirmed":true,"reach":true,"checked":true,"seenAt":"12-25 14:00"}},"log":[],"daily":{}}`
	v.write("data/state.json", legacy)
	v.e.Refresh()
	if h := host(t, v.e, "web1"); h.Status != Ready {
		t.Fatalf("legacy confirmed host should map to Ready, got %+v", h)
	}

	// 같은 날 up -> down -> up => TodayReady, 다시 down => RecoveredOn 초기화 및 Down
	v.write("up.txt", "web1\n")
	must(t, runCheck(t, v.e).Err)
	v.write("up.txt", "")
	must(t, runCheck(t, v.e).Err)
	if h := host(t, v.e, "web1"); h.Status != Down {
		t.Fatalf("expected Down, got %+v", h)
	}
	v.write("up.txt", "web1\n")
	must(t, runCheck(t, v.e).Err)
	if h := host(t, v.e, "web1"); h.Status != TodayReady || h.RecoveredOn != "2026-12-26" {
		t.Fatalf("same-day recovery should be TodayReady: %+v", h)
	}

	// partial 점검(점프 서버 실패): PrevDay/LastDay/TodayReady 유지
	prevDay := host(t, v.e, "web1").LastDay
	v.write("gossh", deadJumpGossh)
	r := runCheck(t, v.e)
	must(t, r.Err)
	if h := host(t, v.e, "web1"); h.Status != TodayReady || h.LastDay != prevDay {
		t.Fatalf("partial probe mutated rollover: %+v", h)
	}

	// TodayReady -> 정상 down => RecoveredOn 초기화
	v.write("gossh", fakeGossh)
	v.write("up.txt", "")
	must(t, runCheck(t, v.e).Err)
	if h := host(t, v.e, "web1"); h.Status != Down || h.RecoveredOn != "" {
		t.Fatalf("down should clear RecoveredOn: %+v", h)
	}

	// 점검 도중 투입(Y)/VM/미래일 변경 시 apply 단계에서 제외
	v.write("up.txt", "web1\nweb2\ndb1\n")
	v.write("sleep", "0.3")
	l, err := v.e.LockCheck()
	must(t, err)
	done := make(chan CheckReport, 1)
	go func() { done <- v.e.RunCheckMode(context.Background(), l, "자동", true, nil) }()
	time.Sleep(100 * time.Millisecond)
	_, err = v.open("b").Record(nil, ParseRecord("web1 INC-MID"))
	must(t, err)
	v.write("servers.txt", strings.Replace(strings.Replace(testList, "2026-12-12\t2026005\tDELL\tweb2\tweb\tA사업부\tON\tN", "2026-12-28\t2026005\tDELL\tweb2\tweb\tA사업부\tON\tN", 1), "2026-12-19\t2026012\tHPE\tdb1\tdb\tB사업부\tOFF\tN", "2026-12-19\t2026012\tHPE\tdb1\tdb\tB사업부\tOFF\tN\t\tO", 1))
	rep := <-done
	must(t, rep.Err)
	if rep.Target != 0 || host(t, v.e, "web2").Reach || host(t, v.e, "db1").Reach {
		t.Fatalf("mid-probe changed hosts were applied: rep=%+v web2=%+v db1=%+v", rep, host(t, v.e, "web2"), host(t, v.e, "db1"))
	}
}

func TestLineSinkANSIAndKorean(t *testing.T) {
	calls := 0
	sink := &lineSink{
		want:    map[string]bool{"h1": true, "h2": true, "esx1": true, "esx2": true},
		marked:  map[string]bool{},
		threads: map[string]int{},
		esxiHT:  map[string]string{},
		onMark:  func(string) { calls++ },
	}
	sink.line("\x1b[32mh1: __SH_OK__\x1b[0m")
	sink.line("\x1b[32mh1: __SH_OK__\x1b[0m") // 중복 marker 는 콜백 1회
	sink.line("\x1b[32mh1: Thread(s) per core:  2\x1b[0m")
	sink.line("h2: __SH_OK__")
	sink.line("h2: 코어당 스레드:  1")
	sink.line("esx1: __SH_OK__")
	sink.line("esx1:    Hyperthreading Active: true")
	sink.line("esx2: __SH_OK__")
	sink.line("esx2:    Hyperthreading Active: false")
	if !sink.marked["h1"] || sink.threads["h1"] != 2 {
		t.Fatalf("h1 ANSI parse failed: marked=%v threads=%v", sink.marked["h1"], sink.threads["h1"])
	}
	if !sink.marked["h2"] || sink.threads["h2"] != 1 {
		t.Fatalf("h2 Korean parse failed: marked=%v threads=%v", sink.marked["h2"], sink.threads["h2"])
	}
	if sink.esxiHT["esx1"] != "ON" || sink.esxiHT["esx2"] != "OFF" {
		t.Fatalf("ESXi HT parse failed: %+v", sink.esxiHT)
	}
	if calls != 4 {
		t.Fatalf("onMark calls=%d want 4", calls)
	}
}
