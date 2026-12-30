package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

// find 는 (x0,y0) 부터의 칸에서 글을 찾아 첫 칸의 자리를 돌려준다.
func (x *tester) find(s string, x0, y0 int) (int, int) {
	x.t.Helper()
	cells, w, h := x.scr.GetContents()
	for y := y0; y < h; y++ {
		line, cols := "", []int{}
		for i := x0; i < w; {
			r := cells[y*w+i].Runes[0]
			for range len(string(r)) {
				cols = append(cols, i)
			}
			line += string(r)
			i += runeWidth(r)
		}
		if at := strings.Index(line, s); at >= 0 {
			return cols[at], y
		}
	}
	x.t.Fatalf("화면에 없음: %q\n%s", s, x.dump())
	return 0, 0
}

func (x *tester) mouseEv(px, py int, b tcell.ButtonMask) { x.event(tcell.NewEventMouse(px, py, b, 0)) }

func (x *tester) clickAt(px, py int) {
	x.mouseEv(px, py, tcell.Button1)
	x.mouseEv(px, py, tcell.ButtonNone)
}

func (x *tester) click(s string, x0, y0 int) { x.clickAt(x.find(s, x0, y0)) }

func TestMouseTabsDatesVendors(t *testing.T) {
	x := newTester(t, mockEnv(t).e, 120, 42)
	for _, c := range []struct {
		label string
		tab   int
	}{{"2 서버 목록", 2}, {"3 이력", 3}, {"1 현황", 1}} {
		x.click(c.label, 0, 0)
		if x.u.tab != c.tab {
			t.Fatal(c.label, x.u.tab)
		}
	}
	x.click("2026-12-12", 0, 12)
	if x.u.filter != "2026-12-12" {
		t.Fatal("일자 줄:", x.u.filter)
	}
	x.click("]▶", 48, 11)
	if x.u.filter != "2026-12-19" {
		t.Fatal("▶:", x.u.filter)
	}
	x.click("◀[", 48, 11)
	x.click("◀[", 48, 11)
	if x.u.filter != "2026-12-05" {
		t.Fatal("◀:", x.u.filter)
	}
	px, py := x.find("]▶", 48, 11)
	x.clickAt(px+1, py) // ▶ 글자
	if x.u.filter != "2026-12-12" {
		t.Fatal("▶ 글자:", x.u.filter)
	}
	// 상태별 대수 행 클릭 필터 (재클릭 해제)
	x.u.filter = ""
	x.u.recalc()
	x.u.draw()
	x.click("HW장애(오늘가능)", 0, 1)
	if x.u.exactStatus != TodayReady || len(x.u.vis) != 1 || x.u.vis[0].Host != "db-a02" {
		t.Fatalf("상태 행 클릭: exact=%s vis=%v", x.u.exactStatus, x.u.vis)
	}
	x.click("HW장애(오늘가능)", 0, 1)
	if x.u.exactStatus != "" {
		t.Fatalf("상태 행 재클릭 해제 실패: %s", x.u.exactStatus)
	}
	// 달력 서비스일(2026-12-05 = 5) 및 이관일(2026-12-23 = •) 클릭 필터
	dx, dy := x.find(" 5", 84, 2)
	x.clickAt(dx, dy)
	if x.u.filter != "2026-12-05" {
		t.Fatalf("달력 서비스일 클릭 실패: %q\n%s", x.u.filter, x.dump())
	}
	hx, hy := x.find("•", 84, 2)
	x.clickAt(hx, hy)
	if x.u.handoverFilter == "" || x.u.filter != "" {
		t.Fatalf("달력 이관일(•) 클릭 실패: handover=%q date=%q\n%s", x.u.handoverFilter, x.u.filter, x.dump())
	}
}

