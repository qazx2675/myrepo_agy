package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/gdamore/tcell/v2"
)

// dialog 는 화면 전체를 덮는 대화 화면이다. release 는 가진 수정 잠금을 푼다.
type dialog interface {
	draw(u *ui, c *canvas)
	key(u *ui, ev *tcell.EventKey)
	editor() *editor // 입력칸이 없으면 nil
	release()
}

func (u *ui) closeDlg() {
	if u.dlg != nil {
		u.dlg.release()
		u.dlg = nil
	}
	u.reload()
}

func dlgTitle(c *canvas, title string) { c.put(2, 1, title, cWhite, opt{bold: true}) }

func (u *ui) drawDlgMsg(c *canvas) {
	if u.msg != "" {
		c.put(2, c.h-1, " "+cut(u.msg, c.w-6)+" ", cBg, opt{bg: cYellow})
	}
}

// ---- 입력칸

type editor struct {
	lines     [][]rune
	x, y      int // 커서
	left, top int // 보이는 시작 칸·줄
	multi     bool
}

func newEditor(text string, multi bool) *editor {
	e := &editor{multi: multi}
	for _, l := range strings.Split(text, "\n") {
		e.lines = append(e.lines, []rune(l))
	}
	e.y = len(e.lines) - 1
	e.x = len(e.lines[e.y])
	return e
}

func (e *editor) text() string {
	out := make([]string, len(e.lines))
	for i, l := range e.lines {
		out[i] = string(l)
	}
	return strings.Join(out, "\n")
}

// insert 는 한 글자를 넣는다. 한 줄 입력칸에서 줄바꿈과 탭은 빈칸이 된다.
func (e *editor) insert(r rune) {
	if !e.multi && (r == '\n' || r == '\t') {
		r = ' '
	}
	l := e.lines[e.y]
	if r == '\n' {
		rest := slices.Clone(l[e.x:])
		e.lines[e.y] = l[:e.x:e.x]
		e.lines = slices.Insert(e.lines, e.y+1, rest)
		e.y, e.x = e.y+1, 0
		return
	}
	if r != '\t' && (r < ' ' || r == 0x7f) {
		return
	}
	e.lines[e.y] = slices.Insert(l, e.x, r)
	e.x++
}

// key 는 편집 키를 처리한다. 글이 바뀌었으면 true.
func (e *editor) key(ev *tcell.EventKey) bool {
	l := e.lines[e.y]
	switch ev.Key() {
	case tcell.KeyRune:
		if ev.Modifiers()&tcell.ModAlt != 0 {
			return false
		}
		e.insert(ev.Rune())
		return true
	case tcell.KeyTab:
		e.insert('\t')
		return true
	case tcell.KeyEnter, tcell.KeyCtrlJ:
		e.insert('\n')
		return true
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		switch {
		case e.x > 0:
			e.lines[e.y] = slices.Delete(l, e.x-1, e.x)
			e.x--
		case e.y > 0:
			prev := e.lines[e.y-1]
			e.x = len(prev)
			e.lines[e.y-1] = append(prev, l...)
			e.lines = slices.Delete(e.lines, e.y, e.y+1)
			e.y--
		default:
			return false
		}
		return true
	case tcell.KeyDelete:
		switch {
		case e.x < len(l):
			e.lines[e.y] = slices.Delete(l, e.x, e.x+1)
		case e.y+1 < len(e.lines):
			e.lines[e.y] = append(l, e.lines[e.y+1]...)
			e.lines = slices.Delete(e.lines, e.y+1, e.y+2)
		default:
			return false
		}
		return true
	case tcell.KeyCtrlU: // 줄 앞부분 지우기
		e.lines[e.y] = slices.Clone(l[e.x:])
		e.x = 0
		return true
	case tcell.KeyLeft:
		if e.x > 0 {
			e.x--
		} else if e.y > 0 {
			e.y--
			e.x = len(e.lines[e.y])
		}
	case tcell.KeyRight:
		if e.x < len(l) {
			e.x++
		} else if e.y+1 < len(e.lines) {
			e.y, e.x = e.y+1, 0
		}
	case tcell.KeyHome, tcell.KeyCtrlA:
		e.x = 0
	case tcell.KeyEnd, tcell.KeyCtrlE:
		e.x = len(l)
	case tcell.KeyUp:
		e.y = max(0, e.y-1)
	case tcell.KeyDown:
		e.y = min(len(e.lines)-1, e.y+1)
	case tcell.KeyPgUp:
		e.y = max(0, e.y-8)
	case tcell.KeyPgDn:
		e.y = min(len(e.lines)-1, e.y+8)
	}
	e.x = min(e.x, len(e.lines[e.y]))
	return false
}

