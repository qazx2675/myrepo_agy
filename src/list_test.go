package main

import (
	"strings"
	"testing"
)

func TestParseList(t *testing.T) {
	ok := "2026-12-12,M1,DELL,h1,web,A,on,n"
	for _, c := range []struct {
		name, in string
		rows     int
		err      string
	}{
		{"쉼표, 8열, 소문자", ok, 1, ""},
		{"탭, 비고에 쉼표, 빈 끝 열", "2026.12.12\tM1\tDELL\th1\tweb\tA\tON\tY\ta,b\t\t\r\n", 1, ""},
		{"머리글·주석·BOM", "\ufeff서비스일자,a\n# x\n\n" + ok, 1, ""},
		{"열 부족", "2026-12-12,M1,DELL", 0, "1번째 줄: 열이 8개~10개여야 합니다 (3개)"},
		{"열 초과", "2026-12-12,M1,DELL,h1,web,A,ON,N,note,O,extra", 0, "1번째 줄: 열이 8개~10개여야 합니다 (11개)"},
		{"빈 열", "2026-12-12,M1,,h1,web,A,ON,N", 0, "1번째 줄: 3번째 열이 비어 있습니다"},
		{"날짜 형식", "12-12,M1,DELL,h1,web,A,ON,N", 0, "서비스일자는"},
		{"없는 날짜", "2026-02-30,M1,DELL,h1,web,A,ON,N", 0, "서비스일자는"},
		{"HT", "2026-12-12,M1,DELL,h1,web,A,O,N", 0, "HT 는 ON 또는 OFF"},
		{"투입", "2026-12-12,M1,DELL,h1,web,A,ON,X", 0, "투입여부는"},
		{"VM여부 오류", "2026-12-12,M1,DELL,h1,web,A,ON,N,,Y", 0, "VM여부는"},
		{"중복은 최신 하단 유지", ok + "\n" + strings.Replace(ok, ",n", ",y", 1), 1, ""},
		{"hostname 문자", "2026-12-12,M1,DELL,h[1-3],web,A,ON,N", 0, "쓸 수 없는 문자"},
		{"hostname 쉼표", "2026-12-12\tM1\tDELL\th1,h2\tweb\tA\tON\tN", 0, "쓸 수 없는 문자"},
		{"EUC-KR", ok + "\n# \xb0\xa1\xb3\xaa", 0, "파일이 UTF-8 이 아닙니다"},
		{"빈 파일", "# only\n", 0, "읽을 수 있는 서버가 없습니다"},
	} {
		rows, errs := ParseList(c.in)
		joined := strings.Join(errs, "|")
		if len(rows) != c.rows || (c.err == "") != (len(errs) == 0) || !strings.Contains(joined, c.err) {
			t.Errorf("%s: rows=%d errs=%q", c.name, len(rows), joined)
		}
	}
}