func TestMouseRows(t *testing.T) {
	v := mockEnv(t)
	x := newTester(t, v.e, 120, 42)
	// 1번 화면은 목록이 낮아서 위쪽 줄을 누른다
	x.click("■ app-a03", 0, 27)
	if x.u.selHost != "app-a03" || x.u.dlg != nil {
		t.Fatal("1번 화면:", x.u.selHost)
	}
	x.press("2")
	x.click("■ web-b02", 0, 3)
	if x.u.selHost != "web-b02" || x.u.dlg != nil {
		t.Fatal("2번 화면:", x.u.selHost)
	}
	v.now = v.now.Add(time.Second)
	// 느린 두 번, 다른 줄을 빠르게 두 번은 Enter 가 아니다
	x.click("■ web-b02", 0, 3)
	v.now = v.now.Add(time.Second)
	x.click("■ web-b02", 0, 3)
	x.click("■ app-b01", 0, 3)
	if x.u.dlg != nil || x.u.selHost != "app-b01" || len(x.copies) != 0 {
		t.Fatal("Enter 가 실행됨", x.u.selHost)
	}
	// 키를 누른 뒤의 누름은 두 번 누름이 아니다
	x.press(tcell.KeyUp)
	x.click("■ app-b01", 0, 3)
	if x.u.dlg != nil {
		t.Fatal("키 뒤의 누름이 Enter")
	}
	x.click("■ app-b01", 0, 3)
	x.has("이관 완료 기록")
	// 대화 화면에서는 아무것도 하지 않는다
	sel := x.u.selHost
	x.mouseEv(10, 10, tcell.WheelDown)
	for y := range 42 {
		for px := 0; px < 120; px += 3 {
			x.clickAt(px, y)
		}
	}
	if x.u.dlg == nil || x.u.selHost != sel || x.u.tab != 2 || x.u.quit {
		t.Fatal("대화 화면에서 마우스가 동작함")
	}
}

func TestMouseHeldAndCopyScreen(t *testing.T) {
	x := newTester(t, mockEnv(t).e, 120, 42)
	x.press("2")
	ax, ay := x.find("■ web-b02", 0, 3)
	bx, by := x.find("■ app-b01", 0, 3)
	x.mouseEv(ax, ay, tcell.Button1)
	x.mouseEv(bx, by, tcell.Button1) // 누른 채
	if x.u.selHost != "web-b02" {
		t.Fatal("누른 동안 다시 동작:", x.u.selHost)
	}
	x.mouseEv(bx, by, tcell.ButtonNone) // 뗄 때는 동작하지 않는다
	if x.u.selHost != "web-b02" {
		t.Fatal("뗄 때 동작:", x.u.selHost)
	}
	x.mouseEv(bx, by, tcell.Button2)
	x.mouseEv(bx, by, tcell.Button3)
	if x.u.selHost != "web-b02" {
		t.Fatal("다른 버튼이 동작:", x.u.selHost)
	}
	// 복사 화면으로 가면 뗀 것이 오지 않는다. 돌아온 첫 누름이 먹혀야 한다
	x.press(tcell.KeyHome)
	kx, ky := x.find("s 요약", 0, 41)
	x.mouseEv(kx, ky, tcell.Button1)
	if len(x.copies) != 1 || !x.u.drainEvents {
		t.Fatal("요약 복사 화면 또는 drainEvents 누락")
	}
	x.mouseEv(bx, by, tcell.Button1)
	if x.u.selHost != "app-b01" {
		t.Fatal("복사 화면 뒤 첫 누름이 무시됨:", x.u.selHost)
	}
}

func TestMouseDoubleClickDone(t *testing.T) {
	x := newTester(t, mockEnv(t).e, 120, 42)
	x.press("2")
	x.click("■ web-b01", 0, 3)
	x.click("■ web-b01", 0, 3)
	if len(x.copies) != 1 || !strings.Contains(x.copies[0], "EDM") {
		t.Log(x.u.selHost, x.u.sel, x.u.msg, x.u.dlg, "\n"+x.dump())
		t.Fatal(x.copies)
	}
}

