package vcuentas

import (
	"strconv"
	"strings"

	"github.com/boombuler/barcode/qr"
)

// qrDibujo es un código QR como un único trazo SVG, en unidades de módulo.
type qrDibujo struct {
	Box  string // viewBox, con el margen blanco de 4 módulos que pide la norma
	Path string // los módulos oscuros
}

const qrMargen = 4

// qrDe dibuja `text` como QR. Se genera en el servidor: el secreto del alta no pasa por ningún JavaScript ni servicio ajeno.
// Devuelve un dibujo vacío si el texto no cabe en un QR.
func QrDe(text string) qrDibujo {
	code, err := qr.Encode(text, qr.M, qr.Auto)
	if err != nil {
		return qrDibujo{}
	}
	b := code.Bounds()
	var d strings.Builder
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if r, _, _, _ := code.At(x, y).RGBA(); r != 0 {
				continue
			}
			run := 1
			for x+run < b.Max.X {
				if r, _, _, _ := code.At(x+run, y).RGBA(); r != 0 {
					break
				}
				run++
			}
			d.WriteString("M" + strconv.Itoa(x-b.Min.X+qrMargen) + " " + strconv.Itoa(y-b.Min.Y+qrMargen) + "h" + strconv.Itoa(run) + "v1h-" + strconv.Itoa(run) + "z")
			x += run - 1
		}
	}
	side := strconv.Itoa(b.Dx() + 2*qrMargen)
	return qrDibujo{Box: "0 0 " + side + " " + side, Path: d.String()}
}
