package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
)

// 한글 입력 상태에서 누른 키도 같은 자리의 영문 키로 받는다.
var jamo = map[rune]rune{'ㅑ': 'i', 'ㅊ': 'c', 'ㄷ': 'e', 'ㄱ': 'r', 'ㅡ': 'm', 'ㅂ': 'q', 'ㄴ': 's', 'ㄹ': 'f', 'ㅔ': 'p', 'ㅈ': 'w'}

func (u *ui) handle(ev tcell.Event) {
	switch ev := ev.(type) {
	case *tcell.EventResize:
		u.scr.Sync()
	case *tcell.EventPaste:
		u.pasting, u.lastCR = ev.Start(), false
	case *tcell.EventMouse:
		u.handleMouse(ev)
	case *tcell.EventKey:
		u.mouse.last = ""
		if ev.Key() == tcell.KeyCtrlC {
			u.quit = true
			return
		}
		if w, h := u.scr.Size(); w < minW || h < minH {
			return // 보이지 않는 화면을 조작하지 않는다
		}
		if u.pasting {
			u.paste(ev)
			return
		}
		u.msg = ""
		switch {
		case u.dlg != nil:
			u.dlg.key(u, ev)
		case u.searchFocus:
			u.searchKey(ev)
		default:
			u.key(ev)
		}
	}
}

// paste 는 붙여넣은 글자를 입력칸에만 넣는다. 다른 화면에서는 버린다 (글자가 단축키로 실행되지 않게).
func (u *ui) paste(ev *tcell.EventKey) {
	cr := u.lastCR
	u.lastCR = ev.Key() == tcell.KeyEnter
	var ed *editor
	switch {
	case u.dlg != nil:
		ed = u.dlg.editor()
	case u.searchFocus:
		ed = u.searchEd
	}
	if ed == nil {
		return
	}
	switch ev.Key() {
	case tcell.KeyRune:
		ed.insert(ev.Rune())
	case tcell.KeyTab:
		if u.dlg != nil {
			ed.insert('\t')
		}
	case tcell.KeyEnter:
		if u.dlg != nil {
			ed.insert('\n')
		}
	case tcell.KeyCtrlJ:
		if u.dlg != nil && !cr { // CRLF 는 한 번만
			ed.insert('\n')
		}
	}
	if u.searchFocus && u.dlg == nil {
		u.search = strings.TrimSpace(u.searchEd.text())
		u.resetSel()
	}
}

func (u *ui) searchKey(ev *tcell.EventKey) {
	switch ev.Key() {
	case tcell.KeyEscape, tcell.KeyEnter:
		u.searchFocus = false
	default:
		if u.searchEd.key(ev) {
			u.search = strings.TrimSpace(u.searchEd.text())
			u.resetSel()
		}
	}
}

func (u *ui) setFilter(date string) {
	if u.filter == date {
		u.filter = ""
	} else {
		u.filter = date
		u.handoverFilter = ""
	}
	u.resetSel()
}

func (u *ui) setHandoverFilter(date string) {
	if u.handoverFilter == date {
		u.handoverFilter = ""
	} else {
		u.handoverFilter = date
		u.filter = ""
	}
	u.resetSel()
}

func (u *ui) setExactStatus(st Status) {
	if u.exactStatus == st {
		u.exactStatus = ""
	} else {
		u.exactStatus = st
		u.statusFilter = ""
		u.filter = ""
		u.handoverFilter = ""
	}
	u.resetSel()
}

func (u *ui) setCategoryFilter(f string) {
	u.statusFilter = f
	if f != "" {
		u.exactStatus = ""
		if u.tab == 3 {
			u.tab = 1
		}
	}
	if f == "fault" || f == "today_ok" || f == "plan" {
		u.handoverFilter = ""
	}
	u.resetSel()
	if f == "" {
		u.msg = "상태 필터 해제 (전체 보기)"
	} else {
		u.msg = fmt.Sprintf("필터: %s (%d대)", StatusFilterLabel(f), len(u.vis))
	}
}

func (u *ui) resetSel() {
	u.sel, u.listTop, u.selHost = 0, 0, ""
	u.recalc()
}

func (u *ui) stepDate(n int) {
	l := append([]string{""}, u.snap.Dates()...)
	at := 0
	for i, d := range l {
		if d == u.filter {
			at = i
		}
	}
	u.filter = l[(at+n+len(l))%len(l)]
	u.handoverFilter = ""
	u.resetSel()
}

