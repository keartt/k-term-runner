// 화면: 왼쪽 명령 목록 + 오른쪽 로그 / 포트 화면 + 추가·수정 창 (Gio 로 직접 그린다)
//
// Gio 는 매 프레임 화면 전체를 코드로 다시 그리는 방식이라, 상태(UI 구조체 필드)만 바꾸고 Invalidate 하면 된다.
// 상태는 화면 스레드(loop)에서만 바꾼다. 다른 고루틴(로그 수신, 파일 읽기)은 post 로 일을 넘긴다.
//
// 앱이 가볍게 뜨도록 지금 보고 있는 명령 + 날짜의 로그만 들고 있다 (나머지는 파일에만 있음)
package main

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/font"
	"gioui.org/font/opentype"
	"gioui.org/io/key"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"github.com/sqweek/dialog"
)

type (
	C = layout.Context
	D = layout.Dimensions
)

// 화면에 들고 있는 최대 줄 수. 넘치면 오래된 줄부터 버린다 (전체는 로그 파일에 있음)
const maxLines = 50000

// 색 (어두운 테마, 포인트 색은 파랑)
var (
	colBg       = rgb(0x171a1d)
	colPanel    = rgb(0x1e2226)
	colLogBg    = rgb(0x14171a)
	colLine     = rgb(0x333b43)
	colHover    = rgb(0x262b30)
	colText     = rgb(0xe6e9ec)
	colMuted    = rgb(0xa6afb8)
	colAccent   = rgb(0x4f8ff7)
	colAccentHv = rgb(0x6ca2f9)
	colOnAccent = rgb(0xffffff)
	colRun      = rgb(0x73c991)
	colWarn     = rgb(0xe9be68)
	colError    = rgb(0xef8d8d)
	colTrace    = rgb(0xc98585) // 스택트레이스 (at ..., Caused by)
	colDebug    = rgb(0x7d8790)
	colDangerBg = rgb(0x3a2326)
)

const (
	uiFace = font.Typeface("Segoe UI, Malgun Gothic, Apple SD Gothic Neo, sans-serif")
	// 고정폭 글꼴(Consolas, Menlo)에는 한글이 없어서 한글 글꼴을 바로 뒤에 둔다 (없는 글자는 다음 글꼴에서 찾는다)
	monoFace = font.Typeface("Consolas, Menlo, Malgun Gothic, Apple SD Gothic Neo, monospace")
)

// 로그 줄 색: 레벨 글자(대문자 단어, 줄에서 처음 나오는 것)로 구분
var (
	levelRe = regexp.MustCompile(`\b(?:(ERROR|FATAL|SEVERE)|(WARN|WARNING)|(DEBUG|TRACE))\b`)
	traceRe = regexp.MustCompile(`^\s+(at |\.\.\. \d+ )|^Caused by:|^[\w$]+(\.[\w$]+)+(Exception|Error)\b`)
)

// lineColor ERROR 빨강 / WARN 노랑 / DEBUG 회색 / 스택트레이스 연한 빨강 / 앱 안내([k-term]) 파랑 / 나머지(INFO) 흰색
func lineColor(l string) color.NRGBA {
	if strings.HasPrefix(l, "[k-term]") {
		return colAccent
	}
	if m := levelRe.FindStringSubmatch(l); m != nil {
		switch {
		case m[1] != "":
			return colError
		case m[2] != "":
			return colWarn
		default:
			return colDebug
		}
	}
	if traceRe.MatchString(l) {
		return colTrace
	}
	return colText
}

func rgb(c uint32) color.NRGBA {
	return color.NRGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 0xff}
}

func fade(c color.NRGBA, a uint8) color.NRGBA {
	c.A = a
	return c
}

// 단축키 표시 (mac 은 Cmd)
var shortcut = map[bool]string{true: "Cmd", false: "Ctrl"}[runtime.GOOS == "darwin"]

const (
	viewLog = iota
	viewPorts
)

type btnKind int

const (
	btnNormal  btnKind = iota
	btnPrimary         // 지금 할 수 있는 주요 동작 (파란 배경)
	btnDanger          // 삭제 / 종료 (빨간 글자)
	btnActive          // 선택된 항목 (파란 테두리)
)

type UI struct {
	a  *App
	th *material.Theme

	mu    sync.Mutex
	w     *app.Window // nil = 창이 닫혀 있음 (트레이에만 있음)
	tasks []func()    // 화면 스레드에서 실행할 일 (post)

	// ===== 상태 =====
	procs     []Proc
	running   map[string]bool
	currentID string // 지금 보고 있는 명령
	lastID    string // 포트 화면으로 가기 전에 보던 명령
	view      int
	today     string // 오늘 날짜 (날짜 목록의 첫 번째)
	day       string // 보고 있는 날짜 (2026-12-08)
	dayList   []Day
	lines     []string // 화면에 보이는 줄 (검색 중이면 일치하는 줄만)
	partial   string   // 아직 줄바꿈이 안 온 마지막 조각
	cut       bool     // 앞부분이 잘렸는지 (그날 로그가 2MB 넘음)
	query     string   // 검색어 (소문자)
	matched   int      // 검색 일치 수 (화면에는 최근 5000줄까지만)
	ready     bool     // 로그를 다 불러왔는지 (불러오는 동안 들어온 로그는 버린다, 파일에는 남아 있음)
	loadSeq   int      // 불러오기 요청 번호 (빨리 바꿔 누르면 늦게 온 이전 응답은 버린다)
	searchSeq int
	ports     []Port
	portMsg   string // 조회 중 / 실패 안내

	// ===== 위젯 =====
	procBtns  map[string]*widget.Clickable
	dayBtns   map[string]*widget.Clickable
	killBtns  map[string]*widget.Clickable
	log       logState // 로그 보기 (접기 / 선택)
	procList  widget.List
	dayListW  widget.List
	logList   widget.List
	portListW widget.List
	search    widget.Editor
	portQ     widget.Editor

	btnPorts, btnAdd, btnAddEmpty                     widget.Clickable
	btnStart, btnStop, btnRestart, btnEdit, btnRemove widget.Clickable
	btnOpen, btnDeleteDay                             widget.Clickable
	btnPortRefresh                                    widget.Clickable

	// ===== 추가 / 수정 창 =====
	formOpen                                   bool
	editingID                                  string // 수정 중인 id ("" 이면 새로 추가)
	formErr                                    string
	fName, fCmd, fCwd, fLogFile, fMax, fKeep   widget.Editor
	fEnc                                       widget.Enum
	formList                                   widget.List
	btnPickDir, btnPickLog, btnCancel, btnSave widget.Clickable
}

