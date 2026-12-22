package gallery

import (
	"crypto/sha256"
	"encoding/binary"
	"strconv"
	"strings"
)

// La portada generada: un SVG que sale solo del identificador del proyecto (el mismo proyecto se ve siempre igual). Todas
// dibujan el tronco lineal de jig (una línea con sus cambios como nodos) en una de ocho composiciones y ocho paletas, con el
// cobalto de la casa en casi todas. Solo atributos de presentación: la CSP de jighub no admite `style=` ni `<style>`; sin
// `id` (una página lleva muchas), sin degradados y sin texto.

const (
	coverW = 640
	coverH = 400
)

// palette son los colores de una portada: fondo, tronco, formas de fondo y el nodo que destaca.
type palette struct{ bg, trunk, soft, mark string }

var palettes = [...]palette{
	{"#156cdd", "#ffffff", "#3f86e6", "#ffd275"}, // cobalto
	{"#101c36", "#5ea8f9", "#243557", "#eaf3ff"}, // noche
	{"#eaf3ff", "#156cdd", "#c3dbf8", "#14161b"}, // papel
	{"#14161b", "#eef1f8", "#2a2e38", "#3f8cf0"}, // tinta
	{"#eec05b", "#14213f", "#f5d58e", "#156cdd"}, // ámbar
	{"#0e5a45", "#c9f2df", "#1a735a", "#7fbdff"}, // bosque
	{"#a9432b", "#ffe9df", "#bf5d44", "#14213f"}, // ladrillo
	{"#33307f", "#cfcafd", "#48449a", "#eec05b"}, // índigo
}

var families = [...]func(*canvas){drawBranches, drawLog, drawSwarm, drawArcs, drawSteps, drawRoute, drawFocus, drawLanes}

// recipe dice qué composición y qué paleta le tocan a un proyecto, y con qué semilla se colocan las piezas.
func recipe(id [16]byte) (family, colors int, seed uint64) {
	h := sha256.Sum256(append([]byte("jighub cover v1"), id[:]...))
	return int(h[0]) % len(families), int(h[1]) % len(palettes), binary.BigEndian.Uint64(h[2:10])
}

// Generated devuelve el SVG de la portada generada de un proyecto, listo para escribirlo dentro de la página. Es decorativo
// (aria-hidden): el nombre del proyecto va al lado, en texto. viewBox 640x400; el tamaño lo pone quien lo coloca
// (la clase es «portada-gen»).
func Generated(id [16]byte) string {
	family, colors, seed := recipe(id)
	c := &canvas{p: palettes[colors], seed: seed}
	c.b.Grow(4096)
	c.b.WriteString(`<svg class="portada-gen" viewBox="0 0 640 400" preserveAspectRatio="xMidYMid slice" aria-hidden="true" focusable="false" xmlns="http://www.w3.org/2000/svg">`)
	c.rect(0, 0, coverW, coverH, 0, c.p.bg)
	mirror := c.n(2) == 1
	if mirror {
		c.b.WriteString(`<g transform="matrix(-1 0 0 1 640 0)">`)
	}
	families[family](c)
	if mirror {
		c.b.WriteString(`</g>`)
	}
	c.b.WriteString(`</svg>`)
	return c.b.String()
}

// canvas escribe las formas y reparte azar repetible (splitmix64: no cambia con la versión de Go).
type canvas struct {
	b    strings.Builder
	p    palette
	seed uint64
}

// n devuelve un entero en [0, max).
func (c *canvas) n(max int) int {
	c.seed += 0x9e3779b97f4a7c15
	z := c.seed
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	z ^= z >> 31
	return int(z % uint64(max))
}

// between devuelve un entero en [lo, hi].
func (c *canvas) between(lo, hi int) int { return lo + c.n(hi-lo+1) }

func (c *canvas) rect(x, y, w, h, r int, fill string) {
	c.b.WriteString(`<rect x="` + strconv.Itoa(x) + `" y="` + strconv.Itoa(y) + `" width="` + strconv.Itoa(w) + `" height="` + strconv.Itoa(h) + `"`)
	if r > 0 {
		c.b.WriteString(` rx="` + strconv.Itoa(r) + `"`)
	}
	c.b.WriteString(` fill="` + fill + `"/>`)
}

func (c *canvas) circle(x, y, r int, fill string) {
	c.b.WriteString(`<circle cx="` + strconv.Itoa(x) + `" cy="` + strconv.Itoa(y) + `" r="` + strconv.Itoa(r) + `" fill="` + fill + `"/>`)
}

