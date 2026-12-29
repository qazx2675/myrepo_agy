package main

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
)

// group 은 목록 제목 줄에 쓰는 대수다. key 는 일자, 일자|벤더|모델.
type group struct{ total, done, fault int }

func modelKey(h Host) string { return h.Date + "|" + h.Vendor + "|" + h.Model }

// recalc 는 snap·필터가 바뀐 뒤 부른다. 선택은 hostname 으로 따라간다.
func (u *ui) recalc() {
	s := u.snap
	dates := s.Dates()
	u.dcolor = map[string]tcell.Color{}
	add := func(d string) {
		if _, ok := u.dcolor[d]; !ok {
			u.dcolor[d] = palette[len(u.dcolor)%len(palette)]
		}
	}
	for _, d := range dates {
		add(d)
	}
	var old []string // 목록에서 지워진 서버의 일자
	for _, h := range s.History {
		old = append(old, h.Date)
	}
	for _, m := range s.Daily {
		for d := range m {
			old = append(old, d)
		}
	}
	sort.Strings(old)
	for _, d := range old {
		add(d)
	}

	found := false
	for _, d := range dates {
		found = found || d == u.filter
	}
	if !found {
		u.filter = ""
	}
	u.groups, u.inList = map[string]*group{}, map[string]bool{}
	for _, h := range s.Hosts {
		u.inList[h.Host] = true
		for _, k := range []string{h.Date, modelKey(h)} {
			g := u.groups[k]
			if g == nil {
				g = &group{}
				u.groups[k] = g
			}
			g.total++
			if h.IsDone() {
				g.done++
			}
			if h.Fault() {
				g.fault++
			}
		}
	}
	u.vis = FilterHostsEx(s.Visible(u.filter), u.handoverFilter, u.exactStatus, u.statusFilter, u.search)
	for i, h := range u.vis {
		if h.Host == u.selHost {
			u.sel = i
		}
	}
	u.move(0)
}

// move 는 선택을 n 줄 옮긴다.
func (u *ui) move(n int) {
	u.sel = max(0, min(u.sel+n, len(u.vis)-1))
	if n != 0 {
		u.mouse.clicked = false
	}
	u.selHost = ""
	if len(u.vis) > 0 {
		u.selHost = u.vis[u.sel].Host
	}
}

func (u *ui) cur() (Host, bool) {
	if len(u.vis) == 0 {
		return Host{}, false
	}
	return u.vis[u.sel], true
}

func nextSlot(now time.Time) string {
	now = now.In(kst)
	for _, s := range slots {
		if now.Hour()*60+now.Minute() < s[0]*60+s[1] {
			return fmt.Sprintf("%02d:%02d", s[0], s[1])
		}
	}
	return fmt.Sprintf("%02d:%02d", slots[0][0], slots[0][1])
}

func (u *ui) draw() {
	w, h := u.scr.Size()
	if u.cv == nil || u.cv.w != w || u.cv.h != h {
		u.cv = newCanvas(w, h)
	}
	c := u.cv
	c.clear()
	u.scr.HideCursor()
	u.mouse.hits, u.mouse.wheel, u.mouse.dy = u.mouse.hits[:0], area{}, 0
	switch {
	case w < minW || h < minH:
		for i, s := range []string{"터미널이 작습니다", fmt.Sprintf("필요 %dx%d · 현재 %dx%d", minW, minH, w, h), "창을 키우면 이어서 보입니다 (Ctrl+C 종료)"} {
			c.put(max(0, (w-width(s))/2), max(0, h/2-1)+i, s, []tcell.Color{cYellow, cWhite, cDim}[i], opt{bold: i == 0})
		}
	case u.dlg != nil:
		u.dlg.draw(u, c)
	default:
		u.drawMain(c, h)
	}
	c.flush(u.scr)
	u.scr.Show()
}

func (u *ui) drawMain(c *canvas, h int) {
	u.drawTop(c)
	switch u.tab {
	case 1:
		l := layoutFor(c.w, c.h)
		u.drawStates(c)
		u.drawGauge(c)
		u.drawCalendar(c)
		c.dy, u.mouse.dy = l.top, l.top
		u.drawDates(c)
		u.drawVendors(c)
		u.drawTrend(c)
		c.dy, u.mouse.dy = 0, 0
		y := 25 + l.top + l.mid
		u.drawList(c, 0, y, l.list, h-y-1)
		u.drawDetail(c, l.list, y, c.w-l.list, h-y-1)
	case 2:
		w := layoutFor(c.w, c.h).list
		u.drawList(c, 0, 1, w, h-2)
		u.drawDetail(c, w, 1, c.w-w, h-2)
	default:
		u.drawHistory(c, h-2)
	}
	if u.filterMode {
		u.mouse.hits = u.mouse.hits[:0] // 필터 모드에서는 배경 클릭 통과를 막는다
	}
	u.drawKeys(c, h)
}

// layout 은 창 크기에 따른 패널 크기다. 96×26 부터 160×50 이상까지 수용한다.
type layout struct {
	states, gauge, calendar int // 윗줄 폭
	dates, vendors, trend   int // 가운데 줄 폭
	top, mid                int // 윗줄, 가운데 줄에 더하는 높이. 낮은 창에서 mid 는 음수다
	list                    int // 서버 목록 폭. 나머지는 상세
}

func layoutFor(w, h int) layout {
	var l layout
	if w < 120 {
		dw := max(0, w-96)
		l = layout{
			states:   30 + dw*6/24,
			calendar: 32 + dw*4/24,
			dates:    36 + dw*12/24,
			trend:    28 + dw*4/24,
			list:     62 + dw*20/24,
		}
	} else {
		dw := w - 120
		l = layout{
			states:   36 + dw*3/10,
			calendar: 36 + dw*2/10,
			dates:    48 + dw*4/10,
			trend:    32 + dw*3/10,
			list:     82 + dw*6/10,
		}
	}
	l.gauge = w - l.states - l.calendar
	l.vendors = w - l.dates - l.trend
	l.top = max(0, min(6, (h-fullH)/3, (l.gauge-48)*2/9))
	l.mid = min(8, max(0, (h-fullH-l.top)/3))
	if h < fullH {
		l.mid = -min(7, (fullH-h)/2)
	}
	return l
}

