// 등록된 명령(java -jar ...)을 자식 프로세스로 실행하고,
// 출력(stdout/stderr)을 로그 파일에 쌓으면서 화면으로도 보낸다.
// 그 밖에 포트 조회/종료를 담당한다.
// 창을 닫아도 트레이에 남아서 프로세스는 계속 돌아간다 (nohup 대용).
// 화면은 Gio(ui.go) 로 직접 그린다 (WebView2 / 브라우저 없이 exe 하나로 뜨게)
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"gioui.org/app"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

//go:embed assets/tray.png
var trayPNG []byte

//go:embed assets/trayTemplate@2x.png
var trayMacPNG []byte

// 사용자 데이터 폴더 (mac: ~/Library/Application Support/k-term-runner, win: %APPDATA%\k-term-runner)
// Electron 버전과 같은 위치라 등록 목록과 로그를 그대로 이어서 쓴다
var (
	dataDir    = filepath.Join(must(os.UserConfigDir()), "k-term-runner")
	configFile = filepath.Join(dataDir, "processes.json") // 등록한 항목 목록
	logDir     = filepath.Join(dataDir, "logs")           // 로그 파일 경로를 따로 지정하지 않은 명령의 로그 위치
)

// 화면에 보낼 때 ANSI 색상 코드(ESC[...m)는 지운다 (터미널이 아니라서 깨져 보이므로)
var ansi = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

const (
	tailBytes   = 2 * 1024 * 1024        // 화면에 처음 불러오는 로그 크기 (그날 로그의 끝부분)
	searchLimit = 5000                   // 검색 결과로 보여 줄 최대 줄 수 (최근 것부터)
	flushEvery  = 100 * time.Millisecond // 로그를 모아서 파일에 쓰고 화면에 보내는 주기
	rotateEvery = time.Minute            // 로그 정리(날짜/크기 확인, 오래된 백업 삭제) 주기
)

// Proc 등록된 명령 하나
type Proc struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Cmd      string `json:"cmd"`
	Cwd      string `json:"cwd"`
	Encoding string `json:"encoding"`
	LogFile  string `json:"logFile"`
	// 로그 자동 정리 (비우면 기본값 50MB, 7일). 화면 입력칸 값을 그대로 저장해서 문자열
	LogMaxMB    string `json:"logMaxMB"`
	LogKeepDays string `json:"logKeepDays"`
}

// 로그 파일 경로: 등록할 때 지정했으면 그 경로, 아니면 기본 위치/<id>.log
func (p Proc) logPath() string {
	if p.LogFile != "" {
		return p.LogFile
	}
	return filepath.Join(logDir, p.ID+".log")
}

type child struct {
	cmd      *exec.Cmd
	done     chan struct{} // 프로세스가 끝나면 닫힌다 (재시작 대기용)
	stopping bool          // 중지를 한 번 눌렀는지 (두 번째는 강제 종료)
}

// App 프로세스 / 로그 / 포트 기능 모음 (화면은 ui.go)
type App struct {
	ui       *UI
	mu       sync.Mutex
	children map[string]*child // 실행 중인 프로세스: id → child

	// 로그는 바로 쓰지 않고 모아 두었다가 100ms 마다 한 번에 파일에 쓰고 화면에 보낸다
	// (스프링이 로그를 쏟아내면 출력 조각이 초당 수천 개 → 조각마다 파일 쓰기 + 화면 전송을 하면 버벅임)
	pmu     sync.Mutex
	pending map[string]*pendingLog // id → 아직 안 쓴 로그
	fileMu  sync.Mutex             // 파일 쓰기 / 정리 / 읽기가 겹치지 않게
}

type pendingLog struct {
	p    Proc
	text strings.Builder
}

