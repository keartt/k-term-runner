# 빌드 명령 모음 (make 는 mac 기본 포함)
# go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0  ← exe 아이콘 리소스(syso) 생성 도구로만 사용 (앱은 Wails 를 쓰지 않음)
WAILS3 ?= $(shell go env GOPATH)/bin/wails3

.PHONY: dev test win mac

dev:        ## mac 에서 바로 실행
	go run .

test:       ## 포트 조회 결과 파싱 테스트
	go test ./...

win:        ## → build/bin/k-term-runner.exe (mac 에서 크로스 컴파일)
	$(WAILS3) generate syso -arch amd64 -icon assets/icon.ico -manifest assets/app.manifest -out rsrc_windows_amd64.syso
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -tags production -trimpath -ldflags="-w -s -H windowsgui" -o build/bin/k-term-runner.exe .
	rm -f rsrc_windows_amd64.syso

mac:        ## → build/bin/k-term-runner (실행 파일 하나, .app 번들 아님)
	go build -tags production -trimpath -ldflags="-w -s" -o build/bin/k-term-runner .
