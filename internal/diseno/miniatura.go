package diseno

import "slices"

// Shape es un rectángulo de la miniatura de un tema (lienzo de 120 × 88).
type Shape struct {
	X, Y, W, H, R int
	Fill, Stroke  string
}

// Thumb dibuja el tema en pequeño: sus colores, sus columnas y sus bloques en el orden en que salen.
func (p Preset) Thumb() []Shape {
	accent, bg := p.Theme.Accent, p.Theme.Background
	if accent == "" {
		accent = "#2f4fd0"
	}
	if bg == "" {
		bg = "#ffffff"
	}
	c := colors(bg, accent)
	radius := map[string]int{"rectas": 0, "suaves": 2, "redondas": 5}[p.Theme.Corners]
	gap := map[string]int{"compacta": 3, "normal": 5, "amplia": 8}[p.Theme.Density]
	out := []Shape{{W: 120, H: 88, Fill: c.bg, Stroke: "none"}}
	bar := func(x, y, w, h int, fill string) {
		out = append(out, Shape{X: x, Y: y, W: w, H: h, R: min(radius, h/2), Fill: fill, Stroke: "none"})
	}
	x, w := [2]int{14, 14}, [2]int{92, 92} // 0 estrecha, 1 ancha
	if slices.ContainsFunc(p.Blocks, func(b Block) bool { return b.Narrow }) {
		x, w = [2]int{7, 41}, [2]int{28, 72}
	}
	y := [2]int{7, 7}
	for _, b := range p.Blocks {
		col := 1
		if b.Narrow {
			col = 0
		}
		bx, by, bw := x[col], y[col], w[col]
		box := -1
		if b.Boxed {
			box = len(out)
			out = append(out, Shape{X: bx, Y: by, W: bw, R: radius, Fill: c.panel, Stroke: c.line})
			bx, by, bw = bx+4, by+4, bw-8
		}
		h := 0
		switch b.ID {
		case "foto":
			side := min(bw, 20)
			r := side / 2
			if b.Variant == "cuadrada" {
				side, r = bw, radius
			}
			out = append(out, Shape{X: bx, Y: by, W: side, H: side, R: r, Fill: c.accent, Stroke: "none"})
			h = side
		case "fijados", "proyectos":
			switch b.Variant {
			case "lista":
				for i := range 2 {
					bar(bx, by+i*7, bw, 1, c.line)
					bar(bx, by+i*7+3, bw/2, 2, c.accent)
				}
				h = 13
			case "destacado":
				bar(bx, by, bw, 13, c.line)
				bar(bx+4, by+4, bw/2, 4, c.accent)
				bar(bx, by+16, bw/2-2, 7, c.line)
				h = 23
			default:
				half := (bw - 4) / 2
				for i := range 2 {
					out = append(out, Shape{X: bx + i*(half+4), Y: by, W: half, H: 12, R: radius, Fill: c.panel, Stroke: c.line})
					bar(bx+i*(half+4)+3, by+3, half-8, 2, c.accent)
				}
				h = 12
			}
		case "calendario":
			for col := range bw / 4 {
				for row := range 3 {
					fill := c.line
					if (col*7+row*5)%3 == 0 {
						fill = c.accent
					}
					bar(bx+col*4, by+row*4, 3, 3, fill)
				}
			}
			h = 11
		case "actividad":
			for i := range 3 {
				bar(bx, by+i*7, bw*(9-i)/10, 2, c.accent)
				bar(bx, by+i*7+3, bw*(5+i)/10, 2, c.ink2)
			}
			h = 19
		case "datos", "readme":
			bar(bx, by, bw*3/5, 3, c.ink)
			bar(bx, by+5, bw*9/10, 2, c.ink2)
			bar(bx, by+9, bw*7/10, 2, c.ink2)
			h = 11
		default:
			bar(bx, by, bw*3/5, 2, c.ink2)
			bar(bx, by+4, bw*2/5, 2, c.ink2)
			h = 6
		}
		if box >= 0 {
			h += 8
			out[box].H = h
		}
		y[col] += h + gap
	}
	return out
}