func (c *canvas) ring(x, y, r int, stroke string, width int) {
	c.b.WriteString(`<circle cx="` + strconv.Itoa(x) + `" cy="` + strconv.Itoa(y) + `" r="` + strconv.Itoa(r) + `" fill="none" stroke="` + stroke +
		`" stroke-width="` + strconv.Itoa(width) + `"/>`)
}

// node es un cambio: un punto relleno, o hueco (el fondo por dentro) cuando todavía no entra.
func (c *canvas) node(x, y, r int, color string, hollow bool) {
	if hollow {
		c.circle(x, y, r, c.p.bg)
		c.ring(x, y, r, color, max(r/3, 3))
		return
	}
	c.circle(x, y, r, color)
}

// path dibuja una línea abierta con las puntas redondas.
func (c *canvas) path(d, stroke string, width int) {
	c.b.WriteString(`<path d="` + d + `" fill="none" stroke="` + stroke + `" stroke-width="` + strconv.Itoa(width) +
		`" stroke-linecap="round" stroke-linejoin="round"/>`)
}

// faint es una línea secundaria en el color del tronco, apagada: se ve igual de bien en las paletas claras y oscuras.
func (c *canvas) faint(d string, width int) {
	c.b.WriteString(`<path d="` + d + `" fill="none" stroke="` + c.p.trunk + `" stroke-opacity="0.45" stroke-width="` + strconv.Itoa(width) +
		`" stroke-linecap="round" stroke-linejoin="round"/>`)
}

// cmd junta un trazo: letras de orden SVG y sus números.
func cmd(parts ...any) string {
	var b strings.Builder
	for _, p := range parts {
		switch v := p.(type) {
		case string:
			b.WriteString(v)
		case int:
			if b.Len() > 0 {
				if s := b.String(); s[len(s)-1] >= '0' && s[len(s)-1] <= '9' {
					b.WriteByte(' ')
				}
			}
			b.WriteString(strconv.Itoa(v))
		}
	}
	return b.String()
}

// drawBranches: el tronco cruza la imagen y de él salen y vuelven las carpetas de trabajo.
func drawBranches(c *canvas) {
	y := c.between(150, 250)
	count := c.between(4, 6)
	step := coverW / count
	xs := make([]int, count)
	for i := range xs {
		xs[i] = step/2 + i*step + c.between(-step/8, step/8)
	}
	c.circleBackdrop()
	side := 1
	if c.n(2) == 0 {
		side = -1
	}
	for i := 0; i < count-1; i += c.between(1, 2) {
		from, to := xs[i], xs[min(i+c.between(1, 2), count-1)]
		h := y + side*c.between(80, 130)
		mid := (from + to) / 2
		c.faint(cmd("M", from, y, "C", from+40, y, from+20, h, mid, h, "S", to-40, y, to, y), 9)
		c.node(mid, h, c.between(11, 15), c.p.trunk, c.n(2) == 0)
		side = -side
	}
	c.path(cmd("M", -20, y, "H", coverW+20), c.p.trunk, 12)
	head := c.between(count-2, count-1)
	for i, x := range xs {
		switch {
		case i == head:
			c.ring(x, y, 40, c.p.mark, 4)
			c.node(x, y, 24, c.p.mark, false)
		case i > head:
			c.node(x, y, c.between(15, 19), c.p.trunk, true)
		default:
			c.node(x, y, c.between(15, 21), c.p.trunk, false)
		}
	}
}

// circleBackdrop pone un disco grande y suave fuera del centro, para que dos portadas del mismo tipo no pesen igual.
func (c *canvas) circleBackdrop() {
	r := c.between(90, 170)
	x, y := c.between(40, coverW-40), c.between(-20, 90)
	if c.n(2) == 0 {
		y = coverH - y
	}
	c.circle(x, y, r, c.p.soft)
}

// drawLog: la historia como lista: el tronco de pie y junto a cada cambio las barras de lo que trajo.
func drawLog(c *canvas) {
	x := c.between(90, 180)
	gap := c.between(68, 92)
	y := c.between(-10, 30)
	lit := c.between(1, 3)
	c.rect(x+c.between(30, 60), y+gap*lit-gap/2+4, coverW, gap-8, 14, c.p.soft)
	c.path(cmd("M", x, -20, "V", coverH+20), c.p.trunk, 10)
	for i := 0; y+gap*i < coverH+30; i++ {
		ny := y + gap*i
		start := x + 56
		first := c.between(120, 340)
		bar := c.p.soft
		if i == lit {
			bar = c.p.trunk
		}
		c.rect(start, ny-9, first, 18, 9, bar)
		if c.n(3) > 0 {
			c.rect(start, ny+18, c.between(60, 200), 10, 5, c.p.soft)
		}
		if c.n(4) == 0 && i != lit {
			c.circle(start+first+28, ny, 9, c.p.mark)
		}
		if i == lit {
			c.node(x, ny, 22, c.p.mark, false)
			continue
		}
		c.node(x, ny, c.between(12, 17), c.p.trunk, i < lit)
	}
}