func editWidth(r rune) int {
	if r == '\t' {
		return 4
	}
	return runeWidth(r)
}

// draw 는 w×h 입력칸을 그리고 커서를 놓는다.
func (e *editor) draw(u *ui, c *canvas, x, y, w, h int) {
	e.drawBg(u, c, x, y, w, h, cBar)
}

func (e *editor) drawBg(u *ui, c *canvas, x, y, w, h int, bg tcell.Color) {
	if e.y < e.top {
		e.top = e.y
	}
	if e.y >= e.top+h {
		e.top = e.y - h + 1
	}
	at := 0
	for _, r := range e.lines[e.y][:e.x] {
		at += editWidth(r)
	}
	if at < e.left {
		e.left = max(0, at-w/2)
	}
	if at > e.left+w-3 {
		e.left = at - w + 3
	}
	for i := range h {
		c.fill(x, y+i, w, bg)
		if e.top+i >= len(e.lines) {
			continue
		}
		p := -e.left
		for _, r := range e.lines[e.top+i] {
			rw := editWidth(r)
			if p >= 0 && p+rw <= w-1 && r != '\t' {
				c.put(x+1+p, y+i, string(r), cWhite, opt{bg: bg})
			}
			p += rw
		}
	}
	u.scr.ShowCursor(x+1+at-e.left, y+e.y-e.top)
}

// ---- 글과 단추

type button struct {
	label string
	fn    func(u *ui)
}

type textDlg struct {
	title   string
	body    string
	buttons []button
	esc     func(u *ui) // nil 이면 그냥 닫는다
	locks   *HostLocks
	focus   int
	top     int
	room    int
}

var closeButton = button{"닫기 (Esc)", (*ui).closeDlg}

func (d *textDlg) editor() *editor { return nil }
func (d *textDlg) release()        { d.locks.Release() }

func (d *textDlg) draw(u *ui, c *canvas) {
	dlgTitle(c, d.title)
	lines := wrap(d.body, c.w-4)
	d.room = c.h - 9
	d.top = max(0, min(d.top, len(lines)-d.room))
	show := lines[d.top:min(len(lines), d.top+d.room)]
	for i, l := range show {
		c.put(2, 3+i, l, cFg)
	}
	y := 3 + len(show) + 1
	if len(lines) > d.room {
		c.put(2, y-1, fmt.Sprintf("%d-%d / %d줄 (↑↓ PgUp PgDn)", d.top+1, d.top+len(show), len(lines)), cDim)
	}
	x := 2
	d.focus = min(d.focus, len(d.buttons)-1)
	for i, b := range d.buttons {
		fg, bg := cFg, cBar
		if i == d.focus {
			fg, bg = cWhite, cSel
		}
		x = c.put(x, y, "  "+b.label+"  ", fg, opt{bg, i == d.focus}) + 2
	}
	help := "Enter 실행 · Esc 닫기"
	if len(d.buttons) > 1 {
		help = "←→ 고르기 · " + help
	}
	c.put(2, y+2, help, cDim)
	u.drawDlgMsg(c)
}

func (d *textDlg) key(u *ui, ev *tcell.EventKey) {
	n := len(d.buttons)
	switch ev.Key() {
	case tcell.KeyEscape:
		if d.esc != nil {
			d.esc(u)
		} else {
			u.closeDlg()
		}
	case tcell.KeyEnter:
		d.buttons[d.focus].fn(u)
	case tcell.KeyRight, tcell.KeyTab:
		d.focus = (d.focus + 1) % n
	case tcell.KeyLeft, tcell.KeyBacktab:
		d.focus = (d.focus + n - 1) % n
	case tcell.KeyUp:
		d.top--
	case tcell.KeyDown:
		d.top++
	case tcell.KeyPgUp:
		d.top -= d.room
	case tcell.KeyPgDn:
		d.top += d.room
	}
}