func newUI(a *App) *UI {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.WithCollection(windowsFonts()))
	th.Face = uiFace
	th.TextSize = 13
	th.Palette = material.Palette{Bg: colBg, Fg: colText, ContrastBg: colAccent, ContrastFg: colOnAccent}
	u := &UI{
		a: a, th: th,
		running:  map[string]bool{},
		procBtns: map[string]*widget.Clickable{},
		dayBtns:  map[string]*widget.Clickable{},
		killBtns: map[string]*widget.Clickable{},
	}
	u.log.reset()
	u.procList.Axis = layout.Vertical
	u.dayListW.Axis = layout.Horizontal
	u.logList.Axis = layout.Vertical
	u.portListW.Axis = layout.Vertical
	u.formList.Axis = layout.Vertical
	for _, e := range []*widget.Editor{&u.search, &u.portQ, &u.fName, &u.fCmd, &u.fCwd, &u.fLogFile, &u.fMax, &u.fKeep} {
		e.SingleLine = true
	}
	u.fMax.Filter, u.fKeep.Filter = "0123456789", "0123456789"
	return u
}

// ===== 창 / 스레드 =====

// show 창 열기 (이미 열려 있으면 앞으로)
func (u *UI) show() {
	u.mu.Lock()
	w := u.w
	if w == nil {
		w = new(app.Window)
		w.Option(app.Title("k-term-runner"), app.Size(unit.Dp(1200), unit.Dp(800)), app.MinSize(unit.Dp(820), unit.Dp(520)))
		u.w = w
		u.tasks = []func(){u.init}
		go u.loop(w)
	}
	u.mu.Unlock()
	w.Perform(system.ActionRaise)
}

func (u *UI) loop(w *app.Window) {
	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent: // 창 닫기(X) = 창만 닫힘. 프로세스는 계속 돌고, 트레이에서 다시 연다
			u.mu.Lock()
			u.w, u.tasks = nil, nil
			u.mu.Unlock()
			return
		case app.FrameEvent:
			u.runTasks()
			gtx := app.NewContext(&ops, e)
			u.layout(gtx)
			e.Frame(gtx.Ops)
		}
	}
}

// post 다른 고루틴에서 화면 상태를 바꿀 때 (창이 닫혀 있으면 버린다. 다시 열 때 init 으로 새로 읽음)
func (u *UI) post(f func()) {
	u.mu.Lock()
	w := u.w
	if w != nil {
		u.tasks = append(u.tasks, f)
	}
	u.mu.Unlock()
	if w != nil {
		w.Invalidate()
	}
}

func (u *UI) runTasks() {
	u.mu.Lock()
	tasks := u.tasks
	u.tasks = nil
	u.mu.Unlock()
	for _, f := range tasks {
		f()
	}
}

// async 파일 읽기 같은 느린 일은 고루틴에서, 결과 반영은 화면 스레드에서
func async[T any](u *UI, work func() T, then func(T)) {
	go func() {
		v := work()
		u.post(func() { then(v) })
	}()
}

// 창을 열 때마다 목록 / 실행 상태를 새로 읽는다
func (u *UI) init() {
	u.procs = u.a.List()
	u.running = map[string]bool{}
	for _, id := range u.a.Running() {
		u.running[id] = true
	}
	if u.view == viewPorts {
		u.loadPorts()
		return
	}
	id := u.currentID
	if u.current() == nil && len(u.procs) > 0 {
		id = u.procs[0].ID
	}
	u.selectProc(id)
}

// ===== Go(백엔드) → 화면 =====

func (u *UI) onStatus(id string, on bool) {
	u.post(func() {
		if on {
			u.running[id] = true
		} else {
			delete(u.running, id)
		}
	})
}

// 실시간 로그 (오늘 로그를 보고 있을 때만 화면에 붙인다)
func (u *UI) onLog(id, txt string) {
	u.post(func() {
		if id != u.currentID || u.day != u.today || !u.ready || u.view != viewLog {
			return
		}
		added := u.splitText(txt)
		if u.query != "" {
			kept := added[:0]
			for _, l := range added {
				if strings.Contains(strings.ToLower(l), u.query) {
					kept = append(kept, l)
				}
			}
			added = kept
			u.matched += len(added)
		}
		if len(added) == 0 {
			return
		}
		u.lines = append(u.lines, added...)
		u.log.dirty = true
		// 한도의 1.2배를 넘을 때만 한 번에 잘라낸다
		if drop := len(u.lines) - maxLines; drop > maxLines/5 {
			u.lines = append([]string(nil), u.lines[drop:]...)
			u.log.trim(drop)
			u.logList.Position.First = 0 // 행 번호가 바뀌므로 (보던 위치가 맨 아래면 그대로 맨 아래)
		}
	})
}

// 들어온 텍스트를 줄 단위로 쪼갠다 (탭은 공백으로: 자바 스택트레이스의 \tat ...)
func (u *UI) splitText(txt string) []string {
	parts := strings.Split(u.partial+txt, "\n")
	u.partial = parts[len(parts)-1] // 마지막 조각은 줄이 아직 안 끝났을 수 있으니 보관
	parts = parts[:len(parts)-1]
	for i, p := range parts {
		parts[i] = cleanLine(p)
	}
	return parts
}

func cleanLine(s string) string {
	return strings.ReplaceAll(strings.TrimSuffix(s, "\r"), "\t", "    ")
}

// ===== 동작 =====

func (u *UI) current() *Proc {
	for i := range u.procs {
		if u.procs[i].ID == u.currentID {
			return &u.procs[i]
		}
	}
	return nil
}

// 왼쪽에서 명령 선택 → 오늘 로그 화면
func (u *UI) selectProc(id string) {
	u.currentID = id
	u.view = viewLog
	u.day = ""
	u.loadDays(true)
}