// drawSwarm: muchos agentes aterrizando en un tronco inclinado.
func drawSwarm(c *canvas) {
	y0, y1 := c.between(300, 370), c.between(60, 170)
	at := func(x int) int { return y0 + (y1-y0)*x/coverW }
	lands := c.between(4, 7)
	for i := range lands {
		tx := (i*coverW + coverW/2) / lands
		ty := at(tx)
		for range c.between(1, 3) {
			sx := tx - c.between(30, 200)
			sy := c.between(20, max(at(sx)-70, 30))
			if c.n(5) == 0 { // alguno llega desde abajo
				sy = min(at(sx)+c.between(70, 130), coverH-18)
			}
			c.faint(cmd("M", sx, sy, "C", sx+(tx-sx)/2, sy, tx-(tx-sx)/3, ty, tx, ty), 5)
			dot := c.p.trunk
			if c.n(5) == 0 {
				dot = c.p.mark
			}
			c.circle(sx, sy, c.between(7, 11), dot)
		}
	}
	c.path(cmd("M", -20, at(-20), "L", coverW+20, at(coverW+20)), c.p.trunk, 12)
	for i := range lands {
		tx := (i*coverW + coverW/2) / lands
		if i == lands-1 {
			c.node(tx, at(tx), 22, c.p.mark, false)
			continue
		}
		c.node(tx, at(tx), c.between(12, 17), c.p.trunk, false)
	}
}

// drawArcs: órbitas desde una esquina; una es el tronco.
func drawArcs(c *canvas) {
	cx, cy := c.between(-20, 60), c.between(380, 440)
	if c.n(2) == 0 {
		cy = coverH - cy
	}
	step := c.between(64, 90)
	first := c.between(60, 100)
	trunk := c.between(2, 3)
	for i := range 8 {
		r := first + i*step
		if i == trunk {
			continue
		}
		w := 6
		if (i+trunk)%2 == 0 {
			w = step / 2
		}
		c.ring(cx, cy, r, c.p.soft, w)
	}
	r := first + trunk*step
	c.ring(cx, cy, r, c.p.trunk, 12)
	down := cy < coverH/2
	// Puntos sobre un arco: cosenos y senos en milésimas, de 8° a 80°.
	dirs := [...][2]int{{990, 139}, {940, 342}, {848, 530}, {719, 695}, {559, 829}, {375, 927}, {174, 985}}
	on := func(radius, i int) (int, int) {
		dy := radius * dirs[i][1] / 1000
		if !down {
			dy = -dy
		}
		return cx + radius*dirs[i][0]/1000, cy + dy
	}
	head := c.between(1, 4)
	for i := c.n(2); i < len(dirs); i += 2 {
		x, y := on(r, i)
		if c.n(2) == 0 {
			ox, oy := on(r+step, i)
			c.path(cmd("M", x, y, "L", ox, oy), c.p.trunk, 5)
			c.node(ox, oy, c.between(9, 13), c.p.trunk, true)
		}
		c.node(x, y, 16, c.p.trunk, false)
	}
	hx, hy := on(r, head)
	c.node(hx, hy, 25, c.p.mark, false)
}

// drawSteps: cada land sube un escalón.
func drawSteps(c *canvas) {
	count := c.between(4, 6)
	w := coverW / count
	y := c.between(300, 345)
	pts := make([][2]int, 0, count)
	d := cmd("M", -20, y)
	area := cmd("M", -20, coverH+20, "V", y)
	for i := range count {
		x := i*w + w/2 + c.between(-w/6, w/6)
		rise := c.between(30, 64)
		if i > 1 && c.n(6) == 0 {
			rise = -rise / 2 // una reversión
		}
		ny := max(y-rise, 46)
		d += cmd("H", x, "V", ny)
		area += cmd("H", x, "V", ny)
		pts = append(pts, [2]int{x, ny})
		y = ny
	}
	d += cmd("H", coverW+20)
	area += cmd("H", coverW+20, "V", coverH+20, "Z")
	c.b.WriteString(`<path d="` + area + `" fill="` + c.p.soft + `"/>`)
	for _, p := range pts {
		if c.n(2) == 0 {
			c.rect(p[0]-7, p[1]+40, 14, max(coverH-p[1]-70, 14), 7, c.p.bg)
		}
	}
	c.path(d, c.p.trunk, 11)
	for i, p := range pts {
		size, color := 30, c.p.trunk
		if i == len(pts)-1 {
			size, color = 44, c.p.mark
		}
		c.rect(p[0]-size/2, p[1]-size/2, size, size, 9, color)
	}
}