func (u *ui) drawTop(c *canvas) {
	s := u.snap
	c.fill(0, 0, c.w, cBar)
	x := c.put(1, 0, "srv_handover v"+Version, cGreen, opt{cBar, true}) + 1
	if u.autoMode {
		x = c.put(x+1, 0, "[자동2h]", cCyan, opt{cBar, true}) + 1
	} else {
		x++
	}
	for i, t := range []string{" 1 현황 ", " 2 서버 목록 ", " 3 이력 "} {
		fg, o := cDim, opt{bg: cBar}
		if u.tab == i+1 {
			fg, o = cWhite, opt{cSel, true}
		}
		end := c.put(x, 0, t, fg, o)
		u.addHit(x, 0, end-x, func() { u.tab = i + 1 })
		x = end + 1
	}
	x = c.put(x+1, 0, fmt.Sprintf("전체 %d·HW장애 %d·전 %d", len(s.Hosts), s.Faults(), s.Count(Plan)+s.Count(PlanOK)), cFg, opt{bg: cBar})
	if n := s.Count(TodayReady); n > 0 && x+12 < c.w {
		x = c.put(x+2, 0, fmt.Sprintf("! 오늘가능 %d", n), cCyan, opt{cBar, true})
	}
	if n := s.Count(Ready); n > 0 && x+10 < c.w {
		x = c.put(x+2, 0, fmt.Sprintf("! 가능 %d", n), cYellow, opt{cBar, true})
	}
	if n := s.HTMismatch(); n > 0 && x+12 < c.w {
		c.put(x+2, 0, fmt.Sprintf("HT불일치 %d", n), cRed, opt{cBar, true})
	}
}

func (u *ui) drawStates(c *canvas) {
	s := u.snap
	l := layoutFor(c.w, c.h)
	boxH := 10 + l.top
	c.box(0, 1, l.states, boxH, "상태별 대수")
	top := 1
	for _, st := range Statuses {
		top = max(top, s.Count(st))
	}
	numW := max(1, len(fmt.Sprint(top)))
	labelW := 17
	if l.states < 34 {
		labelW = 14
	}
	barW := max(3, l.states-2-labelW-numW-4)
	for i, st := range Statuses {
		y, n := 2+l.top/2+i, s.Count(st)
		on := u.exactStatus == st
		var o opt
		if on {
			o = opt{bg: cSel, bold: true}
			c.fill(1, y, l.states-2, cSel)
		}
		u.addHit(1, y, l.states-2, func() { u.setExactStatus(st) })
		lbl := st.Full()
		if l.states < 34 && st == TodayReady {
			lbl = "HW(오늘가능)"
		}
		c.put(2, y, pad(lbl, labelW), statusColor[st], o)
		c.hbar(2+labelW, y, barW, float64(n)/float64(top), statusColor[st])
		num := fmt.Sprint(n)
		numX := l.states - 4 - len(num)
		if on {
			c.put(l.states-2, y, "◀", cCyan, o)
			numX = l.states - 5 - len(num)
		}
		c.put(max(2+labelW+barW+1, numX), y, num, cWhite, opt{o.bg, true})
		if !on {
			c.put(l.states-3, y, "대", cDim)
		}
	}
	c.put(2, boxH, " "+cut(fmt.Sprintf("HW장애 %d / 전체 %d (행 클릭)", s.Faults(), len(s.Hosts)), l.states-6)+" ", cDim)
}

var brailleBit = [4][2]rune{{0x01, 0x08}, {0x02, 0x10}, {0x04, 0x20}, {0x40, 0x80}}

