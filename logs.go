// 로그 파일 정리: 날짜가 바뀌거나 크기가 넘치면 옆으로 옮기고(rotate), 오래된 백업은 지운다
// Spring 의 logging.logback.rollingpolicy (일자별 + max-file-size / max-history) 와 같은 방식
//
//	api.log                        지금 쓰는 파일 (오늘)
//	api.log.2026-12-07             날짜가 바뀌어서 옮긴 파일 (그날 로그)
//	api.log.2026-12-08_153000      크기를 넘어서 옮긴 파일 (그날 15:30:00 까지의 로그)
//
// 보관 일수가 지난 백업은 지운다
package main

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	defaultMaxMB    = 50 // 로그 파일 최대 크기
	defaultKeepDays = 7  // 백업 보관 일수 (0 = 백업 없이 비우기)
	dayLayout       = "2006-01-02"
	stampLayout     = "2006-01-02_150405"
)

var backupRe = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})(_\d{6})?$`)

// 숫자 설정값: 비어 있으면 기본값, 0 이상 숫자만 인정
func num(s string, def float64) float64 {
	n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || n < 0 {
		return def
	}
	return n
}

type backup struct {
	path string
	day  string // 2026-12-08
	name string // 정렬용: 2026-12-08_153000 / 2026-12-08
}

// file 의 백업 목록 (같은 폴더의 file.<날짜>), 시간순
// 같은 날짜 안에서는 크기 초과로 옮긴 조각(_HHMMSS)이 먼저, 날짜가 바뀌어 옮긴 파일(그날 마지막 부분)이 나중
func backups(file string) []backup {
	dir, prefix := filepath.Dir(file), filepath.Base(file)+"."
	entries, _ := os.ReadDir(dir)
	var list []backup
	for _, e := range entries {
		rest, ok := strings.CutPrefix(e.Name(), prefix)
		if m := backupRe.FindStringSubmatch(rest); ok && m != nil {
			name := rest
			if m[2] == "" {
				name += "_999999"
			}
			list = append(list, backup{filepath.Join(dir, e.Name()), m[1], name})
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].name < list[j].name })
	return list
}

// 백업 파일로 옮긴다. 보관 0일이면 백업 없이 비운다. 옮긴 경로(또는 "삭제")를 돌려준다
func moveAside(file, suffix string, keep float64) string {
	if keep == 0 {
		os.Truncate(file, 0)
		return "삭제"
	}
	dst := file + "." + suffix
	if _, err := os.Stat(dst); err == nil { // 같은 이름이 이미 있으면 시각을 붙인다
		dst = file + "." + time.Now().Format(stampLayout)
	}
	if err := os.Rename(file, dst); err != nil {
		return ""
	}
	return dst
}

// rollDay 마지막으로 쓴 날짜가 오늘이 아니면 그날 파일로 옮긴다 (로그를 쓰기 직전마다 확인)
func rollDay(file string, keepDays string, now time.Time) string {
	st, err := os.Stat(file)
	if err != nil || st.Size() == 0 {
		return ""
	}
	if day := st.ModTime().Format(dayLayout); day != now.Format(dayLayout) {
		return moveAside(file, day, num(keepDays, defaultKeepDays))
	}
	return ""
}

// rotate 날짜/크기를 확인해서 옮기고, 보관 일수가 지난 백업을 지운다 (1분마다)
// 크기를 넘어서 옮겼으면 옮긴 경로(또는 "삭제")를 돌려준다
func rotate(file, maxMB, keepDays string, now time.Time) string {
	max, keep := num(maxMB, defaultMaxMB), num(keepDays, defaultKeepDays)
	moved := ""
	if rollDay(file, keepDays, now) == "" {
		if st, err := os.Stat(file); err == nil && max > 0 && st.Size() > int64(max*1024*1024) {
			moved = moveAside(file, now.Format(stampLayout), keep)
		}
	}
	// 보관 일수 = 오늘 포함 며칠 치를 남길지 (7 → 오늘과 지난 6일)
	oldest := now.AddDate(0, 0, -int(keep)).Format(dayLayout)
	for _, b := range backups(file) {
		if b.day <= oldest {
			os.Remove(b.path)
		}
	}
	return moved
}

// ===== 일자별 조회 =====

type Day struct {
	Day  string `json:"day"`  // 2026-12-08
	Size int64  `json:"size"` // 그날 파일들의 합 (bytes)
}

// dayFiles 그날 로그 파일들 (시간순). 오늘이면 지금 쓰는 파일이 마지막
func dayFiles(file, day string, now time.Time) []string {
	var files []string
	for _, b := range backups(file) {
		if b.day == day {
			files = append(files, b.path)
		}
	}
	if day == now.Format(dayLayout) {
		files = append(files, file)
	}
	return files
}

// days 로그가 있는 날짜 목록 (최신순). 오늘은 항상 맨 앞
func days(file string, now time.Time) []Day {
	today := now.Format(dayLayout)
	sizes := map[string]int64{today: 0}
	if st, err := os.Stat(file); err == nil {
		sizes[today] = st.Size()
	}
	for _, b := range backups(file) {
		if st, err := os.Stat(b.path); err == nil {
			sizes[b.day] += st.Size()
		}
	}
	list := []Day{}
	for d, s := range sizes {
		list = append(list, Day{d, s})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Day > list[j].Day })
	return list
}

// readTail 그날 로그의 마지막 max 바이트 (파일이 커도 앱이 느려지지 않게). 잘렸으면 true
func readTail(files []string, max int64) (string, bool) {
	var parts []string
	left := max
	for i := len(files) - 1; i >= 0 && left > 0; i-- {
		f, err := os.Open(files[i])
		if err != nil {
			continue
		}
		st, _ := f.Stat()
		if st.Size() > left {
			f.Seek(-left, io.SeekEnd)
		}
		b, _ := io.ReadAll(f)
		f.Close()
		parts = append([]string{string(b)}, parts...)
		left -= int64(len(b))
	}
	s := strings.Join(parts, "")
	cut := left <= 0
	if cut { // 잘린 첫 줄은 버린다
		if _, rest, ok := strings.Cut(s, "\n"); ok {
			s = rest
		}
	}
	return s, cut
}

// search 그날 로그 전체에서 query 가 들어간 줄 (대소문자 무시). 최근 limit 줄만, 전체 일치 수도 돌려준다
func search(files []string, query string, limit int) ([]string, int) {
	q := strings.ToLower(query)
	ring := make([]string, 0, limit)
	total := 0
	for _, path := range files {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for sc.Scan() {
			if line := sc.Text(); strings.Contains(strings.ToLower(line), q) {
				if len(ring) == limit {
					ring = ring[1:]
				}
				ring = append(ring, line)
				total++
			}
		}
		f.Close()
	}
	return ring, total
}
