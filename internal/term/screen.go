// Package term is Iridium's terminals (docs/term.md): a program in a pseudo-terminal at a computer,
// its bytes kept for the page that draws them (xterm.js) and read as a screen for an agent
// (Screen), which is told what a person would see, not the bytes.
package term

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/width"
)

// A cell of the screen: what is drawn there. w: 1 or 2 columns; 0, nothing (a blank); -1, the
// second column of the wide one before it.
type cell struct {
	s string
	w int8
}

// A row of the screen. wrapped: its text goes on in the next row (the terminal folded it).
type row struct {
	cells   []cell
	wrapped bool
	short   bool // wrapped a column early: a wide character did not fit in the last one
}

// A buffer: the main screen, or the other one full-screen programs draw on.
type buffer struct {
	rows     []row
	x, y     int
	sx, sy   int // the cursor kept (ESC 7)
	top, bot int // the rows that scroll
}

// A line that scrolled off the main screen.
type past struct {
	text    string
	wrapped bool
}

// histMax: the most lines kept of what scrolled off.
const histMax = 10000

type pstate uint8

const (
	ground pstate = iota
	escape
	escSkip // one more byte of an escape that is of no interest (a character set's)
	csi
	str    // an OSC, DCS, APC, PM or SOS string, to its end
	strEsc // an ESC in one: its end if a \ follows
)

// Screen is what a terminal of cols by rows shows after the bytes written to it: enough of an
// xterm to follow where text goes (the cursor, erasing, scrolling, the other screen, wide
// characters), not how it looks (colours are dropped). Not safe for use by several goroutines.
type Screen struct {
	cols, rows int
	main, alt  buffer
	b          *buffer
	onAlt      bool
	pend       bool // the last column is written: the next character starts the next row
	nowrap     bool // DECAWM off
	origin     bool // DECOM
	hist       []past
	dropped    int // lines of hist dropped for histMax

	st     pstate
	params []int
	hasNum bool
	priv   byte // a CSI's private mark (? > = <), or 0
	inter  byte // a CSI's intermediate ($ ! space …), or 0
	part   []byte
	last   string // the last character drawn (REP)

	// Reply, if set, is given what the terminal answers a program that asks it something (where
	// the cursor is, what it is).
	Reply func([]byte)
}

// NewScreen is an empty screen of cols by rows.
func NewScreen(cols, rows int) *Screen {
	s := &Screen{cols: max(cols, 2), rows: max(rows, 1)}
	s.main = s.blank()
	s.alt = s.blank()
	s.b = &s.main
	return s
}

func (s *Screen) blank() buffer {
	b := buffer{rows: make([]row, s.rows), bot: s.rows - 1}
	for i := range b.rows {
		b.rows[i].cells = make([]cell, s.cols)
	}
	return b
}

// Size is the screen's columns and rows.
func (s *Screen) Size() (cols, rows int) { return s.cols, s.rows }

// Asking: the screen looks like one a program waits at for typing: a full-screen program's, or
// the cursor after text on its line (a prompt), not at a line's start.
func (s *Screen) Asking() bool { return s.onAlt || s.b.x > 0 }

// Write feeds the screen what the program wrote.
func (s *Screen) Write(p []byte) (int, error) {
	n := len(p)
	if len(s.part) > 0 {
		p = append(s.part, p...)
		s.part = nil
	}
	for i := 0; i < len(p); {
		c := p[i]
		if s.st == ground && c >= 0x20 && c != 0x7f {
			if c < utf8.RuneSelf {
				s.put(string(rune(c)), 1)
				i++
				continue
			}
			if !utf8.FullRune(p[i:]) {
				s.part = append([]byte(nil), p[i:]...) // the rest of it comes next
				break
			}
			r, size := utf8.DecodeRune(p[i:])
			i += size
			if r == utf8.RuneError && size == 1 {
				r = unicode.ReplacementChar
			}
			s.put(string(r), runeWidth(r))
			continue
		}
		i++
		s.control(c)
	}
	return n, nil
}

func runeWidth(r rune) int {
	if r < 0x300 {
		return 1
	}
	if unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf) {
		return 0
	}
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	}
	return 1
}

