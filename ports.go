// 포트 관리: 지금 열려 있는(LISTEN) TCP 포트와 그 포트를 잡고 있는 프로세스를 조회한다
// mac: lsof, Windows: netstat + tasklist 결과를 파싱한다 (OS 기본 명령이라 따로 설치할 것 없음)
package main

import (
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/korean"
)

type Port struct {
	Port int    `json:"port"`
	Addr string `json:"addr"`
	PID  int    `json:"pid"`
	Name string `json:"name"`
}

// "127.0.0.1:8080", "*:8080", "[::1]:8080" → addr, port
func splitAddr(s string) (string, int) {
	i := strings.LastIndex(s, ":")
	port, _ := strconv.Atoi(s[i+1:])
	return s[:i], port
}

// 같은 포트가 IPv4 / IPv6 로 두 줄 나오는 경우가 많아서 pid+포트+주소로 중복 제거
func dedupe(list []Port) []Port {
	seen := map[string]bool{}
	out := []Port{}
	for _, p := range list {
		key := fmt.Sprintf("%d:%d:%s", p.PID, p.Port, p.Addr)
		if !seen[key] {
			seen[key] = true
			out = append(out, p)
		}
	}
	return out
}

// mac lsof 출력 파싱
// COMMAND   PID   USER   FD   TYPE  DEVICE  SIZE/OFF  NODE  NAME
// java    12345 keartt   45u  IPv6  0x...       0t0   TCP   *:8080 (LISTEN)
func parseLsof(out string) []Port {
	var list []Port
	lines := strings.Split(out, "\n")
	for _, line := range lines[1:] {
		cols := strings.Fields(line)
		if len(cols) < 10 {
			continue
		}
		addr, port := splitAddr(cols[len(cols)-2]) // 마지막은 "(LISTEN)"
		pid, _ := strconv.Atoi(cols[1])
		// lsof 는 이름 안의 공백을 \x20 으로 내보낸다
		list = append(list, Port{port, addr, pid, strings.ReplaceAll(cols[0], `\x20`, " ")})
	}
	return dedupe(list)
}

var tasklistRe = regexp.MustCompile(`^"([^"]*)","(\d+)"`)

// Windows tasklist /fo csv /nh 출력 파싱 → pid → 프로세스 이름
// "java.exe","12345","Console","1","123,456 K"
func parseTasklist(out string) map[int]string {
	names := map[int]string{}
	for _, line := range strings.Split(out, "\n") {
		if m := tasklistRe.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			pid, _ := strconv.Atoi(m[2])
			names[pid] = m[1]
		}
	}
	return names
}

var netstatRe = regexp.MustCompile(`^TCP\s+(\S+)\s+(\S+)\s+.*?(\d+)$`)

// Windows netstat -ano 출력 파싱
//
//	TCP    0.0.0.0:8080     0.0.0.0:0     LISTENING     12345
//
// 상태 글자(LISTENING)는 OS 언어에 따라 바뀔 수 있어서, 상대 주소가 ":0" 인 줄(= 대기 중)로 판단한다
func parseNetstat(out string, names map[int]string) []Port {
	var list []Port
	for _, line := range strings.Split(out, "\n") {
		m := netstatRe.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil || !strings.HasSuffix(m[2], ":0") {
			continue
		}
		addr, port := splitAddr(m[1])
		pid, _ := strconv.Atoi(m[3])
		name, ok := names[pid]
		if !ok {
			name = "?"
		}
		list = append(list, Port{port, addr, pid, name})
	}
	return dedupe(list)
}

// 한글 Windows 의 명령 출력은 CP949 라서 UTF-8 이 아니면 변환한다
func decodeOEM(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	if s, err := korean.EUCKR.NewDecoder().Bytes(b); err == nil {
		return string(s)
	}
	return string(b)
}

func output(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	hide(cmd)
	b, err := cmd.Output()
	return decodeOEM(b), err
}

// 열린 포트 목록 (포트 번호순)
func listPorts() ([]Port, error) {
	var list []Port
	if runtime.GOOS == "windows" {
		net, err := output("netstat", "-ano")
		if err != nil {
			return nil, err
		}
		task, err := output("tasklist", "/fo", "csv", "/nh")
		if err != nil {
			return nil, err
		}
		list = parseNetstat(net, parseTasklist(task))
	} else {
		// -nP: 이름 변환 없이 숫자로(빠름), +c 0: 프로세스 이름을 자르지 않음
		// 열린 포트가 하나도 없으면 lsof 는 종료 코드 1 을 내므로 그 경우는 빈 목록으로 본다
		out, err := output("lsof", "-nP", "+c", "0", "-iTCP", "-sTCP:LISTEN")
		var ee *exec.ExitError
		if err != nil && !(errors.As(err, &ee) && ee.ExitCode() == 1) {
			return nil, err
		}
		list = parseLsof(out)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Port != list[j].Port {
			return list[i].Port < list[j].Port
		}
		return list[i].PID < list[j].PID
	})
	return list, nil
}
