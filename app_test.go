// 테스트: go test (포트 조회 결과 파싱, 출력 디코딩)
package main

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseLsof(t *testing.T) {
	// IPv4/IPv6 중복 제거, 주소/포트 분리, 공백 이름 복원
	out := strings.Join([]string{
		"COMMAND     PID   USER   FD   TYPE             DEVICE SIZE/OFF NODE NAME",
		"java      12345 keartt   45u  IPv4 0x1111111111111111      0t0  TCP *:8080 (LISTEN)",
		"java      12345 keartt   46u  IPv6 0x2222222222222222      0t0  TCP *:8080 (LISTEN)",
		"postgres    700 keartt    7u  IPv6 0x3333333333333333      0t0  TCP [::1]:5432 (LISTEN)",
		`Code\x20Helper 800 keartt 9u IPv4 0x4444444444444444      0t0  TCP 127.0.0.1:3000 (LISTEN)`,
	}, "\n")
	want := []Port{
		{8080, "*", 12345, "java"},
		{5432, "[::1]", 700, "postgres"},
		{3000, "127.0.0.1", 800, "Code Helper"},
	}
	if got := parseLsof(out); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestParseNetstat(t *testing.T) {
	// 대기 중(상대 주소 :0)만, 이름 매칭, 한글 상태값도 처리
	names := parseTasklist("\"java.exe\",\"12345\",\"Console\",\"1\",\"123,456 K\"\r\n\"System\",\"4\",\"Services\",\"0\",\"100 K\"\r\n")
	out := strings.Join([]string{
		"",
		"활성 연결",
		"",
		"  프로토콜  로컬 주소              외부 주소              상태            PID",
		"  TCP    0.0.0.0:8080           0.0.0.0:0              LISTENING       12345",
		"  TCP    [::]:8080              [::]:0                 LISTENING       12345",
		"  TCP    0.0.0.0:445            0.0.0.0:0              수신 대기       4",
		"  TCP    192.168.0.2:50000      142.250.1.1:443        ESTABLISHED     12345",
		"  UDP    0.0.0.0:5353           *:*                                    999",
	}, "\r\n")
	want := []Port{
		{8080, "0.0.0.0", 12345, "java.exe"},
		{8080, "[::]", 12345, "java.exe"},
		{445, "0.0.0.0", 4, "System"},
	}
	if got := parseNetstat(out, names); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

// 한글이 바이트 중간에서 잘려 들어와도 깨지지 않는지 (UTF-8 / EUC-KR)
func TestPumpSplitKorean(t *testing.T) {
	for enc, raw := range map[string][]byte{
		"utf-8":  []byte("시작 \x1b[32mOK\x1b[0m\n"),
		"euc-kr": {0xbd, 0xc3, 0xc0, 0xdb, ' ', 0x1b, '[', '3', '2', 'm', 'O', 'K', 0x1b, '[', '0', 'm', '\n'}, // "시작 OK"
	} {
		r, w := io.Pipe()
		go func() {
			for _, b := range raw { // 한 바이트씩 보내서 글자 중간에서 잘리게 한다
				w.Write([]byte{b})
			}
			w.Close()
		}()
		var got strings.Builder
		pump(r, enc, func(s string) { got.WriteString(s) })
		if got.String() != "시작 OK\n" {
			t.Errorf("%s: got %q", enc, got.String())
		}
	}
}

// ===== 로그 정리 (logs.go) =====

const mb = 1024 * 1024

func writeFile(t *testing.T, path string, size int, mtime time.Time) {
	t.Helper()
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(path, mtime, mtime)
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func TestRotateBySize(t *testing.T) {
	now := time.Date(2026, 12, 8, 15, 30, 0, 0, time.Local)
	file := filepath.Join(t.TempDir(), "a.log")

	writeFile(t, file, 100, now) // 크기 이하면 그대로
	if got := rotate(file, "1", "7", now); got != "" || !exists(file) {
		t.Fatalf("작으면 그대로 둬야 함: %q", got)
	}
	writeFile(t, file, mb+1, now) // 넘으면 백업으로
	if got := rotate(file, "1", "7", now); got != file+".2026-12-08_153000" || exists(file) {
		t.Fatalf("크기 초과 백업: %q", got)
	}
	writeFile(t, file, mb+1, now) // 최대 크기 0 = 제한 없음
	if got := rotate(file, "0", "7", now); got != "" {
		t.Fatalf("제한 없음: %q", got)
	}
	writeFile(t, file, mb+1, now) // 보관 0일 = 백업 없이 비우기
	if got := rotate(file, "1", "0", now); got != "삭제" || len(backups(file)) != 0 {
		t.Fatalf("보관 0일: %q %v", got, backups(file))
	}
	if st, _ := os.Stat(file); st.Size() != 0 {
		t.Fatal("비워야 함")
	}
}

func TestRotateByDayAndRetention(t *testing.T) {
	now := time.Date(2026, 12, 8, 0, 0, 30, 0, time.Local)
	dir := t.TempDir()
	file := filepath.Join(dir, "a.log")
	writeFile(t, file, 10, now.Add(-time.Minute)) // 어제 23:59 에 마지막으로 쓴 파일
	old := file + ".2026-12-01_120000"            // 보관 7일 지남 (오늘 포함 7일 = 12-02 부터)
	keep := file + ".2026-12-02"
	other := filepath.Join(dir, "a.log.bak") // 형식이 다른 파일은 건드리지 않음
	for _, f := range []string{old, keep, other} {
		writeFile(t, f, 1, now)
	}

	rotate(file, "", "", now) // 기본값 50MB, 7일
	if exists(file) || !exists(file+".2026-12-07") {
		t.Fatal("어제 로그는 날짜 파일로 옮겨야 함")
	}
	if exists(old) || !exists(keep) || !exists(other) {
		t.Fatal("보관 일수가 지난 백업만 지워야 함")
	}

	// 일자 목록: 오늘(빈 파일이어도) + 백업 날짜, 최신순
	want := []Day{{"2026-12-08", 0}, {"2026-12-07", 10}, {"2026-12-02", 1}}
	if got := days(file, now); !reflect.DeepEqual(got, want) {
		t.Fatalf("days: %v", got)
	}
}

func TestDayFilesAndSearch(t *testing.T) {
	now := time.Date(2026, 12, 8, 18, 0, 0, 0, time.Local)
	file := filepath.Join(t.TempDir(), "a.log")
	// 같은 날: 크기 초과 조각(시간순) → 지금 쓰는 파일 순서로 이어진다
	os.WriteFile(file+".2026-12-08_100000", []byte("1 ERROR a\n2 info\n"), 0o644)
	os.WriteFile(file+".2026-12-08_090000", []byte("0 error first\n"), 0o644)
	os.WriteFile(file, []byte("3 Error last\n"), 0o644)
	os.WriteFile(file+".2026-12-07", []byte("x error yesterday\n"), 0o644)

	files := dayFiles(file, "2026-12-08", now)
	if want := []string{file + ".2026-12-08_090000", file + ".2026-12-08_100000", file}; !reflect.DeepEqual(files, want) {
		t.Fatalf("dayFiles: %v", files)
	}
	if text, cut := readTail(files, 1024); text != "0 error first\n1 ERROR a\n2 info\n3 Error last\n" || cut {
		t.Fatalf("readTail: %q %v", text, cut)
	}
	if text, cut := readTail(files, 20); text != "3 Error last\n" || !cut { // 잘린 첫 줄은 버린다
		t.Fatalf("readTail cut: %q %v", text, cut)
	}
	lines, total := search(files, "error", 2) // 대소문자 무시, 최근 2줄만
	if !reflect.DeepEqual(lines, []string{"1 ERROR a", "3 Error last"}) || total != 3 {
		t.Fatalf("search: %v %d", lines, total)
	}
}

func TestColAt(t *testing.T) {
	// 두 화면 줄: "ab" / "c"
	bs := []gbox{{0, 1, 0, 10, 0, 20}, {1, 1, 10, 20, 0, 20}, {2, 1, 0, 10, 20, 40}}
	for _, c := range []struct{ x, y, want int }{
		{-5, 5, 0}, {4, 5, 0}, {6, 5, 1}, {16, 5, 2}, {99, 5, 2}, {6, 25, 3}, {0, 25, 2}, {0, 99, 3},
	} {
		if got := colAt(bs, c.x, c.y); got != c.want {
			t.Errorf("colAt(%d,%d) = %d, want %d", c.x, c.y, got, c.want)
		}
	}
}
