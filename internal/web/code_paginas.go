package web

import "strconv"

// Una carpeta puede tener cien mil entradas: la página pinta un tramo y dice cuántas hay. jig da solo ese tramo (folderSlice);
// uno anterior a los tramos de `tree` las da todas y se cortan aquí.

// folderPageSize es cuántas entradas de una carpeta se pintan a la vez.
const folderPageSize = 1000

// FolderPage es el tramo de una carpeta grande que se pinta. El valor cero es una carpeta que cabe entera.
type FolderPage struct {
	From, To, Total int    // entradas que se ven (desde 1) y cuántas hay
	Prev, Next      string // direcciones de los tramos vecinos; "" si no hay
	ByName          bool   // los corta jig: van por bytes del nombre, no con todas las carpetas delante
}

// folderPage corta entries al tramo pedido en `?pagina=`.
func folderPage[T any](entries []T, raw, href string) ([]T, FolderPage) {
	from, to, p := folderBounds(len(entries), raw, href)
	return entries[from:to], p
}

// folderBounds da las posiciones [from, to) del tramo pedido en `?pagina=` (fuera de rango, el más cercano) de total entradas.
// href es la dirección de la carpeta.
func folderBounds(total int, raw, href string) (int, int, FolderPage) {
	if total <= folderPageSize {
		return 0, total, FolderPage{}
	}
	last := (total + folderPageSize - 1) / folderPageSize
	n, _ := strconv.Atoi(raw)
	n = min(max(n, 1), last)
	at := func(n int) string {
		if n == 1 {
			return href
		}
		return href + "?pagina=" + strconv.Itoa(n)
	}
	from := (n - 1) * folderPageSize
	to := min(from+folderPageSize, total)
	p := FolderPage{From: from + 1, To: to, Total: total}
	if n > 1 {
		p.Prev = at(n - 1)
	}
	if n < last {
		p.Next = at(n + 1)
	}
	return from, to, p
}