// drawGauge 의 반원은 점자(Braille) 고정이다.
func (u *ui) drawGauge(c *canvas) {
	s := u.snap
	l := layoutFor(c.w, c.h)
	bx, bw := l.states, l.gauge
	c.box(bx, 1, bw, 10+l.top, "서비스 현황")
	total, bad, done := len(s.Hosts), s.Faults(), 0
	for _, h := range s.Hosts {
		if h.IsDone() {
			done++
		}
	}
	rest := total - done - bad
	const cw, ch = 8.4, 19.0
	rows := 6 + l.top
	cx := float64(bw) / 2 * cw
	cy := float64(2+rows) * ch
	R := min(float64(rows)*ch-1, max(3*cw, float64(bw-6)/2*cw))
	half := min((bw-2)/2, int(R/cw)+1)
	midX := bx + bw/2
	at := func(px, py float64) tcell.Color {
		dx, dy := px-cx, cy-py
		d := math.Hypot(dx, dy)
		if dy < 0 || d > R || d < R*.6 || total == 0 {
			return cNone
		}
		t := (math.Pi - math.Atan2(dy, dx)) / math.Pi * float64(total)
		for _, p := range []struct {
			n int
			c tcell.Color
		}{{done, cDone}, {bad, cRed}} {
			if t < float64(p.n) {
				return p.c
			}
			t -= float64(p.n)
		}
		return cDim
	}
	for y := 2; y < 2+rows; y++ {
		for x := max(bx+1, midX-half); x <= min(bx+bw-2, midX+half); x++ {
			var sub [4][2]tcell.Color
			var seen []tcell.Color
			n := map[tcell.Color]int{}
			for j := range 4 {
				for i := range 2 {
					v := at((float64(x-bx)+(float64(i)+.5)/2)*cw, (float64(y)+(float64(j)+.5)/4)*ch)
					sub[j][i] = v
					if n[v]++; n[v] == 1 {
						seen = append(seen, v)
					}
				}
			}
			sort.SliceStable(seen, func(i, j int) bool { return n[seen[i]] > n[seen[j]] })
			if len(seen) == 1 && seen[0] == cNone {
				continue
			}
			v := cell{fg: seen[0]}
			if v.fg == cNone {
				v.fg = seen[1]
			}
			v.r = 0x2800
			for j := range 4 {
				for i := range 2 {
					if sub[j][i] != cNone {
						v.r |= brailleBit[j][i]
					}
				}
			}
			c.set(x, y, v)
		}
	}
	bold := opt{bold: true}
	c.put(midX-3, 6+l.top, "HW장애", cRed)
	badTxt := fmt.Sprintf("%d대", bad)
	c.put(midX-width(badTxt)/2, 7+l.top, badTxt, cWhite, bold)
	c.put(bx+2, 2, "전체", cDim)
	c.put(bx+2, 3, fmt.Sprintf("%d대", total), cWhite, bold)
	reach, last, reachLabel := "-/-", "미점검", "접속"
	if lc := s.LastCheck; lc != nil {
		reach, last = fmt.Sprintf("%d/%d", lc.OK, lc.Target), "점검 "+lc.At
		if lc.FaultOnly {
			reachLabel = "장애"
			last = "장애점검 " + lc.At
		}
		if len(s.Today) == 10 && strings.HasPrefix(lc.At, s.Today[5:]+" ") {
			if lc.FaultOnly {
				last = "장애점검 " + lc.At[6:]
			} else {
				last = "점검 " + lc.At[6:]
			}
		}
	}
	c.put(bx+bw-2-width(reachLabel), 2, reachLabel, cDim)
	c.put(max(bx+2, bx+bw-2-width(reach)), 3, reach, cWhite, bold)

	restLabel := "전"
	if s.Count(VM) > 0 {
		restLabel = "전·VM"
	}
	items := []struct {
		fg   tcell.Color
		text string
	}{
		{cDone, fmt.Sprintf("완료 %d", done)},
		{cRed, fmt.Sprintf("장애 %d", bad)},
		{cDim, fmt.Sprintf("%s %d", restLabel, rest)},
	}
	legendW := func(gap, padSp int) int {
		tot := 0
		for i, it := range items {
			if i > 0 {
				tot += gap
			}
			tot += 1 + padSp + width(it.text)
		}
		return tot
	}
	gap, padSp := 2, 1
	if bw < 40 || legendW(gap, padSp) > bw-4 {
		gap = 1
	}
	if legendW(gap, padSp) > bw-4 {
		items[0].text = fmt.Sprintf("완%d", done)
		items[1].text = fmt.Sprintf("장%d", bad)
		items[2].text = fmt.Sprintf("전%d", rest)
		padSp = 0
	}
	lw := legendW(gap, padSp)
	lx := bx + max(2, (bw-lw)/2)
	for _, it := range items {
		if lx+1+padSp+width(it.text) > bx+bw-1 {
			break
		}
		lx = c.put(lx, 8+l.top, "■", it.fg)
		lx = c.put(lx+padSp, 8+l.top, cut(it.text, bx+bw-1-(lx+padSp)), cFg) + gap
	}
	info := last + " · 수동(r)"
	if u.autoMode && !u.nextAutoAt.IsZero() {
		info = last + " · 자동 " + u.nextAutoAt.In(kst).Format("15:04")
	}
	c.put(bx+2, 9+l.top, cut(info, bw-4), cCyan)
}

func (u *ui) drawCalendar(c *canvas) {
	s := u.snap
	today, err := time.Parse("2006-01-02", s.Today)
	if err != nil {
		return
	}
	l := layoutFor(c.w, c.h)
	bx := c.w - l.calendar
	ox := bx + (l.calendar-28)/2
	c.box(bx, 1, l.calendar, 10+l.top, fmt.Sprintf("%d년 %d월", today.Year(), today.Month()))
	for i, d := range []string{"일", "월", "화", "수", "목", "금", "토"} {
		fg := cDim
		if i == 0 {
			fg = cRed
		}
		c.put(ox+i*4, 2+l.top/2, d, fg)
	}
	from := map[string][]string{} // 이관 일자 -> 서비스일자
	for _, h := range s.Hosts {
		if l := from[h.IDate]; h.IDate != "" && !slices.Contains(l, h.Date) {
			from[h.IDate] = append(l, h.Date)
		}
	}
	for d := today.AddDate(0, 0, 1-today.Day()); d.Month() == today.Month(); d = d.AddDate(0, 0, 1) {
		key := d.Format("2006-01-02")
		pos := d.Day() - 1 + int(d.AddDate(0, 0, 1-d.Day()).Weekday())
		x, y := ox+pos%7*4, 3+l.top/2+pos/7
		if y >= 9+l.top {
			continue
		}
		fg, o := cFg, opt{}
		hasSvc := u.groups[key] != nil
		if hasSvc {
			fg, o = cBg, opt{u.dcolor[key], true}
		}
		if key == s.Today {
			fg, o = cBg, opt{cWhite, true}
		}
		if u.filter == key {
			fg, o = cBg, opt{cCyan, true}
		}
		c.put(x, y, fmt.Sprintf("%2d", d.Day()), fg, o)
		if hasSvc {
			u.addHit(x, y, 2, func() { u.setFilter(key) })
		}
		if len(from[key]) > 0 {
			dotN := min(2, len(from[key]))
			for i := range dotN {
				sd := from[key][i]
				t := "•"
				if i == 1 && len(from[key]) > 2 {
					t = "+"
				}
				bg := cNone
				if u.handoverFilter == key {
					bg = cSel
				}
				c.put(x+2+i, y, t, u.dcolor[sd], opt{bg: bg, bold: true})
			}
			u.addHit(x+2, y, dotN, func() { u.setHandoverFilter(key) })
		}
	}
	c.put(bx+2, 9+l.top, cut("색칸 서비스일 · • 이관일 (클릭)", l.calendar-4), cDim)
}