// 목록이 넘칠 때 위쪽 줄을 눌러도 줄이 밀리지 않아야 두 번 누름이 같은 서버에 닿는다.
func TestMouseScrolledList(t *testing.T) {
	x := newTester(t, mockEnv(t).e, 120, 42)
	x.press(tcell.KeyEnd)
	top := x.u.listTop
	if top == 0 {
		t.Fatal("목록이 넘치지 않음")
	}
	var h *hit
	for i := range x.u.mouse.hits {
		if p := &x.u.mouse.hits[i]; p.y >= 28 && p.y < 40 && p.x == 1 {
			h = p
			break
		}
	}
	px, py := h.x+5, h.y
	x.clickAt(px, py)
	name := x.u.selHost
	if x.u.listTop != top || x.u.sel == len(x.u.vis)-1 {
		t.Fatal("누른 뒤 목록이 밀림", top, x.u.listTop)
	}
	x.u.reload()
	x.u.draw()
	if x.u.listTop != top {
		t.Fatal("다시 읽은 뒤 목록이 밀림")
	}
	x.clickAt(px, py)
	if x.u.selHost != name || x.u.mouse.last != "" {
		t.Fatal("두 번 누름이 같은 서버에 닿지 않음", name, x.u.selHost)
	}
	x.press(tcell.KeyEscape)
	x.u.dlg, x.u.mouse.clicked = nil, true
	x.u.selHost = name
	x.u.recalc()
	for lt := range 40 {
		x.u.listTop = lt
		x.u.draw()
		x.find("■ "+name, 0, 27)
	}
}

func TestMouseWheel(t *testing.T) {
	x := newTester(t, mockEnv(t).e, 120, 42)
	x.mouseEv(10, 30, tcell.WheelDown)
	if x.u.sel != 3 {
		t.Fatal(x.u.sel)
	}
	x.mouseEv(10, 30, tcell.WheelUp)
	x.mouseEv(100, 5, tcell.WheelDown)  // 달력
	x.mouseEv(100, 30, tcell.WheelDown) // 상세
	if x.u.sel != 0 {
		t.Fatal(x.u.sel)
	}
	x.press("2")
	x.mouseEv(10, 5, tcell.WheelDown)
	if x.u.sel != 3 {
		t.Fatal(x.u.sel)
	}
	x.press("3")
	for len(x.u.snap.History) < 40 {
		x.u.snap.History = append(x.u.snap.History, x.u.snap.History[0])
	}
	x.u.draw()
	x.mouseEv(10, 10, tcell.WheelDown)
	if x.u.histTop != 3 || x.u.sel != 3 {
		t.Fatal(x.u.histTop, x.u.sel)
	}
	x.mouseEv(10, 35, tcell.WheelDown) // 작업 이력은 굴리지 않는다
	x.mouseEv(10, 10, tcell.WheelUp)
	if x.u.histTop != 0 {
		t.Fatal(x.u.histTop)
	}
}

func TestMouseKeyBar(t *testing.T) {
	for _, c := range []struct {
		label string
		ok    func(x *tester) bool
	}{
		{"↓ 선택", func(x *tester) bool { return x.u.sel == 0 }},
		{"Enter 다음", func(x *tester) bool { return x.u.dlg != nil || x.u.msg != "" || len(x.copies) == 1 }},
		{"i 이관", func(x *tester) bool { _, ok := x.u.dlg.(*recordDlg); return ok }},
		{"c 요청", func(x *tester) bool { return len(x.copies) == 1 }},
		{"e 엑셀", func(x *tester) bool { return x.u.dlg != nil || len(x.copies) == 1 || x.u.msg != "" }},
		{"s 요약", func(x *tester) bool {
			return len(x.copies) == 1 && strings.Contains(x.copies[0], "서버 이관 현황")
		}},
		{"[ 이전", func(x *tester) bool { return x.u.filter == "2026-12-28" }},
		{"] 다음", func(x *tester) bool { return x.u.filter == "2026-12-05" }},
		{"f 필터", func(x *tester) bool { return x.u.filterMode }},
		{"/ 검색", func(x *tester) bool { return x.u.searchFocus }},
		{"r 새로고침", func(x *tester) bool { ok := x.u.job != nil; x.job(); return ok }},
		{"p 진행", func(x *tester) bool { _, ok := x.u.dlg.(*progressDlg); return ok }},
		{"m 메모", func(x *tester) bool { _, ok := x.u.dlg.(*memoDlg); return ok }},
		{"q 종료", func(x *tester) bool { return x.u.quit }},
	} {
		x := newTester(t, mockEnv(t).e, 120, 42)
		label := c.label
		if label == "↓ 선택" {
			x.click(label, 0, 41)
			if x.u.sel != 1 {
				t.Fatal("↓", x.u.sel)
			}
			label = "↑"
		}
		x.click(label, 0, 41)
		if !c.ok(x) {
			t.Fatal(c.label, "\n"+x.dump())
		}
	}
}