// 날짜 목록 다시 불러오기. 보던 날짜가 없어졌으면 오늘로
func (u *UI) loadDays(thenLog bool) {
	p := u.current()
	if p == nil {
		u.dayList, u.today, u.day = nil, "", ""
		u.loadLog()
		return
	}
	pp := *p
	async(u, func() []Day { return u.a.Days(pp) }, func(list []Day) {
		if pp.ID != u.currentID {
			return
		}
		u.dayList = list
		u.today = list[0].Day
		found := false
		for _, d := range list {
			found = found || d.Day == u.day
		}
		if !found {
			u.day = u.today
		}
		if thenLog {
			u.loadLog()
		}
	})
}

// 보고 있는 날짜의 로그를 불러온다. 검색 중이면 그날 로그 전체에서 검색 (화면에 없는 앞부분 포함)
func (u *UI) loadLog() {
	u.loadSeq++
	seq := u.loadSeq
	u.ready, u.partial, u.cut = false, "", false
	p := u.current()
	if p == nil || u.day == "" {
		u.setLines(nil)
		return
	}
	pp, day, q := *p, u.day, u.query
	if q != "" {
		async(u, func() SearchResult { return u.a.Search(pp, day, q) }, func(r SearchResult) {
			if seq == u.loadSeq {
				for i, l := range r.Lines {
					r.Lines[i] = cleanLine(l)
				}
				u.matched = r.Total
				u.setLines(r.Lines)
			}
		})
		return
	}
	async(u, func() LogText { return u.a.ReadLog(pp, day) }, func(r LogText) {
		if seq == u.loadSeq {
			lines := u.splitText(r.Text)
			if len(lines) > maxLines {
				lines = lines[len(lines)-maxLines:]
			}
			u.cut = r.Cut
			u.setLines(lines)
		}
	})
}

func (u *UI) setLines(lines []string) {
	u.lines = lines
	u.ready = true
	u.log.reset()
	u.scrollToEdge()
}

func (u *UI) loadPorts() {
	u.portMsg = "조회 중..."
	type res struct {
		list []Port
		err  error
	}
	async(u, func() res { l, err := u.a.Ports(); return res{l, err} }, func(r res) {
		u.ports, u.portMsg = r.list, ""
		if r.err != nil {
			u.portMsg = "조회 실패: " + r.err.Error()
		}
	})
}

// 확인 창 (OS 기본 창). 창이 떠 있는 동안 화면이 멈추지 않게 고루틴에서 묻고, 예를 누르면 then 을 화면 스레드에서
func (u *UI) confirm(msg string, then func()) {
	go func() {
		if dialog.Message("%s", msg).Title("k-term-runner").YesNo() {
			u.post(then)
		}
	}()
}

func alert(msg string) { dialog.Message("%s", msg).Title("k-term-runner").Error() }

func (u *UI) saveProcs() {
	if err := u.a.Save(u.procs); err != nil {
		go alert("저장 실패: " + err.Error())
	}
}

func (u *UI) openForm(p *Proc) {
	u.formOpen, u.formErr, u.editingID = true, "", ""
	if p == nil {
		p = &Proc{Encoding: "utf-8"}
	} else {
		u.editingID = p.ID
	}
	u.fName.SetText(p.Name)
	u.fCmd.SetText(p.Cmd)
	u.fCwd.SetText(p.Cwd)
	u.fLogFile.SetText(p.LogFile)
	u.fMax.SetText(p.LogMaxMB)
	u.fKeep.SetText(p.LogKeepDays)
	u.fEnc.Value = p.Encoding
	if u.fEnc.Value == "" {
		u.fEnc.Value = "utf-8"
	}
	u.formList.Position = layout.Position{}
}

func (u *UI) saveForm() {
	data := Proc{
		Name:        strings.TrimSpace(u.fName.Text()),
		Cmd:         strings.TrimSpace(u.fCmd.Text()),
		Cwd:         strings.TrimSpace(u.fCwd.Text()),
		LogFile:     strings.TrimSpace(u.fLogFile.Text()),
		Encoding:    u.fEnc.Value,
		LogMaxMB:    u.fMax.Text(), // 비우면 기본값 (logs.go: 50MB, 7일)
		LogKeepDays: u.fKeep.Text(),
	}
	if data.Name == "" || data.Cmd == "" {
		u.formErr = "이름과 명령은 꼭 입력하세요"
		return
	}
	id := u.editingID
	if p := u.procByID(id); p != nil {
		// 수정 내용은 다음 시작부터 적용 (실행 중이면 지금 프로세스는 이전 설정 그대로)
		data.ID = id
		*p = data
	} else {
		id = strconv.FormatInt(time.Now().UnixMilli(), 36) // id 는 기본 로그 파일 이름으로도 쓰인다
		data.ID = id
		u.procs = append(u.procs, data)
	}
	u.saveProcs()
	u.formOpen = false
	u.selectProc(id)
}

func (u *UI) procByID(id string) *Proc {
	for i := range u.procs {
		if u.procs[i].ID == id {
			return &u.procs[i]
		}
	}
	return nil
}