func main() {
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		log.Fatal(err)
	}
	// 두 번 실행하면 프로세스 관리가 꼬이므로 하나만 뜨게 한다 → 이미 떠 있으면 그 창을 보여 주고 끝
	showCh, ok := singleInstance()
	if !ok {
		return
	}
	// mac 에서 Finder/Dock 으로 실행한 앱은 PATH 가 /usr/bin:/bin 정도뿐이라
	// brew, docker, sdkman 으로 깐 java 등을 못 찾는다 → 로그인 쉘의 PATH 를 가져와서 쓴다
	if runtime.GOOS == "darwin" {
		loadLoginPath()
	}

	a := &App{children: map[string]*child{}, pending: map[string]*pendingLog{}}
	a.ui = newUI(a)
	a.rotateAll() // 앱을 켤 때 한 번 (어제 로그를 날짜 파일로 옮기기 등)

	go func() {
		for range showCh {
			a.ui.show()
		}
	}()
	go func() {
		flushT, rotateT := time.NewTicker(flushEvery), time.NewTicker(rotateEvery)
		for {
			select {
			case <-flushT.C:
				a.flush()
			case <-rotateT.C:
				a.rotateAll()
			}
		}
	}()

	startTray(a)
	a.ui.show()
	app.Main() // 화면 이벤트 루프 (돌려주지 않는다. 종료는 quit)
}

// quit 실행 중인 프로세스를 모두 중지하고 종료 (트레이 메뉴 "종료")
// 앱 없이도 계속 돌아야 하면 OS 서비스(launchd, NSSM)로
func (a *App) quit() {
	a.mu.Lock()
	for _, c := range a.children {
		killTree(c.cmd.Process.Pid, true)
	}
	a.mu.Unlock()
	a.flush() // 모아 둔 로그를 파일에 남기고 종료
	os.Exit(0)
}

func loadLoginPath() {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/zsh"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, shell, "-ilc", "echo __PATH__$PATH").Output()
	if _, path, ok := strings.Cut(string(out), "__PATH__"); ok {
		os.Setenv("PATH", strings.TrimSpace(strings.SplitN(path, "\n", 2)[0]))
	}
}

// ===== 등록 목록 =====

func (a *App) List() []Proc {
	procs := []Proc{}
	if b, err := os.ReadFile(configFile); err == nil { // 없으면 처음 실행
		json.Unmarshal(b, &procs)
	}
	return procs
}

func (a *App) Save(procs []Proc) error {
	b, err := json.MarshalIndent(procs, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(configFile, b, 0o644)
}

// Running 실행 중인 id 목록 (화면을 새로 열었을 때 상태 복원용)
func (a *App) Running() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	ids := []string{}
	for id := range a.children {
		ids = append(ids, id)
	}
	return ids
}

// ===== 프로세스 =====

func (a *App) emitStatus(id string, running bool) {
	a.ui.onStatus(id, running)
}

func (a *App) Start(p Proc) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.children[p.ID]; ok {
		return // 이미 실행 중
	}

	write := func(text string) { a.writeLog(p, text) }
	fail := func(msg string) { write("[k-term] 실행 실패: " + msg + "\n") }

	write(fmt.Sprintf("\n[k-term] %s 시작: %s\n", now(), p.Cmd))

	cwd := p.Cwd
	if cwd == "" {
		cwd, _ = os.UserHomeDir()
	}
	if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
		fail("작업 폴더가 없습니다 → " + cwd)
		return
	}

	// "java -jar app.jar --옵션" 을 그대로 쓰기 위해 쉘로 실행 (입력은 쓰지 않음)
	cmd := shellCmd(p.Cmd)
	cmd.Dir = cwd
	stdout, _ := cmd.StdoutPipe()
	stderr, _ := cmd.StderrPipe()
	if err := cmd.Start(); err != nil {
		fail(err.Error())
		return
	}
	c := &child{cmd: cmd, done: make(chan struct{})}
	a.children[p.ID] = c
	a.emitStatus(p.ID, true)

	var wg sync.WaitGroup
	for _, r := range []io.Reader{stdout, stderr} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pump(r, p.Encoding, write)
		}()
	}
	// 프로세스가 끝난 경우 (정상 종료, 중지, 크래시 모두)
	// 출력 파이프를 다 읽은 뒤에 Wait 한다. 명령 안에서 백그라운드(&)로 띄운 프로세스가
	// 파이프를 계속 잡고 있으면 그 프로세스가 끝날 때까지 "종료" 가 늦게 찍힌다
	go func() {
		wg.Wait()
		cmd.Wait()
		a.mu.Lock()
		delete(a.children, p.ID)
		a.mu.Unlock()
		write(fmt.Sprintf("[k-term] %s 종료 (%s)\n", now(), cmd.ProcessState))
		a.emitStatus(p.ID, false)
		close(c.done)
	}()
}

