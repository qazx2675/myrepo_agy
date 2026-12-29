package main

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// 날짜·시각은 서버 시간대와 관계없이 한국 시간으로 쓴다.
var kst = time.FixedZone("KST", 9*60*60)

type Status string

const (
	Down       Status = "down"
	TodayReady Status = "todayready"
	Ready      Status = "ready"
	Plan       Status = "plan"
	PlanOK     Status = "planok"
	VM         Status = "vm"
	Done       Status = "done"
)

// Statuses 는 '상태별 대수' 표의 순서다.
var Statuses = []Status{Down, TodayReady, Ready, Plan, PlanOK, VM, Done}

var statusShort = map[Status]string{
	Down:       "X HW장애(불가)",
	TodayReady: "* HW장애(오늘가능)",
	Ready:      "! HW장애(가능)",
	Plan:       "- 전 접속불가",
	PlanOK:     "+ 전 접속가능",
	VM:         "- VM(제외)",
	Done:       "v 완료",
}
var statusFull = map[Status]string{
	Down:       "HW장애(불가)",
	TodayReady: "HW장애(오늘가능)",
	Ready:      "HW장애(가능)",
	Plan:       "전 접속불가",
	PlanOK:     "전 접속가능",
	VM:         "VM(점검제외)",
	Done:       "완료",
}
var statusRank = map[Status]float64{
	Down:       0,
	TodayReady: 1,
	Ready:      2,
	Plan:       3,
	PlanOK:     3.5,
	VM:         3.8,
	Done:       5,
}

func (s Status) Short() string { return statusShort[s] }
func (s Status) Full() string  { return statusFull[s] }

// HostData 는 도구가 state.json 에 쌓는 값이다.
type HostData struct {
	Inc         string   `json:"inc,omitempty"`
	IDate       string   `json:"idate,omitempty"` // 이관 일자
	Memo        string   `json:"memo,omitempty"`
	SeenAt      string   `json:"seenAt,omitempty"` // MM-DD HH:MM
	Reach       bool     `json:"reach,omitempty"`
	Checked     bool     `json:"checked,omitempty"`     // 1회 이상 접속 점검을 수행했는지
	LastDay     string   `json:"lastDay,omitempty"`     // 마지막 점검 날짜 (YYYY-MM-DD)
	PrevDay     string   `json:"prevDay,omitempty"`     // 이전 점검 날짜 (YYYY-MM-DD)
	PrevReach   bool     `json:"prevReach,omitempty"`   // 이전 점검 날짜의 접속 가능 여부
	RecoveredOn string   `json:"recoveredOn,omitempty"` // 접속불가 -> 가능으로 바뀐 날짜 (YYYY-MM-DD)
	HTReal      string   `json:"htReal,omitempty"`      // "" 미조사, ON, OFF, ? 확인 불가
	Hist        []string `json:"hist,omitempty"`
}

// Host 는 화면에 보이는 서버 한 대다 (목록 + 기록).
type Host struct {
	Row
	HostData
	Status Status
}

// days 는 today 에서 date 를 뺀 일수다.
func days(today, date string) int {
	a, _ := time.Parse("2006-01-02", today)
	b, _ := time.Parse("2006-01-02", date)
	return int(a.Sub(b) / (24 * time.Hour))
}

// DPlus 는 D+3, D-2, D-Day 표기다.
func DPlus(today, date string) string {
	switch n := days(today, date); {
	case n > 0:
		return fmt.Sprintf("D+%d", n)
	case n < 0:
		return fmt.Sprintf("D%d", n)
	}
	return "D-Day"
}

// 완료 = 투입 Y 또는 이관 기록 있음 (VM 제외).
func (h Host) IsDone() bool { return h.Status == Done }

// HW장애 = 투입여부 N·미이관 상태에서 서비스일자가 D+1 이상.
func (h Host) Fault() bool {
	return h.Status == Down || h.Status == TodayReady || h.Status == Ready
}