func (u *ui) clearAllFilters() {
	u.filter = ""
	u.handoverFilter = ""
	u.exactStatus = ""
	u.statusFilter = ""
	u.search = ""
	u.searchEd = newEditor("", false)
	u.searchFocus = false
	u.resetSel()
}

func (u *ui) openProgress() {
	d := &progressDlg{focus: 0, wasRunning: u.job != nil}
	if u.job != nil {
		d.focus = 1 // '계속 보기 (Esc)' 기본 포커스
	}
	u.dlg = d
}

func (u *ui) openWeekly() {
	u.dlg = &weeklyDlg{}
}

func (u *ui) key(ev *tcell.EventKey) {
	if u.filterMode {
		switch ev.Key() {
		case tcell.KeyEscape:
			u.filterMode = false
		case tcell.KeyRune:
			r := ev.Rune()
			if j, ok := jamo[r]; ok {
				r = j
			}
			switch r {
			case 'f':
				u.filterMode = false
			case '1':
				u.setCategoryFilter("")
			case '2':
				u.setCategoryFilter("fault")
			case '3':
				u.setCategoryFilter("today_ok")
			case '4':
				u.setCategoryFilter("vm")
			case '5':
				u.setCategoryFilter("plan")
			case '6':
				u.setCategoryFilter("done")
			}
		}
		return
	}

	step := func(n int) {
		if u.tab == 3 {
			u.histTop += n
		} else {
			u.move(n)
		}
	}
	switch ev.Key() {
	case tcell.KeyUp:
		step(-1)
	case tcell.KeyDown:
		step(1)
	case tcell.KeyPgUp:
		step(-10)
	case tcell.KeyPgDn:
		step(10)
	case tcell.KeyHome:
		step(-1 << 20)
	case tcell.KeyEnd:
		step(1 << 20)
	case tcell.KeyEscape:
		u.clearAllFilters()
	case tcell.KeyEnter:
		u.next()
	case tcell.KeyRune:
		r := ev.Rune()
		if j, ok := jamo[r]; ok {
			r = j
		}
		switch r {
		case '1', '2', '3':
			u.tab = int(r - '0')
		case '[':
			u.stepDate(-1)
		case ']':
			u.stepDate(1)
		case 'f':
			u.filterMode = true
		case '/':
			if u.tab == 3 {
				u.tab = 1
			}
			u.searchFocus = true
		case 'c':
			u.request()
		case 'e':
			u.excel()
		case 'w':
			u.openWeekly()
		case 'i':
			u.openRecord("")
		case 'r':
			u.refresh()
		case 'p':
			u.openProgress()
		case 'm':
			u.memo()
		case 's':
			u.summary()
		case 'q':
			u.askQuit()
		}
	}
}

// pick 은 선택 서버다. 이력 탭에서는 선택이 보이지 않으므로 쓰지 않는다.
func (u *ui) pick() (Host, bool) {
	if u.tab == 3 {
		u.msg = "1 또는 2 를 눌러 서버를 선택한 뒤 쓰세요"
		return Host{}, false
	}
	return u.cur()
}

func (u *ui) askQuit() {
	if u.job == nil {
		u.quit = true
		return
	}
	u.dlg = &textDlg{title: u.job.name + " 중입니다", body: "지금 종료하면 진행 중인 작업(" + u.job.name + ")을 중단합니다. 상태는 바뀌지 않습니다.",
		buttons: []button{{"종료", func(u *ui) { u.quit = true }}, {"계속 (Esc)", (*ui).closeDlg}}, focus: 1}
}

func (u *ui) memo() {
	h, ok := u.pick()
	if !ok {
		return
	}
	l, err := u.e.LockHosts(h.Host)
	if err != nil {
		u.msg = err.Error()
		return
	}
	u.reload() // 잠근 뒤의 최신 메모
	for _, v := range u.snap.Hosts {
		if v.Host == h.Host {
			h = v
		}
	}
	u.dlg = &memoDlg{host: h.Host, ed: newEditor(h.Memo, false), locks: l}
}

// lockCheck 는 점검 잠금을 잡는다. 못 잡으면 이유를 돌려준다.
func (u *ui) lockCheck() (*CheckLock, string) {
	if u.job != nil {
		return nil, "이 화면에서 " + u.job.name + " 중입니다"
	}
	l, err := u.e.LockCheck()
	if err != nil {
		return nil, err.Error()
	}
	return l, ""
}