// pump 출력을 읽어서 UTF-8 문자열로 바꿔 write 로 넘긴다
// 한글 Windows 의 java 는 파이프로 출력할 때 MS949(euc-kr) 로 내보내는 경우가 많아 인코딩을 고를 수 있게 했다
// (transform.Reader 가 바이트 중간에서 잘린 한글을 다음 읽기와 이어 붙여 준다)
func pump(r io.Reader, encoding string, write func(string)) {
	var dec transform.Transformer = unicode.UTF8.NewDecoder()
	if encoding == "euc-kr" {
		dec = korean.EUCKR.NewDecoder()
	}
	tr := transform.NewReader(r, dec)
	buf := make([]byte, 32*1024)
	pending := "" // 끝에서 잘린 색상 코드(ESC[3...)는 다음 조각과 합쳐서 지운다
	for {
		n, err := tr.Read(buf)
		s := pending + string(buf[:n])
		pending = ""
		if i := strings.LastIndexByte(s, 0x1b); err == nil && i >= 0 && len(s)-i < 32 {
			if loc := ansi.FindStringIndex(s[i:]); loc == nil || loc[0] != 0 {
				s, pending = s[:i], s[i:]
			}
		}
		if s != "" {
			write(ansi.ReplaceAllString(s, ""))
		}
		if err != nil {
			return
		}
	}
}

// Stop 프로세스 중지 (쉘로 띄웠기 때문에 자식(java)까지 같이 죽인다)
// mac: 첫 번째는 SIGTERM (스프링 graceful shutdown), 한 번 더 누르면 SIGKILL
func (a *App) Stop(id string) {
	a.mu.Lock()
	c := a.children[id]
	if c == nil {
		a.mu.Unlock()
		return
	}
	graceful := !c.stopping
	c.stopping = true
	a.mu.Unlock()
	killTree(c.cmd.Process.Pid, graceful)
}

// Restart 완전히 종료된 뒤에 다시 시작 (포트 충돌 방지)
func (a *App) Restart(p Proc) {
	a.mu.Lock()
	c := a.children[p.ID]
	a.mu.Unlock()
	if c == nil {
		a.Start(p)
		return
	}
	go func() {
		<-c.done
		a.Start(p)
	}()
	a.Stop(p.ID)
}

// ===== 로그 쓰기 / 정리 =====

func (a *App) writeLog(p Proc, text string) {
	a.pmu.Lock()
	defer a.pmu.Unlock()
	b := a.pending[p.ID]
	if b == nil {
		b = &pendingLog{p: p}
		a.pending[p.ID] = b
	}
	b.text.WriteString(text)
}

// flush 모아 둔 로그를 파일에 쓰고 화면에 보낸다
// 쓸 때마다 파일을 열고 닫아서, 실행 중에도 정리(파일 옮기기)를 할 수 있다 (Windows 는 열려 있는 파일을 못 옮김)
func (a *App) flush() {
	a.fileMu.Lock()
	defer a.fileMu.Unlock()
	a.pmu.Lock()
	batch := a.pending
	a.pending = map[string]*pendingLog{}
	a.pmu.Unlock()

	for id, b := range batch {
		path, text := b.p.logPath(), b.text.String()
		rollDay(path, b.p.LogKeepDays, time.Now()) // 자정을 넘겼으면 어제 로그는 날짜 파일로
		os.MkdirAll(filepath.Dir(path), 0o755)     // 지정한 로그 폴더가 없으면 만든다
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err == nil {
			_, err = f.WriteString(text)
			f.Close()
		}
		if err != nil {
			text += "[k-term] 로그 파일 쓰기 실패: " + err.Error() + "\n" // 화면에는 계속 보낸다
		}
		a.ui.onLog(id, text)
	}
}