func statusOf(r Row, d HostData, today string) Status {
	switch {
	case r.YN == "Y" || d.IDate != "":
		if r.VM {
			return VM
		}
		return Done
	case days(today, r.Date) < 1:
		if d.Reach {
			return PlanOK
		}
		return Plan
	case d.Reach:
		if d.RecoveredOn == today || (d.LastDay == today && d.PrevDay != "" && d.PrevDay != today && !d.PrevReach) {
			return TodayReady
		}
		return Ready
	}
	return Down
}

func (h Host) HTBad() bool {
	return !h.VM && (h.HTReal == "ON" || h.HTReal == "OFF") && h.HTReal != h.HT
}

func (h Host) HTText() string {
	switch {
	case h.VM:
		return h.HT + " (점검 제외)"
	case h.HTReal == "":
		return h.HT + " (미조사)"
	case h.HTReal == "?":
		return h.HT + " · 확인 불가"
	case h.HTBad():
		return "목록 " + h.HT + " ≠ 실제 " + h.HTReal
	}
	return h.HT + " · 일치"
}

// target 은 기본 점검 대상인지다. VM 과 투입 완료(Y·이관 기록) 서버는 점검하지 않는다.
func (h Host) target(today string) bool { return !h.VM && h.YN != "Y" && h.IDate == "" }

var statusFilters = []string{"", "fault", "today_ok", "vm", "plan", "done"}

// StatusFilterLabel 은 상태 필터 표시 이름이다.
func StatusFilterLabel(f string) string {
	switch f {
	case "fault":
		return "HW장애"
	case "today_ok":
		return "오늘가능"
	case "vm":
		return "VM"
	case "plan":
		return "서비스 전"
	case "done":
		return "완료"
	}
	return "전체"
}

// FilterHosts 는 상태 필터와 검색어로 서버 목록을 거른다.
func FilterHosts(hosts []Host, statusFilter, search string) []Host {
	return FilterHostsEx(hosts, "", "", statusFilter, search)
}

// FilterHostsEx 는 이관일, 정확 상태(상태별 대수 클릭), 분류 필터, 검색어로 서버 목록을 거른다.
func FilterHostsEx(hosts []Host, handoverDate string, exactStatus Status, statusFilter, search string) []Host {
	q := strings.ToLower(strings.TrimSpace(search))
	if handoverDate == "" && exactStatus == "" && statusFilter == "" && q == "" {
		return hosts
	}
	var out []Host
	for _, h := range hosts {
		if handoverDate != "" && h.IDate != handoverDate {
			continue
		}
		if exactStatus != "" && h.Status != exactStatus {
			continue
		}
		switch statusFilter {
		case "fault":
			if !h.Fault() {
				continue
			}
		case "today_ok":
			if h.Status != TodayReady {
				continue
			}
		case "vm":
			if h.Status != VM {
				continue
			}
		case "plan":
			if h.Status != Plan && h.Status != PlanOK {
				continue
			}
		case "done":
			if !h.IsDone() {
				continue
			}
		}
		if q != "" {
			hay := strings.ToLower(strings.Join([]string{h.Host, h.Model, h.Vendor, h.Job, h.BU, h.Note, h.Date, h.Inc, h.Memo}, "\n"))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, h)
	}
	return out
}

// Snapshot 은 한 시점의 화면 자료다. 만든 뒤에는 바뀌지 않는다.
type Snapshot struct {
	Today     string
	Hosts     []Host // 목록 순서 (일자, 벤더, 모델, hostname)
	History   []Host // 이관 기록이 있는 서버. 목록에서 지워진 서버 포함, 최근 이관 순
	Log       []string
	LastCheck *LastCheck
	Daily     map[string]map[string]int // 날짜 -> 서비스일자 -> HW장애 대수
	ListErrs  []string                  // 있으면 이전 목록을 쓰는 중이다
	StateErr  string                    // state.json 오류
	Missed    []string                  // 점검 기록이 없는 예정 시각 (MM-DD HH:MM)
	Checking  *Holder                   // 점검 중인 사용자
	Editing   map[string]Holder         // hostname -> 수정 중인 사용자
}

