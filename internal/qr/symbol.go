package qr

// symbol is a code being built: its modules and which of them belong to a
// function pattern (finders, timing, alignment, format and version
// information), which data and masking never touch.
type symbol struct {
	ver, size int
	dark, fn  []bool
}

func newSymbol(ver int) *symbol {
	size := 17 + 4*ver
	return &symbol{ver: ver, size: size, dark: make([]bool, size*size), fn: make([]bool, size*size)}
}

func (s *symbol) set(x, y int, dark bool) {
	s.dark[y*s.size+x] = dark
	s.fn[y*s.size+x] = true
}

func (s *symbol) at(x, y int) bool { return s.dark[y*s.size+x] }

// drawFunctions draws the timing patterns, the three finders with their
// separators, the alignment patterns and the version information, and
// reserves the format information's modules (drawFormat fills them).
func (s *symbol) drawFunctions() {
	for i := range s.size {
		s.set(6, i, i%2 == 0)
		s.set(i, 6, i%2 == 0)
	}
	s.drawFinder(3, 3)
	s.drawFinder(s.size-4, 3)
	s.drawFinder(3, s.size-4)

	pos := alignmentPositions(s.ver)
	last := len(pos) - 1
	for i, y := range pos {
		for j, x := range pos {
			// Not over the three finders.
			if (i == 0 && j == 0) || (i == 0 && j == last) || (i == last && j == 0) {
				continue
			}
			s.drawAlignment(x, y)
		}
	}
	s.drawFormat(0)
	s.drawVersion()
}

// drawFinder draws a finder centred on (x, y) with its light separator,
// clipped to the symbol.
func (s *symbol) drawFinder(x, y int) {
	for dy := -4; dy <= 4; dy++ {
		for dx := -4; dx <= 4; dx++ {
			xx, yy := x+dx, y+dy
			if xx < 0 || yy < 0 || xx >= s.size || yy >= s.size {
				continue
			}
			d := max(abs(dx), abs(dy))
			s.set(xx, yy, d != 2 && d != 4)
		}
	}
}

// drawAlignment draws a 5 × 5 alignment pattern centred on (x, y).
func (s *symbol) drawAlignment(x, y int) {
	for dy := -2; dy <= 2; dy++ {
		for dx := -2; dx <= 2; dx++ {
			s.set(x+dx, y+dy, max(abs(dx), abs(dy)) != 1)
		}
	}
}

// alignmentPositions is the rows (and columns) of a version's alignment
// patterns' centres: 6, then evenly spaced up to size−7.
func alignmentPositions(ver int) []int {
	if ver == 1 {
		return nil
	}
	n := ver/7 + 2
	step := (ver*4 + n*2 + 1) / (n*2 - 2) * 2
	out := make([]int, n)
	out[0] = 6
	for i, p := n-1, ver*4+10; i >= 1; i, p = i-1, p-step {
		out[i] = p
	}
	return out
}

// drawFormat writes the 15 format bits, level M and the mask, both copies,
// and the dark module beside the bottom-left finder.
func (s *symbol) drawFormat(mask int) {
	data := 0b00<<3 | mask // level M is 00
	rem := data
	for range 10 {
		rem = rem<<1 ^ (rem>>9)*0x537
	}
	bits := (data<<10 | rem) ^ 0x5412
	bit := func(i int) bool { return bits>>i&1 == 1 }

	for i := 0; i <= 5; i++ {
		s.set(8, i, bit(i))
	}
	s.set(8, 7, bit(6))
	s.set(8, 8, bit(7))
	s.set(7, 8, bit(8))
	for i := 9; i < 15; i++ {
		s.set(14-i, 8, bit(i))
	}
	for i := range 8 {
		s.set(s.size-1-i, 8, bit(i))
	}
	for i := 8; i < 15; i++ {
		s.set(8, s.size-15+i, bit(i))
	}
	s.set(8, s.size-8, true)
}

// drawVersion writes the 18 version bits, both copies, from version 7 on.
func (s *symbol) drawVersion() {
	if s.ver < 7 {
		return
	}
	rem := s.ver
	for range 12 {
		rem = rem<<1 ^ (rem>>11)*0x1F25
	}
	bits := s.ver<<12 | rem
	for i := range 18 {
		d := bits>>i&1 == 1
		a, b := s.size-11+i%3, i/3
		s.set(a, b, d)
		s.set(b, a, d)
	}
}