// rotateAll 등록된 명령의 로그를 정리한다 (logs.go 의 rotate)
func (a *App) rotateAll() {
	a.flush() // 모아 둔 로그를 먼저 이전 파일에 쓴다
	for _, p := range a.List() {
		a.fileMu.Lock()
		moved := rotate(p.logPath(), p.LogMaxMB, p.LogKeepDays, time.Now())
		a.fileMu.Unlock()
		if moved != "" {
			a.writeLog(p, fmt.Sprintf("[k-term] %s 로그가 최대 크기를 넘어 정리함 → %s\n", now(), moved))
		}
	}
}

// ===== 일자별 로그 (명령마다 로그 파일 경로가 달라서 명령 정보 p 를 받는다) =====

func today() string { return time.Now().Format(dayLayout) }

// Days 로그가 있는 날짜 목록 (최신순, 오늘은 항상 맨 앞)
func (a *App) Days(p Proc) []Day {
	a.flush()
	return days(p.logPath(), time.Now())
}

type LogText struct {
	Text string `json:"text"`
	Cut  bool   `json:"cut"` // 앞부분이 잘렸는지 (전체는 파일 열기 / 검색으로)
}

// ReadLog 그날 로그의 마지막 2MB 만 읽는다 (파일이 GB 단위로 커져도 앱이 느려지지 않게)
func (a *App) ReadLog(p Proc, day string) LogText {
	a.flush()
	a.fileMu.Lock()
	defer a.fileMu.Unlock()
	text, cut := readTail(dayFiles(p.logPath(), day, time.Now()), tailBytes)
	return LogText{text, cut}
}

type SearchResult struct {
	Lines []string `json:"lines"`
	Total int      `json:"total"` // 전체 일치 수 (Lines 는 최근 5000 줄까지만)
}

// Search 그날 로그 전체(화면에 없는 앞부분 포함)에서 검색
func (a *App) Search(p Proc, day, query string) SearchResult {
	a.flush()
	a.fileMu.Lock()
	defer a.fileMu.Unlock()
	lines, total := search(dayFiles(p.logPath(), day, time.Now()), query, searchLimit)
	return SearchResult{lines, total}
}

// DeleteDay 그날 로그 삭제. 오늘이면 지금 쓰는 파일은 비운다 (실행 중이어도 됨)
func (a *App) DeleteDay(p Proc, day string) {
	a.pmu.Lock()
	if day == today() {
		delete(a.pending, p.ID) // 아직 안 쓴 로그도 버린다
	}
	a.pmu.Unlock()
	a.fileMu.Lock()
	defer a.fileMu.Unlock()
	for _, f := range dayFiles(p.logPath(), day, time.Now()) {
		if f == p.logPath() {
			os.Truncate(f, 0)
		} else {
			os.Remove(f)
		}
	}
}

// RemoveLog 명령을 삭제할 때 로그 파일과 백업을 모두 지운다
func (a *App) RemoveLog(p Proc) {
	a.fileMu.Lock()
	defer a.fileMu.Unlock()
	os.Remove(p.logPath())
	for _, b := range backups(p.logPath()) {
		os.Remove(b.path)
	}
}

// OpenLog 그날 로그 파일을 OS 기본 프로그램으로 연다 (화면에는 끝부분만 들고 있으므로)
func (a *App) OpenLog(p Proc, day string) error {
	a.flush()
	files := dayFiles(p.logPath(), day, time.Now())
	if len(files) == 0 {
		return nil
	}
	return openPath(files[len(files)-1])
}

// ===== 포트 =====

func (a *App) Ports() ([]Port, error) { return listPorts() }

// KillPid 실패하면 에러 메시지, 성공하면 빈 문자열
func (a *App) KillPid(pid int) string { return killPid(pid) }

func now() string { return time.Now().Format("2006-01-02 15:04:05") }

func must[T any](v T, err error) T {
	if err != nil {
		log.Fatal(err)
	}
	return v
}