// ---- 메모

type memoDlg struct {
	host  string
	ed    *editor
	locks *HostLocks
	err   string
}

func (d *memoDlg) editor() *editor { return d.ed }
func (d *memoDlg) release()        { d.locks.Release() }

func (d *memoDlg) draw(u *ui, c *canvas) {
	dlgTitle(c, d.host+" 메모")
	d.ed.draw(u, c, 2, 3, min(100, max(20, c.w-4)), 1)
	c.put(2, 5, "Enter 저장 · Esc 닫기 (저장 안 함) · 이 서버는 입력하는 동안 다른 사용자가 수정할 수 없습니다", cDim)
	c.put(2, 7, cut(d.err, c.w-4), cRed)
	u.drawDlgMsg(c)
}

func (d *memoDlg) key(u *ui, ev *tcell.EventKey) {
	switch ev.Key() {
	case tcell.KeyEscape:
		u.closeDlg()
	case tcell.KeyEnter:
		if err := u.e.SetMemo(d.locks, d.host, d.ed.text()); err != nil {
			d.err = "저장하지 못했습니다: " + err.Error()
			return
		}
		u.closeDlg()
	default:
		d.ed.key(ev)
	}
}

// ---- 백그라운드 진행 / 결과 보기 (p)

type progressDlg struct {
	top        int
	room       int
	focus      int
	wasRunning bool
}

func (d *progressDlg) editor() *editor { return nil }
func (d *progressDlg) release()        {}

func (d *progressDlg) buttons(u *ui) []button {
	if u.job != nil {
		return []button{
			{"중단", func(u *ui) {
				if u.job != nil {
					u.job.cancel()
					u.msg = u.job.name + " 중단을 요청했습니다"
				}
			}},
			{"계속 보기 (Esc)", (*ui).closeDlg},
		}
	}
	var btns []button
	if u.lastJobCopy != nil {
		btns = append(btns, button{"코멘트 복사", func(u *ui) {
			fn := u.lastJobCopy
			u.closeDlg()
			fn(u)
		}})
	}
	btns = append(btns, button{"새로고침 (r)", func(u *ui) {
		u.refresh()
		if u.job != nil {
			d.wasRunning = true
			d.focus = 1
		}
	}})
	btns = append(btns, closeButton)
	return btns
}

func (d *progressDlg) draw(u *ui, c *canvas) {
	running := u.job != nil
	if d.wasRunning && !running {
		d.focus = len(d.buttons(u)) - 1 // 작업 완료 직후 Enter 로 다른 버튼이 눌리지 않게 닫기로 이동
	}
	d.wasRunning = running
	if u.job != nil {
		doneN, totalN, cur := u.job.progress()
		dlgTitle(c, "백그라운드 진행 현황 (p)")
		c.put(2, 3, fmt.Sprintf("%s 실행 중%s", u.job.name, u.job.note), cCyan, opt{bold: true})
		ratio := 0.0
		if totalN > 0 {
			ratio = float64(doneN) / float64(totalN)
		}
		barW := max(10, min(50, c.w-28))
		c.hbar(2, 5, barW, ratio, cCyan)
		c.put(barW+4, 5, fmt.Sprintf("응답 %d / %d (%d%%)", doneN, totalN, int(ratio*100+.5)), cWhite, opt{bold: true})
		curText := "응답 대기 중..."
		if cur != "" {
			curText = "최근 응답: " + cur
		}
		c.put(2, 7, cut(curText, c.w-4), cFg)
		c.put(2, 9, "Esc 로 닫아도 백그라운드에서 계속 진행됩니다.", cDim)
		btns := d.buttons(u)
		d.focus = max(0, min(d.focus, len(btns)-1))
		x := 2
		for i, b := range btns {
			fg, bg := cFg, cBar
			if i == d.focus {
				fg, bg = cWhite, cSel
			}
			x = c.put(x, 11, "  "+b.label+"  ", fg, opt{bg, i == d.focus}) + 2
		}
		c.put(2, 13, "←→ 고르기 · Enter 실행 · Esc 닫기", cDim)
		u.drawDlgMsg(c)
		return
	}

	title := "최근 점검 / HT 조사 결과 (p)"
	if u.lastJobTitle != "" {
		title = u.lastJobTitle
		if u.lastJobTime != "" {
			title += " · " + u.lastJobTime
		}
	}
	dlgTitle(c, title)
	body := u.lastJobBody
	if body == "" {
		body = "아직 완료된 백그라운드 점검 기록이 없습니다.\n\nr 키를 눌러 새로고침하거나 시작 시 자동 조사를 기다리세요."
	}
	lines := wrap(body, max(20, c.w-4))
	d.room = max(3, c.h-9)
	d.top = max(0, min(d.top, len(lines)-d.room))
	show := lines[d.top:min(len(lines), d.top+d.room)]
	for i, l := range show {
		c.put(2, 3+i, l, cFg)
	}
	y := 3 + len(show) + 1
	if len(lines) > d.room {
		c.put(2, y-1, fmt.Sprintf("%d-%d / %d줄 (↑↓ PgUp PgDn)", d.top+1, d.top+len(show), len(lines)), cDim)
	}
	btns := d.buttons(u)
	d.focus = max(0, min(d.focus, len(btns)-1))
	x := 2
	for i, b := range btns {
		fg, bg := cFg, cBar
		if i == d.focus {
			fg, bg = cWhite, cSel
		}
		x = c.put(x, y, "  "+b.label+"  ", fg, opt{bg, i == d.focus}) + 2
	}
	c.put(2, y+2, "←→ 고르기 · Enter 실행 · r 새로고침 · Esc 닫기", cDim)
	u.drawDlgMsg(c)
}

