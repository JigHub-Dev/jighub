package vadmin

import (
	"math"
	"strconv"
	"strings"
	"time"
)

var MesesCortos = [...]string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"}

func DiaCorto(t time.Time) string {
	t = t.UTC()
	return strconv.Itoa(t.Day()) + " " + MesesCortos[t.Month()-1]
}

// pctTexto da «97,3 %»: trunca a un decimal para no redondear un tronco con incidentes hasta «100 %».
func PctTexto(p float64) string {
	p = math.Floor(p*10) / 10
	if p == math.Trunc(p) {
		return strconv.Itoa(int(p)) + " %"
	}
	return strings.Replace(strconv.FormatFloat(p, 'f', 1, 64), ".", ",", 1) + " %"
}

// pctSinSigno da un decimal con coma: 1,5.
func pctSinSigno(x float64) string {
	return strings.Replace(strconv.FormatFloat(math.Round(x*10)/10, 'f', -1, 64), ".", ",", 1)
}

// minCambiosTasa son los cambios entrados a partir de los cuales un porcentaje dice algo; por debajo se da solo la cuenta.
const minCambiosTasa = 10

// revertidosTexto es «2 de 25 (8 %)», sin porcentaje cuando hay pocos cambios o ninguno revertido.
func revertidosTexto(reverted, entered int) string {
	t := strconv.Itoa(reverted) + " de " + strconv.Itoa(entered)
	if reverted > 0 && entered >= minCambiosTasa {
		t += " (" + PctTexto(float64(reverted)*100/float64(entered)) + ")"
	}
	return t
}

// tendenciaTexto compara los últimos 7 días con los 30 anteriores; `up` es que se revierte más.
func tendenciaTexto(dir string) string {
	switch dir {
	case "up":
		return "se revierte más"
	case "down":
		return "se revierte menos"
	case "flat":
		return "sin cambio"
	}
	return "pocos datos"
}
