package main

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

// 시안의 예시 목록과 상태
const mockList = `서비스일자	모델코드	VENDOR	hostname	job종류	사업부	HT	투입여부	비고
2026-12-05	2026002	DELL	app-a01	compute	A사업부	OFF	Y	
2026-12-05	2026002	DELL	app-a02	compute	A사업부	OFF	Y	
2026-12-05	2026002	DELL	app-a03	compute	A사업부	OFF	N	
2026-12-05	2026011	HPE	db-a01	db	B사업부	ON	Y	
2026-12-05	2026011	HPE	db-a02	db	B사업부	ON	N	
2026-12-05	2026021	LENOVO	gpu-a01	gpu	A사업부	OFF	N	GPU 교체 대기
2026-12-12	2026002	DELL	app-b01	compute	C사업부	OFF	N	
2026-12-12	2026005	DELL	web-b01	web	A사업부	ON	Y	
2026-12-12	2026005	DELL	web-b02	web	A사업부	ON	N	
2026-12-12	2026005	DELL	web-b03	web	A사업부	ON	N	메인보드 교체
2026-12-12	2026011	HPE	db-b01	db	B사업부	ON	N	
2026-12-12	2026011	HPE	db-b02	db	B사업부	ON	Y	
2026-12-12	2026021	LENOVO	gpu-b01	gpu	C사업부	OFF	N	
2026-12-19	2026002	DELL	app-c01	compute	C사업부	OFF	N	
2026-12-19	2026002	DELL	app-c02	compute	C사업부	OFF	N	
2026-12-19	2026012	HPE	db-c01	db	B사업부	ON	N	
2026-12-19	2026012	HPE	db-c02	db	B사업부	ON	N	
2026-12-19	2026022	LENOVO	gpu-c01	gpu	A사업부	OFF	Y	
2026-12-26	2026005	DELL	web-d01	web	A사업부	ON	N	
2026-12-26	2026005	DELL	web-d02	web	A사업부	ON	N	
2026-12-28	2026012	HPE	db-e01	db	B사업부	ON	N	
`

func mockEnv(t *testing.T) *env {
	v := newEnv(t)
	v.write("servers.txt", mockList)
	v.write("up.txt", "")
	v.write("data/check.log", "2026-12-25 08:00:01 자동 완료\n2026-12-25 14:00:01 자동 완료\n2026-12-26 08:00:01 자동 완료\n")
	v.e.Refresh()
	d := func(inc, idate string) HostData { return HostData{Inc: inc, IDate: idate} }
	ready := HostData{Reach: true, SeenAt: "12-26 08:00", Hist: []string{"12-26 08:00 접속 확인"}}
	data := map[string]HostData{
		"app-a03": d("INC-예시-0231", "2026-12-23"), "app-a01": d("INC-예시-0198", "2026-12-22"), "app-a02": d("INC-예시-0198", "2026-12-22"),
		"db-b02": d("INC-예시-0202", "2026-12-22"), "web-b01": d("INC-예시-0231", "2026-12-23"), "db-a01": d("", "2026-12-23"),
		"db-a02":  {LastDay: "2026-12-26", PrevDay: "2026-12-25", PrevReach: false, Reach: true, Checked: true, SeenAt: "12-26 08:00", Hist: []string{"12-25 14:00 접속 불가", "12-26 08:00 접속 확인"}},
		"web-b02": ready, "app-b01": ready, "app-c01": ready, "web-d01": {Reach: true, SeenAt: "12-26 08:00"}, "db-e01": {Reach: true, SeenAt: "12-26 08:00"},
	}
	must(t, v.e.apply(func(st *State) error {
		st.Created = v.now.AddDate(0, 0, -20)
		for h, x := range data {
			rec := st.Hosts[h]
			rec.HostData = x
			if x.IDate != "" {
				rec.Reach, rec.HTReal = true, rec.Info.HT
				rec.Hist = []string{x.IDate[5:] + " 이관 기록: " + x.Inc}
			}
		}
		st.Hosts["web-b01"].HTReal, st.Hosts["db-a01"].HTReal = "OFF", "?"
		st.LastCheck = &LastCheck{At: "12-26 08:00", Target: 14, OK: 7}
		st.Log = []string{"12-26 08:00 [점검] 접속 7/14대 · HW장애 11대 · 오늘가능 1대 (db-a02)"}
		return nil
	}))
	total := map[string]int{"2026-12-05": 6, "2026-12-12": 7, "2026-12-19": 5}
	must(t, v.e.apply(func(st *State) error {
		today := st.Daily["2026-12-26"]
		for i := range 13 {
			day, m := fmt.Sprintf("2026-12-%02d", 13+i), map[string]int{}
			for sd, n := range today {
				if sd < day {
					m[sd] = min(total[sd], n+(13-i+3)/4)
				}
			}
			st.Daily[day] = m
		}
		return nil
	}))
	return v
}

type tester struct {
	t      *testing.T
	u      *ui
	scr    tcell.SimulationScreen
	copies []string
	slot   string
}

func newTester(t *testing.T, e *Engine, w, h int) *tester {
	t.Helper()
	scr := tcell.NewSimulationScreen("UTF-8")
	must(t, scr.Init())
	scr.SetSize(w, h)
	x := &tester{t: t, scr: scr, u: newUI(e, scr), slot: nextSlot(e.now())}
	x.u.copyWait = func(s string) bool { x.copies = append(x.copies, s); return true }
	t.Cleanup(func() { x.u.close(); scr.Fini() })
	x.u.draw()
	return x
}

func (x *tester) event(ev tcell.Event) {
	x.u.handle(ev)
	x.u.draw()
}

// press 는 문자열(글자마다 키 하나)이나 tcell.Key 를 누른다.
func (x *tester) press(keys ...any) {
	for _, k := range keys {
		switch k := k.(type) {
		case string:
			for _, r := range k {
				x.event(tcell.NewEventKey(tcell.KeyRune, r, 0))
			}
		case tcell.Key:
			x.event(tcell.NewEventKey(k, 0, 0))
		}
	}
}

func (x *tester) paste(s string) {
	x.event(tcell.NewEventPaste(true))
	for _, r := range s {
		switch r {
		case '\r':
			x.press(tcell.KeyEnter)
		case '\n':
			x.press(tcell.KeyCtrlJ)
		case '\t':
			x.press(tcell.KeyTab)
		default:
			x.press(string(r))
		}
	}
	x.event(tcell.NewEventPaste(false))
}

// job 은 뒤에서 도는 작업이 끝나기를 기다린다.
func (x *tester) job() {
	x.t.Helper()
	select {
	case f := <-x.u.jobDone:
		x.u.finishJob(f)
		x.u.draw()
	case <-time.After(10 * time.Second):
		x.t.Fatal("작업이 끝나지 않음")
	}
}

