package main

import "fyne.io/systray"

// 트레이 메뉴: 열기 / 종료. 창을 닫아도(X) 앱은 트레이에 남아 프로세스를 계속 돌린다
func trayMenu(a *App) {
	systray.SetTooltip("k-term-runner")
	open := systray.AddMenuItem("열기", "")
	systray.AddSeparator()
	quit := systray.AddMenuItem("종료 (실행 중인 프로세스도 모두 중지)", "")
	go func() {
		for {
			select {
			case <-open.ClickedCh:
				a.ui.show()
			case <-quit.ClickedCh:
				a.quit()
			}
		}
	}()
}
