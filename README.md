<div align="center">

<img src="assets/icon.png" width="128" alt="k-term-runner 아이콘" />

# k-term-runner

**`java -jar` 같은 명령을 여러 개 띄워 두고, 로그를 쌓고 찾아보는 가벼운 데스크톱 앱**

창을 닫아도 트레이에서 계속 실행되고, 로그는 일자별로 정리되며, 쓰고 있는 포트도 한 화면에서 정리할 수 있습니다.

[![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![Gio](https://img.shields.io/badge/UI-Gio-4F8FF7)](https://gioui.org)
![Platform](https://img.shields.io/badge/platform-Windows%20%7C%20macOS-4F8FF7)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

[기능](#-기능) · [시작하기](#-시작하기) · [빌드](#-빌드) · [알아둘 점](#-알아둘-점) · [기여자](#-기여자)

<br />

<img src="docs/screenshot.png" alt="k-term-runner 화면" />

</div>

<br />

## ✨ 기능

| | |
|---|---|
| **명령 실행** | 이름·명령·작업 폴더를 등록하고 시작 / 중지 / 재시작. 상태는 목록과 헤더에 `실행 중` / `중지됨` 으로 표시 |
| **nohup 대용** | 창을 닫아도(X) 트레이에 남아 계속 실행. 진짜 종료는 트레이 메뉴 → 종료 (실행 중인 프로세스도 모두 중지) |
| **일자별 로그** | 날짜 버튼(`오늘`, `2026-12-07` …, 크기 표시)으로 하루치를 골라서 보기. `이 날짜 로그 삭제` |
| **전체 검색** | `Ctrl/Cmd+F` → 선택한 날짜의 로그 **전체**에서 일치하는 줄만 표시 (grep 처럼, 최근 5000줄까지) |
| **추적** | 오래된 로그가 위, 새 로그는 아래로 쌓인다. 끝에 있으면 새 로그를 따라가고, 다른 곳을 보면 `자동 스크롤 멈춤` + `맨 아래로` |
| **선택 · 복사** | 드래그(또는 Shift+클릭)로 원하는 글자만 선택 (여러 줄 가능) → `Ctrl/Cmd+C` 또는 `복사`. `Ctrl/Cmd+A` 전체 선택, `Esc` 해제 |
| **접기** | 스택트레이스처럼 앞 줄에 딸린 줄(`at ...`, `Caused by`, 들여쓴 줄)은 `▼` 로 접고 펼친다. `모두 접기` 로 한 번에 |
| **레벨 강조** | `ERROR` 빨강, `WARN` 노랑, `DEBUG` 회색, 스택트레이스 연한 빨강, 앱 안내(`[k-term]`) 파랑 |
| **로그 자동 정리** | 날짜가 바뀌면 일자별 파일로, 하루 50MB 를 넘으면 나누고, 7일 지난 로그는 삭제 (명령마다 변경 가능) |
| **포트 관리** | 열린(LISTEN) 포트 + PID + 프로세스 목록, 검색, `종료` 로 강제 종료 ("8080 이미 사용 중" 해결) |
| **가벼움** | exe 하나. WebView2 · 브라우저 없이 화면을 직접 그린다. 지금 보는 명령 + 날짜의 로그만 읽어서 로그가 많아도 빨리 뜬다 |

<details>
<summary><b>로그 저장 규칙 자세히</b></summary>

<br />

- 출력은 명령별 로그 파일에 계속 이어서 쌓이고, 앱을 다시 켜도 이전 로그가 보입니다.
- 등록할 때 로그 파일을 지정하면 그 경로에 쌓입니다 (예: `D:\logs\api-server.log`, 폴더가 없으면 만듦).
- 비워 두면 기본 위치: mac `~/Library/Application Support/k-term-runner/logs/`, Windows `%APPDATA%\k-term-runner\logs\`
- 날짜가 바뀌면 `이름.log` → `이름.log.2026-12-07` 로 옮기고 새로 씁니다.
- 하루 로그가 최대 크기(기본 50MB)를 넘으면 `이름.log.2026-12-08_153000` 으로 나눕니다 (같은 날짜 버튼에 합쳐서 보임).
- 보관 일수(기본 7일, 오늘 포함)가 지난 로그는 지웁니다. 1분마다 + 앱을 켤 때 확인합니다.
  최대 크기 `0` = 제한 없음, 보관 `0`일 = 백업 없이 비우기.
- 경로 변경은 다음 시작부터 적용됩니다. 명령을 삭제하면 기본 위치 로그는 지우고, 직접 지정한 로그 파일은 남겨 둡니다.

</details>

## 🚀 시작하기

### 준비 (처음 한 번)

```bash
brew install go
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0   # Windows exe 아이콘 리소스(syso) 생성 도구로만 사용
```

### 실행

```bash
make dev    # mac 에서 바로 실행 (go run .)
make test   # 포트 조회 파싱 / 출력 디코딩 / 로그 정리·검색 테스트
```

### 써 보기

1. `+ 명령 추가` → 명령 `java -jar 내앱.jar`, 작업 폴더, 로그 파일 지정 → 저장 → `시작`
2. 로그가 올라오는지, 로그 파일에도 쌓이는지(`파일 열기`) 확인 → 검색창에 `ERROR` 입력 → 여러 줄 드래그해서 복사
3. 지난 날짜 버튼을 눌러 그날 로그 보기 → `이 날짜 로그 삭제`
4. `포트 관리` → 1번 앱의 포트가 보이는지 → `종료`

## 📦 빌드

```bash
make win   # → build/bin/k-term-runner.exe  (mac 에서 크로스 컴파일, exe 하나로 배포)
make mac   # → build/bin/k-term-runner      (실행 파일. .app 번들은 아님)
```

화면은 Gio 로 직접 그려서 WebView2 나 브라우저가 필요 없습니다. Windows 10/11 에 exe 만 복사하면 됩니다.

아이콘을 바꾸려면 `assets/icon.ico`(exe), `assets/tray.png`(Windows 트레이), `assets/trayTemplate@2x.png`(mac 메뉴바) 를 교체한 뒤 다시 빌드하세요.

## 💡 알아둘 점

- **한글이 깨지면** (주로 한글 Windows): `수정` → 출력 인코딩을 `EUC-KR` 로.
  또는 명령에 `java -Dstdout.encoding=UTF-8 -Dstderr.encoding=UTF-8 -jar app.jar` (Java 18+)
- **중지**: mac 은 SIGTERM(스프링 graceful shutdown) → 안 죽으면 한 번 더 눌러 강제 종료. Windows 는 `taskkill /T /F` 로 바로 강제 종료.
  포트 관리의 `종료` 는 OS 모두 바로 강제 종료.
- **드래그 선택**해도 프로세스가 멈추지 않습니다 (Windows 콘솔은 "빠른 편집 모드"로 출력이 막혀 java 까지 멈춤).
- **포트 목록**: mac 은 내 계정 프로세스만 보입니다 (root 프로세스는 `sudo lsof` 필요). Windows 시스템 프로세스는 종료 권한이 없을 수 있습니다.
- mac 에서 Finder 로 실행한 앱은 PATH 가 짧아서, 시작할 때 로그인 쉘의 PATH 를 가져와 씁니다 (brew, sdkman java 등).
- 화면에는 지금 보는 날짜 로그의 끝부분 2MB(최대 5만 줄)만 들고 있습니다. 그 이전은 검색하거나 `파일 열기` 로 보세요.
- 로그가 쏟아져도 버벅이지 않도록 출력은 100ms 씩 모아서 쓰고, 화면은 보이는 줄만 그립니다.
- 앱을 종료하면 프로세스도 같이 중지됩니다. 앱과 상관없이 계속 돌아야 하면 OS 서비스(mac launchd, Windows NSSM)를 쓰세요.

## 🗂 프로젝트 구조

| 파일 | 역할 |
|---|---|
| `main.go` | 프로세스 실행/중지, 로그 기록, 화면에서 부르는 메서드(`App`) |
| `ui.go` | 화면 (Gio): 목록, 버튼, 검색, 포트 표, 추가/수정 창 |
| `logview.go` | 로그 표시: 줄 접기 / 여러 줄 선택·복사 |
| `tray*.go`, `single.go` | 트레이 메뉴, 중복 실행 방지 |
| `proc_unix.go`, `proc_windows.go` | OS 별 쉘 실행 / 프로세스 종료 |
| `ports.go` | 열린 포트 조회 (lsof / netstat) |
| `logs.go` | 로그 정리(일자별 / 크기 초과 나누기, 오래된 로그 삭제), 일자별 조회 / 검색 |
| `app_test.go` | 포트 조회 파싱, 출력 디코딩, 로그 정리 / 검색 테스트 |
| `assets/` | 아이콘, Windows 매니페스트 |
| `Makefile` | 실행 / 테스트 / 빌드 명령 |

## 📄 라이선스

[MIT](LICENSE)

## 🙌 기여자

<table>
  <tr>
    <td align="center">
      <a href="https://github.com/keartt"><img src="https://github.com/keartt.png?size=100" width="80" alt="keartt" /><br /><sub><b>keartt</b></sub></a>
    </td>
    <td align="center">
      <a href="https://github.com/Yeogibeom"><img src="https://github.com/Yeogibeom.png?size=100" width="80" alt="Yeogibeom" /><br /><sub><b>Yeogibeom</b></sub></a>
    </td>
  </tr>
</table>