// tick 은 1초마다 하는 일이다.
func (x *tester) tick() bool {
	changed, lc := x.u.poll(&x.slot)
	if changed {
		x.u.update(lc)
		x.u.draw()
	}
	return changed
}

func (x *tester) dump() string {
	cells, w, h := x.scr.GetContents()
	var out strings.Builder
	for y := range h {
		line := ""
		for i := 0; i < w; {
			r := cells[y*w+i].Runes[0]
			line += string(r)
			i += runeWidth(r)
		}
		out.WriteString(strings.TrimRight(line, " ") + "\n")
	}
	return out.String()
}

func (x *tester) has(want ...string) {
	x.t.Helper()
	d := x.dump()
	for _, s := range want {
		if !strings.Contains(d, s) {
			x.t.Fatalf("화면에 없음: %q\n%s", s, d)
		}
	}
}

func (x *tester) hasNot(s string) {
	x.t.Helper()
	if d := x.dump(); strings.Contains(d, s) {
		x.t.Fatalf("화면에 있으면 안 됨: %q\n%s", s, d)
	}
}

func (x *tester) sel(name string) {
	x.t.Helper()
	for i, h := range x.u.vis {
		if h.Host == name {
			x.u.move(i - x.u.sel)
			x.u.draw()
			return
		}
	}
	x.t.Fatal("목록에 없음", name)
}

// other 는 다른 사용자가 잠근 상태를 만든다.
func other(t *testing.T, path string) func() {
	t.Helper()
	f, err := tryLock(path, time.Second)
	must(t, err)
	must(t, writeHolder(f, Holder{ID: "10.1.1.7 (pts/3, pid 4242)", PID: 1}))
	return func() { unlock(f) }
}

func TestMainScreen(t *testing.T) {
	x := newTester(t, mockEnv(t).e, 120, 42)
	t.Log("\n" + x.dump())
	x.has("srv_handover v1.5.0", " 1 현황   2 서버 목록   3 이력 ", "전체 21·HW장애 11·전 3", "! 오늘가능 1", "! 가능 3", "HT불일치 1",
		"상태별 대수", "2026년 12월", "점검 08:00 · 수동(r)", "7/14", "■ 2026-12-05  (D+21)  완료 4/6", "app-a01", "■ 완료 7", "오늘 11대", "검색: 호스트명")
	// 모든 줄이 120칸 이하이고 상자 오른쪽 선이 같은 칸에 있다 (한글 줄맞춤)
	x.aligned([]int{0, 35, 36, 83, 84, 119}, []int{0, 47, 48, 87, 88, 119})
	x.press("2")
	x.press(tcell.KeyEnd)
	x.has("이력", "db-e01", "선택 서버 상세")
	x.press("3")
	x.has("이관 기록 (목록에서 지워진 서버 포함)", "INC-예시-0231", "작업 이력 (최근 것부터)", "[점검] 접속 7/14대", "목록 ON ≠ 실제 OFF")
	x.hasNot("확인후 기록필요")
	x.press("m")
	x.has("1 또는 2 를 눌러")
	x.press("1")
	x.has("⣿")
	// b 토글은 제거되었고 점자(Braille) 반원이 고정이다
	x.press("b")
	x.has("⣿")
	x.aligned([]int{0, 35, 36, 83, 84, 119}, []int{0, 47, 48, 87, 88, 119})
}

// aligned 는 모든 줄에서 상자의 세로선이 정한 칸에 있는지 본다.
func (x *tester) aligned(top, mid []int) {
	x.t.Helper()
	cells, w, h := x.scr.GetContents()
	for y := 1; y < h-1; y++ {
		cols := top
		if y >= 11 {
			cols = mid
		}
		if y >= 25 {
			cols = []int{0, 81, 82, 119}
		}
		for _, c := range cols {
			if r := cells[y*w+c].Runes[0]; !strings.ContainsRune("│┌┐└┘", r) {
				x.t.Fatalf("%d줄 %d칸이 선이 아님: %q\n%s", y, c, r, x.dump())
			}
		}
	}
}

func (x *tester) style(px, py int) (tcell.Color, tcell.Color) {
	cells, w, _ := x.scr.GetContents()
	fg, bg, _ := cells[py*w+px].Style.Decompose()
	return fg, bg
}

func TestColors(t *testing.T) {
	x := newTester(t, mockEnv(t).e, 120, 42)
	x.sel("app-a02")
	for y, l := range strings.Split(x.dump(), "\n") {
		if y > 25 && strings.HasPrefix(l, "│ ■ app-a02") {
			if _, bg := x.style(10, y); bg != cSel {
				t.Error("선택 줄 바탕", bg)
			}
			if fg, _ := x.style(26, y); fg != cDone {
				t.Error("완료 색", fg)
			}
		}
	}
	if _, bg := x.style(112, 6); bg != cWhite { // 26일 토요일
		t.Error("오늘", bg)
	}
	if _, bg := x.style(112, 3); bg != palette[0] { // 5일 = 첫 서비스일
		t.Error("서비스일", bg)
	}
	x.press("2")
	x.sel("web-b01")
	x.has("ON≠OFF")
	for y, l := range strings.Split(x.dump(), "\n") {
		if i := strings.Index(l, "ON≠OFF"); i >= 0 {
			if fg, _ := x.style(width(l[:i]), y); fg != cRed {
				t.Error("HT 불일치 색", fg)
			}
		}
	}
}

// 파일은 그대로이고 시각만 지난 때에도 다시 그린다.
func TestTimePasses(t *testing.T) {
	v := mockEnv(t)
	x := newTester(t, v.e, 120, 42)
	if x.tick() {
		t.Fatal("바뀐 것이 없음")
	}
	v.now = time.Date(2026, 12, 26, 14, 0, 1, 0, kst)
	if !x.tick() {
		t.Fatal("다음 점검 시각")
	}
	v.now = time.Date(2026, 12, 27, 0, 0, 1, 0, kst)
	if !x.tick() {
		t.Fatal("자정")
	}
	x.has("(D+22)", "점검 12-26 08:00", "전체 21·HW장애 13·전 1")
}

