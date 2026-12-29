// 화면(TUI). tcell 만 쓴다.
//
//	tui.go         실행·이벤트 루프·복사 화면
//	tui_keys.go    키와 작업 흐름 (점검, 이관 기록, 가동 요청 ...)
//	tui_mouse.go   마우스
//	tui_dialog.go  입력칸·대화 화면
//	tui_draw.go    글자판(canvas)·색
//	tui_panels.go  시안의 칸
package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gdamore/tcell/v2"
)

const defaultAutoInterval = 2 * time.Hour

type ui struct {
	e   *Engine
	scr tcell.Screen
	cv  *canvas

	snap    *Snapshot
	vis     []Host // 목록에 보이는 서버
	groups  map[string]*group
	inList  map[string]bool        // 지금 목록에 있는 hostname
	dcolor  map[string]tcell.Color // 서비스일자 색
	selHost string
	slot    string // 화면에 쓴 다음 점검 시각

	tab, sel, listTop, histTop int
	filter                     string // 선택한 서비스일자, "" 전체
	handoverFilter             string // 선택한 이관 일자(달력 • 클릭), "" 전체
	exactStatus                Status // 상태별 대수 행 클릭 필터, "" 전체
	statusFilter               string // f 필터 모드 분류 필터
	search                     string // 검색어
	searchEd                   *editor
	searchFocus                bool
	filterMode                 bool
	msg                        string
	mouse                      mouseState
	drainEvents                bool

	dlg     dialog
	pasting bool
	lastCR  bool
	quit    bool

	autoMode     bool
	autoInterval time.Duration
	nextAutoAt   time.Time

	ctx          context.Context
	cancel       context.CancelFunc
	job          *job
	jobDone      chan func()
	jobTick      chan struct{}
	lastJobTitle string
	lastJobBody  string
	lastJobTime  string
	lastJobCopy  func(u *ui)

	copyWait func(text string) bool // 일반 화면에 text 를 보이고 Enter 를 기다린다. false 면 종료 신호
}

// job 은 뒤에서 도는 gossh 작업이다. 점검 잠금이 하나라서 동시에 하나만 있다.
type job struct {
	name      string // "점검", "HT 조사"
	note      string // 알림줄에 덧붙이는 말
	cancel    context.CancelFunc
	done      chan struct{}
	startedAt time.Time

	mu      sync.Mutex
	doneN   int
	totalN  int
	current string
}

func (j *job) setProgress(doneN, totalN int, host string) {
	j.mu.Lock()
	j.doneN, j.totalN, j.current = doneN, totalN, host
	j.mu.Unlock()
}

func (j *job) progress() (doneN, totalN int, current string) {
	j.mu.Lock()
	doneN, totalN, current = j.doneN, j.totalN, j.current
	j.mu.Unlock()
	return doneN, totalN, current
}

func newUI(e *Engine, scr tcell.Screen) *ui {
	u := &ui{
		e:            e,
		scr:          scr,
		tab:          1,
		searchEd:     newEditor("", false),
		jobDone:      make(chan func(), 1),
		jobTick:      make(chan struct{}, 1),
		autoInterval: defaultAutoInterval,
	}
	u.ctx, u.cancel = context.WithCancel(context.Background())
	u.slot = nextSlot(e.now())
	u.reload()
	return u
}

func (u *ui) notifyProgress() {
	select {
	case u.jobTick <- struct{}{}:
	default:
	}
}

// reload 는 파일을 다시 읽고 화면 자료를 바꾼다. Refresh 의 결과는 모두 update 로 간다.
func (u *ui) reload() {
	_, lc := u.e.Refresh()
	u.update(lc)
}

func (u *ui) update(lc *ListChange) {
	u.snap = u.e.Snapshot()
	if lc != nil {
		u.msg = lc.Text()
	}
	u.slot = nextSlot(u.e.now())
	u.recalc()
	if d, ok := u.dlg.(*recordDlg); ok {
		d.dirty = true // 다른 사용자의 잠금이 바뀌었을 수 있다
	}
}

// poll 은 파일·시각 변화를 확인한다 (수동 갱신/시험용).
func (u *ui) poll(slot *string) (bool, *ListChange) {
	changed, lc := u.e.Refresh() // 날짜와 누락 점검이 바뀐 것도 여기서 알린다
	if s := nextSlot(u.e.now()); s != *slot {
		*slot, changed = s, true
	}
	return changed, lc
}