func (d *progressDlg) key(u *ui, ev *tcell.EventKey) {
	running := u.job != nil
	btns := d.buttons(u)
	n := len(btns)
	if d.wasRunning != running {
		d.wasRunning = running
		if running {
			d.focus = min(1, n-1)
		} else {
			d.focus = n - 1
		}
		if ev.Key() == tcell.KeyEnter {
			return // 작업 상태가 막 바뀌었으면 의도치 않은 버튼 실행을 막는다
		}
	}
	d.focus = max(0, min(d.focus, n-1))
	switch ev.Key() {
	case tcell.KeyEscape:
		u.closeDlg()
	case tcell.KeyEnter:
		btns[d.focus].fn(u)
	case tcell.KeyRight, tcell.KeyTab:
		d.focus = (d.focus + 1) % n
	case tcell.KeyLeft, tcell.KeyBacktab:
		d.focus = (d.focus + n - 1) % n
	case tcell.KeyUp:
		d.top--
	case tcell.KeyDown:
		d.top++
	case tcell.KeyPgUp:
		d.top -= d.room
	case tcell.KeyPgDn:
		d.top += d.room
	case tcell.KeyRune:
		r := ev.Rune()
		if j, ok := jamo[r]; ok {
			r = j
		}
		if r == 'r' && u.job == nil {
			u.refresh()
			if u.job != nil {
				d.wasRunning = true
				d.focus = 1
			}
		} else if r == 'p' {
			u.closeDlg()
		}
	}
}

// ---- 주간 메일 공유 (w)

type weeklyDlg struct {
	offset int
	top    int
	room   int
	focus  int
}

func (d *weeklyDlg) editor() *editor { return nil }
func (d *weeklyDlg) release()        {}

func (d *weeklyDlg) data(u *ui) (from, to, text string, hpcN, vmN int) {
	from, to = WeeklyRange(u.e.now(), d.offset)
	text, hpcN, vmN = u.snap.WeeklyMail(from, to)
	return from, to, text, hpcN, vmN
}

func (d *weeklyDlg) moveWeek(u *ui, delta int, focusLabel string) {
	d.offset += delta
	d.top = 0
	if focusLabel == "" {
		d.focus = 0
		return
	}
	from, to, text, _, _ := d.data(u)
	for i, b := range d.buttons(u, from, to, text) {
		if b.label == focusLabel {
			d.focus = i
			return
		}
	}
	d.focus = 0
}