// 버튼 / 입력 처리 (그리기 전에 한 번)
// 흐리게 그린 버튼도 클릭 이벤트는 들어오므로, 할 수 없는 동작은 여기서 다시 막는다
func (u *UI) update(gtx C) {
	if u.formOpen {
		u.updateForm(gtx) // 창이 떠 있는 동안 뒤 화면은 누를 수 없게
		return
	}
	for _, p := range u.procs {
		if u.click(gtx, u.procBtns, p.ID) {
			u.selectProc(p.ID)
		}
	}
	if u.btnPorts.Clicked(gtx) {
		if u.view == viewPorts { // 포트 화면에서 한 번 더 누르면 보던 명령으로
			id := u.lastID
			if u.procByID(id) == nil && len(u.procs) > 0 {
				id = u.procs[0].ID
			}
			u.selectProc(id)
		} else {
			u.lastID, u.currentID, u.view = u.currentID, "", viewPorts
			u.loadPorts()
		}
	}
	if u.btnAdd.Clicked(gtx) || u.btnAddEmpty.Clicked(gtx) {
		u.openForm(nil)
	}

	p := u.current()
	if p != nil {
		pp, on := *p, u.running[p.ID]
		if u.btnStart.Clicked(gtx) && !on {
			go u.a.Start(pp)
		}
		if u.btnStop.Clicked(gtx) && on {
			go u.a.Stop(pp.ID)
		}
		if u.btnRestart.Clicked(gtx) {
			go u.a.Restart(pp)
		}
		if u.btnEdit.Clicked(gtx) {
			u.openForm(p)
		}
		if u.btnRemove.Clicked(gtx) && !on { // 실행 중에는 삭제 불가 (먼저 중지)
			// 로그 파일 경로를 직접 지정한 경우는 사용자가 관리하는 파일이라 지우지 않는다
			msg := "'" + pp.Name + "' 을(를) 삭제할까요? 로그 파일도 지워집니다."
			if pp.LogFile != "" {
				msg = "'" + pp.Name + "' 을(를) 삭제할까요? (로그 파일 " + pp.LogFile + " 은 남겨 둡니다)"
			}
			u.confirm(msg, func() {
				if pp.LogFile == "" {
					u.a.RemoveLog(pp)
				}
				procs := u.procs[:0:0]
				for _, x := range u.procs {
					if x.ID != pp.ID {
						procs = append(procs, x)
					}
				}
				u.procs = procs
				u.saveProcs()
				id := ""
				if len(procs) > 0 {
					id = procs[0].ID
				}
				u.selectProc(id)
			})
		}
		if u.btnOpen.Clicked(gtx) {
			day := u.day
			go u.a.OpenLog(pp, day)
		}
		if u.btnDeleteDay.Clicked(gtx) {
			day := u.day
			msg := day + " 로그 파일을 삭제할까요?"
			if day == u.today {
				msg = "오늘 로그를 비울까요? (실행 중이면 이후 로그는 계속 쌓입니다)"
			}
			u.confirm(msg, func() {
				u.a.DeleteDay(pp, day)
				u.loadDays(true)
			})
		}
	}
	for _, d := range u.dayList {
		if u.click(gtx, u.dayBtns, d.Day) {
			u.day = d.Day
			u.loadDays(false)
			u.loadLog()
		}
	}
	u.updateLog(gtx)
	// 입력이 멈추고 300ms 뒤에 그날 로그 전체에서 검색 (파일을 읽으므로 글자마다 하지 않는다)
	for {
		e, ok := u.search.Update(gtx)
		if !ok {
			break
		}
		if _, ok := e.(widget.ChangeEvent); ok {
			u.searchSeq++
			seq := u.searchSeq
			time.AfterFunc(300*time.Millisecond, func() {
				u.post(func() {
					if seq == u.searchSeq {
						u.query = strings.ToLower(strings.TrimSpace(u.search.Text()))
						u.loadLog()
					}
				})
			})
		}
	}

	// Ctrl+F (Windows) / Cmd+F (mac) → 지금 화면의 검색창으로
	for {
		_, ok := gtx.Event(key.Filter{Name: "F", Required: key.ModShortcut})
		if !ok {
			break
		}
		ed := &u.search
		if u.view == viewPorts {
			ed = &u.portQ
		}
		gtx.Execute(key.FocusCmd{Tag: ed})
		ed.SetCaret(ed.Len(), 0)
	}

	// 포트
	if u.btnPortRefresh.Clicked(gtx) {
		u.loadPorts()
	}
	for _, pt := range u.ports {
		if u.click(gtx, u.killBtns, portKey(pt)) {
			pt := pt
			u.confirm(strconv.Itoa(pt.Port)+" 포트의 "+pt.Name+" (PID "+strconv.Itoa(pt.PID)+") 를 강제 종료할까요?", func() {
				go func() {
					if err := u.a.KillPid(pt.PID); err != "" {
						alert("종료 실패: " + err)
					}
					u.post(u.loadPorts)
				}()
			})
		}
	}

}

// 추가 / 수정 창의 버튼 처리
func (u *UI) updateForm(gtx C) {
	if u.btnCancel.Clicked(gtx) {
		u.formOpen = false
	}
	if u.btnSave.Clicked(gtx) {
		u.saveForm()
	}
	if u.btnPickDir.Clicked(gtx) {
		go func() {
			if dir, err := dialog.Directory().Title("작업 폴더").Browse(); err == nil {
				u.post(func() { u.fCwd.SetText(dir) })
			}
		}()
	}
	// 로그 파일 찾기: 입력된 값 → 작업 폴더/이름.log 순으로 기본 위치를 잡아 준다
	// 이미 있는 파일을 고르면 "대치할까요?" 를 묻지만, 실제로는 지우지 않고 뒤에 이어 쓴다
	if u.btnPickLog.Clicked(gtx) {
		name := strings.TrimSpace(u.fName.Text())
		if name == "" {
			name = "app"
		}
		def := strings.TrimSpace(u.fLogFile.Text())
		if def == "" {
			def = filepath.Join(strings.TrimSpace(u.fCwd.Text()), name+".log")
		}
		go func() {
			d := dialog.File().Title("로그 파일").Filter("로그", "log", "txt").SetStartFile(filepath.Base(def))
			if dir := filepath.Dir(def); dir != "." {
				d = d.SetStartDir(dir)
			}
			if file, err := d.Save(); err == nil {
				u.post(func() { u.fLogFile.SetText(file) })
			}
		}()
	}
}

// click 목록 항목처럼 여러 개인 버튼 (key 별로 Clickable 을 만들어 둔다)
func (u *UI) click(gtx C, m map[string]*widget.Clickable, key string) bool {
	c := m[key]
	if c == nil {
		c = new(widget.Clickable)
		m[key] = c
	}
	return c.Clicked(gtx)
}

func portKey(p Port) string { return strconv.Itoa(p.PID) + ":" + strconv.Itoa(p.Port) + ":" + p.Addr }

// ===== 그리기 =====

func (u *UI) layout(gtx C) {
	u.update(gtx)
	paint.Fill(gtx.Ops, colBg)
	under := gtx
	if u.formOpen {
		under = gtx.Disabled() // 창이 떠 있는 동안 뒤 화면은 누를 수 없게
	}
	layout.Flex{}.Layout(under,
		layout.Rigid(u.layoutSide),
		layout.Rigid(func(gtx C) D { return vline(gtx) }),
		layout.Flexed(1, func(gtx C) D {
			if u.view == viewPorts {
				return u.layoutPorts(gtx)
			}
			if len(u.procs) == 0 {
				return u.layoutEmpty(gtx)
			}
			return u.layoutLog(gtx)
		}),
	)
	if u.formOpen {
		paint.FillShape(gtx.Ops, color.NRGBA{A: 0x99}, clip.Rect{Max: gtx.Constraints.Max}.Op())
		layout.Center.Layout(gtx, u.layoutForm)
	}
}