func TestEditorKeys(t *testing.T) {
	e := newEditor("ab\ncd", true)
	key := func(ks ...tcell.Key) {
		for _, k := range ks {
			e.key(tcell.NewEventKey(k, 0, 0))
		}
	}
	at := func(x, y int, text string) {
		t.Helper()
		if e.x != x || e.y != y || e.text() != text {
			t.Fatalf("%d,%d %q", e.x, e.y, e.text())
		}
	}
	at(2, 1, "ab\ncd")
	key(tcell.KeyUp, tcell.KeyCtrlA, tcell.KeyRight, tcell.KeyEnter)
	at(0, 1, "a\nb\ncd")
	key(tcell.KeyLeft)
	at(1, 0, "a\nb\ncd")
	key(tcell.KeyRight, tcell.KeyDown, tcell.KeyCtrlE)
	at(2, 2, "a\nb\ncd")
	key(tcell.KeyPgUp)
	at(1, 0, "a\nb\ncd")
	key(tcell.KeyDelete)
	at(1, 0, "ab\ncd")
	key(tcell.KeyPgDn, tcell.KeyHome, tcell.KeyBackspace)
	at(2, 0, "abcd")
	key(tcell.KeyHome, tcell.KeyLeft, tcell.KeyBackspace, tcell.KeyUp, tcell.KeyEnd, tcell.KeyDelete, tcell.KeyRight)
	at(4, 0, "abcd")
	key(tcell.KeyCtrlU, tcell.KeyTab)
	at(1, 0, "\t")
}

func TestScrollAndButtons(t *testing.T) {
	v := mockEnv(t)
	x := newTester(t, v.e, 120, 42)
	var body []string
	for i := range 100 {
		body = append(body, fmt.Sprintf("줄%03d", i))
	}
	got := ""
	b := func(n string) button { return button{n, func(*ui) { got = n }} }
	x.u.dlg = &textDlg{title: "긴 글", body: strings.Join(body, "\n"), buttons: []button{b("가"), b("나"), b("다")}}
	x.u.draw()
	x.has("줄000", "1-33 / 100줄", "가", "Esc 닫기")
	x.press(tcell.KeyDown, tcell.KeyDown, tcell.KeyUp)
	x.has("2-34 / 100줄")
	x.hasNot("줄000")
	x.press(tcell.KeyPgDn, tcell.KeyPgDn, tcell.KeyPgDn)
	x.has("줄099", "68-100 / 100줄")
	x.press(tcell.KeyPgUp, tcell.KeyTab, tcell.KeyTab, tcell.KeyBacktab, tcell.KeyEnter)
	if got != "나" {
		t.Fatal(got)
	}
	x.press(tcell.KeyLeft, tcell.KeyLeft, tcell.KeyEnter)
	if got != "다" {
		t.Fatal(got)
	}
	x.press(tcell.KeyEscape)

	must(t, v.e.apply(func(st *State) error {
		for _, r := range st.Hosts {
			r.IDate, r.Inc = "2026-12-24", "INC-가"
		}
		return nil
	}))
	x.tick()
	x.press("3")
	x.has("1-18 / 26건")
	x.press(tcell.KeyDown)
	x.has("2-19 / 26건")
	x.press(tcell.KeyEnd)
	x.has("9-26 / 26건")
	x.press(tcell.KeyUp, tcell.KeyHome)
	x.has("1-18 / 26건")
}

func TestKoreanKeys(t *testing.T) {
	x := newTester(t, mockEnv(t).e, 120, 42)
	x.press("ㅑ")
	x.has("이관 완료 기록")
	x.press(tcell.KeyEscape, "ㅡ")
	x.has("app-a01 메모")
	x.press(tcell.KeyEscape, "ㅊ", "ㄷ")
	if len(x.copies) != 2 {
		t.Fatal(x.copies)
	}
	x.press("ㄱ")
	x.job()
	if x.u.dlg != nil || !strings.Contains(x.u.msg, "점검 완료") {
		t.Fatalf("dlg=%v msg=%q", x.u.dlg, x.u.msg)
	}
	x.press("ㅔ")
	x.has("수동 점검 결과")
	x.press(tcell.KeyEscape, "ㅂ")
	if !x.u.quit {
		t.Fatal("ㅂ")
	}
}

func TestSizes(t *testing.T) {
	x := newTester(t, mockEnv(t).e, 95, 25)
	x.has("터미널이 작습니다", "필요 96x26 · 현재 95x25")
	x.press("q")
	if x.u.quit {
		t.Fatal("작은 화면에서 키가 동작함")
	}
	x.scr.SetSize(96, 26)
	x.event(tcell.NewEventResize(96, 26))
	x.has("서버 목록", "상태별 대수")
	if strings.Contains(strings.Split(x.dump(), "\n")[20], "사업부") || strings.Contains(strings.Split(x.dump(), "\n")[20], "HT") {
		t.Fatal("96칸에서는 목록 사업부/HT 열 자동 숨김이 되어야 함\n" + x.dump())
	}
	x.scr.SetSize(140, 60)
	x.event(tcell.NewEventResize(140, 60))
	x.has("web-b03", "이력") // 늘어난 줄은 서버 목록으로
	x.press("2")
	x.has("db-e01")
	x.hasNot("아래 ")
	x.press("3")
	x.has("작업 이력")
	x.scr.SetSize(120, 42)
	x.event(tcell.NewEventResize(120, 42))
	x.press("1")
	x.has("아래 ")
}

func TestListKeys(t *testing.T) {
	x := newTester(t, mockEnv(t).e, 120, 42)
	first := x.u.selHost
	x.press(tcell.KeyDown, tcell.KeyDown, tcell.KeyUp)
	if x.u.sel != 1 || x.u.selHost == first {
		t.Fatal(x.u.sel, x.u.selHost)
	}
	joined := false // 어디서든 선택 줄이 보이고, 잘린 묶음은 제목을 이어서 보인다
	for range 21 {
		x.press(tcell.KeyDown)
		x.has("│ ■ " + x.u.selHost)
		joined = joined || strings.Contains(x.dump(), "위에서 이어짐")
	}
	for range 21 {
		x.press(tcell.KeyUp)
		x.has("│ ■ " + x.u.selHost)
	}
	x.has("■ 2026-12-05  (D+21)  완료 4/6")
	if !joined {
		t.Fatal("이어짐 제목이 없음")
	}
	x.press(tcell.KeyDown, tcell.KeyHome, tcell.KeyUp, tcell.KeyPgDn, tcell.KeyPgUp)
	if x.u.sel != 0 {
		t.Fatal(x.u.sel)
	}
	x.press("]")
	x.has("서버 목록 · 2026-12-05 (Esc 해제)", "■ 2026-12-05  (D+21)")
	x.press("[[")
	x.has("서버 목록 · 2026-12-28 (Esc 해제)")
	x.press(tcell.KeyEscape)
	x.hasNot("Esc 해제")
	x.press("f")
	x.has("[필터]")
	x.press("2")
	x.has("구분:HW장애")
	x.press(tcell.KeyEscape)
	x.hasNot("[필터]")
	x.press(tcell.KeyEscape)
	x.hasNot("구분:")
	x.paste("q\nrm")
	if x.u.quit || x.u.dlg != nil || x.u.job != nil {
		t.Fatal("붙여넣은 글자가 단축키로 실행됨")
	}
	x.press("q")
	if !x.u.quit {
		t.Fatal("q")
	}
}

