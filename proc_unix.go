//go:build !windows

package main

import (
	"errors"
	"os/exec"
	"syscall"
)

// 새 프로세스 그룹으로 만들어서, 중지할 때 쉘 + java 를 한 번에 죽인다
func shellCmd(command string) *exec.Cmd {
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}

func hide(*exec.Cmd) {}

// graceful: SIGTERM (스프링 graceful shutdown), 아니면 SIGKILL
func killTree(pid int, graceful bool) {
	sig := syscall.SIGKILL
	if graceful {
		sig = syscall.SIGTERM
	}
	syscall.Kill(-pid, sig) // 음수 pid = 프로세스 그룹 전체. 이미 죽었으면 에러는 무시
}

// 포트를 비우는 게 목적이라 바로 강제 종료한다
func killPid(pid int) string {
	err := syscall.Kill(pid, syscall.SIGKILL)
	switch {
	case err == nil:
		return ""
	case errors.Is(err, syscall.EPERM):
		return "권한이 없습니다 (다른 사용자/관리자 프로세스)"
	default:
		return err.Error()
	}
}