// maybeRunAuto 는 --auto 모드에서 예정 시각이 지났을 때 HW장애 서버만 재조사한다.
func (u *ui) maybeRunAuto(now time.Time) bool {
	if !u.autoMode || u.autoInterval <= 0 || u.nextAutoAt.IsZero() || now.Before(u.nextAutoAt) {
		return false
	}
	for !u.nextAutoAt.After(now) {
		u.nextAutoAt = u.nextAutoAt.Add(u.autoInterval)
	}
	if u.job != nil {
		u.msg = "자동 재조사 건너뜀 (다른 작업 진행 중)"
		return false
	}
	u.reload()
	if len(u.snap.FaultTargets()) == 0 {
		u.msg = "자동 재조사 건너뜀 (대상 HW장애 없음)"
		return false
	}
	u.startCheck("자동", true)
	return true
}

// loop 는 종료할 때까지 돈다. sig 를 받으면 그 신호를 돌려준다.
func (u *ui) loop(sig <-chan os.Signal) os.Signal {
	events := make(chan tcell.Event, 4096)
	go func() {
		for {
			ev := u.scr.PollEvent()
			if ev == nil {
				return
			}
			select {
			case events <- ev:
			case <-u.ctx.Done():
				return
			}
		}
	}()

	var autoTimer *time.Timer
	var autoCh <-chan time.Time
	defer func() {
		if autoTimer != nil {
			autoTimer.Stop()
		}
	}()
	armAuto := func() {
		if !u.autoMode || u.autoInterval <= 0 || u.nextAutoAt.IsZero() {
			return
		}
		wait := max(time.Millisecond, u.nextAutoAt.Sub(u.e.now()))
		if autoTimer == nil {
			autoTimer = time.NewTimer(wait)
		} else {
			if !autoTimer.Stop() {
				select {
				case <-autoTimer.C:
				default:
				}
			}
			autoTimer.Reset(wait)
		}
		autoCh = autoTimer.C
	}
	armAuto()

	drain := func() {
		for {
			select {
			case <-events:
			default:
				return
			}
		}
	}

	for {
		u.draw()
		select {
		case s := <-sig:
			return s
		case ev := <-events:
			u.handle(ev)
			if u.drainEvents {
				u.drainEvents = false
				drain()
			} else {
				for more := true; more && !u.quit; { // 밀린 키를 모두 처리하고 한 번만 그린다
					select {
					case ev := <-events:
						u.handle(ev)
						if u.drainEvents {
							u.drainEvents = false
							drain()
							more = false
						}
					default:
						more = false
					}
				}
			}
		case <-u.jobTick:
		case f := <-u.jobDone:
			u.finishJob(f)
		case <-autoCh:
			u.maybeRunAuto(u.e.now())
			armAuto()
		}
		if u.quit {
			return nil
		}
	}
}

// close 는 작업을 중단하고 끝나기를 기다린 뒤 잠금을 푼다.
func (u *ui) close() {
	u.cancel()
	if u.job != nil {
		<-u.job.done
	}
	if u.dlg != nil {
		u.dlg.release()
		u.dlg = nil
	}
}

// startJob 은 run 을 뒤에서 돌린다. run 이 돌려준 함수는 화면 goroutine 에서 실행한다.
func (u *ui) startJob(name, note string, totalN int, run func(context.Context, *job) func()) {
	ctx, cancel := context.WithCancel(u.ctx)
	j := &job{name: name, note: note, cancel: cancel, done: make(chan struct{}), startedAt: u.e.now(), totalN: totalN}
	u.job = j
	go func() {
		defer close(j.done)
		defer cancel()
		u.jobDone <- run(ctx, j)
	}()
	u.reload() // 점검 중 표시
}

func (u *ui) finishJob(f func()) {
	u.job = nil
	u.reload()
	f()
}