func TestParseListDedup(t *testing.T) {
	in := "\ufeff서비스일자,모델,벤더,hostname,업무,사업부,HT,투입여부,비고,VM여부\n" +
		"# 유지할 주석\n" +
		"2026-12-12,R650,DELL,h1,web,A,ON,N,이전행,\n" +
		"2026-12-12,R650,DELL,h2,db,B,OFF,N,유지행,\n" +
		"2026-12-12,R650,DELL,h1,web,A,ON,N,중간행,\n" +
		"2026-12-12,R650,DELL,h1,web,A,OFF,Y,최신행,\n"
	rows, deduped, cleaned, errs := ParseListDedup(in)
	if len(errs) != 0 || len(rows) != 2 {
		t.Fatalf("rows=%+v errs=%v", rows, errs)
	}
	if len(deduped) != 1 || deduped[0] != "h1" {
		t.Fatalf("deduped=%v", deduped)
	}
	if rows[0].Host != "h1" || rows[0].YN != "Y" || rows[0].HT != "OFF" || rows[0].Note != "최신행" {
		t.Fatalf("expected latest h1, got %+v", rows[0])
	}
	if !strings.HasPrefix(cleaned, "\ufeff") || !strings.Contains(cleaned, "# 유지할 주석") ||
		strings.Contains(cleaned, "이전행") || strings.Contains(cleaned, "중간행") ||
		!strings.Contains(cleaned, "최신행") || !strings.Contains(cleaned, "유지행") || !strings.HasSuffix(cleaned, "\n") {
		t.Fatalf("unexpected cleaned:\n%q", cleaned)
	}

	// 다른 줄에 오류가 있으면 cleaned 는 비어 있어야 한다
	bad := "2026-12-12,R650,DELL,h1,web,A,ON,N,1,\n2026-12-12,R650,DELL,h1,web,A,ON,N,2,\nbad\n"
	_, _, cleaned, errs = ParseListDedup(bad)
	if len(errs) == 0 || cleaned != "" {
		t.Fatalf("expected error and empty cleaned: errs=%v cleaned=%q", errs, cleaned)
	}

	// CRLF 와 마지막 개행 없음 보존
	crlf := "2026-12-12,R650,DELL,h1,web,A,ON,N,old,\r\n2026-12-12,R650,DELL,h2,db,B,OFF,N,keep,\r\n2026-12-12,R650,DELL,h1,web,A,OFF,N,new,"
	rows, deduped, cleaned, errs = ParseListDedup(crlf)
	if len(errs) != 0 || len(rows) != 2 || len(deduped) != 1 || cleaned != "2026-12-12,R650,DELL,h2,db,B,OFF,N,keep,\r\n2026-12-12,R650,DELL,h1,web,A,OFF,N,new," {
		t.Fatalf("CRLF/no-trailing-newline mismatch: rows=%+v deduped=%v cleaned=%q errs=%v", rows, deduped, cleaned, errs)
	}
}

func TestParseListVM(t *testing.T) {
	for _, c := range []struct {
		name, in string
		wantVM   bool
	}{
		{"대문자 O", "2026-12-12\tM1\tDELL\tv1\tweb\tA\tON\tN\t비고\tO", true},
		{"소문자 o + 빈 비고", "2026-12-12\tM1\tDELL\tv2\tweb\tA\tON\tN\t\to", true},
		{"X", "2026-12-12\tM1\tDELL\tv3\tweb\tA\tON\tN\t\tX", false},
		{"N", "2026-12-12\tM1\tDELL\tv4\tweb\tA\tON\tN\t\tn", false},
		{"빈칸", "2026-12-12\tM1\tDELL\tv5\tweb\tA\tON\tN\t\t", false},
		{"끝 빈 탭", "2026-12-12\tM1\tDELL\tv6\tweb\tA\tON\tN\t비고\tO\t\t\r\n", true},
		{"쉼표 10열", "2026-12-12,M1,DELL,v7,web,A,ON,N,,O", true},
	} {
		rows, errs := ParseList(c.in)
		if len(errs) != 0 || len(rows) != 1 || rows[0].VM != c.wantVM {
			t.Errorf("%s: rows=%+v errs=%v wantVM=%v", c.name, rows, errs, c.wantVM)
		}
	}
}

func TestParseSort(t *testing.T) {
	rows, _ := ParseList("2026-12-19,2,HPE,b,j,u,ON,N\n2026-12-12,2,HPE,a,j,u,ON,N\n2026-12-12,1,dell,c,j,u,ON,N\n2026-12-12,1,LENOVO,d,j,u,ON,N")
	var got []string
	for _, r := range rows {
		got = append(got, r.Host)
	}
	if strings.Join(got, "") != "cadb" {
		t.Fatal(got)
	}
}

