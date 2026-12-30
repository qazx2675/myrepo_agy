package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	marker        = "__SH_OK__"
	remoteCmd     = `echo __SH_OK__; env LC_ALL=C LANG=C lscpu | grep "^Thread(s) per core"`
	remoteCmdESXi = `echo __SH_OK__; esxcli hardware cpu global get`
	threadKey     = "Thread(s) per core:"
	threadKeyKor  = "코어당 스레드:"
	esxiHTKey     = "hyperthreading active:"
)

var errGosshExec = errors.New("gossh 실행 불가")

// probe 는 gossh 한 번의 결과다.
type probe struct {
	ok      map[string]string // 접속된 host -> HT "ON" | "OFF" | "?"
	partial bool              // 시간 제한 등으로 끊겨서, 결과 없는 서버는 모른다
	why     string            // partial 인 이유
	warn    string            // 점검은 했지만 알려야 할 것
}

// jumpSink 는 gossh 표준 오류에서 점프 서버 자체의 실패 안내와 첫 오류 줄을 찾는다.
// 줄마다 maxErrLine 바이트까지만 가지고 있는다.
type jumpSink struct {
	buf      []byte
	why      string
	firstErr string
}

const (
	maxErrLine = 512
	jumpTag    = "[점프] "
)

func (s *jumpSink) Write(p []byte) (int, error) {
	for _, c := range p {
		if c == '\n' {
			s.line()
		} else if len(s.buf) < maxErrLine {
			s.buf = append(s.buf, c)
		}
	}
	return len(p), nil
}

func (s *jumpSink) line() {
	// 색 코드가 앞뒤에 붙을 수 있다. "[점프] 점프 서버 접속 실패: ..." 와 "[점프] 점프 서버가 TCP 포워딩을 ..." 이 실패 안내다
	l := strings.TrimSpace(ansiRe.ReplaceAllString(strings.ToValidUTF8(string(s.buf), ""), ""))
	s.buf = s.buf[:0]
	if l != "" && s.firstErr == "" {
		s.firstErr = l
	}
	if t, ok := strings.CutPrefix(l, jumpTag); ok && s.why == "" && strings.HasPrefix(t, "점프 서버") {
		s.why = t
	}
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// lineSink 는 gossh 표준 출력을 줄 단위로 읽어, 끊겨도 그 전 결과가 남게 한다.
type lineSink struct {
	buf     []byte
	want    map[string]bool
	marked  map[string]bool
	threads map[string]int
	esxiHT  map[string]string
	onMark  func(host string)
}

func (s *lineSink) Write(p []byte) (int, error) {
	s.buf = append(s.buf, p...)
	for {
		i := strings.IndexByte(string(s.buf), '\n')
		if i < 0 {
			return len(p), nil
		}
		s.line(string(s.buf[:i]))
		s.buf = s.buf[i+1:]
	}
}

func (s *lineSink) line(l string) {
	l = ansiRe.ReplaceAllString(strings.TrimRight(l, "\r"), "")
	host, text, ok := strings.Cut(l, ": ")
	if !ok || !s.want[host] {
		return
	}
	text = strings.TrimSpace(text)
	if text == marker {
		if !s.marked[host] {
			s.marked[host] = true
			if s.onMark != nil {
				s.onMark(host)
			}
		}
		return
	}
	for _, key := range []string{threadKey, threadKeyKor} {
		if v, ok := strings.CutPrefix(text, key); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				s.threads[host] = n
			}
			return
		}
	}
	lower := strings.ToLower(text)
	if strings.HasPrefix(lower, esxiHTKey) {
		val := strings.TrimSpace(lower[len(esxiHTKey):])
		if s.esxiHT == nil {
			s.esxiHT = map[string]string{}
		}
		switch val {
		case "true":
			s.esxiHT[host] = "ON"
		case "false":
			s.esxiHT[host] = "OFF"
		}
	}
}

// gossh 는 hosts 를 한 번에 조사한다. 오류면 어떤 상태도 바꾸면 안 된다.
func (e *Engine) gossh(ctx context.Context, hosts []string) (probe, error) {
	return e.gosshWithProgress(ctx, hosts, nil)
}