// copyText 는 화면을 잠시 벗어나 복사할 글을 일반 글자로 출력하고, 같은 글을 out/ 에 저장한다.
func (u *ui) copyText(kind, title string, before []string, text string, after []string) {
	path, err := u.e.SaveOut(kind, text)
	saved := "저장한 파일: " + path
	if err != nil {
		saved = "파일로 저장하지 못했습니다: " + err.Error()
	}
	line := strings.Repeat("-", 60)
	out := append([]string{"", title}, before...)
	out = append(out, line, text, line)
	out = append(out, after...)
	out = append(out, saved, "Enter 를 누르면 화면으로 돌아갑니다.")
	if !u.copyWait(strings.Join(out, "\n") + "\n") {
		u.quit = true
	}
	// 마우스를 끈 동안에는 버튼을 뗀 것이 오지 않는다. 복귀 직후 잔여 이벤트도 버린다.
	u.mouse.held, u.mouse.last, u.drainEvents = false, "", true
}

// ttyCopyWait 는 실제 터미널용 copyWait 다. 이때 터미널은 일반 모드라서 Ctrl+C 는 신호로 온다.
func ttyCopyWait(scr tcell.Screen, sig chan os.Signal) func(string) bool {
	return func(text string) bool {
		if err := scr.Suspend(); err != nil {
			return true
		}
		fmt.Print(text)
		line := make(chan struct{})
		go func() {
			defer close(line)
			if tty, err := os.Open("/dev/tty"); err == nil {
				defer tty.Close()
				bufio.NewReader(tty).ReadString('\n')
			}
		}()
		select {
		case <-line:
		case s := <-sig:
			sig <- s // loop 가 종료 코드로 쓴다
			return false
		}
		return scr.Resume() == nil
	}
}

// newScreen 은 글자 집합을 UTF-8 로 고정하고 화면을 연다. LANG=C 이면 tcell 이 한글을 ? 로 바꾸기 때문이다.
// gossh 가 물려받지 않도록 환경 변수는 되돌린다.
func newScreen() (tcell.Screen, error) {
	old, had := os.LookupEnv("LC_ALL")
	os.Setenv("LC_ALL", "C.UTF-8")
	defer func() {
		if had {
			os.Setenv("LC_ALL", old)
		} else {
			os.Unsetenv("LC_ALL")
		}
	}()
	scr, err := tcell.NewScreen()
	if err != nil {
		return nil, err
	}
	return scr, scr.Init()
}

func runTUI(e *Engine, autoMode bool) int {
	// 이 변수가 있으면 tcell 이 ·■ 같은 글자를 2칸으로 계산할 수 있다. 값은 시작할 때 읽으므로 지우고 다시 실행한다.
	if os.Getenv("RUNEWIDTH_EASTASIAN") != "" {
		os.Unsetenv("RUNEWIDTH_EASTASIAN")
		if exe, err := os.Executable(); err == nil {
			syscall.Exec(exe, os.Args, os.Environ())
		}
	}
	scr, err := newScreen()
	if err != nil {
		fmt.Fprintln(os.Stderr, "화면을 열 수 없습니다:", err)
		return 1
	}
	var once sync.Once
	fini := func() {
		once.Do(func() {
			scr.DisableMouse()
			scr.Fini()
		})
	}
	defer fini() // panic 이어도 터미널을 되돌린다
	scr.EnablePaste()
	scr.EnableMouse(tcell.MouseButtonEvents) // 움직임은 받지 않는다. 종료 시 DisableMouse+Fini 가 끈다

	sig := make(chan os.Signal, 2)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	// 복사 화면에서 Ctrl+Z 로 멈추면 잠금을 가진 채 남는다. Ignore 는 gossh 가 물려받으므로 받아서 버린다.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGTSTP)
	u := newUI(e, scr)
	if autoMode {
		u.autoMode = true
		u.nextAutoAt = e.now().Add(u.autoInterval)
	}
	if jump, saved, err := e.Cfg.sharedJump(); err != nil {
		u.msg = confName + " 에 점프 서버를 저장하지 못했습니다: " + err.Error()
	} else if saved {
		u.msg = "점프 서버를 " + confName + " 에 저장했습니다: JUMP=" + jump
	}
	u.copyWait = ttyCopyWait(scr, sig)
	u.startCheck("초기", false)
	got := u.loop(sig)
	fini()
	u.close()
	if got == nil {
		select {
		case got = <-sig:
		default:
		}
	}
	if s, ok := got.(syscall.Signal); ok {
		return 128 + int(s)
	}
	return 0
}
