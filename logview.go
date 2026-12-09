// 로그 보기: 줄 묶음(접기/펼치기) + 여러 줄 드래그 선택 / 복사
//
// 정렬은 항상 오래된 것이 위, 새 로그는 아래로 계속 쌓인다.
// 스택트레이스처럼 앞 줄에 딸린 줄(들여쓰기, at ..., Caused by, ...Exception)은 그 앞 "시작 줄" 의 자식으로 묶어 접을 수 있다.
// 선택은 글자 단위다: 드래그(또는 Shift+클릭)로 고르고 Ctrl/Cmd+C 로 복사 (여러 줄 가능)
package main

import (
	"image"
	"io"
	"regexp"
	"strconv"
	"strings"

	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"golang.org/x/image/math/fixed"
)

// 앞 줄에 딸린 줄
var contRe = regexp.MustCompile(`^(\s+\S|Caused by:|Suppressed:|\.\.\. \d+ more|[\w$]+(\.[\w$]+)+(Exception|Error|Throwable)\b)`)

const gutterDp = 22 // 줄 왼쪽 접기 화살표 칸

// tpos 글자 위치 (col 은 룬 단위)
type tpos struct{ line, col int }

func (a tpos) less(b tpos) bool { return a.line < b.line || a.line == b.line && a.col < b.col }

type logState struct {
	rows      []int        // 화면에 보이는 줄 번호 (접힌 자식은 빠짐)
	kids      map[int]int  // 시작 줄 번호 → 딸린 줄 수
	cont      []bool       // 줄별 "앞 줄에 딸린 줄" 여부 (새로 붙은 줄만 정규식 검사)
	folded    map[int]bool // 시작 줄별 접힘 (foldAll 과 다르게 바꾼 것만)
	foldAll   bool
	dirty     bool // rows 를 다시 만들어야 함
	selA      tpos // 선택 시작 (line -1 = 선택 없음)
	selB      tpos // 선택 끝 (드래그 중인 쪽)
	dragging  bool
	rowH      map[int]int // 지난 프레임에 그린 행 높이 (마우스 위치 → 행 계산용)
	cellW     map[int]int // 지난 프레임의 행별 글자 칸 너비
	width     int         // 지난 프레임의 로그 영역 크기
	areaH     int
	foldBtns  map[int]*widget.Clickable
	tag       bool // 로그 영역의 이벤트 대상 (주소만 쓴다)
	btnCopy   widget.Clickable
	btnFold   widget.Clickable
	btnToEdge widget.Clickable
}

func (s *logState) reset() {
	s.folded, s.foldBtns = map[int]bool{}, map[int]*widget.Clickable{}
	s.selA, s.selB, s.dragging, s.dirty, s.cont = tpos{-1, 0}, tpos{-1, 0}, false, true, nil
}

func (s *logState) isFolded(start int) bool {
	if v, ok := s.folded[start]; ok {
		return v
	}
	return s.foldAll
}

// rebuild 보이는 행 목록 다시 만들기 (검색 중에는 묶지 않는다: 일치한 줄만 있어서)
func (u *UI) rebuildRows() {
	s := &u.log
	s.rows, s.kids = s.rows[:0], map[int]int{}
	for len(s.cont) < len(u.lines) {
		s.cont = append(s.cont, contRe.MatchString(u.lines[len(s.cont)]))
	}
	parent := -1
	for i := range u.lines {
		if u.query == "" && parent >= 0 && s.cont[i] {
			s.kids[parent]++
			if s.isFolded(parent) {
				continue
			}
		} else {
			parent = i
		}
		s.rows = append(s.rows, i)
	}
	s.dirty = false
}

// trim 앞쪽 줄 drop 개를 버렸을 때 줄 번호로 들고 있는 상태를 맞춘다
func (s *logState) trim(drop int) {
	folded := map[int]bool{}
	for k, v := range s.folded {
		if k >= drop {
			folded[k-drop] = v
		}
	}
	s.folded, s.foldBtns = folded, map[int]*widget.Clickable{}
	s.cont = s.cont[min(drop, len(s.cont)):]
	s.selA.line, s.selB.line = s.selA.line-drop, s.selB.line-drop
	if s.selA.line < 0 || s.selB.line < 0 {
		s.selA.line, s.selB.line = -1, -1
	}
	s.dirty = true
}