func (e *Engine) gosshWithProgress(ctx context.Context, hosts []string, onProgress func(done, total int, host string)) (probe, error) {
	return e.gosshCmdWithProgress(ctx, hosts, remoteCmd, onProgress)
}

// gosshCmdWithProgress 는 1단계 직접 접속 후, JUMP 설정이 있으면 미응답 서버만 2단계 gossh -J 로 재시도한다.
func (e *Engine) gosshCmdWithProgress(ctx context.Context, hosts []string, cmdStr string, onProgress func(done, total int, host string)) (probe, error) {
	// 점검 잠금을 가진 상태라서 남아 있는 run-* 는 죽은 실행의 것이다
	old, _ := filepath.Glob(filepath.Join(e.Cfg.tmpDir(), "run-*"))
	for _, d := range old {
		os.RemoveAll(d)
	}
	warn := ""
	jump, _, err := e.Cfg.sharedJump()
	if err != nil {
		warn = confName + " 에 점프 서버를 저장하지 못했습니다: " + err.Error()
	}
	run, cancel := context.WithTimeout(ctx, e.Cfg.CheckTimeout)
	defer cancel()

	done, total := 0, len(hosts)
	onMark := func(host string) {
		done++
		if onProgress != nil {
			onProgress(done, total, host)
		}
	}

	p1, err1 := e.gosshOnce(run, ctx, hosts, "", cmdStr, onMark)
	if ctx.Err() != nil {
		return probe{}, errors.New("점검을 중단했습니다")
	}
	if jump == "" {
		p1.warn = warn
		return p1, err1
	}
	if err1 != nil && errors.Is(err1, errGosshExec) {
		return probe{}, err1
	}

	var miss []string
	for _, h := range hosts {
		if _, ok := p1.ok[h]; !ok {
			miss = append(miss, h)
		}
	}
	if len(miss) == 0 {
		p1.partial, p1.why, p1.warn = false, "", warn
		return p1, nil
	}
	if run.Err() != nil {
		if p1.ok == nil {
			p1.ok = map[string]string{}
		}
		p1.partial, p1.why, p1.warn = true, "시간 제한으로 중단", warn
		return p1, nil
	}

	p2, err2 := e.gosshOnce(run, ctx, miss, jump, cmdStr, onMark)
	if ctx.Err() != nil {
		return probe{}, errors.New("점검을 중단했습니다")
	}
	if p1.ok == nil {
		p1.ok = map[string]string{}
	}
	for h, ht := range p2.ok {
		p1.ok[h] = ht
	}
	p1.warn = warn
	if err2 != nil {
		if len(p1.ok) == 0 {
			return probe{}, err2
		}
		p1.partial, p1.why = true, err2.Error()
		return p1, nil
	}
	p1.partial, p1.why = p2.partial, p2.why
	return p1, nil
}

func (e *Engine) gosshOnce(run, parent context.Context, hosts []string, jump, cmdStr string, onMark func(host string)) (probe, error) {
	dir, err := os.MkdirTemp(e.Cfg.tmpDir(), "run-*")
	if err != nil {
		return probe{}, err
	}
	defer os.RemoveAll(dir)
	list := filepath.Join(dir, "hosts")
	if err := os.WriteFile(list, []byte(strings.Join(hosts, "\n")+"\n"), 0o644); err != nil {
		return probe{}, err
	}
	args := []string{"-w", list, "-t", "10"}
	if jump != "" {
		args = append(args, "-J", jump)
	}
	if e.Cfg.User != "" {
		args = append(args, "-u", e.Cfg.User)
	}
	args = append(args, cmdStr)

	sink := &lineSink{
		want:    map[string]bool{},
		marked:  map[string]bool{},
		threads: map[string]int{},
		esxiHT:  map[string]string{},
		onMark:  onMark,
	}
	for _, h := range hosts {
		sink.want[h] = true
	}
	cmd := exec.CommandContext(run, e.Cfg.Gossh, args...)
	cmd.Dir = dir // gossh 가 여기에 *_res_off 를 쓴다
	cmd.Stdout = sink
	esink := &jumpSink{}
	cmd.Stderr = esink
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return probe{}, fmt.Errorf("%w: gossh 를 실행할 수 없습니다: %v", errGosshExec, err)
	}
	werr := cmd.Wait()
	if len(sink.buf) > 0 {
		sink.line(string(sink.buf))
	}
	esink.line()
	if parent.Err() != nil {
		return probe{}, errors.New("점검을 중단했습니다")
	}

	p := probe{ok: map[string]string{}}
	for h := range sink.marked {
		p.ok[h] = "?"
		if ht, ok := sink.esxiHT[h]; ok {
			p.ok[h] = ht
		} else if n, ok := sink.threads[h]; ok {
			p.ok[h] = "OFF"
			if n > 1 {
				p.ok[h] = "ON"
			}
		}
	}
	var exit *exec.ExitError
	switch {
	case run.Err() != nil:
		p.partial, p.why = true, "시간 제한으로 중단"
	case esink.why != "":
		p.partial, p.why = true, esink.why
	case errors.As(werr, &exit) && !exit.Exited(): // 신호로 죽음
		p.partial, p.why = true, "gossh 가 강제로 종료됨"
	case werr != nil && !errors.Is(werr, exec.ErrWaitDelay) && len(p.ok) == 0:
		if esink.firstErr != "" {
			return probe{}, fmt.Errorf("gossh 가 실패했습니다: %v (%s)", werr, esink.firstErr)
		}
		return probe{}, fmt.Errorf("gossh 가 실패했습니다: %v", werr)
	}
	return p, nil
}

