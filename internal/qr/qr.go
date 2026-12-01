// Package qr encodes a short text, such as a page's address, as a QR code
// (VAQ-300), with the standard library only.
//
// It does one thing: byte mode, error correction level M (about 15% of the
// symbol can be lost), versions 1 to 20 (21 to 97 modules a side, up to 666
// bytes), the smallest version the data fits. The mask is the one of the
// eight with the lowest penalty under ISO/IEC 18004's four rules, scored as
// the widely used ZXing encoder scores them (its rule 3 matches only the
// 1:1:3:1:1 pattern one module wide, with four light modules, or the edge,
// on either side); a tie goes to the lower mask. Any mask makes a valid
// code; the penalty only picks the easiest to read.
//
// Encode returns ErrTooLong for data over 666 bytes. Code.PNG draws the
// symbol black on white, whatever the page's theme, with the four-module
// quiet zone the standard asks for.
//
// The tests compare whole matrices with golden ones made once by an
// established encoder outside this repo (testdata/golden.txt says how).
package qr

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
)

// MaxVersion is the largest version Encode makes, and MaxBytes the most
// data it holds at level M.
const (
	MaxVersion = 20
	MaxBytes   = 666
)

// QuietZone is the light border, in modules, PNG draws around the symbol.
const QuietZone = 4

// ErrTooLong is data over MaxBytes.
var ErrTooLong = errors.New("qr: data too long for a version 20 code")

// Code is an encoded symbol: Size × Size modules, without the quiet zone.
type Code struct {
	Version int
	Mask    int
	Size    int
	dark    []bool // row-major
}

// Dark reports whether the module at column x, row y is dark; outside the
// symbol it is light.
func (c *Code) Dark(x, y int) bool {
	if x < 0 || y < 0 || x >= c.Size || y >= c.Size {
		return false
	}
	return c.dark[y*c.Size+x]
}

// Encode makes the smallest code that holds data at level M, with the mask
// the penalty rules choose.
func Encode(data []byte) (*Code, error) {
	return encode(data, -1)
}

// encode is Encode with the mask forced when mask is 0 to 7 (the tests).
func encode(data []byte, mask int) (*Code, error) {
	ver := 0
	for v := 1; v <= MaxVersion; v++ {
		if 4+countBits(v)+8*len(data) <= 8*dataCodewords(v) {
			ver = v
			break
		}
	}
	if ver == 0 {
		return nil, ErrTooLong
	}
	codewords := interleave(ver, dataBytes(ver, data))

	s := newSymbol(ver)
	s.drawFunctions()
	s.drawCodewords(codewords)

	if mask < 0 {
		best := -1
		for m := range 8 {
			s.applyMask(m)
			s.drawFormat(m)
			if p := s.penalty(); best < 0 || p < best {
				best, mask = p, m
			}
			s.applyMask(m) // XOR again: undone
		}
	}
	s.applyMask(mask)
	s.drawFormat(mask)
	return &Code{Version: ver, Mask: mask, Size: s.size, dark: s.dark}, nil
}

// PNG draws the code black on white, scale pixels a module, with the quiet
// zone: (Size+2·QuietZone)·scale pixels a side.
func (c *Code) PNG(scale int) []byte {
	if scale < 1 {
		scale = 1
	}
	side := (c.Size + 2*QuietZone) * scale
	img := image.NewPaletted(image.Rect(0, 0, side, side), color.Palette{color.White, color.Black})
	for y := range side {
		my := y/scale - QuietZone
		for x := range side {
			if c.Dark(x/scale-QuietZone, my) {
				img.Pix[y*img.Stride+x] = 1
			}
		}
	}
	var b bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&b, img); err != nil {
		// Encoding a valid in-memory image to a buffer can't fail.
		panic("qr: " + err.Error())
	}
	return b.Bytes()
}

// Level M's error correction for versions 1 to 20 (index 0 unused): the
// error correction codewords in each block, and the number of blocks.
var (
	eccPerBlock = [MaxVersion + 1]int{0, 10, 16, 26, 18, 24, 16, 18, 22, 22, 26, 30, 22, 22, 24, 24, 28, 28, 26, 26, 26}
	numBlocks   = [MaxVersion + 1]int{0, 1, 1, 1, 2, 2, 4, 4, 4, 5, 5, 5, 8, 9, 9, 10, 10, 11, 13, 14, 16}
)