// selRange 선택 범위 (lo < hi). 선택이 없거나 빈 선택이면 ok=false
func (u *UI) selRange() (lo, hi tpos, ok bool) {
	s := &u.log
	lo, hi = s.selA, s.selB
	if hi.less(lo) {
		lo, hi = hi, lo
	}
	return lo, hi, lo.line >= 0 && lo != hi && hi.line < len(u.lines)
}

// rowAt 로그 영역 안의 y 위치에 있는 행과 그 행의 위쪽 y. 없으면 -1 (clamp 면 맨 위/아래 행)
func (u *UI) rowAt(y int, clamp bool) (int, int) {
	pos := u.logList.Position
	y0 := -pos.Offset
	last, lastY := -1, 0
	for r := pos.First; r < pos.First+pos.Count && r < len(u.log.rows); r++ {
		h, ok := u.log.rowH[r]
		if !ok {
			break
		}
		if (y < y0 && clamp) || (y >= y0 && y < y0+h) {
			return r, y0
		}
		last, lastY = r, y0
		y0 += h
	}
	if clamp {
		return last, lastY
	}
	return -1, 0
}

// gbox 글자(클러스터) 하나의 자리
type gbox struct{ r, n, x0, x1, top, bot int }

// logLabel 로그 한 줄 라벨 (그리기와 글자 위치 계산이 같은 설정을 쓰도록)
func (u *UI) logLabel(line string) material.LabelStyle {
	l := u.label(12, lineColor(line), line)
	l.Font.Typeface = monoFace
	return l
}

// glyphBoxes 줄을 너비 w 로 그렸을 때 글자별 자리 (셰이퍼가 결과를 캐시하므로 라벨과 두 번 해도 가볍다)
func (u *UI) glyphBoxes(gtx C, line string, w int) []gbox {
	l := u.logLabel(line)
	sh := u.th.Shaper
	sh.LayoutString(text.Parameters{
		Font: l.Font, PxPerEm: fixed.I(gtx.Sp(l.TextSize)), MaxLines: l.MaxLines, Truncator: l.Truncator,
		Alignment: l.Alignment, WrapPolicy: l.WrapPolicy, MaxWidth: w, Locale: gtx.Locale,
		LineHeight: fixed.I(gtx.Sp(l.LineHeight)), LineHeightScale: l.LineHeightScale,
	}, line)
	var out []gbox
	first, r, cx, curY, top, bot := true, 0, -1, int32(0), 0, 0
	for g, ok := sh.NextGlyph(); ok; g, ok = sh.NextGlyph() {
		if first || g.Y != curY { // 새 화면 줄: 위 경계는 앞 줄 아래 경계에 붙인다 (줄 사이 틈 없이)
			top = bot
			if first {
				top = int(g.Y) - g.Ascent.Ceil()
			}
			first, curY, bot = false, g.Y, int(g.Y)+g.Descent.Ceil()
		}
		if cx < 0 {
			cx = g.X.Round()
		}
		if g.Runes == 0 { // 클러스터가 아직 안 끝남
			continue
		}
		out = append(out, gbox{r, int(g.Runes), cx, (g.X + g.Advance).Round(), top, bot})
		r, cx = r+int(g.Runes), -1
	}
	return out
}

// colAt 글자 칸 안의 (x, y) 에 가장 가까운 글자 경계
func colAt(bs []gbox, x, y int) int {
	col := -1
	for _, b := range bs {
		if b.bot <= y { // 위쪽 화면 줄
			col = b.r + b.n
			continue
		}
		if b.top > y && col >= 0 { // 아래쪽 화면 줄
			break
		}
		if x < (b.x0+b.x1)/2 {
			return b.r
		}
		col = b.r + b.n
	}
	return max(col, 0)
}

// posAt 로그 영역 안의 마우스 위치 → 글자 위치
func (u *UI) posAt(gtx C, x, y int, clamp bool) (tpos, bool) {
	s := &u.log
	r, top := u.rowAt(y, clamp)
	if r < 0 {
		return tpos{}, false
	}
	i := s.rows[r]
	switch {
	case y < top:
		return tpos{i, 0}, true
	case y >= top+s.rowH[r]:
		return tpos{i, len([]rune(u.lines[i]))}, true
	}
	bs := u.glyphBoxes(gtx, u.lines[i], s.cellW[r])
	return tpos{i, colAt(bs, x-gtx.Dp(gutterDp), y-top)}, true
}