func TestMouseSmallTerminal(t *testing.T) {
	x := newTester(t, mockEnv(t).e, 95, 25)
	for y := range 25 {
		for px := 0; px < 95; px += 2 {
			x.clickAt(px, y)
		}
	}
	x.mouseEv(10, 10, tcell.WheelDown)
	if x.u.quit || x.u.dlg != nil || x.u.tab != 1 || x.u.sel != 0 {
		t.Fatal("작은 화면에서 마우스가 동작함")
	}
}

func TestSummary(t *testing.T) {
	v := mockEnv(t)
	x := newTester(t, v.e, 120, 42)
	b := v.open("userB")
	cl, err := b.LockCheck()
	must(t, err)
	defer cl.Release()
	hl, err := b.LockHosts("web-b02")
	must(t, err)
	defer hl.Release()
	x.press("s")
	x.press("ㄴ")
	if len(x.copies) != 2 || x.u.msg != "" {
		t.Fatal(len(x.copies), x.u.msg)
	}
	got := x.u.snap.Summary(v.now)
	t.Log("\n" + got)
	want := `서버 이관 현황 (2026-12-26 08:12)
전체 21대 · HW장애 11대 · 서비스 전 3대

[상태별]
HW장애(불가) 7대
HW장애(오늘가능) 1대
HW장애(가능) 3대
전 접속불가 1대
전 접속가능 2대
VM(점검제외) 0대
완료 7대
HT 불일치 1대

[서비스 일자별 완료/전체]
`
	if !strings.HasPrefix(got, want) || !strings.HasSuffix(got, "\n\n마지막 점검 12-26 08:00 (접속 7/14)") || !strings.Contains(x.copies[0], got) {
		t.Fatal(got)
	}
	for _, d := range x.u.snap.DateStats() {
		if strings.Count(got, "\n"+d.Date+" "+DPlus(x.u.snap.Today, d.Date)+" ") != 1 {
			t.Fatal(d.Date)
		}
	}
	for _, h := range x.u.snap.Hosts {
		if strings.Contains(got, h.Host) {
			t.Fatal("서버 이름:", h.Host)
		}
	}
	for _, r := range got {
		if r == '\t' || r >= 0x2500 && r <= 0x28ff {
			t.Fatalf("붙여넣기에 맞지 않는 글자 %q", r)
		}
	}
	files, _ := filepath.Glob(filepath.Join(v.dir, "out", "*-summary*.txt"))
	if len(files) != 2 {
		t.Fatal(files)
	}
	if saved, _ := os.ReadFile(files[0]); string(saved) != got+"\n" {
		t.Fatal(string(saved))
	}
	if empty := (&Snapshot{Today: "2026-12-26"}).Summary(v.now); !strings.HasSuffix(empty, "\n점검 기록 없음") {
		t.Fatal(empty)
	}
}

func TestKeyBarFits(t *testing.T) {
	for _, size := range [][2]int{{96, 26}, {110, 30}, {114, 30}, {120, 42}} {
		x := newTester(t, mockEnv(t).e, size[0], size[1])
		d := strings.Split(strings.TrimRight(x.dump(), "\n"), "\n")
		last := d[len(d)-1]
		if !strings.Contains(last, "w") || !strings.Contains(last, "p") || !strings.HasSuffix(last, "종료") || width(last) > size[0] {
			t.Fatalf("%v keybar invalid (%d): %q", size, width(last), last)
		}
		x.press("f")
		d = strings.Split(strings.TrimRight(x.dump(), "\n"), "\n")
		last = d[len(d)-1]
		if !strings.Contains(last, "[필터]") || !strings.Contains(last, "Esc 복귀") || width(last) > size[0] {
			t.Fatalf("%v filter bar invalid (%d): %q", size, width(last), last)
		}
	}
}

