package vbase

// CalDayVM es un cuadro del calendario.
type CalDayVM struct {
	X, Y  string
	Level string // 0 a 4
	Title string
}

// CalTextVM es un rótulo (mes o día de la semana).
type CalTextVM struct {
	X, Y, Text string
}

// CalendarVM es el año de actividad, por día.
type CalendarVM struct {
	Days                     []CalDayVM
	Months, Weekdays         []CalTextVM
	Active                   []string // los días con algo, en texto: lo que no se saca de un dibujo
	Total                    int
	Lands, Issues, Proposals int
	Reviews, Reverted        int
	Width, Height, ViewBox   string
}

// TodoVM es algo que le falta al perfil propio.
type TodoVM struct {
	Icon, Title, Detail, Label, Href string
}

// palabra es la forma que acompaña a una cifra escrita aparte.
func Palabra(n int, una, varias string) string {
	if n == 1 {
		return una
	}
	return varias
}

// cifra es el contador de una pestaña; sin nada no se escribe un cero.
func cifra(n int) string {
	if n == 0 {
		return ""
	}
	return ItoaC(n)
}