// refresh 는 수동 재조사(r)다. --auto 모드에서도 자동 재조사 예정 시각(nextAutoAt)을 초기화하지 않는다.
func (u *ui) refresh() {
	u.reload()
	u.startCheck("수동", false)
}

func (u *ui) startCheck(kind string, faultOnly bool) {
	l, why := u.lockCheck()
	if l == nil {
		u.msg = why
		return
	}
	targets := u.snap.Targets()
	if faultOnly {
		targets = u.snap.FaultTargets()
	}
	note := fmt.Sprintf(" · 대상 %d대", len(targets))
	if faultOnly {
		note = fmt.Sprintf(" · HW장애 %d대", len(targets))
	}
	u.startJob(kind+" 점검", note, len(targets), func(ctx context.Context, j *job) func() {
		rep := u.e.RunCheckMode(ctx, l, kind, faultOnly, func(done, total int, host string) {
			j.setProgress(done, total, host)
			u.notifyProgress()
		})
		return func() {
			u.lastJobTitle = kind + " 점검 결과"
			u.lastJobBody = rep.Text()
			u.lastJobTime = u.e.now().In(kst).Format("15:04")
			u.lastJobCopy = nil
			if rep.Err != nil {
				u.msg = fmt.Sprintf("%s 점검 실패 · p 로 상세 보기", kind)
				return
			}
			todayOK := u.snap.Count(TodayReady)
			u.msg = fmt.Sprintf("%s 점검 완료 · 접속 %d/%d대 · HW장애 %d대 · 오늘가능 %d대 · p 로 결과 보기", kind, rep.OK, rep.Target, u.snap.Faults(), todayOK)
		}
	})
}

func (u *ui) request() {
	if u.job != nil {
		u.msg = "이 화면에서 " + u.job.name + " 중입니다"
		return
	}
	text, err := u.e.ConfirmRequest()
	u.reload()
	if err != nil {
		u.msg = err.Error()
		return
	}
	u.copyText("confirm", "확인 요청 문구", nil, text, nil)
}

func (u *ui) excel() {
	name := ""
	if h, ok := u.cur(); ok && u.tab != 3 {
		name = h.Host
	}
	one, today := u.snap.ExcelChoice(name)
	switch {
	case one != nil && len(today) > 0 && !(len(today) == 1 && today[0].Host == one.Host):
		u.dlg = &textDlg{title: "어느 것을 복사할까요?", buttons: []button{
			{one.Host + " 1줄", func(u *ui) { u.closeDlg(); u.excelText([]Host{*one}) }},
			{fmt.Sprintf("오늘 기록 %d줄", len(today)), func(u *ui) { u.closeDlg(); u.excelText(today) }},
		}}
	case one != nil:
		u.excelText([]Host{*one})
	case len(today) > 0:
		u.excelText(today)
	default:
		u.msg = "완료 서버를 선택하거나 i 로 이관 기록을 먼저 넣으세요"
	}
}

func (u *ui) excelText(list []Host) {
	after := []string{"줄 순서 (복사하지 않는 안내)"}
	for i, h := range list {
		after = append(after, fmt.Sprintf("%d번째 줄 = %s  (%s, %s %s)", i+1, h.Host, h.Date, h.Vendor, h.Model))
	}
	if len(list) > 1 {
		after = append(after, "주의: EDM의 행이 이 순서로 붙어 있지 않으면 한 줄씩 붙여넣으세요.")
	}
	u.copyText("excel", "EDM 문서 기록 안내", []string{
		"EDM 문서 가장 끝의 3개 셀(서비스 투입 여부 · 인시던트명 · 이관 일자)에 붙여넣습니다.",
		"첫 번째 셀을 선택하고 Ctrl+V 하세요. 값 사이는 탭입니다.",
	}, ExcelText(list), after)
}

// summary 는 s 키다. 잠금 없이 지금 화면의 값을 글로 보인다.
func (u *ui) summary() {
	u.copyText("summary", "현황 요약", nil, u.snap.Summary(u.e.now()), nil)
}