func TestReviewGUIRegressions(t *testing.T) {
	v := mockEnv(t)
	x := newTester(t, v.e, 120, 42)

	// 1) filterMode 중 배경 클릭 및 휠 스크롤 차단
	x.u.filterMode = true
	x.u.draw()
	x.click("2026-12-12", 0, 12)
	if x.u.filter != "" {
		t.Fatalf("filterMode leaked click: %s", x.u.filter)
	}
	selBefore := x.u.sel
	x.mouseEv(20, 30, tcell.WheelDown)
	if x.u.sel != selBefore {
		t.Fatalf("filterMode leaked wheel: %d -> %d", selBefore, x.u.sel)
	}
	x.press(tcell.KeyEscape)

	// 2) 전역 상태별 대수 행 클릭 시 서비스일/이관일 필터 해제
	x.u.filter = "2026-12-12"
	x.u.handoverFilter = "2026-12-23"
	x.u.recalc()
	x.u.draw()
	x.click("HW장애(오늘가능)", 0, 1)
	if x.u.filter != "" || x.u.handoverFilter != "" || x.u.exactStatus != TodayReady || len(x.u.vis) != 1 || x.u.vis[0].Host != "db-a02" {
		t.Fatalf("exactStatus did not clear dates: filter=%q handover=%q exact=%s vis=%v", x.u.filter, x.u.handoverFilter, x.u.exactStatus, x.u.vis)
	}
	x.press(tcell.KeyEscape)

	// 3) 인라인 검색창 클릭 포커스 + 붙여넣기 실시간 필터
	x.click("검색: 호스트명", 0, 26)
	if !x.u.searchFocus {
		t.Fatal("검색창 클릭 포커스 실패")
	}
	x.paste("메인보드")
	if x.u.search != "메인보드" || len(x.u.vis) != 1 || x.u.vis[0].Host != "web-b03" {
		t.Fatalf("search paste failed: search=%q vis=%v", x.u.search, x.u.vis)
	}
	x.press(tcell.KeyEscape, tcell.KeyEscape)

	// 4) memoDlg 96x26 폭 제한
	x.scr.SetSize(96, 26)
	x.event(tcell.NewEventResize(96, 26))
	x.press("m")
	x.has(" 메모")
	if cx, _, ok := x.scr.GetCursor(); !ok || cx >= 96 {
		t.Fatalf("memoDlg cursor out of bounds: ok=%v cx=%d", ok, cx)
	}
	x.press(tcell.KeyEscape)

	// 5) progressDlg 작업 완료 직후 Enter 가 다른 버튼을 오실행하지 않음
	v.write("sleep", "0.2")
	x.press("r", "p")
	x.has("응답 ")
	x.job()
	x.u.dlg.key(x.u, tcell.NewEventKey(tcell.KeyEnter, 0, 0))
	if x.u.job != nil || len(x.copies) != 0 {
		t.Fatalf("progressDlg Enter raced after job completion: job=%v copies=%v", x.u.job, x.copies)
	}
	x.press(tcell.KeyEscape)

	// 6) 96x26, 120대 환경에서 상자 오른쪽 테두리 정렬 확인
	var list strings.Builder
	for i := range 120 {
		fmt.Fprintf(&list, "2026-12-%02d,m%d,DELL,host-%03d,web,A사업부,ON,N\n", 1+i%3, i%2, i)
	}
	v.write("servers.txt", list.String())
	v.e.Refresh()
	x.u.update(nil)
	x.scr.SetSize(96, 26)
	x.event(tcell.NewEventResize(96, 26))
	lines := strings.Split(x.dump(), "\n")
	for y := 1; y < 25; y++ {
		if width(lines[y]) != 96 {
			t.Fatalf("96x26 120-host line %d width=%d: %q", y, width(lines[y]), lines[y])
		}
	}
}