// 왼쪽: 포트 관리 + 등록된 명령 목록
func (u *UI) layoutSide(gtx C) D {
	w := gtx.Dp(240)
	gtx.Constraints = layout.Exact(image.Pt(w, gtx.Constraints.Max.Y))
	paint.FillShape(gtx.Ops, colPanel, clip.Rect{Max: gtx.Constraints.Max}.Op())
	return layout.Inset{Top: 16, Bottom: 16, Left: 12, Right: 12}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				l := u.label(18, colText, "k-term-runner")
				l.Font.Weight = font.Bold
				return layout.Inset{Left: 4, Bottom: 12}.Layout(gtx, l.Layout)
			}),
			layout.Rigid(func(gtx C) D {
				k := btnNormal
				if u.view == viewPorts {
					k = btnActive
				}
				return u.button(gtx, &u.btnPorts, "포트 관리", k, true, true)
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 16, Bottom: 6, Left: 4}.Layout(gtx, u.label(12, colMuted, "명령").Layout)
			}),
			layout.Flexed(1, func(gtx C) D {
				if len(u.procs) == 0 {
					return layout.Inset{Left: 4, Top: 4}.Layout(gtx, u.label(12, colMuted, "아직 등록된 명령이 없습니다").Layout)
				}
				return material.List(u.th, &u.procList).Layout(gtx, len(u.procs), func(gtx C, i int) D {
					return u.layoutProcRow(gtx, u.procs[i])
				})
			}),
			layout.Rigid(layout.Spacer{Height: 12}.Layout),
			layout.Rigid(func(gtx C) D { return u.button(gtx, &u.btnAdd, "+ 명령 추가", btnNormal, true, true) }),
		)
	})
}

func (u *UI) layoutProcRow(gtx C, p Proc) D {
	c := u.procBtns[p.ID]
	if c == nil {
		c = new(widget.Clickable)
		u.procBtns[p.ID] = c
	}
	active, on := p.ID == u.currentID && u.view == viewLog, u.running[p.ID]
	return c.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx C) D {
				sz := gtx.Constraints.Min
				if active || c.Hovered() {
					paint.FillShape(gtx.Ops, colHover, clip.UniformRRect(image.Rectangle{Max: sz}, gtx.Dp(6)).Op(gtx.Ops))
				}
				if active {
					paint.FillShape(gtx.Ops, colAccent, clip.Rect{Max: image.Pt(gtx.Dp(2), sz.Y)}.Op())
				}
				return D{Size: sz}
			}),
			layout.Stacked(func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Inset{Top: 8, Bottom: 8, Left: 10, Right: 10}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							state, sc := "중지됨", colMuted
							if on {
								state, sc = "실행 중", colRun
							}
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx C) D { return dot(gtx, sc) }),
								layout.Rigid(layout.Spacer{Width: 8}.Layout),
								layout.Flexed(1, func(gtx C) D {
									l := u.label(13, colText, p.Name)
									l.Font.Weight = font.SemiBold
									l.MaxLines = 1
									return l.Layout(gtx)
								}),
								layout.Rigid(u.label(11, sc, state).Layout),
							)
						}),
						layout.Rigid(func(gtx C) D {
							l := u.label(11, colMuted, p.Cmd)
							l.Font.Typeface = monoFace
							l.MaxLines = 1
							return layout.Inset{Top: 2, Left: 16}.Layout(gtx, l.Layout)
						}),
					)
				})
			}),
		)
	})
}

// 명령이 하나도 없을 때
func (u *UI) layoutEmpty(gtx C) D {
	return layout.Center.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				l := u.label(18, colText, "등록된 명령이 없습니다")
				l.Font.Weight = font.Bold
				return l.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Rigid(func(gtx C) D {
				l := u.label(13, colMuted, "java -jar app.jar 처럼 자주 띄우는 명령을 등록하면\n여기서 시작·중지하고 일자별 로그를 볼 수 있습니다.")
				l.Alignment = text.Middle
				return l.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: 16}.Layout),
			layout.Rigid(func(gtx C) D { return u.button(gtx, &u.btnAddEmpty, "+ 명령 추가", btnPrimary, true, false) }),
		)
	})
}