// next 는 Enter: 선택 서버의 다음 단계.
func (u *ui) next() {
	h, ok := u.pick()
	if !ok {
		return
	}
	switch h.Status {
	case Done:
		u.excelText([]Host{h})
	case Plan, PlanOK:
		u.msg = "서비스 전입니다. 서비스일자 다음 날부터 HW장애로 봅니다"
	case VM:
		u.msg = "VM 서버는 점검 대상에서 제외됩니다. 이관 완료는 i 로 기록하세요"
	case Down:
		u.msg = "HW장애(접속 불가) 서버입니다. r 로 새로고침하세요"
	case TodayReady, Ready:
		u.openRecord(h.Host + " ")
	}
}

func (u *ui) openRecord(text string) {
	u.dlg = &recordDlg{ed: newEditor(text, true), locks: map[string]*HostLocks{}, dirty: true}
}

// showRecord 는 기록 결과를 저장하고, 기록된 서버(HPC: lscpu, VM: ESXi esxcli)의 HT 조사를 백그라운드로 실행한다.
// 완료 시 강제 팝업을 띄우지 않으며, p 로 진행/결과 및 가동 요청 코멘트를 확인할 수 있다.
func (u *ui) showRecord(res RecordResult, left string) {
	var saved []string // 같은 서버를 두 번 쓴 입력도 한 번만 조사한다
	seen := map[string]bool{}
	for _, name := range res.Saved {
		if seen[name] {
			continue
		}
		seen[name] = true
		saved = append(saved, name)
	}
	summary := strings.Join(res.Text(u.snap), "\n")
	if len(saved) == 0 {
		u.lastJobTitle = "이관 기록 결과"
		u.lastJobBody = summary
		u.lastJobTime = u.e.now().In(kst).Format("15:04")
		u.lastJobCopy = nil
		if left != "" {
			u.dlg = &textDlg{title: "이관 기록 결과 (미입력 줄 있음)", body: summary, buttons: []button{
				{"남은 줄 고쳐서 다시 입력", func(u *ui) { u.closeDlg(); u.openRecord(left) }},
				closeButton,
			}}
			return
		}
		u.msg = fmt.Sprintf("이관 기록 %d건 처리됨 · p 로 결과 보기", len(res.Lines))
		return
	}
	cl, why := u.lockCheck()
	if cl == nil {
		u.lastJobTitle = "이관 기록 결과 (HT 조사 대기)"
		u.lastJobBody = summary + "\n\nHT 는 조사하지 못했습니다: " + why
		u.lastJobTime = u.e.now().In(kst).Format("15:04")
		u.lastJobCopy = nil
		u.msg = "이관 기록 저장됨 · HT 조사 불가: " + why + " (p 보기)"
		return
	}
	u.lastJobTitle = "이관 기록 결과"
	u.lastJobBody = summary
	u.lastJobTime = u.e.now().In(kst).Format("15:04")
	u.lastJobCopy = nil
	u.startJob("HT 조사", fmt.Sprintf(" · 대상 %d대", len(saved)), len(saved), func(ctx context.Context, j *job) func() {
		rep := u.e.RunRecordHTWithProgress(ctx, cl, saved, func(done, total int, host string) {
			j.setProgress(done, total, host)
			u.notifyProgress()
		})
		return func() {
			body := strings.Join(res.Text(u.snap), "\n")
			u.lastJobTitle = "이관 기록 · HT 조사 결과"
			u.lastJobTime = u.e.now().In(kst).Format("15:04")
			if rep.Text == "" {
				u.lastJobBody = body + "\n\n" + rep.Message()
				u.lastJobCopy = nil
				u.msg = "HT 조사 완료 · p 로 결과 보기"
			} else {
				var note []string
				if n := rep.Note(); n != "" {
					note = []string{n}
				}
				u.lastJobBody = body + "\n\n" + strings.Join(append(note, rep.Text), "\n\n")
				u.lastJobCopy = func(u *ui) { u.copyText("ask", "서비스 가동 요청 코멘트", note, rep.Text, nil) }
				u.msg = "HT 조사 완료 · p 로 결과/코멘트 복사"
			}
		}
	})
	if left != "" {
		u.dlg = &textDlg{title: "이관 기록 결과 (미입력 줄 있음)", body: summary + "\n\nHT 조사는 백그라운드에서 진행 중입니다 (p 보기).", buttons: []button{
			{"남은 줄 고쳐서 다시 입력", func(u *ui) { u.closeDlg(); u.openRecord(left) }},
			closeButton,
		}}
		return
	}
	u.msg = fmt.Sprintf("이관 %d대 저장됨 · HT 조사 백그라운드 실행 중 (p 보기)", len(saved))
}