// control takes a byte that is not text where it stands: a control character, or part of an
// escape sequence.
func (s *Screen) control(c byte) {
	switch s.st {
	case str:
		switch c {
		case 0x07:
			s.st = ground
		case 0x1b:
			s.st = strEsc
		}
		return
	case strEsc:
		if c == '\\' {
			s.st = ground
			return
		}
		s.st = escape // a new escape: the string ended without its end
	}
	switch {
	case c == 0x1b:
		s.st = escape
		return
	case c < 0x20 || c == 0x7f:
		s.c0(c)
		return
	}
	switch s.st {
	case escSkip:
		s.st = ground
	case escape:
		s.esc(c)
	case csi:
		switch {
		case c >= '0' && c <= '9':
			if !s.hasNum {
				s.params, s.hasNum = append(s.params, 0), true
			}
			if v := &s.params[len(s.params)-1]; *v < 100000 {
				*v = *v*10 + int(c-'0')
			}
		case c == ';' || c == ':':
			if !s.hasNum {
				s.params = append(s.params, 0)
			}
			s.hasNum = false
		case c >= '<' && c <= '?':
			s.priv = c
		case c >= 0x20 && c <= 0x2f:
			s.inter = c
		case c >= 0x40 && c <= 0x7e:
			s.st = ground
			s.doCSI(c)
		default:
			s.st = ground
		}
	}
}

func (s *Screen) c0(c byte) {
	b := s.b
	switch c {
	case '\b':
		s.pend = false
		if b.x > 0 {
			b.x--
		}
	case '\t':
		s.pend = false
		b.x = min(s.cols-1, (b.x/8+1)*8)
	case '\n', 0x0b, 0x0c:
		s.pend = false
		s.lineFeed()
	case '\r':
		s.pend = false
		b.x = 0
	}
}

func (s *Screen) esc(c byte) {
	s.st = ground
	b := s.b
	switch c {
	case '[':
		s.st, s.params, s.hasNum, s.priv, s.inter = csi, s.params[:0], false, 0, 0
	case ']', 'P', '_', '^', 'X':
		s.st = str
	case '(', ')', '*', '+', '-', '.', '/', '#', '%', ' ':
		s.st = escSkip
	case '7':
		b.sx, b.sy = b.x, b.y
	case '8':
		b.x, b.y, s.pend = min(b.sx, s.cols-1), min(b.sy, s.rows-1), false
	case 'D':
		s.pend = false
		s.lineFeed()
	case 'E':
		s.pend = false
		b.x = 0
		s.lineFeed()
	case 'M':
		s.pend = false
		if b.y == b.top {
			s.scrollDown(b.top, 1)
		} else if b.y > 0 {
			b.y--
		}
	case 'c':
		cols, rows, reply := s.cols, s.rows, s.Reply
		*s = *NewScreen(cols, rows)
		s.b, s.Reply = &s.main, reply
	}
}

// arg is the CSI's i-th number, or def when it gave none (or 0).
func (s *Screen) arg(i, def int) int {
	if i < len(s.params) && s.params[i] > 0 {
		return s.params[i]
	}
	return def
}