// 오른쪽: 선택한 명령의 로그
func (u *UI) layoutLog(gtx C) D {
	p := u.current()
	if p == nil {
		return layout.Center.Layout(gtx, u.label(13, colMuted, "왼쪽에서 명령을 선택하세요").Layout)
	}
	on := u.running[p.ID]
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		// 헤더: 이름 / 명령 / 폴더 + 버튼
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 16, Bottom: 12, Left: 20, Right: 20}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Start}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx C) D {
										l := u.label(18, colText, p.Name)
										l.Font.Weight = font.Bold
										l.MaxLines = 1
										return l.Layout(gtx)
									}),
									layout.Rigid(layout.Spacer{Width: 10}.Layout),
									layout.Rigid(func(gtx C) D {
										if on {
											return badge(gtx, u, "실행 중", colRun)
										}
										return badge(gtx, u, "중지됨", colMuted)
									}),
								)
							}),
							layout.Rigid(func(gtx C) D {
								l := u.label(12, colText, p.Cmd)
								l.Font.Typeface = monoFace
								l.MaxLines = 1
								return layout.Inset{Top: 6}.Layout(gtx, l.Layout)
							}),
							layout.Rigid(func(gtx C) D {
								cwd := p.Cwd
								if cwd == "" {
									cwd = "홈 폴더"
								}
								l := u.label(12, colMuted, "폴더  "+cwd)
								l.MaxLines = 1
								return layout.Inset{Top: 4}.Layout(gtx, l.Layout)
							}),
						)
					}),
					layout.Rigid(func(gtx C) D {
						// 지금 할 수 있는 동작 하나만 강조: 중지 상태 → 시작, 실행 중 → 재시작
						startK, restartK := btnPrimary, btnNormal
						if on {
							startK, restartK = btnNormal, btnPrimary
						}
						return hbox(gtx, 6,
							func(gtx C) D { return u.button(gtx, &u.btnStart, "▶ 시작", startK, !on, false) },
							func(gtx C) D { return u.button(gtx, &u.btnStop, "■ 중지", btnDanger, on, false) },
							func(gtx C) D { return u.button(gtx, &u.btnRestart, "재시작", restartK, true, false) },
							func(gtx C) D { return u.button(gtx, &u.btnEdit, "수정", btnNormal, true, false) },
							// 실행 중에는 삭제 불가 (먼저 중지)
							func(gtx C) D { return u.button(gtx, &u.btnRemove, "삭제", btnDanger, !on, false) },
						)
					}),
				)
			})
		}),
		layout.Rigid(hline),
		// 날짜 버튼: 하루치를 골라서 아래에 그날 로그만 표시
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 10, Left: 20, Right: 20}.Layout(gtx, func(gtx C) D {
				return u.dayListW.Layout(gtx, len(u.dayList), func(gtx C, i int) D {
					d := u.dayList[i]
					c := u.dayBtns[d.Day]
					if c == nil {
						c = new(widget.Clickable)
						u.dayBtns[d.Day] = c
					}
					k := btnNormal
					if d.Day == u.day {
						k = btnActive
					}
					return layout.Inset{Right: 6}.Layout(gtx, func(gtx C) D {
						return u.button(gtx, c, u.dayLabel(d.Day)+"  "+size(d.Size), k, true, false)
					})
				})
			})
		}),
		// 검색 + 정렬 / 파일 열기 / 날짜 삭제
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 8, Bottom: 10, Left: 20, Right: 20}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
						return u.input(gtx, &u.search, "로그 검색 (그날 로그 전체에서)", false)
					}),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Rigid(u.label(12, colMuted, u.scope()).Layout),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Rigid(func(gtx C) D {
						fold := "모두 접기"
						if u.log.foldAll {
							fold = "모두 펼치기"
						}
						return hbox(gtx, 6,
							// 스택트레이스처럼 딸린 줄을 한 번에 접기 / 펼치기 (검색 중에는 묶지 않음)
							func(gtx C) D { return u.button(gtx, &u.log.btnFold, fold, btnNormal, u.query == "", false) },
							func(gtx C) D { return u.button(gtx, &u.btnOpen, "파일 열기", btnNormal, true, false) },
							func(gtx C) D {
								return u.button(gtx, &u.btnDeleteDay, "이 날짜 로그 삭제", btnDanger, true, false)
							},
						)
					}),
				)
			})
		}),
		// 로그
		layout.Flexed(1, func(gtx C) D {
			paint.FillShape(gtx.Ops, colLogBg, clip.Rect{Max: gtx.Constraints.Max}.Op())
			gtx.Constraints.Min = gtx.Constraints.Max
			return layout.Inset{Top: 8, Bottom: 8}.Layout(gtx, u.layoutLines)
		}),
		layout.Rigid(hline),
		layout.Rigid(u.layoutFooter),
	)
}

// 하단: 줄 수 / 인코딩 / 실시간 추적 상태
func (u *UI) layoutFooter(gtx C) D {
	p := u.current()
	count := strconv.Itoa(len(u.lines)) + "줄"
	if u.cut {
		count += " (앞부분 생략: 끝 2MB 만 표시. 전체는 검색 / 파일 열기로)"
	}
	if u.query != "" {
		count = strconv.Itoa(u.matched) + "건 일치"
		if u.matched > len(u.lines) {
			count += " (최근 " + strconv.Itoa(len(u.lines)) + "건만 표시)"
		}
	}
	enc := strings.ToUpper(p.Encoding)
	if enc == "" {
		enc = "UTF-8"
	}
	edge := u.atEdge()
	live, lc := "● 실시간", colRun
	switch {
	case u.day != u.today:
		live, lc = "지난 로그", colMuted
	case !edge:
		live, lc = "자동 스크롤 멈춤", colWarn
	}
	return layout.Inset{Top: 6, Bottom: 6, Left: 20, Right: 20}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(u.label(12, colMuted, count).Layout),
			// 선택한 줄 수 + 복사
			layout.Rigid(func(gtx C) D {
				lo, hi, ok := u.selRange()
				if !ok {
					return D{}
				}
				return layout.Inset{Left: 14}.Layout(gtx, func(gtx C) D {
					return hbox(gtx, 8,
						u.label(12, colAccent, strconv.Itoa(hi.line-lo.line+1)+"줄 선택").Layout,
						func(gtx C) D { return u.button(gtx, &u.log.btnCopy, "복사 ("+shortcut+"+C)", btnNormal, true, false) },
					)
				})
			}),
			layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
			layout.Rigid(u.label(12, colMuted, enc).Layout),
			layout.Rigid(layout.Spacer{Width: 14}.Layout),
			layout.Rigid(u.label(12, lc, live).Layout),
			layout.Rigid(func(gtx C) D {
				if edge {
					return D{}
				}
				return layout.Inset{Left: 10}.Layout(gtx, func(gtx C) D {
					return u.button(gtx, &u.log.btnToEdge, "맨 아래로 ↓", btnNormal, true, false)
				})
			}),
		)
	})
}