func (u *UI) copySel(gtx C) {
	lo, hi, ok := u.selRange()
	if !ok {
		return
	}
	var b strings.Builder
	for i := lo.line; i <= hi.line; i++ {
		rs := []rune(u.lines[i])
		a, e := 0, len(rs)
		if i == lo.line {
			a = min(lo.col, e)
		}
		if i == hi.line {
			e = min(hi.col, e)
		}
		b.WriteString(string(rs[a:e]))
		if i < hi.line {
			b.WriteByte('\n')
		}
	}
	gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(b.String()))})
}

// updateLog 로그 영역의 마우스 / 키 / 버튼 처리
func (u *UI) updateLog(gtx C) {
	s := &u.log
	for {
		ev, ok := gtx.Event(
			pointer.Filter{Target: &s.tag, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel},
			key.FocusFilter{Target: &s.tag},
			key.Filter{Focus: &s.tag, Name: "C", Required: key.ModShortcut},
			key.Filter{Focus: &s.tag, Name: "A", Required: key.ModShortcut},
			key.Filter{Focus: &s.tag, Name: key.NameEscape},
		)
		if !ok {
			break
		}
		switch e := ev.(type) {
		case pointer.Event:
			x, y := int(e.Position.X), int(e.Position.Y)
			switch e.Kind {
			case pointer.Press:
				if e.Buttons != pointer.ButtonPrimary {
					continue
				}
				gtx.Execute(key.FocusCmd{Tag: &s.tag})
				// 접기 화살표 칸 / 스크롤바 위는 선택하지 않는다
				if x < gtx.Dp(gutterDp+8) || x > s.width-gtx.Dp(14) {
					continue
				}
				p, ok := u.posAt(gtx, x, y, false)
				if !ok {
					s.selA, s.selB = tpos{-1, 0}, tpos{-1, 0}
					continue
				}
				if e.Modifiers.Contain(key.ModShift) && s.selA.line >= 0 {
					s.selB = p
				} else {
					s.selA, s.selB = p, p
				}
				s.dragging = true
			case pointer.Drag:
				if !s.dragging {
					continue
				}
				// 영역 밖으로 끌면 그쪽으로 조금씩 스크롤
				if y < 0 {
					u.logList.ScrollBy(-0.5)
				} else if y > s.areaH {
					u.logList.ScrollBy(0.5)
				}
				if p, ok := u.posAt(gtx, x, y, true); ok {
					s.selB = p
				}
			case pointer.Release, pointer.Cancel:
				s.dragging = false
			}
		case key.Event:
			if e.State != key.Press {
				continue
			}
			switch e.Name {
			case "C":
				u.copySel(gtx)
			case "A":
				if len(u.lines) > 0 {
					s.selA, s.selB = tpos{0, 0}, tpos{len(u.lines) - 1, len([]rune(u.lines[len(u.lines)-1]))}
				}
			case key.NameEscape:
				s.selA, s.selB = tpos{-1, 0}, tpos{-1, 0}
			}
		}
	}
	for k, c := range s.foldBtns {
		if c.Clicked(gtx) {
			s.folded[k] = !s.isFolded(k)
			s.dirty = true
		}
	}
	if s.btnFold.Clicked(gtx) && u.query == "" {
		s.foldAll = !s.foldAll
		s.folded = map[int]bool{}
		s.dirty = true
	}
	if s.btnCopy.Clicked(gtx) {
		u.copySel(gtx)
	}
	if s.btnToEdge.Clicked(gtx) {
		u.scrollToEdge()
	}
}

// 새 로그가 붙는 끝(맨 아래)에 붙어 있는지 (사용자가 스크롤해서 다른 곳을 보는 중이면 false)
func (u *UI) atEdge() bool { return !u.logList.Position.BeforeEnd }

func (u *UI) scrollToEdge() { u.logList.Position = layout.Position{} }

