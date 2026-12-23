package web

import (
	"bytes"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

// Un archivo de texto que no está en UTF-8 (UTF-16 con marca de orden de bytes, como los que escribe Windows, o Latin-1) no es
// un binario: se muestra convertido y se dice. El crudo y la descarga dan siempre los bytes originales.

const (
	encodingUTF16  = "UTF-16"
	encodingLatin1 = "Windows-1252 (Latin-1)"
	// encodingSample es lo que se mira para decidir que algo es texto de 8 bits y no un binario.
	encodingSample = 8 << 10
)

// wholeRunes quita el carácter que un corte dejó a medias al final, como mucho 3 bytes. Nunca recorre hacia atrás más que eso:
// un byte inválido en mitad del texto no es un corte.
func wholeRunes(data []byte) []byte {
	for i := 1; i < utf8.UTFMax && i <= len(data); i++ {
		if c := data[len(data)-i]; utf8.RuneStart(c) {
			if !utf8.FullRune(data[len(data)-i:]) {
				return data[:len(data)-i]
			}
			break
		}
	}
	return data
}

// decodeText devuelve el texto en UTF-8 y cómo estaba escrito. Con enc vacío no hay nada que convertir: es UTF-8 o es binario.
// cut dice que data es solo el principio del archivo, así que puede acabar a medias de un carácter.
func decodeText(data []byte, cut bool) (out []byte, enc string) {
	if len(data) >= 2 && (data[0] == 0xFF && data[1] == 0xFE || data[0] == 0xFE && data[1] == 0xFF) {
		return decodeUTF16(data)
	}
	sample := data[:min(len(data), encodingSample)]
	if utf8.Valid(data) || cut && utf8.Valid(wholeRunes(data)) {
		return data, ""
	}
	high := 0
	for _, c := range sample {
		switch {
		case c >= 0x80:
			high++
		case c < 0x20 && c != '\t' && c != '\n' && c != '\r' && c != '\f' && c != 0x1B, c == 0x7F:
			return data, ""
		}
	}
	// Un texto latino lleva pocos bytes altos; lo comprimido y lo cifrado, la mitad.
	if high*10 > len(sample)*3 || bytes.IndexByte(data, 0) >= 0 {
		return data, ""
	}
	conv, err := charmap.Windows1252.NewDecoder().Bytes(data)
	if err != nil {
		return data, ""
	}
	return conv, encodingLatin1
}

func decodeUTF16(data []byte) ([]byte, string) {
	little := data[0] == 0xFF
	units := make([]uint16, 0, len(data)/2)
	for i := 2; i+1 < len(data); i += 2 {
		a, b := uint16(data[i]), uint16(data[i+1])
		if little {
			a, b = b, a
		}
		u := a<<8 | b
		if u == 0 { // UTF-32 o un binario que empieza como la marca
			return data, ""
		}
		units = append(units, u)
	}
	return []byte(string(utf16.Decode(units))), encodingUTF16
}
