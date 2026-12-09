package main

/*
#include <dispatch/dispatch.h>
extern void trayStartMain(void*);
static void trayRunOnMain(void) { dispatch_async_f(dispatch_get_main_queue(), NULL, trayStartMain); }
*/
import "C"

import (
	"os/exec"
	"unsafe"

	"fyne.io/systray"
)

var trayStart func()

// mac 메뉴바 아이콘은 화면(Gio)과 같은 메인 스레드 루프를 쓴다 → 시작만 메인 스레드에서
func startTray(a *App) {
	start, _ := systray.RunWithExternalLoop(func() {
		systray.SetTemplateIcon(trayMacPNG, trayMacPNG) // 다크/라이트 모드에 맞춰 색이 바뀐다
		trayMenu(a)
	}, nil)
	trayStart = start
	C.trayRunOnMain()
}

//export trayStartMain
func trayStartMain(unsafe.Pointer) { trayStart() }

// openPath OS 기본 프로그램으로 파일 열기
func openPath(path string) error { return exec.Command("open", path).Start() }