// drawCodewords places the codewords in the zigzag: two columns at a time
// from the right, up then down, skipping the vertical timing column and
// every function module. The remainder bits stay light.
func (s *symbol) drawCodewords(cw []byte) {
	i := 0
	for right := s.size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		up := (right+1)&2 == 0
		for v := range s.size {
			y := v
			if up {
				y = s.size - 1 - v
			}
			for j := range 2 {
				x := right - j
				if s.fn[y*s.size+x] || i >= len(cw)*8 {
					continue
				}
				s.dark[y*s.size+x] = cw[i>>3]>>(7-i&7)&1 == 1
				i++
			}
		}
	}
}

// applyMask flips every non-function module the mask selects; applying the
// same mask twice undoes it.
func (s *symbol) applyMask(mask int) {
	for y := range s.size {
		for x := range s.size {
			if s.fn[y*s.size+x] {
				continue
			}
			var flip bool
			switch mask {
			case 0:
				flip = (x+y)%2 == 0
			case 1:
				flip = y%2 == 0
			case 2:
				flip = x%3 == 0
			case 3:
				flip = (x+y)%3 == 0
			case 4:
				flip = (x/3+y/2)%2 == 0
			case 5:
				flip = x*y%2+x*y%3 == 0
			case 6:
				flip = (x*y%2+x*y%3)%2 == 0
			case 7:
				flip = ((x+y)%2+x*y%3)%2 == 0
			}
			if flip {
				s.dark[y*s.size+x] = !s.dark[y*s.size+x]
			}
		}
	}
}

// Penalty weights, ISO/IEC 18004 section 7.8.3.
const (
	penaltyN1 = 3
	penaltyN2 = 3
	penaltyN3 = 40
	penaltyN4 = 10
)

// penalty is the symbol's score under the four rules; lower reads better.
func (s *symbol) penalty() int {
	return s.penaltyRuns() + s.penaltyBlocks() + s.penaltyFinders() + s.penaltyBalance()
}

// penaltyRuns is rule 1: a run of five or more modules of one colour in a
// row or column scores N1 plus one for each module past five.
func (s *symbol) penaltyRuns() int {
	p := 0
	for _, horizontal := range []bool{true, false} {
		for i := range s.size {
			run := 0
			var prev bool
			for j := range s.size {
				d := s.line(horizontal, i, j)
				if j > 0 && d == prev {
					run++
				} else {
					if run >= 5 {
						p += penaltyN1 + run - 5
					}
					run, prev = 1, d
				}
			}
			if run >= 5 {
				p += penaltyN1 + run - 5
			}
		}
	}
	return p
}

// penaltyBlocks is rule 2: N2 for every 2 × 2 block of one colour.
func (s *symbol) penaltyBlocks() int {
	p := 0
	for y := 0; y+1 < s.size; y++ {
		for x := 0; x+1 < s.size; x++ {
			d := s.at(x, y)
			if d == s.at(x+1, y) && d == s.at(x, y+1) && d == s.at(x+1, y+1) {
				p += penaltyN2
			}
		}
	}
	return p
}

// penaltyFinders is rule 3: N3 for every dark-light-dark-dark-dark-light-
// dark run (1:1:3:1:1) in a row or column with four light modules, or the
// symbol's edge, before or after it.
func (s *symbol) penaltyFinders() int {
	pattern := [7]bool{true, false, true, true, true, false, true}
	p := 0
	for _, horizontal := range []bool{true, false} {
		for i := range s.size {
			for j := 0; j+7 <= s.size; j++ {
				match := true
				for k, want := range pattern {
					if s.line(horizontal, i, j+k) != want {
						match = false
						break
					}
				}
				if match && (s.lightSpan(horizontal, i, j-4, j) || s.lightSpan(horizontal, i, j+7, j+11)) {
					p += penaltyN3
				}
			}
		}
	}
	return p
}

// lightSpan reports whether line i has no dark module from from up to to;
// beyond the edge counts as light.
func (s *symbol) lightSpan(horizontal bool, i, from, to int) bool {
	for j := max(from, 0); j < min(to, s.size); j++ {
		if s.line(horizontal, i, j) {
			return false
		}
	}
	return true
}

// penaltyBalance is rule 4: N4 for every full 5% the share of dark modules
// is away from half.
func (s *symbol) penaltyBalance() int {
	dark := 0
	for _, d := range s.dark {
		if d {
			dark++
		}
	}
	total := len(s.dark)
	return abs(dark*2-total) * 10 / total * penaltyN4
}

// line is module j of row i (horizontal) or column i.
func (s *symbol) line(horizontal bool, i, j int) bool {
	if horizontal {
		return s.at(j, i)
	}
	return s.at(i, j)
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