func (s *Screen) doCSI(c byte) {
	b := s.b
	n := s.arg(0, 1)
	if s.priv != 0 || s.inter != 0 {
		s.doPrivate(c)
		return
	}
	// Each of these leaves the wrap that waited: the cursor is where they put it.
	switch c {
	case 'm', 'n', 'c', 't', 'h', 'l', 'q', 'g':
	default:
		s.pend = false
	}
	switch c {
	case 'A':
		s.up(n)
	case 'B', 'e':
		s.down(n)
	case 'C', 'a':
		b.x = min(s.cols-1, b.x+n)
	case 'D':
		b.x = max(0, b.x-n)
	case 'E':
		s.down(n)
		b.x = 0
	case 'F':
		s.up(n)
		b.x = 0
	case 'G', '`':
		b.x = min(s.cols-1, n-1)
	case 'd':
		s.toRow(n - 1)
	case 'H', 'f':
		s.toRow(n - 1)
		b.x = min(s.cols-1, s.arg(1, 1)-1)
	case 'J':
		s.eraseDisplay(s.arg(0, 0))
	case 'K':
		r := &b.rows[b.y]
		switch s.arg(0, 0) {
		case 0:
			s.erase(r, b.x, s.cols)
			r.wrapped, r.short = false, false
		case 1:
			s.erase(r, 0, b.x+1)
		case 2:
			s.erase(r, 0, s.cols)
			r.wrapped, r.short = false, false
		}
	case 'L':
		if b.y >= b.top && b.y <= b.bot {
			s.scrollDown(b.y, n)
			b.x = 0
		}
	case 'M':
		if b.y >= b.top && b.y <= b.bot {
			s.scrollUp(b.y, n, false)
			b.x = 0
		}
	case 'P':
		r := &b.rows[b.y]
		n = min(n, s.cols-b.x)
		s.erase(r, b.x, b.x+n)
		s.unpair(r, s.cols-1)
		copy(r.cells[b.x:], r.cells[b.x+n:])
		clear(r.cells[s.cols-n:])
	case '@':
		r := &b.rows[b.y]
		n = min(n, s.cols-b.x)
		s.unpair(r, b.x)
		s.erase(r, s.cols-n, s.cols)
		copy(r.cells[b.x+n:], r.cells[b.x:s.cols-n])
		clear(r.cells[b.x : b.x+n])
	case 'X':
		s.erase(&b.rows[b.y], b.x, min(s.cols, b.x+n))
	case 'S':
		s.scrollUp(b.top, n, true)
	case 'T':
		s.scrollDown(b.top, n)
	case 'r':
		top, bot := s.arg(0, 1)-1, s.arg(1, s.rows)-1
		if top < bot && bot < s.rows {
			b.top, b.bot = top, bot
		} else {
			b.top, b.bot = 0, s.rows-1
		}
		b.x = 0
		s.toRow(0)
	case 's':
		b.sx, b.sy = b.x, b.y
	case 'u':
		b.x, b.y = min(b.sx, s.cols-1), min(b.sy, s.rows-1)
	case 'b':
		if s.last != "" {
			w := 1
			if r, _ := utf8.DecodeRuneInString(s.last); r != utf8.RuneError {
				w = max(1, runeWidth(r))
			}
			for range min(n, s.cols*s.rows) {
				s.put(s.last, w)
			}
		}
	case 'n':
		switch s.arg(0, 0) {
		case 5:
			s.reply("\x1b[0n")
		case 6:
			y := b.y
			if s.origin {
				y -= b.top
			}
			s.reply("\x1b[" + strconv.Itoa(y+1) + ";" + strconv.Itoa(b.x+1) + "R")
		}
	case 'c':
		if s.arg(0, 0) == 0 {
			s.reply("\x1b[?1;2c") // a VT100 with the advanced video option, as xterm.js says
		}
	case 't':
		if s.arg(0, 0) == 18 {
			s.reply("\x1b[8;" + strconv.Itoa(s.rows) + ";" + strconv.Itoa(s.cols) + "t")
		}
	}
}

// doPrivate is a CSI with a private mark or an intermediate.
func (s *Screen) doPrivate(c byte) {
	b := s.b
	switch {
	case s.priv == '?' && s.inter == 0 && (c == 'h' || c == 'l'):
		on := c == 'h'
		for _, p := range s.params {
			switch p {
			case 6:
				s.origin, s.pend = on, false
				b.x = 0
				s.toRow(0)
			case 7:
				s.nowrap = !on
				if !on {
					s.pend = false
				}
			case 47, 1047:
				s.screen(on, false)
			case 1049:
				s.screen(on, true)
			}
		}
	case s.priv == '?' && s.inter == 0 && c == 'n':
		if s.arg(0, 0) == 6 {
			s.reply("\x1b[?" + strconv.Itoa(b.y+1) + ";" + strconv.Itoa(b.x+1) + "R")
		}
	case s.priv == '>' && s.inter == 0 && c == 'c':
		if s.arg(0, 0) == 0 {
			s.reply("\x1b[>0;276;0c")
		}
	case s.priv == '?' && s.inter == '$' && c == 'p':
		s.reply("\x1b[?" + strconv.Itoa(s.arg(0, 0)) + ";0$y") // a mode it does not know
	case s.priv == 0 && s.inter == '!' && c == 'p':
		b.top, b.bot, s.origin, s.nowrap, s.pend = 0, s.rows-1, false, false, false
	}
}

func (s *Screen) reply(a string) {
	if s.Reply != nil {
		s.Reply([]byte(a))
	}
}

// screen goes to the other screen (on) or back; with keep, the cursor is kept and put back, and
// the other screen starts empty (1049).
func (s *Screen) screen(on, keep bool) {
	if on == s.onAlt {
		return
	}
	s.pend = false
	if on {
		if keep {
			s.main.sx, s.main.sy = s.main.x, s.main.y
		}
		s.alt = s.blank()
		s.b, s.onAlt = &s.alt, true
		return
	}
	s.b, s.onAlt = &s.main, false
	if keep {
		s.main.x, s.main.y = min(s.main.sx, s.cols-1), min(s.main.sy, s.rows-1)
	}
}

