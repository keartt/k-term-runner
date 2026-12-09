package main

import (
	"net"
	"os"
	"path/filepath"
)

// singleInstance 앱이 이미 떠 있으면 그 앱에 "창 보여 줘" 를 보내고 false.
// 처음 뜬 앱이면 true 와, 나중에 실행된 쪽이 보낸 신호를 받는 채널
// (로컬 소켓 파일 사용. Windows 10 1803 이상 지원)
func singleInstance() (<-chan struct{}, bool) {
	sock := filepath.Join(dataDir, "instance.sock")
	if c, err := net.Dial("unix", sock); err == nil {
		c.Close()
		return nil, false
	}
	os.Remove(sock) // 이전 실행이 비정상 종료해서 남은 파일
	ch := make(chan struct{}, 1)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return ch, true // 소켓을 못 쓰는 환경이면 중복 확인 없이 실행
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}()
	return ch, true
}
