package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// templates/confirm.txt, templates/ask.txt 가 있으면 그 내용을 쓴다. {count} {today} {list} 를 바꿔 넣는다.
const (
	confirmTemplate = "아래서버 {count}대는 현재 접속가능한 것으로 확인됩니다. 해당장비들 서비스 가능여부 확인부탁드립니다.\n\n{list}"
	askTemplate     = "안녕하세요. CF 담당자 님\n해당장비들 서비스일자에 hw 장애로인해 이관되지못한 장비들로 서비스 가동요청드립니다.\n서비스투입일 : {today}\nhostname|job종류|사업부\n{list}"
)

func (e *Engine) render(name, def string, list []string) (string, error) {
	t := def
	b, err := os.ReadFile(filepath.Join(e.Cfg.Dir, "templates", name))
	switch {
	case err == nil:
		t = strings.TrimRight(strings.ReplaceAll(strings.TrimPrefix(string(b), "\ufeff"), "\r\n", "\n"), "\n")
	case !errors.Is(err, os.ErrNotExist):
		return "", err
	}
	return strings.NewReplacer("{count}", fmt.Sprint(len(list)), "{today}", e.today(), "{list}", strings.Join(list, "\n")).Replace(t), nil
}

var ErrNoReady = errors.New("HW장애(가능/오늘가능) 서버가 없습니다")

// ConfirmRequest 는 '확인 요청 문구'(c 키)다. 점검 중이면 *BusyError.
func (e *Engine) ConfirmRequest() (string, error) {
	l, err := e.LockCheck()
	if err != nil {
		return "", err
	}
	defer l.Release()
	var list []string
	for _, h := range e.read().Hosts {
		if h.Status == TodayReady || h.Status == Ready {
			list = append(list, fmt.Sprintf("- %s / %s %s, %s (%s, HT %s) / 서비스일자 %s / 접속 확인 %s", h.Host, h.Vendor, h.Model, h.BU, h.Job, h.HT, h.Date, h.SeenAt))
		}
	}
	if len(list) == 0 {
		return "", ErrNoReady
	}
	return e.render("confirm.txt", confirmTemplate, list)
}

// EDM 은 EDM 문서 끝의 3개 셀이다: 서비스 투입 여부, 인시던트명, 이관 일자.
func EDM(h Host) []string {
	return []string{"Y", h.Inc, h.IDate}
}

func ExcelText(list []Host) string {
	var out []string
	for _, h := range list {
		out = append(out, strings.Join(EDM(h), "\t"))
	}
	return strings.Join(out, "\n")
}

// ExcelChoice 는 e 키의 선택지다. one 은 선택 서버(완료일 때), today 는 오늘 기록.
// 둘 다 있고 서로 다르면 화면에서 물어본다.
func (s *Snapshot) ExcelChoice(selected string) (one *Host, today []Host) {
	if h, ok := s.Host(selected); ok && h.IsDone() {
		one = &h
	}
	return one, s.filter(func(h Host) bool { return h.IDate == s.Today })
}

// Summary 는 메신저에 붙일 현황 글이다(s 키). 서버 이름은 넣지 않는다.
func (s *Snapshot) Summary(now time.Time) string {
	out := []string{
		"서버 이관 현황 (" + now.In(kst).Format("2006-01-02 15:04") + ")",
		fmt.Sprintf("전체 %d대 · HW장애 %d대 · 서비스 전 %d대", len(s.Hosts), s.Faults(), s.Count(Plan)+s.Count(PlanOK)),
		"",
		"[상태별]",
	}
	for _, st := range Statuses {
		out = append(out, fmt.Sprintf("%s %d대", st.Full(), s.Count(st)))
	}
	out = append(out, fmt.Sprintf("HT 불일치 %d대", s.HTMismatch()), "", "[서비스 일자별 완료/전체]")
	for _, d := range s.DateStats() {
		tail := "완료"
		switch d.Rank {
		case 0:
			tail = fmt.Sprintf("장애 %d", d.Fault)
		case 1:
			if rem := d.Total - d.Done; rem == d.VM {
				tail = fmt.Sprintf("VM %d", d.VM)
			} else {
				tail = fmt.Sprintf("예정 %d", rem)
			}
		}
		out = append(out, fmt.Sprintf("%s %s %d/%d %s", d.Date, DPlus(s.Today, d.Date), d.Done, d.Total, tail))
	}
	last := "점검 기록 없음"
	if l := s.LastCheck; l != nil {
		if l.FaultOnly {
			last = fmt.Sprintf("마지막 점검 %s (HW장애 접속 %d/%d)", l.At, l.OK, l.Target)
		} else {
			last = fmt.Sprintf("마지막 점검 %s (접속 %d/%d)", l.At, l.OK, l.Target)
		}
	}
	return strings.Join(append(out, "", last), "\n")
}

