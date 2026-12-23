package geojson

// Unos datos a los dos lados del meridiano 180 (Fiyi, Aleutianas) saldrían en las dos puntas del dibujo, con un mundo vacío
// en medio y las líneas que lo cruzan atravesándolo entero. Si todo cabe en 90° alrededor del 180, las longitudes del lado
// oeste se cuentan seguidas (-178 pasa a 182).

const unwrapGap = 270 // grados sin ningún vértice que tiene que haber para mover el lado oeste

func (r *reader) unwrap() {
	var used [360]bool
	r.eachPos(func(p *pos) { used[min(int(p.lon+180), 359)] = true })
	from, to, last := 0, 0, -1
	for i, u := range used {
		if !u {
			continue
		}
		if last >= 0 && i-last-1 > to-from-1 {
			from, to = last, i
		}
		last = i
	}
	// Solo -180 y 180 es un rectángulo del mundo entero, no unos datos a caballo del meridiano.
	west, east := 0, 0
	for i, u := range used {
		if u && i <= from {
			west = i
		}
		if u && i >= to && east == 0 {
			east = i
		}
	}
	if to-from-1 < unwrapGap || (west == 0 && east == 359) {
		return
	}
	r.eachPos(func(p *pos) {
		if min(int(p.lon+180), 359) <= from {
			p.lon += 360
		}
	})
}

func (r *reader) eachPos(f func(*pos)) {
	for i := range r.shapes {
		sh := &r.shapes[i]
		for j := range sh.points {
			f(&sh.points[j])
		}
		for _, group := range [2][][]pos{sh.lines, sh.rings} {
			for _, l := range group {
				for j := range l {
					f(&l[j])
				}
			}
		}
	}
}