func (u *UI) layoutLines(gtx C) D {
	if !u.ready {
		return layout.Center.Layout(gtx, u.label(12, colMuted, "불러오는 중...").Layout)
	}
	if len(u.lines) == 0 {
		msg := "로그가 없습니다"
		if u.query != "" {
			msg = "일치하는 줄이 없습니다"
		}
		return layout.Center.Layout(gtx, u.label(12, colMuted, msg).Layout)
	}
	s := &u.log
	if s.dirty {
		u.rebuildRows()
	}
	// 줄이 적어서 화면이 남으면 위에서부터 채우고, 넘치기 시작하면 끝에 붙어서 새 로그를 따라간다
	pos := &u.logList.Position
	fits := pos.First == 0 && pos.OffsetLast > 0
	if end := !fits; end != u.logList.ScrollToEnd {
		u.logList.ScrollToEnd = end
		gtx.Execute(op.InvalidateCmd{}) // 바뀐 정렬로 한 번 더 그린다
	}
	if fits {
		pos.Offset = 0
	}
	if len(s.foldBtns) > 500 { // 화살표 버튼은 보이는 줄 것만 있으면 된다
		s.foldBtns = map[int]*widget.Clickable{}
	}
	s.width, s.areaH = gtx.Constraints.Max.X, gtx.Constraints.Max.Y
	s.rowH, s.cellW = map[int]int{}, map[int]int{}
	lo, hi, ok := u.selRange()
	if !ok {
		lo, hi = tpos{-1, 0}, tpos{-1, 0}
	}

	area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
	event.Op(gtx.Ops, &s.tag)
	pointer.CursorText.Add(gtx.Ops)
	dims := material.List(u.th, &u.logList).Layout(gtx, len(s.rows), func(gtx C, r int) D {
		d := u.layoutRow(gtx, r, lo, hi)
		s.rowH[r] = d.Size.Y
		return d
	})
	area.Pop()
	return dims
}

func (u *UI) layoutRow(gtx C, r int, lo, hi tpos) D {
	s := &u.log
	i := s.rows[r]
	line := u.lines[i]
	kids := 0
	if u.query == "" {
		kids = s.kids[i]
	}
	folded := kids > 0 && s.isFolded(i)
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return layout.Flex{}.Layout(gtx,
		// 접기 화살표 (딸린 줄이 있는 시작 줄만)
		layout.Rigid(func(gtx C) D {
			w := gtx.Dp(gutterDp)
			if kids == 0 {
				return D{Size: image.Pt(w, 0)}
			}
			c := s.foldBtns[i]
			if c == nil {
				c = new(widget.Clickable)
				s.foldBtns[i] = c
			}
			return c.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
				arrow := "▼" // 맑은 고딕에도 있는 기호만 쓴다 (▾▸ 는 Windows 에서 네모로 나올 수 있음)
				if folded {
					arrow = "▶"
				}
				col := colMuted
				if c.Hovered() {
					col = colText
				}
				l := u.label(10, col, arrow)
				l.Alignment = text.End
				return layout.Inset{Right: 4}.Layout(gtx, l.Layout)
			})
		}),
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min.X = 0
			s.cellW[r] = gtx.Constraints.Max.X
			if i >= lo.line && i <= hi.line {
				u.paintSel(gtx, line, i, lo, hi)
			}
			return u.logLabel(line).Layout(gtx)
		}),
		// 접혀 있으면 숨은 줄 수
		layout.Rigid(func(gtx C) D {
			if !folded {
				return layout.Spacer{Width: 16}.Layout(gtx)
			}
			return layout.Inset{Left: 10, Right: 16}.Layout(gtx,
				u.label(11, colMuted, "+"+strconv.Itoa(kids)+"줄").Layout)
		}),
	)
}

// paintSel 줄 i 에서 선택된 글자 뒤를 칠한다 (같은 화면 줄의 글자는 한 칸으로 합쳐서)
func (u *UI) paintSel(gtx C, line string, i int, lo, hi tpos) {
	a, e := 0, 1<<30
	if i == lo.line {
		a = lo.col
	}
	if i == hi.line {
		e = hi.col
	}
	var cur image.Rectangle
	flush := func() {
		if !cur.Empty() {
			paint.FillShape(gtx.Ops, fade(colAccent, 0x55), clip.Rect(cur).Op())
		}
	}
	for _, b := range u.glyphBoxes(gtx, line, gtx.Constraints.Max.X) {
		if b.r < a || b.r >= e {
			continue
		}
		rc := image.Rect(b.x0, b.top, b.x1, b.bot)
		if !cur.Empty() && cur.Min.Y == rc.Min.Y {
			cur = cur.Union(rc)
			continue
		}
		flush()
		cur = rc
	}
	flush()
}