func TestStatus(t *testing.T) {
	past, prev, today, future := "2026-12-20", "2026-12-25", "2026-12-26", "2026-12-28"
	for i, c := range []struct {
		date, yn string
		vm       bool
		d        HostData
		want     Status
		fault    bool
		target   bool
	}{
		{past, "N", false, HostData{}, Down, true, true},
		{past, "N", false, HostData{Reach: true, LastDay: today, PrevDay: prev, PrevReach: true}, Ready, true, true},
		{past, "N", false, HostData{Reach: true, LastDay: today, PrevDay: prev, PrevReach: false}, TodayReady, true, true},
		{past, "N", false, HostData{Reach: true, LastDay: prev, PrevDay: "2026-12-24", PrevReach: false, RecoveredOn: prev}, Ready, true, true},
		{past, "N", false, HostData{Reach: true, RecoveredOn: today}, TodayReady, true, true},
		{past, "N", false, HostData{Reach: true, RecoveredOn: prev}, Ready, true, true},
		{past, "Y", false, HostData{}, Done, false, false},
		{past, "Y", false, HostData{Checked: true, Reach: false}, Done, false, false},
		{past, "N", false, HostData{IDate: today}, Done, false, false},
		{past, "N", false, HostData{IDate: today, Inc: "INC"}, Done, false, false},
		{today, "N", false, HostData{}, Plan, false, true},
		{future, "N", false, HostData{Reach: true}, PlanOK, false, true},
		{past, "N", true, HostData{}, Down, true, false},
		{future, "N", true, HostData{}, Plan, false, false},
		{past, "Y", true, HostData{}, VM, false, false},
		{past, "N", true, HostData{IDate: today}, VM, false, false},
	} {
		h := Host{Row: Row{Date: c.date, YN: c.yn, VM: c.vm}, HostData: c.d}
		h.Status = statusOf(h.Row, c.d, today)
		if h.Status != c.want || h.Fault() != c.fault {
			t.Errorf("%d: got %s fault=%v want %s fault=%v", i, h.Status, h.Fault(), c.want, c.fault)
		}
		if h.target(today) != c.target {
			t.Errorf("%d: target=%v want %v", i, h.target(today), c.target)
		}
		if c.vm && h.IsDone() {
			t.Errorf("%d: VM must not be done", i)
		}
	}
	vmUnprobed := Host{Row: Row{Date: past, HT: "ON", YN: "N", VM: true}}
	if vmUnprobed.HTBad() || vmUnprobed.HTText() != "ON (점검 제외)" {
		t.Errorf("unprobed VM HT: bad=%v text=%q", vmUnprobed.HTBad(), vmUnprobed.HTText())
	}
	vmProbed := Host{Row: Row{Date: past, HT: "ON", YN: "N", VM: true}, HostData: HostData{HTReal: "OFF"}}
	if !vmProbed.HTBad() || vmProbed.HTText() != "목록 ON ≠ 실제 OFF" {
		t.Errorf("probed VM HT: bad=%v text=%q", vmProbed.HTBad(), vmProbed.HTText())
	}
	for d, want := range map[string]string{prev: "D+1", today: "D-Day", future: "D-2"} {
		if got := DPlus(today, d); got != want {
			t.Error(d, got)
		}
	}
}

func TestFilterHosts(t *testing.T) {
	hosts := []Host{
		{Row: Row{Host: "web-01", Vendor: "DELL", Model: "R650", Job: "web", BU: "A사업부", Note: "보드교체"}, Status: Down},
		{Row: Row{Host: "web-02", Vendor: "DELL", Model: "R650", Job: "web", BU: "A사업부"}, Status: TodayReady},
		{Row: Row{Host: "vm-01", Vendor: "VMWARE", Model: "VM", Job: "api", BU: "A사업부", VM: true}, Status: VM},
		{Row: Row{Host: "new-01", Vendor: "DELL", Model: "R750", Job: "web", BU: "C사업부"}, Status: Plan},
		{Row: Row{Host: "done-01", Vendor: "DELL", Model: "R650", Job: "web", BU: "A사업부"}, HostData: HostData{IDate: "2026-12-22"}, Status: Done},
	}
	cases := []struct {
		handover string
		exact    Status
		filter   string
		search   string
		want     string
	}{
		{"", "", "", "", "web-01,web-02,vm-01,new-01,done-01"},
		{"", "", "fault", "", "web-01,web-02"},
		{"", "", "today_ok", "", "web-02"},
		{"", "", "vm", "", "vm-01"},
		{"", "", "plan", "", "new-01"},
		{"", "", "done", "", "done-01"},
		{"", Down, "", "", "web-01"},
		{"2026-12-22", "", "", "", "done-01"},
		{"", "", "", "보드", "web-01"},
		{"", "", "fault", "a사업부", "web-01,web-02"},
		{"", "", "today_ok", "web-01", ""},
	}
	for _, c := range cases {
		var names []string
		for _, h := range FilterHostsEx(hosts, c.handover, c.exact, c.filter, c.search) {
			names = append(names, h.Host)
		}
		if got := strings.Join(names, ","); got != c.want {
			t.Errorf("case %+v: got %q want %q", c, got, c.want)
		}
	}
}