func (u *ui) drawDates(c *canvas) {
	s := u.snap
	l := layoutFor(c.w, c.h)
	boxH := 14 + l.mid
	rows := max(1, 11+l.mid)
	c.box(0, 11, l.dates, boxH, "서비스 일자별 진행")
	shortDate := l.dates < 44
	dateColW := 10
	if shortDate {
		dateColW = 5
	}
	ds := s.DateStats()
	more := len(ds) - rows
	if more > 0 {
		ds = ds[:rows]
	}
	nw := 4
	statW := 7
	tags := make([]string, len(ds))
	for i, d := range ds {
		nw = max(nw, len(fmt.Sprintf("%d/%d", d.Done, d.Total)))
		switch d.Rank {
		case 0:
			tags[i] = fmt.Sprintf("장애 %d", d.Fault)
		case 1:
			if rem := d.Total - d.Done; rem == d.VM {
				tags[i] = fmt.Sprintf("VM %d", d.VM)
			} else {
				tags[i] = fmt.Sprintf("예정 %d", rem)
			}
		default:
			tags[i] = "완료"
		}
		statW = max(statW, width(tags[i]))
	}
	barStart := 4 + dateColW + 1 + 6
	if shortDate {
		barStart = 4 + dateColW + 1 + 5
	}
	barW := max(3, l.dates-barStart-nw-statW-2)
	c.put(4, 12, cut("일자 · 경과 · 진행", l.dates-12), cDim)
	c.put(max(12, l.dates-10), 12, "완료/전체", cDim)
	for i, d := range ds {
		y, on := 13+i, u.filter == d.Date
		u.addHit(1, y, l.dates-2, func() { u.setFilter(d.Date) })
		var o opt
		if on {
			o.bg = cSel
			c.fill(1, y, l.dates-2, cSel)
		}
		c.put(2, y, "■", u.dcolor[d.Date], o)
		fg := cWhite
		if d.Rank == 2 {
			fg = cDim
		}
		dt := d.Date
		if shortDate && len(dt) == 10 {
			dt = dt[5:]
		}
		c.put(4, y, dt, fg, opt{o.bg, on})
		dpW := 6
		if shortDate {
			dpW = 5
		}
		c.put(4+dateColW+1, y, pad(DPlus(s.Today, d.Date), dpW), cFg, o)
		c.hbar(barStart, y, barW, float64(d.Done)/float64(d.Total), cDone)
		c.put(barStart+barW+1, y, cut(fmt.Sprintf("%d/%d", d.Done, d.Total), max(0, l.dates-statW-1-(barStart+barW+1))), cFg, o)
		tagX := max(barStart+barW+2, l.dates-statW-1)
		tagFg := cDone
		switch d.Rank {
		case 0:
			tagFg = cRed
		case 1:
			if rem := d.Total - d.Done; rem == d.VM {
				tagFg = cVM
			} else {
				tagFg = cDim
			}
		}
		c.put(tagX, y, cut(tags[i], max(0, l.dates-1-tagX)), tagFg, o)
	}
	if more > 0 {
		c.put(max(2, l.dates-16), 11+boxH-1, fmt.Sprintf(" 외 %d개 일자 ", more), cDim)
	}
}

func (u *ui) drawVendors(c *canvas) {
	s := u.snap
	l := layoutFor(c.w, c.h)
	bx, bw := l.dates, l.vendors
	boxH := 14 + l.mid
	lines := max(1, 9+l.mid)
	c.box(bx, 11, bw, boxH, "벤더·모델별")
	bold := opt{bold: true}
	end := c.put(bx+2, 12, "◀[", cCyan, bold)
	u.addHit(bx+2, 12, end-(bx+2), func() { u.stepDate(-1) })
	title := "전체 일자"
	if u.filter != "" {
		title = u.filter
		if bw < 36 && len(title) == 10 {
			title = title[5:]
		}
	}
	tw := width(title)
	tx := bx + max(5, (bw-tw)/2)
	c.put(tx, 12, cut(title, bw-10), cWhite, bold)
	rx := bx + bw - 4
	end = c.put(rx, 12, "]▶", cCyan, bold)
	u.addHit(rx, 12, end-rx, func() { u.stepDate(1) })
	c.put(bx+2, 13, "벤더 · 모델", cDim)
	c.put(max(bx+14, bx+bw-9), 13, "완/장/전", cDim)

	type row struct {
		vendor, model string
		n             [4]int // 완료, HW장애, 전 불가/VM, 전 가능
	}
	by := map[string]*row{}
	var rows []*row
	for _, h := range s.Hosts {
		if u.filter != "" && h.Date != u.filter {
			continue
		}
		k := h.Vendor + "|" + h.Model
		if by[k] == nil {
			by[k] = &row{vendor: h.Vendor, model: h.Model}
			rows = append(rows, by[k])
		}
		i := 2
		switch {
		case h.IsDone():
			i = 0
		case h.Fault():
			i = 1
		case h.Status == PlanOK:
			i = 3
		}
		by[k].n[i]++
	}
	sort.SliceStable(rows, func(i, j int) bool {
		return cmpKeys(rows[i].vendor, rows[j].vendor, rows[i].model, rows[j].model) < 0
	})
	top := 1
	for _, r := range rows {
		top = max(top, r.n[0]+r.n[1]+r.n[2]+r.n[3])
	}
	more := len(rows) - lines
	if more > 0 {
		rows = rows[:lines]
	}
	nums, nw := make([]string, len(rows)), 5
	for i, r := range rows {
		nums[i] = fmt.Sprintf("%d/%d/%d", r.n[0], r.n[1], r.n[2]+r.n[3])
		nw = max(nw, len(nums[i]))
	}
	vw, mw := 6, 7
	if bw >= 40 {
		vw, mw = 7, 8+(bw-40)/3
	}
	barStart := bx + 2 + vw + 1 + mw + 1
	barW := bx + bw - 2 - nw - 1 - barStart
	if barW < 3 {
		shrink := 3 - barW
		cutM := min(shrink, max(0, mw-3))
		mw -= cutM
		shrink -= cutM
		vw = max(3, vw-shrink)
		barStart = bx + 2 + vw + 1 + mw + 1
		barW = max(1, bx+bw-2-nw-1-barStart)
	}
	prev := ""
	for i, r := range rows {
		y := 14 + i
		if r.vendor != prev {
			c.put(bx+2, y, cut(r.vendor, vw), cWhite, bold)
		}
		prev = r.vendor
		c.put(bx+2+vw+1, y, cut(r.model, mw), cFg)
		cum, at := 0, 0
		for j, fg := range []tcell.Color{cDone, cRed, cDim, cGreen} {
			cum += r.n[j]
			for end := int(float64(cum)/float64(top)*float64(barW) + .5); at < end && at < barW; at++ {
				c.set(barStart+at, y, cell{r: '▆', fg: fg})
			}
		}
		numX := max(barStart+barW+1, bx+bw-1-len(nums[i]))
		c.put(numX, y, cut(nums[i], max(0, bx+bw-1-numX)), cFg)
	}
	if more > 0 {
		c.put(max(bx+2, bx+bw-15), 11+boxH-1, fmt.Sprintf(" 외 %d개 모델 ", more), cDim)
	}
	ly := 11 + boxH - 2
	lx := bx + 2
	for _, m := range []struct {
		c  tcell.Color
		at string
	}{{cDone, "완"}, {cRed, "장"}, {cDim, "불"}, {cGreen, "가"}} {
		if bw >= 40 {
			lbls := map[string]string{"완": "완료", "장": "HW장애", "불": "전불가", "가": "전가능"}
			m.at = lbls[m.at]
		}
		if lx+2+width(m.at) >= bx+bw-1 {
			break
		}
		c.put(lx, ly, "■", m.c)
		lx = c.put(lx+2, ly, m.at, cDim) + 1
	}
}