func (d *weeklyDlg) buttons(u *ui, from, to, text string) []button {
	var btns []button
	if text != "" {
		btns = append(btns, button{"메일 복사", func(u *ui) {
			u.copyText("weekly", fmt.Sprintf("주간 이관 메일 (%s ~ %s)", from, to), []string{
				"구분자는 탭(\\t)입니다. 메일·엑셀에 그대로 붙여넣으세요.",
			}, text, nil)
		}})
	}
	btns = append(btns,
		button{"이전 주 ([)", func(u *ui) { d.moveWeek(u, -1, "이전 주 ([)") }},
		button{"다음 주 (])", func(u *ui) { d.moveWeek(u, 1, "다음 주 (])") }},
		closeButton,
	)
	return btns
}

func (d *weeklyDlg) draw(u *ui, c *canvas) {
	from, to, text, hpcN, vmN := d.data(u)
	dlgTitle(c, fmt.Sprintf("주간 메일 공유 (w) · %s ~ %s (HPC %d · VM %d)", from, to, hpcN, vmN))
	body := text
	if body == "" {
		body = fmt.Sprintf("해당 기간(%s ~ %s)에 이관 완료된 서버가 없습니다.\n\n[ / ] 키로 이전·다음 주를 확인하세요.", from, to)
	}
	lines := wrap(body, max(20, c.w-4))
	d.room = max(3, c.h-9)
	d.top = max(0, min(d.top, len(lines)-d.room))
	show := lines[d.top:min(len(lines), d.top+d.room)]
	for i, l := range show {
		c.put(2, 3+i, l, cFg)
	}
	y := 3 + len(show) + 1
	if len(lines) > d.room {
		c.put(2, y-1, fmt.Sprintf("%d-%d / %d줄 (↑↓ PgUp PgDn)", d.top+1, d.top+len(show), len(lines)), cDim)
	}
	btns := d.buttons(u, from, to, text)
	d.focus = max(0, min(d.focus, len(btns)-1))
	x := 2
	for i, b := range btns {
		fg, bg := cFg, cBar
		if i == d.focus {
			fg, bg = cWhite, cSel
		}
		x = c.put(x, y, "  "+b.label+"  ", fg, opt{bg, i == d.focus}) + 2
	}
	c.put(2, y+2, "←→ 고르기 · Enter 실행 · [ ] 주 이동 · w/Esc 닫기", cDim)
	u.drawDlgMsg(c)
}

func (d *weeklyDlg) key(u *ui, ev *tcell.EventKey) {
	from, to, text, _, _ := d.data(u)
	btns := d.buttons(u, from, to, text)
	n := len(btns)
	d.focus = max(0, min(d.focus, n-1))
	switch ev.Key() {
	case tcell.KeyEscape:
		u.closeDlg()
	case tcell.KeyEnter:
		btns[d.focus].fn(u)
	case tcell.KeyRight, tcell.KeyTab:
		d.focus = (d.focus + 1) % n
	case tcell.KeyLeft, tcell.KeyBacktab:
		d.focus = (d.focus + n - 1) % n
	case tcell.KeyUp:
		d.top--
	case tcell.KeyDown:
		d.top++
	case tcell.KeyPgUp:
		d.top -= d.room
	case tcell.KeyPgDn:
		d.top += d.room
	case tcell.KeyRune:
		r := ev.Rune()
		if j, ok := jamo[r]; ok {
			r = j
		}
		switch r {
		case '[':
			d.moveWeek(u, -1, "")
		case ']':
			d.moveWeek(u, 1, "")
		case 'w':
			u.closeDlg()
		}
	}
}

// hostLines 는 hostname 을 중간에서 끊지 않고 w 칸에 맞춰 줄로 나눈다.
func hostLines(hosts []string, w int) []string {
	out := []string{""}
	for i, h := range hosts {
		if i < len(hosts)-1 {
			h += ","
		}
		last := &out[len(out)-1]
		switch {
		case *last == "":
			*last = h
		case width(*last)+1+width(h) <= w:
			*last += " " + h
		default:
			out = append(out, h)
		}
	}
	return out
}

// ---- 이관 완료 기록

type recordDlg struct {
	ed    *editor
	locks map[string]*HostLocks // 입력한 hostname 마다 하나
	busy  []string
	err   string
	dirty bool
}

func (d *recordDlg) editor() *editor { d.dirty = true; return d.ed }