func (s *Screen) up(n int) {
	b := s.b
	stop := 0
	if b.y >= b.top {
		stop = b.top
	}
	b.y = max(stop, b.y-n)
}

func (s *Screen) down(n int) {
	b := s.b
	stop := s.rows - 1
	if b.y <= b.bot {
		stop = b.bot
	}
	b.y = min(stop, b.y+n)
}

func (s *Screen) toRow(y int) {
	b := s.b
	if s.origin {
		b.y = min(b.bot, b.top+max(0, y))
		return
	}
	b.y = min(s.rows-1, max(0, y))
}

func (s *Screen) lineFeed() {
	b := s.b
	switch {
	case b.y == b.bot:
		s.scrollUp(b.top, 1, true)
	case b.y < s.rows-1:
		b.y++
	}
}

// scrollUp moves the rows from top to the scrolling rows' last up by n, empty rows coming in
// below; keep: what leaves the main screen's top is kept as past lines.
func (s *Screen) scrollUp(top, n int, keep bool) {
	b := s.b
	n = min(n, b.bot-top+1)
	if n <= 0 {
		return
	}
	if keep && !s.onAlt && top == 0 {
		for _, r := range b.rows[:n] {
			s.hist = append(s.hist, past{rowText(r), r.wrapped})
		}
		if over := len(s.hist) - histMax; over > 0 {
			s.hist = append(s.hist[:0], s.hist[over:]...)
			s.dropped += over
		}
	}
	out := make([]row, n)
	copy(out, b.rows[top:top+n])
	copy(b.rows[top:], b.rows[top+n:b.bot+1])
	for i := range out {
		clear(out[i].cells)
		out[i].wrapped, out[i].short = false, false
		b.rows[b.bot-n+1+i] = out[i]
	}
}

// scrollDown moves the rows from top to the scrolling rows' last down by n, empty rows coming in
// at top.
func (s *Screen) scrollDown(top, n int) {
	b := s.b
	n = min(n, b.bot-top+1)
	if n <= 0 {
		return
	}
	out := make([]row, n)
	copy(out, b.rows[b.bot-n+1:b.bot+1])
	copy(b.rows[top+n:], b.rows[top:b.bot-n+1])
	for i := range out {
		clear(out[i].cells)
		out[i].wrapped, out[i].short = false, false
		b.rows[top+i] = out[i]
	}
	if top > 0 {
		b.rows[top-1].wrapped, b.rows[top-1].short = false, false
	}
}

func (s *Screen) eraseDisplay(mode int) {
	b := s.b
	switch mode {
	case 0:
		s.erase(&b.rows[b.y], b.x, s.cols)
		b.rows[b.y].wrapped, b.rows[b.y].short = false, false
		for i := b.y + 1; i < s.rows; i++ {
			s.erase(&b.rows[i], 0, s.cols)
			b.rows[i].wrapped, b.rows[i].short = false, false
		}
	case 1:
		for i := 0; i < b.y; i++ {
			s.erase(&b.rows[i], 0, s.cols)
			b.rows[i].wrapped, b.rows[i].short = false, false
		}
		s.erase(&b.rows[b.y], 0, b.x+1)
	case 2:
		for i := range b.rows {
			s.erase(&b.rows[i], 0, s.cols)
			b.rows[i].wrapped, b.rows[i].short = false, false
		}
	case 3:
		s.hist, s.dropped = nil, 0
	}
}

// unpair empties both halves of a wide character one of whose halves is at x, so that none is
// left alone when x is written over or moved.
func (s *Screen) unpair(r *row, x int) {
	if x < 0 || x >= s.cols {
		return
	}
	switch r.cells[x].w {
	case 2:
		r.cells[x] = cell{}
		if x+1 < s.cols {
			r.cells[x+1] = cell{}
		}
	case -1:
		r.cells[x] = cell{}
		if x > 0 {
			r.cells[x-1] = cell{}
		}
	}
}

// erase empties r's cells from to to-1.
func (s *Screen) erase(r *row, from, to int) {
	from, to = max(0, from), min(s.cols, to)
	if from >= to {
		return
	}
	s.unpair(r, from)
	s.unpair(r, to-1)
	clear(r.cells[from:to])
}

