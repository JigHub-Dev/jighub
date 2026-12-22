package imaging

import (
	"bytes"
	"encoding/binary"
)

// HeaderSize lee el ancho y el alto de un GIF o un WebP solo de su cabecera, sin su decodificador. Los dos decodificadores
// entran en el programa (aparte.go), pero solo se llaman en el proceso aparte.
func HeaderSize(b []byte) (width, height int, format string, ok bool) {
	le16 := func(at int) int { return int(binary.LittleEndian.Uint16(b[at:])) }
	switch {
	case len(b) >= 10 && (string(b[:6]) == "GIF87a" || string(b[:6]) == "GIF89a"):
		width, height, format = le16(6), le16(8), "gif"
	case len(b) >= 30 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		format = "webp"
		switch string(b[12:16]) {
		case "VP8 ":
			if string(b[23:26]) == "\x9d\x01\x2a" {
				width, height = le16(26)&0x3fff, le16(28)&0x3fff
			}
		case "VP8L":
			if b[20] == 0x2f {
				bits := binary.LittleEndian.Uint32(b[21:])
				width, height = int(bits&0x3fff)+1, int(bits>>14&0x3fff)+1
			}
		case "VP8X":
			width, height = le16(24)|int(b[26])<<16+1, le16(27)|int(b[29])<<16+1
		}
	}
	return width, height, format, width > 0 && height > 0
}

type webpTraits struct {
	animated    bool
	heavy       bool // sin pérdida o con transparencia: decodificarlo cuesta varias veces más
	orientation int  // etiqueta EXIF, 1 a 8
}

// webpInfo recorre los bloques de un WebP. No decodifica ni copia nada.
func webpInfo(b []byte) webpTraits {
	info := webpTraits{orientation: 1}
	for i := 12; i+8 <= len(b); {
		id, n := string(b[i:i+4]), int(binary.LittleEndian.Uint32(b[i+4:]))
		body := b[i+8:]
		if n < len(body) {
			body = body[:n]
		}
		switch id {
		case "VP8X":
			if len(body) > 0 {
				info.animated = info.animated || body[0]&0x02 != 0
				info.heavy = info.heavy || body[0]&0x10 != 0
			}
		case "ANIM", "ANMF":
			info.animated = true
		case "VP8L", "ALPH":
			info.heavy = true
		case "EXIF":
			info.orientation = tiffOrientation(bytes.TrimPrefix(body, []byte("Exif\x00\x00")))
		}
		i += 8 + n + n&1
	}
	return info
}