func (d *recordDlg) release() {
	for h, l := range d.locks {
		l.Release()
		delete(d.locks, h)
	}
}

// syncLocks 는 입력한 hostname 을 잠그고, 지운 hostname 은 푼다.
func (d *recordDlg) syncLocks(u *ui) {
	d.dirty, d.busy = false, nil
	want := map[string]bool{}
	for _, en := range ParseRecord(d.ed.text()) {
		if !u.inList[en.Host] || want[en.Host] {
			continue
		}
		want[en.Host] = true
		if d.locks[en.Host] != nil {
			continue
		}
		if h, ok := u.snap.Editing[en.Host]; ok && !h.Mine() {
			d.busy = append(d.busy, en.Host+" ("+h.ID+" 수정 중)")
			continue
		}
		l, err := u.e.LockHosts(en.Host)
		if err != nil {
			d.busy = append(d.busy, err.Error())
			continue
		}
		d.locks[en.Host] = l
	}
	for h, l := range d.locks {
		if !want[h] {
			l.Release()
			delete(d.locks, h)
		}
	}
}

func (d *recordDlg) draw(u *ui, c *canvas) {
	if d.dirty {
		d.syncLocks(u)
	}
	dlgTitle(c, "이관 완료 기록")
	c.put(2, 3, "한 줄에 \"hostname 인시던트명\". 이관 일자는 오늘("+u.snap.Today+")로 기록합니다. 엑셀에서 두 칸을 복사해 붙여넣어도 됩니다.", cFg)
	c.put(2, 4, "인시던트명은 생략할 수 있으며, \"hostname 취소\" 는 이관 기록을 취소합니다.", cFg)
	h := max(4, c.h-19)
	d.ed.draw(u, c, 2, 6, c.w-4, h)
	y := 7 + h
	if len(d.ed.lines) == 1 && len(d.ed.lines[0]) == 0 {
		c.put(4, 6, "예) app-b01 INC-1234", cDim, opt{bg: cBar})
	}
	c.put(2, y, "Ctrl+S 기록하고 HT 조사 · Enter 줄바꿈 · Esc 닫기 (기록 안 함)", cGreen, opt{bold: true})
	c.put(2, y+1, fmt.Sprintf("%d줄 · 입력한 서버는 다른 사용자가 수정할 수 없습니다", len(ParseRecord(d.ed.text()))), cDim)
	msg, fg := d.err, cRed
	if msg == "" && len(d.busy) > 0 {
		msg, fg = "다른 사용자가 수정 중이라 지금은 기록할 수 없습니다: "+strings.Join(d.busy, ", "), cYellow
	}
	for i, l := range wrap(msg, c.w-4) {
		if i < 6 {
			c.put(2, y+3+i, l, fg)
		}
	}
	u.drawDlgMsg(c)
}

func (d *recordDlg) key(u *ui, ev *tcell.EventKey) {
	switch ev.Key() {
	case tcell.KeyEscape:
		u.closeDlg()
	case tcell.KeyCtrlS:
		d.save(u)
	default:
		if d.ed.key(ev) {
			d.err, d.dirty = "", true
		}
	}
}

func (d *recordDlg) save(u *ui) {
	text := d.ed.text()
	list := ParseRecord(text)
	if len(list) == 0 {
		d.err = "기록할 줄이 없습니다"
		return
	}
	held := &HostLocks{files: map[string]*os.File{}} // 잠금의 주인은 d.locks 다. held 는 풀지 않는다
	for h, l := range d.locks {
		held.files[h] = l.files[h]
	}
	res, err := u.e.Record(held, list)
	var busy *BusyError
	if errors.As(err, &busy) {
		d.err = "아무것도 기록하지 않았습니다. 다른 사용자가 수정 중입니다: " + err.Error()
		return
	}
	if err != nil {
		d.err = "아무것도 기록하지 않았습니다: " + err.Error()
		return
	}
	u.closeDlg()
	var left []string // 목록에 없는 hostname 은 고쳐서 다시 넣을 수 있게 남긴다
	lines := strings.Split(text, "\n")
	for _, en := range list {
		if !u.inList[en.Host] {
			left = append(left, strings.TrimSpace(lines[en.Line-1]))
		}
	}
	u.showRecord(res, strings.Join(left, "\n"))
}