// drawRoute: un recorrido en codos y diagonales, con bloques sueltos detrás (los archivos que fue tocando).
func drawRoute(c *canvas) {
	const step = 56
	const x0, y0, cols, rows = 40, 32, 11, 7
	for x := c.between(-20, 60); x < coverW; x += c.between(120, 190) {
		w, h := c.between(70, 150), c.between(60, 190)
		y := c.between(-20, 40)
		if c.n(2) == 0 {
			y = coverH - h - y
		}
		c.rect(x, y, w, h, 22, c.p.soft)
	}
	col, row := 0, c.between(1, rows-2)
	d := cmd("M", -20, y0+row*step, "H", x0)
	nodes := [][2]int{{x0, y0 + row*step}}
	for col < cols-1 {
		run := min(c.between(1, 3), cols-1-col)
		col += run
		d += cmd("H", x0+col*step)
		nodes = append(nodes, [2]int{x0 + col*step, y0 + row*step})
		if col >= cols-1 {
			break
		}
		turn := c.between(1, 2)
		if row+turn > rows-1 || (row-turn >= 0 && c.n(2) == 0) {
			turn = -turn
		}
		// En diagonal: una columna por cada fila que se mueve.
		diag := min(abs(turn), cols-1-col)
		if turn < 0 {
			row -= diag
		} else {
			row += diag
		}
		col += diag
		d += cmd("L", x0+col*step, y0+row*step)
		nodes = append(nodes, [2]int{x0 + col*step, y0 + row*step})
	}
	d += cmd("H", coverW+20)
	c.path(d, c.p.trunk, 11)
	head := c.n(len(nodes))
	for i, p := range nodes {
		if i == head {
			c.ring(p[0], p[1], 30, c.p.mark, 5)
			c.node(p[0], p[1], 17, c.p.mark, false)
			continue
		}
		c.node(p[0], p[1], 13, c.p.trunk, i%3 == 2)
	}
}

// drawFocus: un cambio visto de cerca, con el tronco atravesándolo.
func drawFocus(c *canvas) {
	cx, cy := c.between(360, 520), c.between(130, 270)
	r := c.between(96, 140)
	for i := range c.between(2, 4) {
		c.ring(cx, cy, r+46+i*c.between(34, 52), c.p.soft, c.between(8, 20))
	}
	c.circle(cx, cy, r, c.p.soft)
	slope := c.between(-110, 110)
	at := func(x int) int { return cy + slope*(x-cx)/400 }
	c.path(cmd("M", -20, at(-20), "L", coverW+20, at(coverW+20)), c.p.trunk, 14)
	c.ring(cx, cy, r, c.p.trunk, c.between(10, 18))
	c.node(cx, cy, r/2, c.p.mark, false)
	for x := c.between(30, 90); x < cx-r-20; x += c.between(64, 104) {
		c.node(x, at(x), c.between(13, 20), c.p.trunk, c.n(3) == 0)
	}
	// Un satélite: la carpeta que todavía no entra.
	sx, sy := c.between(60, 220), c.between(50, 90)
	if at(sx) < coverH/2 {
		sy = coverH - sy
	}
	c.faint(cmd("M", sx, sy, "Q", (sx+cx-r)/2, sy, cx-r, at(cx-r)), 5)
	c.node(sx, sy, 20, c.p.trunk, true)
}

// drawLanes: cada agente en su carril y los lands bajando al tronco.
func drawLanes(c *canvas) {
	count := c.between(3, 4)
	trunkY := c.between(290, 340)
	gap := (trunkY - 60) / count
	for i := range count {
		y := 52 + i*gap
		c.path(cmd("M", -20, y, "H", coverW+20), c.p.soft, 4)
		from := c.between(20, 250)
		to := from + c.between(90, 240)
		c.rect(from, y-13, to-from, 26, 13, c.p.soft)
		drop := to + c.between(20, 60)
		land := min(drop+c.between(50, 90), coverW-20)
		c.path(cmd("M", to-13, y, "H", drop, "C", drop+40, y, land-40, trunkY, land, trunkY), c.p.trunk, 6)
		c.node(from+13, y, 13, c.p.trunk, false)
		c.node(to-13, y, 13, c.p.trunk, true)
	}
	c.path(cmd("M", -20, trunkY, "H", coverW+20), c.p.trunk, 14)
	head := c.between(440, 590)
	for x := c.between(30, 70); x < coverW; x += c.between(72, 112) {
		if abs(x-head) < 50 {
			continue
		}
		c.node(x, trunkY, 15, c.p.trunk, false)
	}
	c.node(head, trunkY, 27, c.p.mark, false)
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
