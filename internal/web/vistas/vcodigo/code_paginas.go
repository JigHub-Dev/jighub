package vcodigo

// FolderPage es el tramo de una carpeta grande que se pinta. El valor cero es una carpeta que cabe entera.
type FolderPage struct {
	From, To, Total int    // entradas que se ven (desde 1) y cuántas hay
	Prev, Next      string // direcciones de los tramos vecinos; "" si no hay
	ByName          bool   // los corta jig: van por bytes del nombre, no con todas las carpetas delante
}