// countBits is the width of byte mode's character count.
func countBits(ver int) int {
	if ver <= 9 {
		return 8
	}
	return 16
}

// rawModules is the number of modules a version has for data and error
// correction: everything but the function patterns and format and version
// information.
func rawModules(ver int) int {
	n := (16*ver+128)*ver + 64
	if ver >= 2 {
		align := ver/7 + 2
		n -= (25*align-10)*align - 55
		if ver >= 7 {
			n -= 36
		}
	}
	return n
}

// dataCodewords is the number of data codewords at level M.
func dataCodewords(ver int) int {
	return rawModules(ver)/8 - eccPerBlock[ver]*numBlocks[ver]
}

// dataBytes is the data codewords: mode 0100, the count, the bytes, up to
// four terminator bits, zero bits to a byte, then 0xEC 0x11 alternating.
func dataBytes(ver int, data []byte) []byte {
	var w bitWriter
	w.put(0b0100, 4)
	w.put(len(data), countBits(ver))
	for _, b := range data {
		w.put(int(b), 8)
	}
	capBits := 8 * dataCodewords(ver)
	w.put(0, min(4, capBits-w.n))
	w.put(0, (8-w.n%8)%8)
	for pad := 0xEC; len(w.b) < dataCodewords(ver); pad ^= 0xEC ^ 0x11 {
		w.b = append(w.b, byte(pad))
	}
	return w.b
}

// bitWriter appends bits most significant first.
type bitWriter struct {
	b []byte
	n int // bits written
}

func (w *bitWriter) put(v, bits int) {
	for i := bits - 1; i >= 0; i-- {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		if v>>i&1 == 1 {
			w.b[len(w.b)-1] |= 0x80 >> (w.n % 8)
		}
		w.n++
	}
}

// interleave splits the data into blocks (the short ones first, one data
// codeword shorter), adds each block's error correction, and reads the
// blocks column by column, data then error correction.
func interleave(ver int, data []byte) []byte {
	nb, ecc := numBlocks[ver], eccPerBlock[ver]
	raw := rawModules(ver) / 8
	short := nb - raw%nb
	shortLen := raw/nb - ecc // data codewords in a short block
	div := rsDivisor(ecc)

	blocks := make([][]byte, nb)
	eccs := make([][]byte, nb)
	k := 0
	for i := range nb {
		n := shortLen
		if i >= short {
			n++
		}
		blocks[i] = data[k : k+n]
		eccs[i] = rsRemainder(blocks[i], div)
		k += n
	}
	out := make([]byte, 0, raw)
	for i := 0; i <= shortLen; i++ {
		for j := range nb {
			if i < len(blocks[j]) {
				out = append(out, blocks[j][i])
			}
		}
	}
	for i := range ecc {
		for j := range nb {
			out = append(out, eccs[j][i])
		}
	}
	return out
}

// gfMul multiplies in GF(2^8) modulo x^8+x^4+x^3+x^2+1.
func gfMul(x, y byte) byte {
	var z byte
	for i := 7; i >= 0; i-- {
		hi := z & 0x80
		z <<= 1
		if hi != 0 {
			z ^= 0x1D
		}
		if y>>i&1 == 1 {
			z ^= x
		}
	}
	return z
}

// rsDivisor is the Reed–Solomon generator polynomial of the given degree,
// (x−α^0)(x−α^1)…, its coefficients from the highest power down, the
// leading 1 left out.
func rsDivisor(degree int) []byte {
	out := make([]byte, degree)
	out[degree-1] = 1
	root := byte(1)
	for range degree {
		for j := range out {
			out[j] = gfMul(out[j], root)
			if j+1 < len(out) {
				out[j] ^= out[j+1]
			}
		}
		root = gfMul(root, 0x02)
	}
	return out
}

// rsRemainder is data's error correction under div.
func rsRemainder(data, div []byte) []byte {
	out := make([]byte, len(div))
	for _, b := range data {
		f := b ^ out[0]
		copy(out, out[1:])
		out[len(out)-1] = 0
		for i, d := range div {
			out[i] ^= gfMul(d, f)
		}
	}
	return out
}