// 포트 관리 화면
func (u *UI) layoutPorts(gtx C) D {
	q := strings.ToLower(strings.TrimSpace(u.portQ.Text()))
	var shown []Port
	for _, p := range u.ports {
		if q == "" || strings.Contains(strings.ToLower(strconv.Itoa(p.Port)+" "+strconv.Itoa(p.PID)+" "+p.Name+" "+p.Addr), q) {
			shown = append(shown, p)
		}
	}
	cols := []int{90, 200, 90} // 포트 / 주소 / PID 칸 너비 (dp). 나머지는 프로세스 이름
	row := func(gtx C, cells []layout.Widget, last layout.Widget) D {
		children := []layout.FlexChild{}
		for i, c := range cells {
			if i < len(cols) {
				w := cols[i]
				c := c
				children = append(children, layout.Rigid(func(gtx C) D {
					gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(unit.Dp(w)), gtx.Constraints.Max.Y))
					gtx.Constraints.Min.Y = 0
					return c(gtx)
				}))
			} else {
				children = append(children, layout.Flexed(1, c))
			}
		}
		children = append(children, layout.Rigid(last))
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
	}
	cell := func(s string, col color.NRGBA) layout.Widget {
		l := u.label(13, col, s)
		l.MaxLines = 1
		return l.Layout
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 16, Bottom: 12, Left: 20, Right: 20}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								l := u.label(18, colText, "포트 관리")
								l.Font.Weight = font.Bold
								return l.Layout(gtx)
							}),
							layout.Rigid(func(gtx C) D {
								return layout.Inset{Top: 4}.Layout(gtx, u.label(12, colMuted, "열린 포트 (LISTEN)").Layout)
							}),
						)
					}),
					layout.Rigid(func(gtx C) D { return u.button(gtx, &u.btnPortRefresh, "새로고침", btnNormal, true, false) }),
				)
			})
		}),
		layout.Rigid(hline),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 10, Bottom: 10, Left: 20, Right: 20}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
				return u.input(gtx, &u.portQ, "포트 / 프로세스 이름 / PID 검색", false)
			})
		}),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: 20, Right: 20, Bottom: 6}.Layout(gtx, func(gtx C) D {
				return row(gtx, []layout.Widget{cell("포트", colMuted), cell("주소", colMuted), cell("PID", colMuted), cell("프로세스", colMuted)},
					func(gtx C) D { return D{Size: image.Pt(gtx.Dp(70), 0)} })
			})
		}),
		layout.Rigid(hline),
		layout.Flexed(1, func(gtx C) D {
			msg := u.portMsg
			if msg == "" && len(shown) == 0 {
				msg = "열린 포트가 없습니다"
				if q != "" {
					msg = "일치하는 포트가 없습니다"
				}
			}
			if msg != "" {
				return layout.Inset{Top: 16, Left: 20}.Layout(gtx, u.label(13, colMuted, msg).Layout)
			}
			return material.List(u.th, &u.portListW).Layout(gtx, len(shown), func(gtx C, i int) D {
				p := shown[i]
				c := u.killBtns[portKey(p)]
				if c == nil {
					c = new(widget.Clickable)
					u.killBtns[portKey(p)] = c
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Inset{Top: 6, Bottom: 6, Left: 20, Right: 20}.Layout(gtx, func(gtx C) D {
							return row(gtx, []layout.Widget{
								cell(strconv.Itoa(p.Port), colText), cell(p.Addr, colMuted), cell(strconv.Itoa(p.PID), colMuted), cell(p.Name, colText),
							}, func(gtx C) D { return u.button(gtx, c, "종료", btnDanger, true, false) })
						})
					}),
					layout.Rigid(hline),
				)
			})
		}),
	)
}

// 명령 추가 / 수정 창
func (u *UI) layoutForm(gtx C) D {
	gtx.Constraints.Max.X = min(gtx.Constraints.Max.X-gtx.Dp(40), gtx.Dp(600))
	gtx.Constraints.Max.Y -= gtx.Dp(40)
	gtx.Constraints.Min = image.Point{}
	title := "명령 추가"
	if u.editingID != "" {
		title = "명령 수정"
	}
	field := func(label string, w layout.Widget) layout.Widget {
		return func(gtx C) D {
			return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return layout.Inset{Bottom: 6}.Layout(gtx, u.label(12, colMuted, label).Layout) }),
					layout.Rigid(w),
				)
			})
		}
	}
	withPick := func(ed *widget.Editor, hint string, b *widget.Clickable) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return u.input(gtx, ed, hint, false) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(func(gtx C) D { return u.button(gtx, b, "찾기", btnNormal, true, false) }),
			)
		}
	}
	small := func(ed *widget.Editor, hint string) layout.Widget {
		return func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(70), gtx.Constraints.Max.Y))
			gtx.Constraints.Min.Y = 0
			return u.input(gtx, ed, hint, false)
		}
	}
	items := []layout.Widget{
		func(gtx C) D {
			l := u.label(18, colText, title)
			l.Font.Weight = font.Bold
			return layout.Inset{Bottom: 16}.Layout(gtx, l.Layout)
		},
	}
	if u.editingID != "" && u.running[u.editingID] {
		items = append(items, func(gtx C) D {
			return layout.Inset{Bottom: 12}.Layout(gtx, u.label(12, colWarn, "실행 중입니다. 변경 사항은 다음 실행부터 적용됩니다.").Layout)
		})
	}
	items = append(items,
		field("이름", func(gtx C) D { return u.input(gtx, &u.fName, "api-server", false) }),
		field("명령", func(gtx C) D { return u.input(gtx, &u.fCmd, "java -jar app.jar --spring.profiles.active=dev", true) }),
		field("작업 폴더 (선택)", withPick(&u.fCwd, "비우면 홈 폴더", &u.btnPickDir)),
		field("로그 파일: 경로 + 파일 이름 (선택)", withPick(&u.fLogFile, "비우면 기본 위치 (앱 데이터 폴더/logs)", &u.btnPickLog)),
		field("로그 자동 정리 (1분마다 확인, 날짜가 바뀌면 일자별 파일로 나눔)", func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(small(&u.fMax, "50")),
				layout.Rigid(u.label(13, colText, "  MB 넘으면 나누기,   ").Layout),
				layout.Rigid(small(&u.fKeep, "7")),
				layout.Rigid(u.label(13, colText, "  일치 보관").Layout),
			)
		}),
		field("출력 인코딩", func(gtx C) D {
			radio := func(key, label string) layout.Widget {
				r := material.RadioButton(u.th, &u.fEnc, key, label)
				r.Color, r.IconColor = colText, colAccent
				return r.Layout
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(radio("utf-8", "UTF-8")),
				layout.Rigid(layout.Spacer{Width: 16}.Layout),
				layout.Rigid(radio("euc-kr", "EUC-KR (한글 Windows 에서 깨질 때)")),
			)
		}),
	)
	if u.formErr != "" {
		items = append(items, func(gtx C) D { return layout.Inset{Bottom: 8}.Layout(gtx, u.label(12, colError, u.formErr).Layout) })
	}
	items = append(items, func(gtx C) D {
		return layout.Flex{}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
			layout.Rigid(func(gtx C) D {
				return hbox(gtx, 8,
					func(gtx C) D { return u.button(gtx, &u.btnCancel, "취소", btnNormal, true, false) },
					func(gtx C) D { return u.button(gtx, &u.btnSave, "저장", btnPrimary, true, false) },
				)
			}),
		)
	})
	return box(gtx, colPanel, colLine, 10, func(gtx C) D {
		return layout.UniformInset(24).Layout(gtx, func(gtx C) D {
			return u.formList.Layout(gtx, len(items), func(gtx C, i int) D { return items[i](gtx) })
		})
	})
}

