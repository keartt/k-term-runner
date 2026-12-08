package main

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

const createNoWindow = 0x08000000

// 검은 콘솔 창이 뜨지 않게 (GUI 앱에서 콘솔 프로그램을 실행하면 창이 깜빡인다)
func hide(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= createNoWindow
}

// Node 의 shell: true 와 같은 방식: cmd.exe /d /s /c "명령"
func shellCmd(command string) *exec.Cmd {
	comspec := os.Getenv("ComSpec")
	if comspec == "" {
		comspec = "cmd.exe"
	}
	cmd := exec.Command(comspec)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /d /s /c "` + command + `"`}
	hide(cmd)
	return cmd
}

// /T: 자식 프로세스까지, /F: 강제 종료 (Windows 는 graceful 없이 바로 강제 종료)
func killTree(pid int, _ bool) {
	cmd := exec.Command("taskkill", "/pid", strconv.Itoa(pid), "/T", "/F")
	hide(cmd)
	cmd.Run()
}

func killPid(pid int) string {
	cmd := exec.Command("taskkill", "/pid", strconv.Itoa(pid), "/T", "/F")
	hide(cmd)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return ""
	}
	return strings.TrimSpace(decodeOEM(out))
}