// SaveOut 은 복사용 글을 out/ 에 저장하고 경로를 돌려준다. kind 예: confirm, ask, excel.
func (e *Engine) SaveOut(kind, text string) (string, error) {
	dir := filepath.Join(e.Cfg.Dir, "out")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	base := e.now().In(kst).Format("20060102-150405") + "-" + kind
	for i := 1; ; i++ {
		name := base + ".txt"
		if i > 1 {
			name = fmt.Sprintf("%s-%d.txt", base, i)
		}
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.WriteString(text + "\n")
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return f.Name(), err
	}
}

// WeeklyRange 는 주간 메일 공유 기간(YYYY-MM-DD, 양끝 포함)이다.
// offset=0: 월요일 실행 시 지난주 월~오늘(월), 화~일 실행 시 이번 주 월~오늘.
// offset!=0: 기준 주 월요일에서 7*offset 일 이동한 월~일 7일.
func WeeklyRange(now time.Time, weekOffset int) (from, to string) {
	t := now.In(kst)
	wd := int(t.Weekday()) // 일=0, 월=1, ..., 토=6
	daysSinceMon := (wd + 6) % 7
	thisMon := time.Date(t.Year(), t.Month(), t.Day()-daysSinceMon, 0, 0, 0, 0, kst)
	today := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, kst)
	if weekOffset == 0 {
		if wd == int(time.Monday) {
			return thisMon.AddDate(0, 0, -7).Format("2006-01-02"), today.Format("2006-01-02")
		}
		return thisMon.Format("2006-01-02"), today.Format("2006-01-02")
	}
	anchor := thisMon
	if wd == int(time.Monday) {
		anchor = thisMon.AddDate(0, 0, -7)
	}
	start := anchor.AddDate(0, 0, 7*weekOffset)
	end := start.AddDate(0, 0, 6)
	return start.Format("2006-01-02"), end.Format("2006-01-02")
}

// WeeklyMail 은 기간(from~to, IDate 기준, 목록 삭제 서버 포함) 내 이관 완료 서버를
// HPC / VM 섹션별 탭 구분 표로 만든다. 0대인 섹션은 생략한다.
func (s *Snapshot) WeeklyMail(from, to string) (text string, hpcCount, vmCount int) {
	var hpc, vm []Host
	for _, h := range s.History {
		if h.IDate == "" || h.IDate < from || h.IDate > to {
			continue
		}
		if h.VM {
			vm = append(vm, h)
		} else {
			hpc = append(hpc, h)
		}
	}
	if len(hpc) == 0 && len(vm) == 0 {
		return "", 0, 0
	}
	sortHosts := func(list []Host) {
		sort.Slice(list, func(i, j int) bool {
			return cmpKeys(list[i].Date, list[j].Date, list[i].Host, list[j].Host) < 0
		})
	}
	sortHosts(hpc)
	sortHosts(vm)

	names := make([]string, 0, len(hpc)+len(vm))
	for _, h := range hpc {
		names = append(names, h.Host)
	}
	for _, h := range vm {
		names = append(names, h.Host)
	}
	const hdr = "서비스일자\tjob종류\t서비스사업부\t투입상태\t투입요청인시던트\t투입요청일자"
	out := []string{strings.Join(names, ", ") + " 장애처리 완료되어 job 투입 내역 전달드립니다."}
	addSection := func(title string, list []Host) {
		if len(list) == 0 {
			return
		}
		out = append(out, "", title, hdr)
		for _, h := range list {
			out = append(out, strings.Join([]string{h.Date, h.Job, h.BU, "투입완료", h.Inc, h.IDate}, "\t"))
		}
	}
	addSection("* HPC", hpc)
	addSection("* VM", vm)
	return strings.Join(out, "\n"), len(hpc), len(vm)
}