// CheckReport 는 '점검 결과 · 이전 점검과 달라진 것' 이다.
type CheckReport struct {
	Target, OK, Same int
	FaultOnly        bool
	On, Off          []string // "host  (일자, 서비스 전|HW장애)"
	Unknown          int      // 확인하지 못한 서버 (상태 유지)
	Why              string   // 확인하지 못한 이유: 시간 제한, 점프 서버 접속 실패 ...
	Warn             []string // 점검 결과와 별개로 실패한 것 (check.log 기록 등)
	Err              error    // 있으면 상태를 바꾸지 않았다
}

// listFormat 은 목록 오류 안내에 붙이는 servers.txt 양식이다.
const listFormat = "서비스일자, 모델, 벤더, hostname, 업무, 사업부, HT(ON|OFF), 투입여부(Y|N), 비고(생략 가능), VM여부(O|X, 생략 가능)"

// listError 는 목록 파일에 오류가 있어 점검을 중단한 것이다. 이전 목록은 점검하지 않는다.
type listError []string

// Error 는 check.log 에 남는 한 줄이다.
func (l listError) Error() string {
	s := "servers.txt 오류로 점검 중단: " + l[0]
	if len(l) > 1 {
		s += fmt.Sprintf(" 외 %d건", len(l)-1)
	}
	return s + " / 양식에 맞게 고치세요: " + listFormat
}

// text 는 화면과 check 명령에 보이는 안내다.
func (l listError) text() string {
	out := []string{"점검 중단: servers.txt 에 오류가 있습니다. 아무 서버에도 접속하지 않았고 상태는 바꾸지 않았습니다."}
	for _, e := range l {
		out = append(out, "  "+e)
	}
	return strings.Join(append(out, "",
		"아래 양식에 맞게 고친 뒤 다시 점검하세요.",
		"  "+listFormat,
		"  구분은 탭 또는 쉼표, 저장은 UTF-8",
		"  예) 2026-12-01,R650,DELL,example-web01,웹,A사업부,OFF,N,,O"), "\n")
}

func (r CheckReport) Text() string {
	var bad listError
	if errors.As(r.Err, &bad) {
		return strings.Join(append([]string{bad.text()}, r.Warn...), "\n")
	}
	if r.Err != nil {
		return strings.Join(append([]string{"점검 실패: " + r.Err.Error() + " (상태는 바꾸지 않았습니다)"}, r.Warn...), "\n")
	}
	scope := "미투입·비VM"
	if r.FaultOnly {
		scope = "HW장애"
	}
	out := []string{fmt.Sprintf("대상 %d대 (%s) · 접속 %d대", r.Target, scope, r.OK)}
	if r.Why != "" {
		out = append(out, r.Why, fmt.Sprintf("결과가 없는 %d대는 확인하지 못해 이전 상태를 유지합니다", r.Unknown))
	}
	out = append(out, r.Warn...)
	out = append(out, fmt.Sprintf("새로 접속됨 %d대", len(r.On)))
	for _, x := range r.On {
		out = append(out, "  "+x)
	}
	out = append(out, fmt.Sprintf("접속 끊김 %d대", len(r.Off)))
	for _, x := range r.Off {
		out = append(out, "  "+x)
	}
	return strings.Join(append(out, fmt.Sprintf("변화 없음 %d대", r.Same)), "\n")
}

