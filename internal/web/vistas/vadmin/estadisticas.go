package vadmin

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

var MesesCortos = [...]string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"} // idioma: no

func DiaCorto(t time.Time) string {
	t = t.UTC()
	return strconv.Itoa(t.Day()) + " " + MesesCortos[t.Month()-1]
}

// DiaCortoIn es DiaCorto en el idioma de ctx.
func DiaCortoIn(ctx context.Context, t time.Time) string {
	if idioma.Actual(ctx) == idioma.ES {
		return DiaCorto(t)
	}
	return t.UTC().Format("Jan 2")
}

// DurIn pasa al idioma de ctx una duración que escribió vbase.FmtDur.
func DurIn(ctx context.Context, s string) string {
	if idioma.Actual(ctx) == idioma.ES {
		return s
	}
	if d, ok := strings.CutSuffix(s, " días"); ok { // idioma: no
		return d + " days"
	}
	if s == "menos de 1 s" { // idioma: no
		return textos.OrgCMenosDe1s.T(ctx)
	}
	return s
}

// decimalIn deja la coma decimal en español y pone el punto en los demás.
func decimalIn(ctx context.Context, s string) string {
	if idioma.Actual(ctx) == idioma.ES {
		return strings.Replace(s, ".", ",", 1)
	}
	return s
}

// PctTextoIn es PctTexto en el idioma de ctx: «97.3%» en inglés.
func PctTextoIn(ctx context.Context, p float64) string {
	if idioma.Actual(ctx) == idioma.ES {
		return PctTexto(p)
	}
	return strconv.FormatFloat(math.Floor(p*10)/10, 'f', -1, 64) + "%"
}

// pctTexto da «97,3 %»: trunca a un decimal para no redondear un tronco con incidentes hasta «100 %».
func PctTexto(p float64) string {
	p = math.Floor(p*10) / 10
	if p == math.Trunc(p) {
		return strconv.Itoa(int(p)) + " %"
	}
	return strings.Replace(strconv.FormatFloat(p, 'f', 1, 64), ".", ",", 1) + " %"
}

// pctSinSigno da un decimal, con coma en español: 1,5.
func pctSinSigno(ctx context.Context, x float64) string {
	return decimalIn(ctx, strconv.FormatFloat(math.Round(x*10)/10, 'f', -1, 64))
}

// minCambiosTasa son los cambios entrados a partir de los cuales un porcentaje dice algo; por debajo se da solo la cuenta.
const minCambiosTasa = 10

// revertidosTexto es «2 de 25 (8 %)», sin porcentaje cuando hay pocos cambios o ninguno revertido.
func revertidosTexto(ctx context.Context, reverted, entered int) string {
	t := textos.OrgCRevertidosDe.T(ctx, strconv.Itoa(reverted), strconv.Itoa(entered))
	if reverted > 0 && entered >= minCambiosTasa {
		t += " (" + PctTextoIn(ctx, float64(reverted)*100/float64(entered)) + ")"
	}
	return t
}

// tendenciaTexto compara los últimos 7 días con los 30 anteriores; `up` es que se revierte más.
func tendenciaTexto(ctx context.Context, dir string) string {
	switch dir {
	case "up":
		return textos.OrgCSeRevierteMas.T(ctx)
	case "down":
		return textos.OrgCSeRevierteMenos.T(ctx)
	case "flat":
		return textos.OrgCSinCambio.T(ctx)
	}
	return textos.OrgCPocosDatos.T(ctx)
}