func (u *ui) drawTrend(c *canvas) {
	s := u.snap
	l := layoutFor(c.w, c.h)
	bx, bw := c.w-l.trend, l.trend
	boxH := 14 + l.mid
	maxBars := max(4, min(14, (bw-4)/2))
	step := max(2, (bw-4)/maxBars)
	base := 11 + boxH - 4
	high := max(2, base-13)
	c.box(bx, 11, bw, boxH, fmt.Sprintf("HW장애 추이 (%d일)", maxBars))
	tr := s.Trend()
	tr = tr[len(tr)-maxBars:]
	sum := func(m map[string]int) (n int) {
		for _, v := range m {
			n += v
		}
		return n
	}
	top := 1
	for _, d := range tr {
		top = max(top, sum(d.ByDate))
	}
	for i, d := range tr {
		n := sum(d.ByDate)
		if n == 0 {
			continue
		}
		var dates []string
		for k := range d.ByDate {
			dates = append(dates, k)
		}
		sort.Strings(dates)
		rows := max(1, int(float64(n)/float64(top)*float64(high)+.5))
		for r := range rows {
			at, k := (float64(r)+.5)/float64(rows)*float64(n), dates[len(dates)-1]
			for _, dt := range dates {
				if at -= float64(d.ByDate[dt]); at <= 0 {
					k = dt
					break
				}
			}
			for j := range step - 1 {
				px := bx + 2 + i*step + j
				if px < bx+bw-1 {
					c.set(px, base-r, cell{r: '█', fg: u.dcolor[k]})
				}
			}
		}
	}
	c.put(bx+2, 12, fmt.Sprintf("오늘 %d대", s.Faults()), cWhite, opt{bold: true})
	c.put(bx+2, base+1, tr[0].Day[5:], cDim)
	endX := min(bx+bw-6, bx+2+(len(tr)-1)*step-3)
	c.put(max(bx+8, endX), base+1, tr[len(tr)-1].Day[5:], cDim)
	lx := bx + 2
	for _, d := range s.Dates() {
		if u.groups[d].fault > 0 && lx+7 < bx+bw-1 {
			c.put(lx, base+2, "■", u.dcolor[d])
			lx = c.put(lx+1, base+2, d[5:], cDim) + 1
		}
	}
}

var pidRe = regexp.MustCompile(`, pid \d+\)$`)

// shortID 는 좁은 칸에서 pid 를 뺀 사용자 표시다.
func shortID(h Holder) string { return pidRe.ReplaceAllString(h.ID, ")") }

// editedBy 는 다른 사용자가 수정 중이면 "<사용자> 수정 중" 이다. w 칸을 넘으면 사용자 쪽을 자른다.
func (u *ui) editedBy(host string, w int) string {
	h, ok := u.snap.Editing[host]
	if !ok || h.Mine() {
		return ""
	}
	return cut(shortID(h), w-8) + " 수정 중"
}