// RunCheck 는 점검 대상 전체(미투입·비VM)를 한 번 점검하고 l 을 푼다.
func (e *Engine) RunCheck(ctx context.Context, l *CheckLock, kind string) CheckReport {
	return e.RunCheckMode(ctx, l, kind, false, nil)
}

// RunCheckMode 는 점검 대상을 고르고(faultOnly 면 HW장애만) 진행 콜백을 호출하며 점검한다. l 을 푼다.
func (e *Engine) RunCheckMode(ctx context.Context, l *CheckLock, kind string, faultOnly bool, onProgress func(done, total int, host string)) (rep CheckReport) {
	defer l.Release()
	start := e.now()
	logKind := kind
	if faultOnly {
		logKind = kind + "(HW장애)"
	}
	defer func() {
		status := fmt.Sprintf("완료 대상 %d 접속 %d", rep.Target, rep.OK)
		if rep.Why != "" {
			status = fmt.Sprintf("일부 미확인 대상 %d 접속 %d 미확인 %d (%s)", rep.Target, rep.OK, rep.Unknown, rep.Why)
		}
		if rep.Err != nil {
			status = "실패 " + rep.Err.Error()
		}
		if err := e.appendLog(start, logKind+" "+status); err != nil {
			rep.Warn = append(rep.Warn, "check.log 에 기록하지 못했습니다: "+err.Error())
		}
	}()

	s := e.read()
	if s.StateErr != "" {
		rep.Err = errors.New(s.StateErr)
		return rep
	}
	if len(s.ListErrs) > 0 {
		rep.Err = listError(s.ListErrs)
		return rep
	}
	if len(s.Hosts) == 0 {
		rep.Err = errors.New("목록에 서버가 없습니다")
		return rep
	}
	targets := s.Targets()
	if faultOnly {
		targets = s.FaultTargets()
	}
	var names []string
	for _, h := range targets {
		names = append(names, h.Host)
	}
	p := probe{ok: map[string]string{}}
	if len(names) > 0 {
		var err error
		if p, err = e.gosshWithProgress(ctx, names, onProgress); err != nil {
			rep.Err = err
			return rep
		}
	}

	// 점검하는 동안 사용자가 바꾼 값은 건드리지 않도록, 새로 읽은 상태에 접속 결과만 적용한다
	err := e.apply(func(st *State) error {
		rep = CheckReport{FaultOnly: faultOnly, Why: p.why}
		if p.warn != "" {
			rep.Warn = []string{p.warn}
		}
		today, at := e.today(), e.stamp()
		for _, name := range names {
			rec, ok := inList(st, name)
			if !ok || rec.Info.VM || rec.Info.YN == "Y" || rec.IDate != "" {
				continue
			}
			if faultOnly && days(today, rec.Info.Date) < 1 {
				continue
			}
			rep.Target++
			ht, up := p.ok[name]
			wasChecked, was := rec.Checked, rec.Reach
			if up || !p.partial {
				if rec.LastDay != "" && rec.LastDay != today {
					rec.PrevDay, rec.PrevReach = rec.LastDay, rec.Reach
				}
				rec.LastDay = today
			}
			switch {
			case up:
				rec.Reach, rec.Checked, rec.SeenAt = true, true, at
				if ht != "?" || rec.HTReal == "" { // Thread 줄이 없으면 알고 있던 HT 를 유지한다
					rec.HTReal = ht
				}
				if (rec.PrevDay != "" && rec.PrevDay != today && !rec.PrevReach) || (wasChecked && !was) {
					rec.RecoveredOn = today
				}
			case p.partial:
				rep.Unknown++
			default:
				rec.Reach, rec.Checked = false, true
				if rec.RecoveredOn == today {
					rec.RecoveredOn = ""
				}
			}
			if rec.Reach {
				rep.OK++
			}
			if rec.Reach == was {
				rep.Same++
				continue
			}
			why := "HW장애"
			if days(today, rec.Info.Date) < 1 {
				why = "서비스 전"
			}
			item := fmt.Sprintf("%s  (%s, %s)", name, rec.Info.Date, why)
			if rec.Reach {
				rep.On = append(rep.On, item)
				e.hist(st, name, "접속 확인") // 전체 작업 이력에는 아래 요약 한 줄만 남긴다
			} else {
				rep.Off = append(rep.Off, item)
				e.hist(st, name, "접속 끊김")
			}
		}
		faultN := 0
		var todayReadyHosts []string
		for _, r := range st.Rows {
			rec := st.Hosts[r.Host]
			if rec == nil {
				continue
			}
			sv := statusOf(r, rec.HostData, today)
			if (Host{Status: sv}).Fault() {
				faultN++
			}
			if sv == TodayReady {
				todayReadyHosts = append(todayReadyHosts, r.Host)
			}
		}
		suffix := ""
		if len(todayReadyHosts) > 0 {
			suffix = " (" + strings.Join(todayReadyHosts, ", ") + ")"
		}
		st.LastCheck = &LastCheck{At: at, Target: rep.Target, OK: rep.OK, FaultOnly: faultOnly}
		st.Log = append(st.Log, fmt.Sprintf("%s [점검] 접속 %d/%d대 · HW장애 %d대 · 오늘가능 %d대 · %s%s", at, rep.OK, rep.Target, faultN, len(todayReadyHosts), logKind, suffix))
		return nil
	})
	if err != nil {
		rep = CheckReport{Err: err}
	}
	return rep
}

