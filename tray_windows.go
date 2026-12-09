package main

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"os/exec"
	"runtime"

	"fyne.io/systray"
)

// Windows 트레이는 자기 메시지 루프가 필요해서 전용 스레드에서 돌린다
func startTray(a *App) {
	go func() {
		runtime.LockOSThread()
		systray.Run(func() {
			systray.SetIcon(pngToICO(trayPNG))
			systray.SetOnTapped(a.ui.show) // 왼쪽 클릭 = 열기 (오른쪽 클릭은 메뉴)
			trayMenu(a)
		}, nil)
	}()
}

// pngToICO Windows 트레이 아이콘은 .ico 만 받는다 → PNG 를 그대로 담은 ico 로 감싼다 (Vista 이상 지원)
func pngToICO(b []byte) []byte {
	cfg, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return b
	}
	size := func(n int) byte { // 256 이상은 0 으로 적는 규칙
		if n >= 256 {
			return 0
		}
		return byte(n)
	}
	var buf bytes.Buffer
	binary.Write(&buf, binary.LittleEndian, [3]uint16{0, 1, 1}) // 예약, 형식(아이콘), 개수
	buf.Write([]byte{size(cfg.Width), size(cfg.Height), 0, 0})
	binary.Write(&buf, binary.LittleEndian, [2]uint16{1, 32}) // 색 평면, 비트 수
	binary.Write(&buf, binary.LittleEndian, [2]uint32{uint32(len(b)), 22})
	buf.Write(b)
	return buf.Bytes()
}

// openPath OS 기본 프로그램으로 파일 열기
func openPath(path string) error {
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", path)
	hide(cmd)
	return cmd.Start()
}