func (u *ui) drawList(c *canvas, x, y, w, h int) {
	s := u.snap
	title := "서버 목록"
	if u.filter != "" {
		title += " · " + u.filter
	}
	if u.handoverFilter != "" {
		title += " · 이관:" + u.handoverFilter
	}
	if u.exactStatus != "" {
		title += " · " + u.exactStatus.Full()
	}
	if u.statusFilter != "" {
		title += " · 구분:" + StatusFilterLabel(u.statusFilter)
	}
	if u.search != "" {
		title += " · 검색:" + u.search
	}
	if u.filter != "" || u.handoverFilter != "" || u.exactStatus != "" || u.statusFilter != "" || u.search != "" {
		title += " (Esc 해제)"
	}
	c.box(x, y, w, h, title)

	// 상시 노출 인라인 검색창 (y+1)
	searchBg := cBar
	prefixFg := cCyan
	if u.searchFocus {
		searchBg = cSel
		prefixFg = cWhite
	}
	c.fill(x+1, y+1, w-2, searchBg)
	c.put(x+2, y+1, "/", prefixFg, opt{searchBg, true})
	u.addHit(x+1, y+1, w-2, func() { u.searchFocus = true })
	countTxt := fmt.Sprintf(" %d/%d ", len(u.vis), len(s.Hosts))
	countW := width(countTxt)
	edW := max(10, w-5-countW)
	switch {
	case u.searchFocus && u.searchEd != nil:
		u.searchEd.drawBg(u, c, x+3, y+1, edW, 1, searchBg)
	case u.search != "":
		c.put(x+4, y+1, cut(u.search, edW-1), cWhite, opt{bg: searchBg})
	default:
		ph := "검색: 호스트명 · 사업부 · 비고 · 모델 · 벤더 (클릭 또는 /)"
		if w < 68 {
			ph = "검색: 호스트·사업부·비고 (/)"
		}
		c.put(x+4, y+1, cut(ph, edW-1), cDim, opt{bg: searchBg})
	}
	c.put(x+w-1-countW, y+1, countTxt, cDim, opt{bg: searchBg})

	// 열 폭 계산 및 좁은 창 자동 숨김 (auth_info 패턴: HT -> 사업부 -> job)
	const (
		ynW    = 5
		stateW = 19
		dayW   = 6
	)
	hw := 14
	if w >= 82 {
		hw = 16 + (w-82)/2
	}
	rem := w - (4 + hw + ynW + stateW + dayW + 2)
	showJob := rem >= 9
	showBU := rem >= 19
	showHT := rem >= 26
	jw, bw := 0, 0
	if showJob {
		jw = 8
	}
	if showBU {
		bw = 10
		if w > 82 {
			bw += (w - 82) - (w-82)/2
			if showHT {
				bw = max(10, rem-jw-8)
			}
		}
	}
	if showJob && !showBU && rem > 8 {
		jw = min(14, rem)
	}

	hdr := pad("hostname", hw) + pad("투입", ynW) + pad("상태", stateW) + pad("경과", dayW)
	if showJob {
		hdr += pad("job", jw)
	}
	if showBU {
		hdr += pad("사업부", bw)
	}
	if showHT {
		hdr += "HT"
	}
	c.put(x+4, y+2, cut(hdr, w-5), cDim)

	type line struct {
		head string
		fg   tcell.Color
		i    int
	}
	var rows []line
	pd, pm, at := "", "", 0
	for i, v := range u.vis {
		if v.Date != pd {
			g := u.groups[v.Date]
			t := fmt.Sprintf("■ %s  (%s)  완료 %d/%d", v.Date, DPlus(s.Today, v.Date), g.done, g.total)
			if days(s.Today, v.Date) < 1 {
				t += "  서비스 전"
			}
			rows = append(rows, line{head: t, fg: u.dcolor[v.Date]})
			pd, pm = v.Date, ""
		}
		if k := modelKey(v); k != pm {
			rows = append(rows, line{head: fmt.Sprintf("  %s / %s  (HW장애 %d)", v.Vendor, v.Model, u.groups[k].fault), fg: cFg})
			pm = k
		}
		if i == u.sel {
			at = len(rows)
		}
		rows = append(rows, line{i: i})
	}
	room := max(0, h-4)
	u.mouse.wheel = area{x, y + u.mouse.dy, w, h}
	margin := 1
	if room >= 4 && !u.mouse.clicked {
		margin = 2
	}
	if at < u.listTop+margin {
		u.listTop = at - margin
	}
	if at >= u.listTop+room {
		u.listTop = at - room + 1
	}
	u.listTop = max(0, min(u.listTop, len(rows)-room))

	end := min(len(rows), u.listTop+room)
	for j, r := range rows[u.listTop:end] {
		yy := y + 3 + j
		if r.head != "" {
			c.put(x+2, yy, cut(r.head, w-4), r.fg, opt{bold: true})
			continue
		}
		v := u.vis[r.i]
		if j == 0 && u.listTop > 0 {
			c.put(x+2, yy, cut(fmt.Sprintf("■ %s  %s / %s  (위에서 이어짐)", v.Date, v.Vendor, v.Model), w-4), u.dcolor[v.Date], opt{bold: true})
			continue
		}
		u.addHit(x+1, yy, w-2, func() { u.clickRow(v.Host) })
		on := r.i == u.sel
		var o opt
		if on {
			o.bg = cSel
			c.fill(x+1, yy, w-2, cSel)
		}
		name, nameFg, dayFg, day := v.Host, cWhite, cFg, DPlus(s.Today, v.Date)
		if v.Memo != "" {
			name = cut(name, hw-3) + " *"
		}
		if v.IsDone() || v.Status == Plan || v.Status == VM {
			nameFg, dayFg = cDim, cDim
		}
		if v.IsDone() {
			day = "-"
		}
		c.put(x+2, yy, "■", u.dcolor[v.Date], o)
		xx := c.put(x+4, yy, pad(name, hw), nameFg, opt{o.bg, on})
		xx = c.put(xx, yy, pad(v.YN, ynW), cFg, o)
		xx = c.put(xx, yy, pad(v.Status.Short(), stateW), statusColor[v.Status], o)
		xx = c.put(xx, yy, pad(day, dayW), dayFg, o)
		if by := u.editedBy(v.Host, x+w-2-xx); by != "" {
			c.put(xx, yy, by, cYellow, opt{o.bg, true})
			continue
		}
		if showJob {
			xx = c.put(xx, yy, pad(v.Job, jw), cDim, o)
		}
		if showBU {
			xx = c.put(xx, yy, pad(v.BU, bw), cDim, o)
		}
		if showHT {
			switch {
			case v.VM:
				c.put(xx, yy, cut(v.HT, x+w-2-xx), cDim, o)
			case v.HTBad():
				c.put(xx, yy, cut(v.HT+"≠"+v.HTReal, x+w-2-xx), cRed, opt{o.bg, true})
			case v.HTReal == "?":
				c.put(xx, yy, cut(v.HT+" ?", x+w-2-xx), cDim, o)
			default:
				c.put(xx, yy, cut(v.HT, x+w-2-xx), cDim, o)
			}
		}
	}
	if more := len(rows) - u.listTop - room; more > 0 {
		c.put(max(x+2, x+w-14), y+h-1, fmt.Sprintf(" 아래 %d줄 ", more), cDim)
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func (u *ui) drawDetail(c *canvas, x, y, w, h int) {
	c.box(x, y, w, h, "선택 서버 상세")
	v, ok := u.cur()
	if !ok {
		c.put(x+2, y+2, "서버가 없습니다", cDim)
		return
	}
	type item struct {
		k, v string
		fg   tcell.Color
	}
	htFg := cFg
	if v.HTBad() {
		htFg = cRed
	}
	reach := "미점검"
	switch {
	case v.VM:
		reach = "점검 제외 (VM)"
	case v.Reach:
		reach = strings.TrimSpace("가능 " + v.SeenAt)
	case v.Checked:
		reach = "불가"
	}
	vmText := "-"
	if v.VM {
		vmText = "O"
	}
	items := []item{
		{"hostname", v.Host, cWhite}, {"서비스일자", v.Date + " " + DPlus(u.snap.Today, v.Date), u.dcolor[v.Date]},
		{"VENDOR/모델", v.Vendor + " / " + v.Model, cFg}, {"job / 사업부", v.Job + " / " + v.BU, cFg},
		{"HT", v.HTText(), htFg}, {"투입(목록)", v.YN, cFg}, {"VM여부", vmText, cFg}, {"상태", v.Status.Full(), statusColor[v.Status]},
		{"접속 확인", reach, cFg},
	}
	switch v.Status {
	case TodayReady:
		items = append(items, item{"전일→금일", "이전 점검 불가 → 오늘 가능", cCyan})
	case Ready:
		items = append(items, item{"전일→금일", "이전부터 접속가능 (미투입)", cYellow})
	}
	items = append(items,
		item{"인시던트명", orDash(v.Inc), cFg},
		item{"이관 일자", orDash(v.IDate), cFg},
		item{"비고(목록)", orDash(v.Note), cFg},
	)
	memo, by := wrap(v.Memo, max(8, w-17)), u.editedBy(v.Host, w-4)
	tailRows := 1
	if by != "" || (v.Memo != "" && len(memo) > 1) {
		tailRows = 2
	}
	for _, k := range []string{"투입(목록)", "VM여부", "job / 사업부", "HT", "VENDOR/모델", "서비스일자", "비고(목록)", "접속 확인", "전일→금일", "이관 일자", "인시던트명"} {
		if len(items)+tailRows <= h-2 {
			break
		}
		items = slices.DeleteFunc(items, func(r item) bool { return r.k == k })
	}
	for i, r := range items {
		if y+1+i >= y+h-1 {
			break
		}
		c.put(x+2, y+1+i, pad(r.k, 13), cDim)
		c.put(x+15, y+1+i, cut(r.v, max(4, w-17)), r.fg, opt{bold: i == 0})
	}
	my := y + 1 + len(items)
	if my < y+h-1 {
		c.put(x+2, my, "메모", cDim)
		if v.Memo == "" {
			c.put(x+15, my, cut("(m 키로 입력)", max(4, w-17)), cDim)
		} else {
			c.put(x+15, my, cut(memo[0], max(4, w-17)), cWhite)
		}
	}
	if tailRows == 2 && my+1 < y+h-1 {
		if by != "" {
			c.put(x+2, my+1, by, cYellow, opt{bold: true})
		} else {
			t := memo[1]
			if len(memo) > 2 {
				t = cut(t, max(4, w-20)) + "..."
			}
			c.put(x+15, my+1, t, cWhite)
		}
	}
	if histY := my + tailRows + 1; histY+1 < y+h-1 {
		c.put(x+2, histY, "이력", cCyan)
		for i, t := range tail(v.Hist, y+h-1-(histY+1)) {
			c.put(x+2, histY+1+i, cut(t, max(4, w-4)), cDim)
		}
	}
}

// drawHistory 의 h 는 상자 높이다. 늘어난/줄어든 줄은 위아래로 나눈다.
func (u *ui) drawHistory(c *canvas, h int) {
	s := u.snap
	c.box(0, 1, c.w, h, "이력")
	e := max(0, c.w-minW)
	hw, iw := 16+e*2/5, 22+e*2/5
	nRec := max(3, 18+(h-40)/2)
	nLog := max(2, h-nRec-7)
	u.histTop = max(0, min(u.histTop, len(s.History)-nRec))
	u.mouse.wheel = area{0, 1, c.w, 3 + nRec} // 제목 두 줄과 이관 기록 줄
	c.put(3, 2, "이관 기록 (목록에서 지워진 서버 포함)", cCyan, opt{bold: true})
	if len(s.History) > nRec {
		c.put(max(42, c.w-32), 2, fmt.Sprintf("%d-%d / %d건 (↑↓ PgUp PgDn)", u.histTop+1, min(len(s.History), u.histTop+nRec), len(s.History)), cDim)
	}
	c.put(3, 3, pad("이관 일자", 12)+pad("hostname", hw)+pad("인시던트명", iw)+pad("서비스일자", 12)+"HT", cDim)
	for i, v := range s.History[u.histTop:min(len(s.History), u.histTop+nRec)] {
		y, htFg := 4+i, cDim
		if v.HTBad() {
			htFg = cRed
		}
		x := c.put(3, y, pad(orDash(v.IDate), 12), cFg)
		x = c.put(x, y, pad(v.Host, hw), cWhite)
		x = c.put(x, y, pad(orDash(v.Inc), iw), cFg)
		x = c.put(x, y, pad(v.Date, 12), u.dcolor[v.Date])
		c.put(x, y, cut(v.HTText(), max(4, c.w-x-2)), htFg)
	}
	y := 5 + nRec
	c.put(3, y, "작업 이력 (최근 것부터)", cCyan, opt{bold: true})
	for i := 0; i < nLog && i < len(s.Log); i++ {
		c.put(3, y+1+i, cut(s.Log[len(s.Log)-1-i], c.w-6), cFg)
	}
}

// banner 는 계속 보여야 하는 알림이다: 파일 오류, 백그라운드 진행 현황.
func (u *ui) banner() (string, tcell.Color) {
	s := u.snap
	if s.StateErr != "" {
		return s.StateErr, cRed
	}
	var out []string
	fg := cYellow
	if n := len(s.ListErrs); n > 0 {
		t := "목록 오류: 이전 목록 유지·점검 중단 · " + s.ListErrs[0]
		if n > 1 {
			t += fmt.Sprintf(" 외 %d건", n-1)
		}
		out, fg = append(out, t), cRed
	}
	if u.job != nil {
		doneN, totalN, cur := u.job.progress()
		if totalN > 0 {
			prog := fmt.Sprintf("%s 중 응답 %d/%d", u.job.name, doneN, totalN)
			if cur != "" {
				prog += " · " + cur
			}
			prog += " (p 진행 보기)"
			out = append(out, prog)
		} else {
			out = append(out, u.job.name+" 중"+u.job.note+" (p 진행 보기)")
		}
		if fg != cRed {
			fg = cCyan
		}
	} else if s.Checking != nil {
		out = append(out, s.Checking.ID+" 점검 중")
	}
	return strings.Join(out, " · "), fg
}

func (u *ui) drawKeys(c *canvas, h int) {
	barBg := cBar
	press := func(k tcell.Key, r rune) func() {
		return func() { u.key(tcell.NewEventKey(k, r, 0)) }
	}
	if u.filterMode {
		barBg = cSel
		c.fill(0, h-1, c.w, barBg)
		x := c.put(1, h-1, "[필터]", cCyan, opt{barBg, true}) + 2
		items := [][3]string{
			{"1", "전체", ""},
			{"2", "HW장애", "fault"},
			{"3", "오늘가능", "today_ok"},
			{"4", "VM", "vm"},
			{"5", "전", "plan"},
			{"6", "완료", "done"},
		}
		for _, it := range items {
			start := x
			fg := cFg
			bold := false
			if u.statusFilter == it[2] {
				fg, bold = cWhite, true
			}
			x = c.put(x, h-1, it[0], cGreen, opt{barBg, true})
			x = c.put(x+1, h-1, it[1], fg, opt{barBg, bold})
			u.addHit(start, h-1, x-start, press(tcell.KeyRune, rune(it[0][0])))
			x += 2
		}
		start := c.w - 9
		end := c.put(max(x, start), h-1, "Esc", cYellow, opt{barBg, true})
		end = c.put(end+1, h-1, "복귀", cWhite, opt{barBg, false})
		u.addHit(max(x, start), h-1, end-max(x, start), press(tcell.KeyEscape, 0))
	} else {
		c.fill(0, h-1, c.w, barBg)
		x := 1
		compact := c.w < 110
		var keys [][2]string
		if compact {
			keys = [][2]string{
				{"↑↓", "선택"}, {"Ent", "다음"}, {"i", "이관"}, {"c", "요청"},
				{"e", "엑셀"}, {"s", "요약"}, {"[", "이전"}, {"]", "다음"},
				{"f", "필터"}, {"/", "검색"}, {"r", "갱신"}, {"p", "진행"},
				{"m", "메모"}, {"q", "종료"},
			}
		} else {
			keys = [][2]string{
				{"↑↓", "선택"}, {"Enter", "다음"}, {"i", "이관"}, {"c", "요청"},
				{"e", "엑셀"}, {"s", "요약"}, {"[", "이전"}, {"]", "다음"},
				{"f", "필터"}, {"/", "검색"}, {"r", "새로고침"}, {"p", "진행"},
				{"m", "메모"}, {"q", "종료"},
			}
		}
		for _, k := range keys {
			start := x
			keyFg := cGreen
			if k[0] == "p" && u.job != nil {
				keyFg = cCyan
			}
			x = c.put(x, h-1, k[0], keyFg, opt{barBg, true})
			gap := 1
			if compact {
				gap = 0
			}
			x = c.put(x+gap, h-1, k[1], cDim, opt{bg: barBg})
			switch k[0] {
			case "↑↓":
				u.addHit(start, h-1, runeWidth('↑'), press(tcell.KeyUp, 0))
				u.addHit(start+runeWidth('↑'), h-1, runeWidth('↓'), press(tcell.KeyDown, 0))
			case "Enter", "Ent":
				u.addHit(start, h-1, x-start, press(tcell.KeyEnter, 0))
			default:
				u.addHit(start, h-1, x-start, press(tcell.KeyRune, rune(k[0][0])))
			}
			x++
		}
	}
	bannerText, fg := u.banner()
	bannerEnd := 0
	if bannerText != "" {
		b := " " + cut(bannerText, c.w-6) + " "
		bannerEnd = c.put(2, h-2, b, cBg, opt{fg, true})
		if u.job != nil {
			u.addHit(2, h-2, bannerEnd-2, func() { u.openProgress() })
		}
	}
	if u.msg != "" {
		avail := c.w - 4
		if bannerEnd > 0 {
			avail = c.w - bannerEnd - 4
		}
		if avail >= 10 {
			m := cut(u.msg, avail-2)
			c.put(max(1, c.w-width(m)-3), h-2, " "+m+" ", cBg, opt{bg: cYellow})
		}
	}
}