func TestEnterByStatus(t *testing.T) {
	v := mockEnv(t)
	x := newTester(t, v.e, 120, 42)
	x.sel("web-d01")
	x.press(tcell.KeyEnter)
	x.has("서비스 전입니다. 서비스일자 다음 날부터 HW장애로 봅니다")
	x.sel("gpu-a01")
	x.press(tcell.KeyEnter)
	x.has("HW장애(접속 불가) 서버입니다. r 로 새로고침하세요")
	x.sel("app-a01")
	x.press(tcell.KeyEnter)
	if len(x.copies) != 1 || !strings.Contains(x.copies[0], "\nY\tINC-예시-0198\t2026-12-22\n") || !strings.Contains(x.copies[0], "1번째 줄 = app-a01  (2026-12-05, DELL 2026002)") {
		t.Fatal(x.copies)
	}
	x.sel("app-b01")
	x.press(tcell.KeyEnter)
	x.has("이관 완료 기록")
	if d, ok := x.u.dlg.(*recordDlg); !ok || d.ed.text() != "app-b01 " {
		t.Fatalf("unexpected dialog: %T", x.u.dlg)
	}
	x.press(tcell.KeyEscape)
	if x.u.dlg != nil {
		t.Fatal("닫히지 않음")
	}
}

func TestMemoAndLocks(t *testing.T) {
	v := mockEnv(t)
	x := newTester(t, v.e, 120, 42)
	x.sel("app-b01")
	x.press("m")
	x.has("app-b01 메모")
	b := v.open("b")
	if _, ok := b.Snapshot().Editing["app-b01"]; !ok {
		t.Fatal("입력 중 잠금 없음")
	}
	x.press("전원q 확인", tcell.KeyLeft, tcell.KeyLeft, tcell.KeyBackspace2, "·", tcell.KeyHome, tcell.KeyDelete, tcell.KeyEnd)
	x.paste("a\tb\r\nc")
	x.has("원q·확인a b c")
	x.press(tcell.KeyEnter)
	if h := host(t, v.e, "app-b01"); h.Memo != "원q·확인a b c" || x.u.dlg != nil {
		t.Fatalf("%q", h.Memo)
	}
	x.has("app-b01 *", "원q·확인")
	b.Refresh()
	if len(b.Snapshot().Editing) != 0 {
		t.Fatal("닫은 뒤 잠금이 남음")
	}
	x.press("m", "버림", tcell.KeyEscape)
	if host(t, v.e, "app-b01").Memo != "원q·확인a b c" {
		t.Fatal("Esc 인데 저장됨")
	}

	free := other(t, v.e.editPath("app-b01"))
	if !x.tick() {
		t.Fatal("다른 사용자의 잠금이 안 보임")
	}
	x.has("10.1.1.7 (pts/3) 수정 중")
	x.press("m")
	x.has("app-b01 (10.1.1.7 (pts/3, pid 4242) 수정 중)")
	if x.u.dlg != nil {
		t.Fatal("잠긴 서버의 메모가 열림")
	}
	free()
	x.tick()
	x.hasNot("pts/3) 수정 중 ")
	if x.tick() {
		t.Fatal("바뀐 것이 없는데 다시 그림")
	}

	free = other(t, v.cfg.locksDir()+"/"+checkLockName)
	x.tick()
	x.has("10.1.1.7 (pts/3, pid 4242) 점검 중")
	x.press("r")
	if x.u.job != nil || !strings.Contains(x.u.msg, "점검 중") {
		t.Fatal(x.u.msg)
	}
	x.press("c")
	if len(x.copies) != 0 || !strings.Contains(x.u.msg, "점검 중") {
		t.Fatal("점검 중에 요청 문구가 만들어짐")
	}
	free()
}

func TestCheckKey(t *testing.T) {
	v := mockEnv(t)
	v.write("up.txt", "web-d02\ngpu-a01\nweb-b02\napp-b01\napp-c01\ndb-a02\nweb-d01\napp-a03\napp-a01\napp-a02\ndb-b02\nweb-b01\ndb-a01\n")
	v.write("sleep", "0.5")
	x := newTester(t, v.e, 120, 42)
	x.press("r")
	x.has("수동 점검 중")
	x.press("r")
	x.has("이 화면에서 수동 점검 중입니다")
	x.sel("db-b01")
	x.press("m", "점검 중 메모") // 점검이 키를 막지 않는다
	x.job()
	x.has("db-b01 메모") // 입력 중이면 결과가 화면을 빼앗지 않는다
	x.press(tcell.KeyEnter)
	if x.u.dlg != nil {
		t.Fatal("완료 후 강제 팝업이 뜨면 안 됨")
	}
	x.has("점검 08:12")
	x.press("p")
	x.has("수동 점검 결과", "대상 14대", "새로 접속됨 2대", "web-d02  (2026-12-26, 서비스 전)", "접속 끊김 1대", "db-e01")
	x.press(tcell.KeyEscape)
	if host(t, v.e, "db-b01").Memo != "점검 중 메모" {
		t.Fatal("메모")
	}
	v.write("sleep", "20")
	x.press("r", "q")
	x.has("수동 점검 중입니다", "중단합니다")
	x.press(tcell.KeyEnter)
	if x.u.quit {
		t.Fatal("계속인데 종료")
	}
	x.press("q", tcell.KeyLeft, tcell.KeyEnter)
	start := time.Now()
	x.u.close()
	if !x.u.quit || time.Since(start) > 3*time.Second {
		t.Fatal(time.Since(start))
	}
	if l, err := v.open("b").LockCheck(); err != nil {
		t.Fatal("종료 뒤 점검 잠금이 남음", err)
	} else {
		l.Release()
	}
}

