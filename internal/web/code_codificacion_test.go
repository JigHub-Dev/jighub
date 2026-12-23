package web

import (
	"bytes"
	"testing"
)

func TestDecodeText(t *testing.T) {
	for _, c := range []struct {
		name      string
		in        []byte
		want, enc string
	}{
		{"utf-8", []byte("año\n"), "año\n", ""},
		{"latin-1 que acaba en tilde", []byte("el texto acaba en \xe9"), "el texto acaba en é", encodingLatin1},
		{"utf-16 le", []byte("\xff\xfea\x00\xf1\x00\n\x00"), "añ\n", encodingUTF16},
		{"utf-16 be", []byte("\xfe\xff\x00a\x00\xf1"), "añ", encodingUTF16},
		{"latin-1", []byte("se\xf1al y ca\xf1\xf3n en una l\xednea larga de texto normal\n"), "señal y cañón en una línea larga de texto normal\n", encodingLatin1},
		{"binario con nulos", []byte("abc\xff\x00def"), "abc\xff\x00def", ""},
		{"binario con controles", []byte("abc\xff\x01def ghi jkl"), "abc\xff\x01def ghi jkl", ""},
		{"comprimido", bytes.Repeat([]byte{0xC9, 0xFE, 'a', 0x9C}, 8), string(bytes.Repeat([]byte{0xC9, 0xFE, 'a', 0x9C}, 8)), ""},
		{"utf-32", []byte("\xff\xfe\x00\x00a\x00\x00\x00"), "\xff\xfe\x00\x00a\x00\x00\x00", ""},
	} {
		out, enc := decodeText(c.in, false)
		if string(out) != c.want || enc != c.enc {
			t.Errorf("%s: %q %q", c.name, out, enc)
		}
	}
	if _, enc := decodeText([]byte("a\xc3"), true); enc != "" {
		t.Errorf("un corte no es otra codificación: %q", enc)
	}
	for in, want := range map[string]string{"ab€": "ab€", "ab\xe2\x82": "ab", "ab\xc3": "ab", "a\xffb": "a\xffb", "": ""} {
		if got := string(wholeRunes([]byte(in))); got != want {
			t.Errorf("wholeRunes(%q) = %q", in, got)
		}
	}
}