// HTReport 는 HT 조사와 서비스 가동 요청 코멘트다.
type HTReport struct {
	Hosts     []string
	VMHosts   []string // ESXi HT 를 조회한 VM 서버
	VMResults []string // "host: ESXi HT ..."
	VMWhy     string   // VM ESXi HT 조사 일부/실패 이유
	Text      string   // HPC 서버가 모두 일치할 때만 있다
	Bad       []string // 일치하지 않거나 확인하지 못한 HPC 서버 "host: HT ..."
	Skip      []string // 조사하는 사이 이관 기록이 취소되어 뺀 서버
	Why       string   // HPC 확인하지 못한 이유 (점프 서버 접속 실패 ...)
	Err       error    // 조사 실패. 상태를 바꾸지 않았다
}

// Note 는 뺀 서버 및 VM ESXi HT 조회 안내다. 없으면 "".
func (r HTReport) Note() string {
	var out []string
	if len(r.Skip) > 0 {
		out = append(out, "이관 기록이 취소되어 뺀 서버: "+strings.Join(r.Skip, ", "))
	}
	if len(r.VMResults) > 0 {
		head := "VM(ESXi) HT 조회 결과 (가동 요청 코멘트 제외):"
		if r.VMWhy != "" {
			head += " [" + r.VMWhy + "]"
		}
		out = append(out, head+"\n  "+strings.Join(r.VMResults, "\n  "))
	} else if r.VMWhy != "" {
		out = append(out, "VM(ESXi) HT 조회 실패: "+r.VMWhy)
	}
	return strings.Join(out, "\n")
}

// Message 는 코멘트를 만들지 않은 이유다.
func (r HTReport) Message() string {
	if r.Err != nil {
		return "HT 조사 실패: " + r.Err.Error()
	}
	var out []string
	if len(r.Bad) > 0 {
		out = append(out, "HT 가 일치하지 않아 코멘트를 만들지 않았습니다.")
		if r.Why != "" {
			out = append(out, r.Why)
		}
		out = append(out, r.Bad...)
	}
	if n := r.Note(); n != "" {
		out = append(out, n)
	}
	return strings.Join(out, "\n")
}

// RunHT 는 hosts 의 HT 를 조사해 저장하고, HPC 가 모두 목록과 같으면 가동 요청 코멘트를 만든다. l 을 푼다.
// VM(O) 서버는 ESXi HT 만 조회해 저장한다. 접속 상태는 바꾸지 않는다.
func (e *Engine) RunHT(ctx context.Context, l *CheckLock, hosts []string) HTReport {
	return e.runHT(ctx, l, hosts, false, nil)
}