func TestRequestAndExcel(t *testing.T) {
	v := mockEnv(t)
	x := newTester(t, v.e, 120, 42)
	x.press("c")
	if len(x.copies) != 1 || !strings.Contains(x.copies[0], "아래서버 4대는") || !strings.Contains(x.copies[0], "- web-b02 / DELL 2026005") {
		t.Fatal(x.copies)
	}
	files, _ := os.ReadDir(v.dir + "/out")
	if len(files) != 1 || !strings.Contains(v.read("out/"+files[0].Name()), "아래서버 4대는") {
		t.Fatal(files)
	}
	x.sel("gpu-a01")
	x.press("e")
	x.has("완료 서버를 선택하거나 i 로 이관 기록을 먼저 넣으세요")
	_, err := v.e.Record(nil, ParseRecord("app-b01 INC-1\napp-c01 INC-1"))
	must(t, err)
	x.tick()
	x.press("e")
	if !strings.Contains(x.copies[1], "Y\tINC-1\t2026-12-26\nY\tINC-1\t2026-12-26") || !strings.Contains(x.copies[1], "주의: EDM") {
		t.Fatal(x.copies[1])
	}
	x.sel("app-a01")
	x.press("e")
	x.has("어느 것을 복사할까요?", "app-a01 1줄", "오늘 기록 2줄")
	x.press(tcell.KeyRight, tcell.KeyEnter)
	x.press("e", tcell.KeyEnter)
	if len(x.copies) != 4 || !strings.Contains(x.copies[2], "2번째 줄 = app-c01") || strings.Contains(x.copies[3], "app-c01") {
		t.Fatal(x.copies)
	}
	x.press("e", tcell.KeyEscape)
	if x.u.dlg != nil {
		t.Fatal("Esc")
	}
}

func TestRecordKey(t *testing.T) {
	v := mockEnv(t)
	v.write("up.txt", "app-b01\napp-c01\n")
	x := newTester(t, v.e, 120, 42)
	x.press("i")
	x.has("이관 완료 기록", "Ctrl+S 기록하고 HT 조사", "예) app-b01")
	x.press(tcell.KeyCtrlS)
	x.has("기록할 줄이 없습니다")
	x.paste("app-b01\tINC-9 디스크\r\napp-c01\r\nnohost INC-9\r\n")
	x.has("3줄", "INC-9 디스크", "nohost")
	b := v.open("b")
	if ed := b.Snapshot().Editing; len(ed) != 2 {
		t.Fatal("입력한 서버가 잠기지 않음", ed)
	}
	free := other(t, v.e.editPath("db-b01"))
	x.press("db-b01 INC-9")
	x.has("다른 사용자가 수정 중이라 지금은 기록할 수 없습니다: db-b01 (10.1.1.7")
	x.press(tcell.KeyCtrlS)
	x.has("아무것도 기록하지 않았습니다. 다른 사용자가 수정 중입니다: db-b01")
	if host(t, v.e, "app-b01").IDate != "" {
		t.Fatal("일부만 기록됨")
	}
	x.press(tcell.KeyCtrlU)
	free()
	x.tick()
	v.write("sleep", "0.3")
	x.press(tcell.KeyCtrlS)
	x.has("이관 기록 결과 (미입력 줄 있음)", "app-b01: 완료 · HT OFF (미조사)", "app-c01: 완료 · HT OFF (미조사)", "3번째 줄: 목록에 없는 hostname 입니다: nohost", "HT 조사는 백그라운드에서 진행 중입니다 (p 보기).")
	x.job()
	x.press(tcell.KeyEnter) // "남은 줄 고쳐서 다시 입력"
	x.has("이관 완료 기록", "nohost INC-9")
	x.press(tcell.KeyEscape, "p")
	x.has("app-b01: 완료 · HT OFF · 일치", "서비스 가동요청드립니다", "app-c01|compute|C사업부", "코멘트 복사")
	x.press(tcell.KeyEnter)
	if len(x.copies) != 1 || !strings.Contains(x.copies[0], "서비스투입일 : 2026-12-26\nhostname|job종류|사업부\napp-b01|compute|C사업부\napp-c01|compute|C사업부\n") {
		t.Fatal(x.copies)
	}
	if h := host(t, v.e, "app-b01"); h.Inc != "INC-9 디스크" || h.Status != Done {
		t.Fatal(h)
	}

	// HT 불일치: 강제 팝업 없이 백그라운드 완료 후 p 로 확인
	v.write("ht_on.txt", "app-c02\n")
	v.write("up.txt", "app-c02\n")
	x.press("i", "app-c02 INC-1", tcell.KeyCtrlS)
	if x.u.dlg != nil || x.u.job == nil {
		t.Fatalf("dlg=%v job=%v", x.u.dlg, x.u.job)
	}
	x.job()
	if x.u.dlg != nil {
		t.Fatal("HT 조사 완료 후 강제 팝업이 뜨면 안 됨")
	}
	x.press("p")
	x.has("HT 가 일치하지 않아 코멘트를 만들지 않았습니다.", "app-c02: HT 목록 OFF ≠ 실제 ON")
	x.press(tcell.KeyEscape)

	// 다른 사용자가 점검 중: 기록은 저장하고 HT 조사는 나중에
	free = other(t, v.cfg.locksDir()+"/"+checkLockName)
	x.press("i", "db-c01 INC-1", tcell.KeyCtrlS)
	if x.u.dlg != nil || !strings.Contains(x.u.msg, "HT 조사 불가") {
		t.Fatalf("dlg=%v msg=%q", x.u.dlg, x.u.msg)
	}
	x.press("p")
	x.has("HT 는 조사하지 못했습니다: 10.1.1.7 (pts/3, pid 4242) 점검 중")
	free()
	x.press(tcell.KeyEscape, "i", "db-c01 취소", tcell.KeyCtrlS, "p")
	x.has("db-c01: 이관 기록을 취소했습니다")
}

func TestBannerAndReload(t *testing.T) {
	v := mockEnv(t)
	x := newTester(t, v.e, 120, 42)
	x.sel("web-b02")
	time.Sleep(20 * time.Millisecond)
	v.write("servers.txt", mockList+"2026-12-28\t2026012\tHPE\tdb-e02\tdb\tB사업부\tON\tN\n")
	x.tick()
	x.has("파일 반영: 추가 1 삭제 0 변경 0", "전체 22")
	if x.u.selHost != "web-b02" {
		t.Fatal("선택이 바뀜", x.u.selHost)
	}
	time.Sleep(20 * time.Millisecond)
	v.write("servers.txt", "bad\n")
	x.tick()
	x.press(tcell.KeyDown)
	x.has("목록 오류: 이전 목록 유지·점검 중단 · 1번째 줄: 열이 8개", "전체 22")
	v.write("data/state.json", "{broken")
	x.tick()
	x.has("state.json 이 손상되었습니다")
	x.press(tcell.KeyUp, "123")

	e := newEnv(t)
	e.write("servers.txt", "")
	e.now = t0.AddDate(0, 1, 6) // 새 달, 빈 목록에 가까운 상태
	os.RemoveAll(e.dir + "/data")
	y := newTester(t, e.open("c"), 120, 42)
	y.has("서버가 없습니다", "미점검", "2027년 2월")
	y.press("m", tcell.KeyEnter, "[]hbe23", tcell.KeyDown)
}