// ===== 그리기 도우미 =====

func (u *UI) label(sz unit.Sp, col color.NRGBA, s string) material.LabelStyle {
	l := material.Label(u.th, sz, s)
	l.Color = col
	return l
}

func (u *UI) dayLabel(d string) string {
	if d == u.today {
		return "오늘"
	}
	return d
}

// 검색창 옆 안내: 검색이 화면 일부가 아니라 그날 로그 전체에서 된다는 걸 보여준다
func (u *UI) scope() string {
	for _, d := range u.dayList {
		if d.Day == u.day {
			if u.query != "" {
				return u.dayLabel(d.Day) + " 전체에서 검색"
			}
			return u.dayLabel(d.Day) + " · " + size(d.Size)
		}
	}
	return ""
}

func size(n int64) string {
	if n >= 1024*1024 {
		return strconv.FormatFloat(float64(n)/1024/1024, 'f', 1, 64) + "MB"
	}
	return strconv.FormatInt((n+1023)/1024, 10) + "KB"
}

// button 높이 32, 모서리 6 의 버튼. full = 가로 꽉 채우기
func (u *UI) button(gtx C, c *widget.Clickable, label string, k btnKind, enabled, full bool) D {
	if !enabled {
		gtx = gtx.Disabled()
	}
	return c.Layout(gtx, func(gtx C) D {
		bg, fg, border := color.NRGBA{}, colText, colLine
		hover := c.Hovered() && enabled
		switch k {
		case btnPrimary:
			bg, fg, border = colAccent, colOnAccent, colAccent
			if hover {
				bg, border = colAccentHv, colAccentHv
			}
		case btnDanger:
			fg = colError
			if hover {
				bg, border = colDangerBg, colError
			}
		case btnActive:
			fg, border = colAccent, colAccent
			if hover {
				bg = colHover
			}
		default:
			if hover {
				bg = colHover
			}
		}
		if !enabled { // 흐리게
			bg.A, fg.A, border.A = bg.A/3, fg.A*2/5, border.A*2/5
		}
		if full {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
		}
		return box(gtx, bg, border, 6, func(gtx C) D {
			gtx.Constraints.Min.Y = gtx.Dp(32)
			l := u.label(13, fg, label)
			l.MaxLines = 1
			if k == btnPrimary {
				l.Font.Weight = font.SemiBold
			}
			return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx C) D {
				return layout.Center.Layout(gtx, l.Layout) // 글자를 세로 가운데로
			})
		})
	})
}

// input 한 줄 입력칸 (포커스되면 파란 테두리)
func (u *UI) input(gtx C, ed *widget.Editor, hint string, mono bool) D {
	border := colLine
	if gtx.Focused(ed) {
		border = colAccent
	}
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return box(gtx, colLogBg, border, 6, func(gtx C) D {
		gtx.Constraints.Min.Y = gtx.Dp(32)
		return layout.Inset{Left: 10, Right: 10}.Layout(gtx, func(gtx C) D {
			return layout.W.Layout(gtx, func(gtx C) D {
				// 가로는 칸 전체(어디를 눌러도 입력), 세로는 글자 높이만 (W 가 가운데로 놓는다)
				gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
				e := material.Editor(u.th, ed, hint)
				e.Color, e.HintColor, e.SelectionColor = colText, fade(colMuted, 0xaa), fade(colAccent, 0x66)
				e.TextSize = 13
				if mono {
					e.Font.Typeface = monoFace
				}
				return e.Layout(gtx)
			})
		})
	})
}

// box 배경 + 테두리 + 둥근 모서리. 크기는 내용(w)에 맞춘다 (Min 을 넘겨받은 만큼 채움)
func box(gtx C, bg, border color.NRGBA, radius unit.Dp, w layout.Widget) D {
	min := gtx.Constraints.Min
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx C) D {
			sz := gtx.Constraints.Min
			rr := clip.UniformRRect(image.Rectangle{Max: sz}, gtx.Dp(radius))
			if bg.A > 0 {
				paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
			}
			if border.A > 0 {
				paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: float32(gtx.Dp(1))}.Op())
			}
			return D{Size: sz}
		}),
		layout.Stacked(func(gtx C) D {
			gtx.Constraints.Min = min
			return w(gtx)
		}),
	)
}

func badge(gtx C, u *UI, s string, col color.NRGBA) D {
	return box(gtx, fade(col, 0x22), fade(col, 0x66), 10, func(gtx C) D {
		return layout.Inset{Top: 2, Bottom: 2, Left: 8, Right: 8}.Layout(gtx, u.label(11, col, s).Layout)
	})
}

func dot(gtx C, col color.NRGBA) D {
	d := gtx.Dp(8)
	paint.FillShape(gtx.Ops, col, clip.Ellipse{Max: image.Pt(d, d)}.Op(gtx.Ops))
	return D{Size: image.Pt(d, d)}
}

func hline(gtx C) D {
	sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(1))
	paint.FillShape(gtx.Ops, colLine, clip.Rect{Max: sz}.Op())
	return D{Size: sz}
}

func vline(gtx C) D {
	sz := image.Pt(gtx.Dp(1), gtx.Constraints.Max.Y)
	paint.FillShape(gtx.Ops, colLine, clip.Rect{Max: sz}.Op())
	return D{Size: sz}
}

// hbox 가로로 간격(gap)을 두고 나란히
func hbox(gtx C, gap unit.Dp, ws ...layout.Widget) D {
	children := make([]layout.FlexChild, 0, len(ws)*2)
	for i, w := range ws {
		if i > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Width: gap}.Layout))
		}
		children = append(children, layout.Rigid(w))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

// windowsFonts Windows 의 맑은 고딕을 직접 읽어서 등록한다
// (시스템 글꼴 자동 검색만으로는 한글이 네모로 나오는 PC 가 있었다)
func windowsFonts() []font.FontFace {
	if runtime.GOOS != "windows" {
		return nil
	}
	var faces []font.FontFace
	for _, name := range []string{"malgun.ttf", "malgunbd.ttf"} {
		b, err := os.ReadFile(filepath.Join(os.Getenv("WINDIR"), "Fonts", name))
		if err != nil {
			continue
		}
		if fs, err := opentype.ParseCollection(b); err == nil {
			faces = append(faces, fs...)
		}
	}
	return faces
}