// RunRecordHT 는 이관 기록 뒤의 RunHT 다. 그 사이 기록이 취소된 서버는 빼고 Skip 에 남긴다.
func (e *Engine) RunRecordHT(ctx context.Context, l *CheckLock, hosts []string) HTReport {
	return e.runHT(ctx, l, hosts, true, nil)
}

// RunRecordHTWithProgress 는 진행 콜백을 받으며 이관 기록 뒤 HT 를 조사한다.
func (e *Engine) RunRecordHTWithProgress(ctx context.Context, l *CheckLock, hosts []string, onProgress func(done, total int, host string)) HTReport {
	return e.runHT(ctx, l, hosts, true, onProgress)
}

func (e *Engine) runHT(ctx context.Context, l *CheckLock, hosts []string, recorded bool, onProgress func(done, total int, host string)) (rep HTReport) {
	defer l.Release()
	s := e.read()
	var hpcNames, vmNames, skip []string
	for _, n := range hosts {
		h, ok := s.Host(n)
		switch {
		case ok && recorded && h.IDate == "":
			skip = append(skip, n)
		case ok && h.VM:
			vmNames = append(vmNames, n)
		case ok:
			hpcNames = append(hpcNames, n)
		}
	}
	total := len(hpcNames) + len(vmNames)
	if total == 0 && len(skip) > 0 {
		rep.Skip = skip
		return rep
	}
	if total == 0 {
		rep.Err = errors.New("대상 서버가 없습니다")
		return rep
	}

	done := 0
	stepProgress := func(_, _ int, host string) {
		done++
		if onProgress != nil {
			onProgress(done, total, host)
		}
	}
	pHPC := probe{ok: map[string]string{}}
	if len(hpcNames) > 0 {
		var err error
		pHPC, err = e.gosshCmdWithProgress(ctx, hpcNames, remoteCmd, stepProgress)
		if err != nil {
			rep.Err = err
			return rep
		}
	}
	pVM := probe{ok: map[string]string{}}
	if len(vmNames) > 0 {
		var err error
		pVM, err = e.gosshCmdWithProgress(ctx, vmNames, remoteCmdESXi, stepProgress)
		if err != nil {
			if len(hpcNames) == 0 {
				rep.Err = err
				return rep
			}
			pVM = probe{ok: map[string]string{}, partial: true, why: err.Error()}
		}
	}

	var list []string
	err := e.apply(func(st *State) error {
		rep, list = HTReport{Skip: slices.Clone(skip), Why: pHPC.why, VMWhy: pVM.why}, nil
		for _, name := range hpcNames {
			rec, ok := inList(st, name)
			if !ok {
				continue
			}
			if recorded && rec.IDate == "" { // 조사하는 동안 취소했다
				rep.Skip = append(rep.Skip, name)
				continue
			}
			if rec.Info.VM { // 조사하는 동안 VM 으로 바뀌었다
				continue
			}
			rep.Hosts = append(rep.Hosts, name)
			got, up := pHPC.ok[name]
			if !up {
				got = "?"
			}
			if up || !pHPC.partial {
				rec.HTReal = got
			}
			h := Host{Row: rec.Info, HostData: HostData{HTReal: got}}
			if got != h.HT {
				rep.Bad = append(rep.Bad, name+": HT "+h.HTText())
			}
			list = append(list, h.Host+"|"+h.Job+"|"+h.BU)
		}
		for _, name := range vmNames {
			rec, ok := inList(st, name)
			if !ok {
				continue
			}
			if recorded && rec.IDate == "" {
				rep.Skip = append(rep.Skip, name)
				continue
			}
			if !rec.Info.VM { // 조사하는 동안 일반 서버로 바뀌었다
				continue
			}
			rep.VMHosts = append(rep.VMHosts, name)
			got, up := pVM.ok[name]
			if !up {
				got = "?"
			}
			if up || !pVM.partial {
				rec.HTReal = got
			}
			h := Host{Row: rec.Info, HostData: HostData{HTReal: got}}
			rep.VMResults = append(rep.VMResults, name+": ESXi HT "+h.HTText())
		}
		return nil
	})
	if err == nil && len(rep.Bad) == 0 && len(list) > 0 {
		rep.Text, err = e.render("ask.txt", askTemplate, list)
	}
	if err != nil {
		rep.Err = err
	}
	return rep
}