func TestLowColorAndWidth(t *testing.T) {
	for _, c := range append([]tcell.Color{cFg, cDim, cRed, cYellow, cOrange, cGreen, cCyan, cWhite, cBorder, cDone, cNeed, cVM, cPink}, palette...) {
		fg, bg, _ := styleFor(cell{r: 'x', fg: c}, 8).Decompose()
		if fg == bg || fg == tcell.ColorDefault || fg == tcell.ColorBlack || fg > tcell.ColorSilver || bg != tcell.ColorBlack {
			t.Errorf("%06x: %v on %v", c.Hex(), fg, bg)
		}
	}
	if fg, bg, _ := styleFor(cell{fg: cBg, bg: cYellow}, 8).Decompose(); fg != tcell.ColorBlack || bg != tcell.ColorOlive {
		t.Error(fg, bg)
	}
	if _, _, a := styleFor(cell{bg: cSel}, 8).Decompose(); a&tcell.AttrReverse == 0 {
		t.Error("선택 줄이 안 보임")
	}
	for _, r := range "·■•≠◀▶↑↓←→─│┌┐└┘▏█▆▟⣿" {
		if runeWidth(r) != 1 {
			t.Errorf("%c", r)
		}
	}
	if width("가a힣") != 5 || cut("가나다", 5) != "가나" || width(pad("가나다", 6)) != 6 {
		t.Error("한글 폭")
	}
	c := newCanvas(6, 1) // 2칸 글자를 반만 덮는 경우
	c.put(0, 0, "가나", cFg)
	c.put(1, 0, "x", cFg)
	c.put(2, 0, "y", cFg)
	if c.cells[0].r != ' ' || c.cells[3].skip {
		t.Error(c.cells)
	}
}