func (s *Snapshot) Count(st Status) int {
	n := 0
	for _, h := range s.Hosts {
		if h.Status == st {
			n++
		}
	}
	return n
}

func (s *Snapshot) Faults() int     { return s.count(Host.Fault) }
func (s *Snapshot) HTMismatch() int { return s.count(Host.HTBad) }
func (s *Snapshot) Targets() []Host { return s.filter(func(h Host) bool { return h.target(s.Today) }) }
func (s *Snapshot) FaultTargets() []Host {
	return s.filter(func(h Host) bool { return h.target(s.Today) && days(s.Today, h.Date) >= 1 })
}

func (s *Snapshot) count(f func(Host) bool) int { return len(s.filter(f)) }

func (s *Snapshot) filter(f func(Host) bool) []Host {
	var out []Host
	for _, h := range s.Hosts {
		if f(h) {
			out = append(out, h)
		}
	}
	return out
}

func (s *Snapshot) Host(name string) (Host, bool) {
	for _, h := range s.Hosts {
		if h.Host == name {
			return h, true
		}
	}
	return Host{}, false
}

// Visible 은 서버 목록의 표시 순서다. 일자→벤더→모델 묶음 안에서 HW장애를 위로, 완료를 아래로.
func (s *Snapshot) Visible(date string) []Host {
	v := s.filter(func(h Host) bool { return date == "" || h.Date == date })
	sort.SliceStable(v, func(i, j int) bool {
		a, b := v[i], v[j]
		if c := cmpKeys(a.Date, b.Date, a.Vendor, b.Vendor, a.Model, b.Model); c != 0 {
			return c < 0
		}
		if statusRank[a.Status] != statusRank[b.Status] {
			return statusRank[a.Status] < statusRank[b.Status]
		}
		return cmpText(a.Host, b.Host) < 0
	})
	return v
}

// Dates 는 서비스일자를 오름차순으로 돌려준다 (이전/다음 일자, 일자 색 순서).
func (s *Snapshot) Dates() []string {
	seen := map[string]bool{}
	var out []string
	for _, h := range s.Hosts {
		if !seen[h.Date] {
			seen[h.Date] = true
			out = append(out, h.Date)
		}
	}
	sort.Strings(out)
	return out
}

// DateStat 은 '서비스 일자별 진행' 한 줄이다. Rank 0 HW장애 있음, 1 예정/VM 있음, 2 모두 완료.
type DateStat struct {
	Date                         string
	Total, Done, Fault, VM, Rank int
}

// DateStats 는 HW장애 일자 → 서비스 전 → 모두 완료 순서다.
func (s *Snapshot) DateStats() []DateStat {
	var out []DateStat
	for _, d := range s.Dates() {
		st := DateStat{Date: d, Rank: 2}
		for _, h := range s.Hosts {
			if h.Date != d {
				continue
			}
			st.Total++
			if h.IsDone() {
				st.Done++
			}
			if h.Fault() {
				st.Fault++
			}
			if h.Status == VM {
				st.VM++
			}
		}
		if st.Fault > 0 {
			st.Rank = 0
		} else if st.Done < st.Total {
			st.Rank = 1
		}
		out = append(out, st)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Rank < out[j].Rank })
	return out
}

// DayCount 는 추이 그래프의 하루다. Recorded 가 false 면 빈 막대다.
type DayCount struct {
	Day      string
	Recorded bool
	ByDate   map[string]int
}

// Trend 는 오늘까지 14일이다.
func (s *Snapshot) Trend() []DayCount {
	t, _ := time.Parse("2006-01-02", s.Today)
	out := make([]DayCount, 14)
	for i := range out {
		day := t.AddDate(0, 0, i-13).Format("2006-01-02")
		m, ok := s.Daily[day]
		out[i] = DayCount{day, ok, m}
	}
	return out
}
