// Package vpktest writes small packages in the game's formats for tests, so
// none of Valve's files have to be in the repository.
package vpktest

import (
	"bytes"
	"encoding/binary"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

// Write makes <dir>/pak01_dir.vpk with the given files (path -> content) in it.
func Write(t testing.TB, dir string, files map[string][]byte) string {
	t.Helper()
	le := binary.LittleEndian
	var tree, data bytes.Buffer
	for p, content := range files {
		ext := path.Ext(p)
		tree.WriteString(strings.TrimPrefix(ext, ".") + "\x00" + path.Dir(p) + "\x00" + strings.TrimSuffix(path.Base(p), ext) + "\x00")
		// crc, preload bytes, archive (0x7fff: this file), offset, length, terminator
		for _, field := range []any{uint32(0), uint16(0), uint16(0x7fff), uint32(data.Len()), uint32(len(content)), uint16(0xffff)} {
			_ = binary.Write(&tree, le, field)
		}
		tree.WriteString("\x00\x00") // end of this folder's names, end of this extension's folders
		data.Write(content)
	}
	tree.WriteString("\x00")
	var out bytes.Buffer
	_ = binary.Write(&out, le, []uint32{0x55aa1234, 1, uint32(tree.Len())})
	out.Write(tree.Bytes())
	out.Write(data.Bytes())
	file := filepath.Join(dir, "pak01_dir.vpk")
	if err := os.WriteFile(file, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

// Texture is an uncompressed RGBA .vtex_c of one colour.
func Texture(w, h int, rgba [4]byte) []byte {
	const headerSize = 68 // resource header (16), one block entry (12), texture header (40)
	le := binary.LittleEndian
	d := make([]byte, headerSize, headerSize+w*h*4)
	le.PutUint32(d[0:], headerSize)
	le.PutUint32(d[8:], 8)  // block list: right after the resource header
	le.PutUint32(d[12:], 1) // one block
	copy(d[16:], "DATA")
	le.PutUint32(d[20:], 8) // its data: right after the block list
	tex := d[28:]
	le.PutUint16(tex[20:], uint16(w))
	le.PutUint16(tex[22:], uint16(h))
	tex[26] = 4 // RGBA8888
	tex[27] = 1 // one mip
	return append(d, bytes.Repeat(rgba[:], w*h)...)
}