// put draws a character of w columns at the cursor (w 0: one that joins the character before).
func (s *Screen) put(ch string, w int) {
	b := s.b
	if w == 0 {
		// It goes with the last character drawn, where that is still.
		x := b.x - 1
		if s.pend {
			x = b.x
		}
		r := &b.rows[b.y]
		if x >= 0 && r.cells[x].w == -1 {
			x--
		}
		if x >= 0 && r.cells[x].w > 0 && len(r.cells[x].s) < 32 {
			r.cells[x].s += ch
		}
		return
	}
	if s.pend {
		s.pend = false
		b.rows[b.y].wrapped, b.rows[b.y].short = true, false
		b.x = 0
		s.lineFeed()
	}
	if w == 2 && b.x == s.cols-1 {
		if s.nowrap {
			return
		}
		b.rows[b.y].wrapped, b.rows[b.y].short = true, true
		b.x = 0
		s.lineFeed()
	}
	r := &b.rows[b.y]
	s.unpair(r, b.x)
	r.cells[b.x] = cell{ch, int8(w)}
	if w == 2 {
		s.unpair(r, b.x+1)
		r.cells[b.x+1] = cell{w: -1}
	}
	s.last = ch
	b.x += w
	if b.x >= s.cols {
		b.x = s.cols - 1
		s.pend = !s.nowrap
	}
}

// Resize makes the screen cols by rows: rows that no longer fit leave at the top (the main
// screen's are kept as past lines), text past the last column is cut. Lines are not folded anew.
func (s *Screen) Resize(cols, rows int) {
	cols, rows = max(cols, 2), max(rows, 1)
	if cols == s.cols && rows == s.rows {
		return
	}
	for _, b := range []*buffer{&s.main, &s.alt} {
		for over := len(b.rows) - rows; over > 0; over-- {
			// An empty row at the bottom goes first, then the top one.
			if last := len(b.rows) - 1; b.y < last && rowText(b.rows[last]) == "" {
				b.rows = b.rows[:last]
				continue
			}
			if b == &s.main {
				s.hist = append(s.hist, past{rowText(b.rows[0]), b.rows[0].wrapped})
			}
			b.rows = b.rows[1:]
			b.y = max(0, b.y-1)
			b.sy = max(0, b.sy-1)
		}
		for len(b.rows) < rows {
			b.rows = append(b.rows, row{})
		}
		for i := range b.rows {
			r := &b.rows[i]
			switch {
			case len(r.cells) > cols:
				r.cells = r.cells[:cols:cols]
				if r.cells[cols-1].w == 2 {
					r.cells[cols-1] = cell{}
				}
				r.wrapped, r.short = false, false
			case len(r.cells) < cols:
				r.cells = append(r.cells, make([]cell, cols-len(r.cells))...)
				r.wrapped, r.short = false, false
			}
		}
		b.top, b.bot = 0, rows-1
		b.x, b.y = min(b.x, cols-1), min(b.y, rows-1)
	}
	s.cols, s.rows, s.pend = cols, rows, false
}

// rowText is a row's text; one not wrapped loses the spaces at its end.
func rowText(r row) string {
	var sb strings.Builder
	for _, c := range r.cells {
		switch c.w {
		case 0:
			sb.WriteByte(' ')
		case -1:
		default:
			sb.WriteString(c.s)
		}
	}
	if r.wrapped {
		if r.short {
			return strings.TrimSuffix(sb.String(), " ")
		}
		return sb.String()
	}
	return strings.TrimRight(sb.String(), " ")
}

// Lines is the screen as lines of text, as a person reads it: what scrolled off the main screen
// and what it shows (while a full-screen program draws on the other screen, that alone), a line
// the terminal folded being one line again, spaces at a line's end and empty lines at the end
// dropped. dropped: how many earlier lines are no longer kept.
func (s *Screen) Lines() (lines []string, dropped int) {
	var sb strings.Builder
	add := func(text string, wrapped bool) {
		sb.WriteString(text)
		if !wrapped {
			lines = append(lines, strings.TrimRight(sb.String(), " "))
			sb.Reset()
		}
	}
	if !s.onAlt {
		for _, p := range s.hist {
			add(p.text, p.wrapped)
		}
		dropped = s.dropped
	}
	for _, r := range s.b.rows {
		add(rowText(r), r.wrapped)
	}
	if sb.Len() > 0 {
		lines = append(lines, strings.TrimRight(sb.String(), " "))
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines, dropped
}
