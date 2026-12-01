package qr

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"fmt"
	"image/color"
	"image/png"
	"os"
	"strconv"
	"strings"
	"testing"
)

// goldenCase is one case from testdata/golden.txt.
type goldenCase struct {
	name          string
	data          []byte
	version, mask int
	rows          []string
}

func readGolden(t *testing.T) []goldenCase {
	t.Helper()
	f, err := os.Open("testdata/golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []goldenCase
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "" || line == "#" || strings.HasPrefix(line, "# "):
			// A blank line or a comment; rows hold only '#' and '.'.
		case strings.HasPrefix(line, "case "):
			out = append(out, goldenCase{name: strings.TrimPrefix(line, "case ")})
		case strings.HasPrefix(line, "data "):
			b, err := hex.DecodeString(strings.TrimPrefix(line, "data "))
			if err != nil {
				t.Fatal(err)
			}
			out[len(out)-1].data = b
		case strings.HasPrefix(line, "version "):
			out[len(out)-1].version, _ = strconv.Atoi(strings.TrimPrefix(line, "version "))
		case strings.HasPrefix(line, "mask "):
			out[len(out)-1].mask, _ = strconv.Atoi(strings.TrimPrefix(line, "mask "))
		default:
			out[len(out)-1].rows = append(out[len(out)-1].rows, line)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func (c *Code) rows() []string {
	out := make([]string, c.Size)
	for y := range c.Size {
		var b strings.Builder
		for x := range c.Size {
			if c.Dark(x, y) {
				b.WriteByte('#')
			} else {
				b.WriteByte('.')
			}
		}
		out[y] = b.String()
	}
	return out
}

// TestGolden compares every module with the reference encoder's matrix,
// with the reference's mask forced (testdata/golden.txt says why).
func TestGolden(t *testing.T) {
	cases := readGolden(t)
	if len(cases) < 16 {
		t.Fatalf("read %d golden cases, want at least 16", len(cases))
	}
	versions, masks := map[int]bool{}, map[int]bool{}
	for _, g := range cases {
		t.Run(g.name, func(t *testing.T) {
			versions[g.version], masks[g.mask] = true, true
			if len(g.rows) != 17+4*g.version {
				t.Fatalf("golden has %d rows, want %d", len(g.rows), 17+4*g.version)
			}
			c, err := encode(g.data, g.mask)
			if err != nil {
				t.Fatal(err)
			}
			if c.Version != g.version || c.Mask != g.mask {
				t.Fatalf("version %d mask %d, want %d and %d", c.Version, c.Mask, g.version, g.mask)
			}
			got := c.rows()
			for y := range got {
				if got[y] != g.rows[y] {
					t.Fatalf("row %d:\n got %s\nwant %s", y, got[y], g.rows[y])
				}
			}
			// Encode (penalty-chosen mask) makes the same symbol but for
			// the mask: unmasked, the two agree.
			auto, err := Encode(g.data)
			if err != nil {
				t.Fatal(err)
			}
			if auto.Version != g.version {
				t.Fatalf("Encode chose version %d, want %d", auto.Version, g.version)
			}
			if !bytes.Equal(unmasked(auto), unmasked(c)) {
				t.Fatal("Encode's symbol, unmasked, differs from the forced one")
			}
		})
	}
	for _, v := range []int{1, 2, 6, 7, 10, 14, 20} {
		if !versions[v] {
			t.Errorf("no golden case at version %d", v)
		}
	}
	if len(masks) != 8 {
		t.Errorf("golden cases cover masks %v, want all eight", masks)
	}
}

// unmasked is the code's modules with its mask undone and the format
// information cleared, as bytes ('#', '.').
func unmasked(c *Code) []byte {
	s := newSymbol(c.Version)
	s.drawFunctions()
	copy(s.dark, c.dark)
	s.applyMask(c.Mask)
	s.drawFormat(0)
	return []byte(strings.Join((&Code{Size: s.size, dark: s.dark}).rows(), "\n"))
}

// TestCapacity holds each version's edge: the most bytes it holds, and one
// more takes the next version; past 666 bytes is ErrTooLong.
func TestCapacity(t *testing.T) {
	want := []int{0, 14, 26, 42, 62, 84, 106, 122, 152, 180, 213, 251, 287, 331, 362, 412, 450, 504, 560, 624, 666}
	for v := 1; v <= MaxVersion; v++ {
		c, err := Encode(bytes.Repeat([]byte("a"), want[v]))
		if err != nil || c.Version != v {
			t.Fatalf("%d bytes: version %v, %v; want %d", want[v], c, err, v)
		}
		if v < MaxVersion {
			c, err = Encode(bytes.Repeat([]byte("a"), want[v]+1))
			if err != nil || c.Version != v+1 {
				t.Fatalf("%d bytes: %v, %v; want version %d", want[v]+1, c, err, v+1)
			}
		}
		// The block structure accounts for every codeword.
		raw := rawModules(v)
		if raw/8 != dataCodewords(v)+eccPerBlock[v]*numBlocks[v] {
			t.Errorf("version %d: codewords don't add up", v)
		}
	}
	if _, err := Encode(bytes.Repeat([]byte("a"), MaxBytes+1)); err != ErrTooLong {
		t.Fatalf("667 bytes: %v, want ErrTooLong", err)
	}
	if MaxBytes != want[MaxVersion] {
		t.Fatalf("MaxBytes %d, want %d", MaxBytes, want[MaxVersion])
	}
}

// TestMaskIsLowestPenalty holds Encode to the lowest-penalty mask, the
// lower one on a tie.
func TestMaskIsLowestPenalty(t *testing.T) {
	for _, data := range []string{"a", "https://vaquero.example.com/p/VAQ/t/VAQ-300", strings.Repeat("xyz0", 60)} {
		c, err := Encode([]byte(data))
		if err != nil {
			t.Fatal(err)
		}
		chosen := -1
		for m := range 8 {
			f, _ := encode([]byte(data), m)
			p := (&symbol{ver: f.Version, size: f.Size, dark: f.dark}).penalty()
			if chosen < 0 || p < chosen {
				chosen = p
			}
			if m == c.Mask && p != chosen {
				t.Fatalf("%q: mask %d scores %d, not the lowest", data, m, p)
			}
		}
		g, _ := encode([]byte(data), c.Mask)
		if p := (&symbol{ver: g.Version, size: g.Size, dark: g.dark}).penalty(); p != chosen {
			t.Fatalf("%q: chosen mask %d scores %d, lowest is %d", data, c.Mask, p, chosen)
		}
	}
}

// TestPenaltyRules scores small hand-made symbols under each rule.
func TestPenaltyRules(t *testing.T) {
	grid := func(rows ...string) *symbol {
		s := &symbol{size: len(rows), dark: make([]bool, len(rows)*len(rows))}
		for y, r := range rows {
			for x, ch := range r {
				s.dark[y*s.size+x] = ch == '#'
			}
		}
		return s
	}
	// Rule 1: seven rows of seven score 3+2 each; each column, its one
	// dark module then six light, 3+1.
	s := grid("#######", ".......", ".......", ".......", ".......", ".......", ".......")
	if got, want := s.penaltyRuns(), 7*5+7*4; got != want {
		t.Errorf("rule 1: %d, want %d", got, want)
	}
	// Rule 2: a 3 × 3 square holds four 2 × 2 blocks.
	s = grid("###", "###", "###")
	if got := s.penaltyBlocks(); got != 4*penaltyN2 {
		t.Errorf("rule 2: %d, want %d", got, 4*penaltyN2)
	}
	// Rule 3: the finder-like run at the left edge of an 11-wide row with
	// four light after it counts; one with dark on both sides doesn't.
	s = grid(
		"#.###.#....",
		"...........",
		"...........",
		"...........",
		"...........",
		"...........",
		"...........",
		"...........",
		"...........",
		"...........",
		"...........",
	)
	if got := s.penaltyFinders(); got != penaltyN3 {
		t.Errorf("rule 3: %d, want %d", got, penaltyN3)
	}
	s = grid(
		"##.###.#.##",
		"#.........#",
		"#.........#",
		"#.........#",
		"#.........#",
		"#.........#",
		"#.........#",
		"#.........#",
		"#.........#",
		"#.........#",
		"#.........#",
	)
	if got := s.penaltyFinders(); got != 0 {
		t.Errorf("rule 3, hemmed in: %d, want 0", got)
	}
	// Rule 4: all light is 50% off, ten 5% steps.
	s = grid("....", "....", "....", "....")
	if got := s.penaltyBalance(); got != 10*penaltyN4 {
		t.Errorf("rule 4: %d, want %d", got, 10*penaltyN4)
	}
	s = grid("##..", "##..", "..##", "..##")
	if got := s.penaltyBalance(); got != 0 {
		t.Errorf("rule 4, balanced: %d, want 0", got)
	}
}

// TestPNG draws black on white with the quiet zone, at the scale asked.
func TestPNG(t *testing.T) {
	c, err := Encode([]byte("https://vaquero.example.com/"))
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(c.PNG(3)))
	if err != nil {
		t.Fatal(err)
	}
	side := (c.Size + 2*QuietZone) * 3
	if b := img.Bounds(); b.Dx() != side || b.Dy() != side {
		t.Fatalf("PNG is %v, want %d a side", b, side)
	}
	black := color.GrayModel.Convert(color.Black)
	white := color.GrayModel.Convert(color.White)
	for y := range side {
		for x := range side {
			want := white
			if c.Dark(x/3-QuietZone, y/3-QuietZone) {
				want = black
			}
			if got := color.GrayModel.Convert(img.At(x, y)); got != want {
				t.Fatalf("pixel (%d, %d) is %v, want %v", x, y, got, want)
			}
		}
	}
}

// FuzzEncode reads every code back: the format information names level M
// and the mask, each block's error correction checks, and the data is the
// input. Over 666 bytes is ErrTooLong.
func FuzzEncode(f *testing.F) {
	f.Add([]byte("https://vaquero.example.com/p/VAQ/t/VAQ-300?q=1"))
	f.Add([]byte{})
	f.Add(bytes.Repeat([]byte{0xff}, 213))
	f.Add(bytes.Repeat([]byte("é"), 333))
	f.Fuzz(func(t *testing.T, data []byte) {
		c, err := Encode(data)
		if len(data) > MaxBytes {
			if err != ErrTooLong {
				t.Fatalf("%d bytes: %v, want ErrTooLong", len(data), err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if c.Version > 1 && 4+countBits(c.Version-1)+8*len(data) <= 8*dataCodewords(c.Version-1) {
			t.Fatalf("%d bytes in version %d: a smaller one fits", len(data), c.Version)
		}
		got, err := readBack(c)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("read back %x, want %x", got, data)
		}
	})
}

// readBack decodes c the long way round: the format bits, the mask
// undone, the zigzag read, the blocks taken apart and checked, the data.
func readBack(c *Code) ([]byte, error) {
	s := newSymbol(c.Version)
	s.drawFunctions()
	fn := s.fn
	// Format bits, first copy, read back as drawFormat placed them.
	pos := [][2]int{{8, 0}, {8, 1}, {8, 2}, {8, 3}, {8, 4}, {8, 5}, {8, 7}, {8, 8}, {7, 8}, {5, 8}, {4, 8}, {3, 8}, {2, 8}, {1, 8}, {0, 8}}
	bits := 0
	for i, p := range pos {
		if c.Dark(p[0], p[1]) {
			bits |= 1 << i
		}
	}
	bits ^= 0x5412
	if bits>>13 != 0 {
		return nil, fmt.Errorf("level bits %b, want M (00)", bits>>13)
	}
	if mask := bits >> 10 & 7; mask != c.Mask {
		return nil, fmt.Errorf("format names mask %d, code says %d", mask, c.Mask)
	}
	m := &symbol{ver: c.Version, size: c.Size, dark: append([]bool(nil), c.dark...), fn: fn}
	m.applyMask(c.Mask)

	// Zigzag, as drawCodewords.
	raw := rawModules(c.Version) / 8
	cw := make([]byte, raw)
	i := 0
	for right := m.size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		up := (right+1)&2 == 0
		for v := range m.size {
			y := v
			if up {
				y = m.size - 1 - v
			}
			for j := range 2 {
				x := right - j
				if fn[y*m.size+x] || i >= raw*8 {
					continue
				}
				if m.at(x, y) {
					cw[i>>3] |= 0x80 >> (i & 7)
				}
				i++
			}
		}
	}

	// De-interleave and check each block.
	nb, ecc := numBlocks[c.Version], eccPerBlock[c.Version]
	short := nb - raw%nb
	shortLen := raw/nb - ecc
	blocks := make([][]byte, nb)
	k := 0
	for d := 0; d <= shortLen; d++ {
		for b := range nb {
			if d < shortLen || b >= short {
				blocks[b] = append(blocks[b], cw[k])
				k++
			}
		}
	}
	var data []byte
	div := rsDivisor(ecc)
	for range ecc {
		for b := range nb {
			blocks[b] = append(blocks[b], cw[k])
			k++
		}
	}
	for b := range nb {
		n := len(blocks[b]) - ecc
		if !bytes.Equal(rsRemainder(blocks[b][:n], div), blocks[b][n:]) {
			return nil, fmt.Errorf("block %d: error correction doesn't check", b)
		}
		data = append(data, blocks[b][:n]...)
	}

	// Mode, count, bytes.
	bit := func(at int) int { return int(data[at>>3]>>(7-at&7)) & 1 }
	read := func(at, n int) int {
		v := 0
		for j := range n {
			v = v<<1 | bit(at+j)
		}
		return v
	}
	if mode := read(0, 4); mode != 0b0100 {
		return nil, fmt.Errorf("mode %04b, want byte (0100)", mode)
	}
	cb := countBits(c.Version)
	n := read(4, cb)
	out := make([]byte, n)
	for j := range n {
		out[j] = byte(read(4+cb+8*j, 8))
	}
	return out, nil
}