// 실제 loop: 키, r 수동 새로고침, 신호.
func TestLoop(t *testing.T) {
	v := mockEnv(t)
	x := newTester(t, v.e, 120, 42)
	sig := make(chan os.Signal, 1)
	done := make(chan os.Signal, 1)
	go func() { done <- x.u.loop(sig) }()
	x.scr.InjectKey(tcell.KeyRune, '2', 0)
	time.Sleep(200 * time.Millisecond)
	memo(t, v.open("b"), "app-a01", "다른 사용자 메모")
	time.Sleep(200 * time.Millisecond)
	x.scr.InjectKey(tcell.KeyRune, 'r', 0) // r 새로고침으로 백그라운드 반영(완료 모달 없음)
	time.Sleep(500 * time.Millisecond)
	sig <- syscall.SIGTERM
	if s := <-done; s != syscall.SIGTERM {
		t.Fatal(s)
	}
	x.has("다른 사용자 메모")
	x = newTester(t, v.open("c"), 120, 42)
	go func() { done <- x.u.loop(sig) }()
	x.scr.InjectKey(tcell.KeyCtrlC, 0, 0)
	select {
	case s := <-done:
		if s != nil {
			t.Fatal(s)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Ctrl+C")
	}
}

func TestDrawPerf500(t *testing.T) {
	v := newEnv(t)
	var list strings.Builder
	for i := range 500 {
		fmt.Fprintf(&list, "2026-12-%02d,m%d,DELL,host-%03d,web,A사업부,ON,%c\n", 1+i%28, i%9, i, "YN"[i%2])
	}
	v.write("servers.txt", list.String())
	x := newTester(t, v.e, 120, 42)
	t.Log("\n" + x.dump())
	x.aligned([]int{0, 35, 36, 83, 84, 119}, []int{0, 47, 48, 87, 88, 119})
	measure := func(name string, f func()) {
		start := time.Now()
		for range 100 {
			f()
		}
		d := time.Since(start) / 100
		t.Logf("%s: %v", name, d)
		if d > 100*time.Millisecond {
			t.Errorf("%s 느림", name)
		}
	}
	measure("↓ 키 1회", func() { x.press(tcell.KeyDown) })
	measure("] 키 1회", func() { x.press("]") })
	measure("자료 갱신+그리기", func() { x.u.update(nil); x.u.draw() })
	x.press("i")
	var in strings.Builder
	for i := range 500 {
		fmt.Fprintf(&in, "host-%03d\tINC-%d\r\n", i, i)
	}
	start := time.Now()
	x.u.handle(tcell.NewEventPaste(true))
	for _, r := range in.String() {
		k := tcell.KeyRune
		if r < ' ' {
			k = tcell.Key(r)
		}
		x.u.handle(tcell.NewEventKey(k, r, 0))
	}
	x.u.handle(tcell.NewEventPaste(false))
	x.u.draw()
	t.Logf("500줄 붙여넣기와 잠금: %v", time.Since(start))
	x.has("500줄")
}

func TestTUIVM(t *testing.T) {
	if statusColor[VM] == statusColor[Plan] {
		t.Fatal("VM 색상과 전 접속불가 색상이 같음")
	}
	v := newEnv(t)
	v.write("servers.txt", testList+
		"2026-12-20\tVM\tVMWARE\tvm1\tweb\tA사업부\tOFF\tY\tVM 서버\tO\n")
	v.e.Refresh()

	x := newTester(t, v.e, 120, 42)
	x.aligned([]int{0, 35, 36, 83, 84, 119}, []int{0, 47, 48, 87, 88, 119})
	x.has("VM(점검제외)", "- VM(제외)", "VM 1", "전·VM")
	x.press("2")
	x.sel("vm1")
	x.has("VM여부", "점검 제외 (VM)", "OFF (점검 제외)")
	x.press(tcell.KeyEnter)
	x.has("VM 서버는 점검 대상에서 제외됩니다")

	sum := x.u.snap.Summary(v.now)
	if !strings.Contains(sum, "VM(점검제외) 1대") || !strings.Contains(sum, "2026-12-20 D+6 0/1 VM 1") {
		t.Fatalf("unexpected summary:\n%s", sum)
	}

	// 낮은 창(96x26, 120x30)에서도 아래 테두리가 깨지지 않는다
	for _, sz := range [][2]int{{96, 26}, {120, 30}} {
		x.scr.SetSize(sz[0], sz[1])
		x.event(tcell.NewEventResize(sz[0], sz[1]))
		x.press("1")
		lines := strings.Split(x.dump(), "\n")
		if b := strings.TrimRight(lines[sz[1]-2], " "); !strings.HasSuffix(b, "┘") && !strings.HasSuffix(b, "╯") {
			t.Fatalf("%dx%d 아래 테두리가 덮임: %q\n%s", sz[0], sz[1], b, x.dump())
		}
	}

	// VM 만 이관 기록: 백그라운드 ESXi HT 조회 실행, 강제 팝업 없이 p 로 확인, 상태는 VM(점검제외) 유지
	v.write("up.txt", "vm1\n")
	x.scr.SetSize(120, 42)
	x.event(tcell.NewEventResize(120, 42))
	x.press("i")
	x.paste("vm1 INC-VM1")
	x.press(tcell.KeyCtrlS)
	if x.u.job == nil || x.u.dlg != nil {
		t.Fatalf("VM 기록 후 ESXi HT 조사가 백그라운드로 시작되어야 함: job=%v dlg=%v", x.u.job, x.u.dlg)
	}
	x.job()
	x.press("p")
	x.has("vm1: 완료 · HT OFF · 일치", "VM(ESXi) HT 조회 결과")
	x.press(tcell.KeyEscape)
	if h := host(t, v.e, "vm1"); h.Status != VM || h.IsDone() || h.Inc != "INC-VM1" || h.HTReal != "OFF" {
		t.Fatalf("vm1 status after record: %+v", h)
	}
}

func TestFilterAndStartupCheck(t *testing.T) {
	v := newEnv(t)
	v.write("servers.txt", testList+
		"2026-12-20\tVM\tVMWARE\tvm1\tweb\tA사업부\tOFF\tY\tVM 서버\tO\n")
	v.e.Refresh()
	x := newTester(t, v.e, 120, 42)

	// 초기 자동 조사: 모달 창 없이 알림 메시지 출력, db2(Y)와 vm1(VM)은 제외되어 대상 4대
	x.u.startCheck("초기", false)
	x.job()
	if x.u.dlg != nil || !strings.Contains(x.u.msg, "초기 점검 완료 · 접속 2/4대") {
		t.Fatalf("startup check: dlg=%v msg=%q", x.u.dlg, x.u.msg)
	}
	if db2 := host(t, v.e, "db2"); db2.Status != Done || db2.Checked {
		t.Fatalf("db2 must stay Done and unchecked: %+v", db2)
	}
	x.u.msg = ""
	x.u.draw()
	x.aligned([]int{0, 35, 36, 83, 84, 119}, []int{0, 47, 48, 87, 88, 119})

	// f: 필터 모드 바 전환 (2 HW장애, 4 VM)
	x.press("f")
	x.has("[필터]")
	x.press("2")
	x.has("구분:HW장애", "web1")
	x.hasNot("db2")
	x.press("4")
	x.has("구분:VM", "vm1")
	x.press(tcell.KeyEscape)
	x.hasNot("[필터]")
	x.press(tcell.KeyEscape)
	x.hasNot("구분:")
	x.has("web1", "db2", "vm1")

	// 상시 노출 인라인 검색창: Enter 없이 실시간 필터링
	x.press("/")
	x.press("메인보드")
	x.has("검색:메인보드", "web1")
	x.hasNot("db2")
	x.press(tcell.KeyEscape)
	if x.u.searchFocus {
		t.Fatal("검색 포커스가 풀리지 않음")
	}
	x.press(tcell.KeyEscape)
	x.hasNot("· 검색:")

	// r 새로고침: servers.txt 변경 반영 + 완료 모달 없이 p 로 확인
	time.Sleep(20 * time.Millisecond)
	v.write("servers.txt", testList+"2026-12-20\tR650\tDELL\tadded1\tweb\tA사업부\tOFF\tN\t추가됨\n")
	x.press("r")
	x.job()
	if x.u.dlg != nil {
		t.Fatal("r 완료 후 강제 팝업이 뜨면 안 됨")
	}
	if _, ok := x.u.snap.Host("added1"); !ok {
		t.Fatal("added1 이 r 새로고침으로 반영되지 않음")
	}
	x.press("p")
	x.has("대상 5대")
}

func TestAutoMode2HourNoResetOnManual(t *testing.T) {
	v := newEnv(t)
	v.write("servers.txt", testList+
		"2026-12-20\tVM\tVMWARE\tvm1\tweb\tA사업부\tOFF\tY\tVM 서버\tO\n")
	v.e.Refresh()
	x := newTester(t, v.e, 120, 42)
	wantNext := v.now.Add(2 * time.Hour)
	x.u.autoMode = true
	x.u.nextAutoAt = wantNext
	x.u.draw()
	x.has("[자동2h]", "자동 "+wantNext.In(kst).Format("15:04"))

	// 수동 r: 전체 미투입·비VM 조사(new1 포함, db2/vm1 제외), nextAutoAt 미초기화
	x.press("r")
	x.job()
	if !x.u.nextAutoAt.Equal(wantNext) {
		t.Fatalf("수동 r 이 자동 타이머를 초기화함: got %v want %v", x.u.nextAutoAt, wantNext)
	}
	if !host(t, v.e, "new1").Checked || host(t, v.e, "db2").Checked || host(t, v.e, "vm1").Checked {
		t.Fatalf("target mismatch: new1=%+v db2=%+v vm1=%+v", host(t, v.e, "new1"), host(t, v.e, "db2"), host(t, v.e, "vm1"))
	}
	x.press("p")
	x.has("대상 4대 (미투입·비VM)")
	x.press(tcell.KeyEscape)

	// 2시간 경과 후 자동 재조사: HW장애만 조사(new1/db2/vm1 제외), nextAutoAt +2h
	v.write("up.txt", "web1\nweb2\n")
	v.now = wantNext
	if !x.u.maybeRunAuto(v.now) {
		t.Fatal("자동 재조사가 시작되지 않음")
	}
	x.job()
	if !x.u.nextAutoAt.Equal(wantNext.Add(2 * time.Hour)) {
		t.Fatalf("nextAutoAt did not advance: %v", x.u.nextAutoAt)
	}
	if !host(t, v.e, "new1").Reach {
		t.Fatal("자동 재조사가 서비스 전 서버(new1)를 덮어씀")
	}
	if !host(t, v.e, "web2").Reach {
		t.Fatal("자동 재조사가 HW장애 서버(web2)를 갱신하지 않음")
	}
	x.press("p")
	x.has("대상 3대 (HW장애)")
}

func TestAutoModeSkipAndLoopTimer(t *testing.T) {
	v := newEnv(t)
	x := newTester(t, v.e, 120, 42)
	x.u.autoMode = true
	x.u.autoInterval = 20 * time.Millisecond
	x.u.nextAutoAt = v.now

	// 1) 다른 작업 진행 중이면 건너뜀 알림
	x.u.job = &job{name: "수동 점검", done: make(chan struct{})}
	if x.u.maybeRunAuto(v.now) || !strings.Contains(x.u.msg, "자동 재조사 건너뜀 (다른 작업 진행 중)") {
		t.Fatalf("expected busy skip notice, got %q", x.u.msg)
	}
	x.u.job = nil

	// 2) 대상 HW장애 없음 건너뜀 알림
	v.write("servers.txt", "2026-12-28\t2026012\tHPE\tnew1\tdb\tB사업부\tON\tN\n")
	v.e.Refresh()
	x.u.nextAutoAt = v.now
	if x.u.maybeRunAuto(v.now) || !strings.Contains(x.u.msg, "대상 HW장애 없음") {
		t.Fatalf("expected empty skip notice, got %q", x.u.msg)
	}

	// 3) loop 내 autoTimer 실제 발화
	v.write("servers.txt", testList)
	v.e.Refresh()
	var clkMu sync.Mutex
	curNow := v.now
	v.e.now = func() time.Time {
		clkMu.Lock()
		defer clkMu.Unlock()
		return curNow
	}
	x.u.nextAutoAt = curNow.Add(20 * time.Millisecond)
	sig := make(chan os.Signal, 1)
	done := make(chan os.Signal, 1)
	go func() { done <- x.u.loop(sig) }()
	deadline := time.Now().Add(2 * time.Second)
	gotLog := ""
	for time.Now().Before(deadline) {
		clkMu.Lock()
		curNow = curNow.Add(30 * time.Millisecond)
		clkMu.Unlock()
		time.Sleep(30 * time.Millisecond)
		if b, err := os.ReadFile(v.cfg.logPath()); err == nil {
			gotLog = string(b)
			if strings.Contains(gotLog, "자동(HW장애) 완료") {
				break
			}
		}
	}
	sig <- syscall.SIGTERM
	<-done
	if !strings.Contains(gotLog, "자동(HW장애) 완료") {
		t.Fatalf("autoTimer did not trigger check in loop: %q", gotLog)
	}
}

func TestWeeklyMailDialog(t *testing.T) {
	// 1) WeeklyRange: 월요일(2026-12-28) -> 지난주 월(12-21)~오늘(12-28), 화~일(2026-12-26 토) -> 이번 주 월(12-21)~오늘(12-26)
	mon := time.Date(2026, 12, 28, 9, 0, 0, 0, kst)
	if f, to := WeeklyRange(mon, 0); f != "2026-12-21" || to != "2026-12-28" {
		t.Fatalf("Monday offset 0: %s ~ %s", f, to)
	}
	if f, to := WeeklyRange(mon, -1); f != "2026-12-14" || to != "2026-12-20" {
		t.Fatalf("Monday offset -1: %s ~ %s", f, to)
	}
	if f, to := WeeklyRange(mon, 1); f != "2026-12-28" || to != "2027-01-03" {
		t.Fatalf("Monday offset +1: %s ~ %s", f, to)
	}
	sat := time.Date(2026, 12, 26, 9, 0, 0, 0, kst)
	if f, to := WeeklyRange(sat, 0); f != "2026-12-21" || to != "2026-12-26" {
		t.Fatalf("Saturday offset 0: %s ~ %s", f, to)
	}
	// 단일 섹션(HPC만)일 때 * VM 섹션 생략
	onlyHPC := &Snapshot{History: []Host{{Row: Row{Date: "2026-12-12", Host: "h1", Job: "web", BU: "A"}, HostData: HostData{IDate: "2026-12-26", Inc: "INC-1"}}}}
	if txt, hn, vn := onlyHPC.WeeklyMail("2026-12-21", "2026-12-26"); hn != 1 || vn != 0 || !strings.Contains(txt, "* HPC") || strings.Contains(txt, "* VM") {
		t.Fatalf("HPC-only WeeklyMail: hn=%d vn=%d txt=%q", hn, vn, txt)
	}

	// 2) HPC + VM + 목록 삭제 서버 포함, 탭 구분 표 + w/ㅈ 단축키 + 주간 이동 + 복사
	v := newEnv(t)
	v.write("servers.txt", testList+
		"2026-12-20\tVM\tVMWARE\tvm1\tweb\tA사업부\tOFF\tN\tESXi\tO\n")
	v.e.Refresh()
	_, err := v.e.Record(nil, ParseRecord("web1 INC-100\nweb2\nvm1 INC-200"))
	must(t, err)
	// web2 를 목록에서 삭제해도 주간 메일 집계에 포함되어야 한다
	v.write("servers.txt", strings.Replace(testList, "2026-12-12\t2026005\tDELL\tweb2\tweb\tA사업부\tON\tN\n", "", 1)+
		"2026-12-20\tVM\tVMWARE\tvm1\tweb\tA사업부\tOFF\tN\tESXi\tO\n")
	v.e.Refresh()

	x := newTester(t, v.e, 120, 42)
	x.press("ㅈ") // 한글 w
	x.has("주간 메일 공유 (w) · 2026-12-21 ~ 2026-12-26 (HPC 2 · VM 1)",
		"web1, web2, vm1 장애처리 완료되어 job 투입 내역 전달드립니다.",
		"* HPC", "* VM", "투입완료")
	x.press(tcell.KeyEnter) // 메일 복사
	if len(x.copies) != 1 {
		t.Fatalf("copies=%d", len(x.copies))
	}
	wantHPC := "2026-12-12\tweb\tA사업부\t투입완료\tINC-100\t2026-12-26\n2026-12-12\tweb\tA사업부\t투입완료\t\t2026-12-26"
	wantVM := "* VM\n서비스일자\tjob종류\t서비스사업부\t투입상태\t투입요청인시던트\t투입요청일자\n2026-12-20\tweb\tA사업부\t투입완료\tINC-200\t2026-12-26"
	if !strings.Contains(x.copies[0], wantHPC) || !strings.Contains(x.copies[0], wantVM) {
		t.Fatalf("unexpected weekly mail copy:\n%s", x.copies[0])
	}
	// 버튼 포커스 안정성: '이전 주 ([)' 선택 후 두 번 Enter -> 연속 이전 주(-1 -> -2)로 이동해야 함
	x.press(tcell.KeyRight, tcell.KeyEnter)
	x.has("2026-12-14 ~ 2026-12-20 (HPC 0 · VM 0)", "이관 완료된 서버가 없습니다")
	x.press(tcell.KeyEnter)
	x.has("2026-12-07 ~ 2026-12-13 (HPC 0 · VM 0)")
	// '다음 주 (])' 선택 후 두 번 Enter -> 12-21~12-26 복귀, 복사 버튼 오실행 없음
	x.press(tcell.KeyRight, tcell.KeyEnter, tcell.KeyEnter)
	x.has("2026-12-21 ~ 2026-12-26 (HPC 2 · VM 1)")
	if len(x.copies) != 1 {
		t.Fatalf("navigating back triggered copy: copies=%d", len(x.copies))
	}
	x.press("[", "]")
	x.has("2026-12-21 ~ 2026-12-26 (HPC 2 · VM 1)")
	x.press("w")
	if x.u.dlg != nil {
		t.Fatal("w 로 닫히지 않음")
	}
}
