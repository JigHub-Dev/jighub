package estadisticas

// Cuánto rinde lo que se gasta (docs/diseno/ESTADISTICAS.md «Cuánto rinde»): el gasto de tokens declarado, cruzado con los
// cambios que entraron en principal y con los que se revirtieron. Es lo que cada uno envió, no una medida: puede faltar gasto
// y el @N lo pone quien envía. Todo lo que sale de aquí es de los miembros del proyecto; comprobarlo es de quien llama.

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/hojacsv"
	"jighub/internal/store"
)

// TopeGasto son las sumas (quien envió, modelo y @N) que se leen de un periodo. Las de sin @N van primero: no se recortan.
const TopeGasto = 20000

// GastoDeCambio es lo que una cuenta envió de un modelo para un @N.
type GastoDeCambio struct {
	Cuenta string
	Agente bool
	Modelo string
	Cambio int64 // 0: sin @N
	Tokens int64
	// Entro: el @N es un cambio que entró en principal. Revertido: y después se revirtió.
	Entro, Revertido bool
}

// FilaRinde son las cifras del total, de un modelo o de quien envió.
type FilaRinde struct {
	Nombre string
	Agente bool // en las filas por quien envió

	Cambios    int   // cambios entrados con gasto atribuido
	Revertidos int   // de esos, cuántos se revirtieron
	Tokens     int64 // lo atribuido a esos cambios
	Mediana    int64 // tokens por cambio, la mediana
	// TokensRevertidos es la parte de Tokens que fue a cambios que se revirtieron.
	TokensRevertidos int64
	Otros            int64 // con un @N que no es un cambio entrado en principal
	SinCambio        int64 // sin @N
}

// Declarado es todo lo enviado: lo atribuido a cambios entrados, lo de otros @N y lo que no tiene @N.
func (f FilaRinde) Declarado() int64 { return f.Tokens + f.Otros + f.SinCambio }

// ParteSinCambio es qué tanto por ciento de lo declarado no tiene @N.
func (f FilaRinde) ParteSinCambio() float64 {
	if f.Declarado() == 0 {
		return 0
	}
	return float64(f.SinCambio) * 100 / float64(f.Declarado())
}

// Rinde es el cruce de un periodo. Las filas van en orden alfabético: no es una clasificación.
type Rinde struct {
	Total           FilaRinde
	Modelos, Envios []FilaRinde
	Recortado       bool // había más sumas que TopeGasto
}

type sumaRinde struct {
	fila    FilaRinde
	cambios map[int64]int64 // tokens de cada cambio entrado
	rev     map[int64]bool
}

func (s *sumaRinde) sumar(g GastoDeCambio) {
	switch {
	case g.Cambio == 0:
		s.fila.SinCambio += g.Tokens
	case !g.Entro:
		s.fila.Otros += g.Tokens
	default:
		if s.cambios == nil {
			s.cambios, s.rev = map[int64]int64{}, map[int64]bool{}
		}
		s.cambios[g.Cambio] += g.Tokens
		if g.Revertido {
			s.rev[g.Cambio] = true
		}
	}
}

func (s *sumaRinde) cerrar() FilaRinde {
	f := s.fila
	f.Cambios, f.Revertidos = len(s.cambios), len(s.rev)
	porCambio := make([]int64, 0, len(s.cambios))
	for tx, n := range s.cambios {
		porCambio = append(porCambio, n)
		f.Tokens += n
		if s.rev[tx] {
			f.TokensRevertidos += n
		}
	}
	if n := len(porCambio); n > 0 {
		slices.Sort(porCambio)
		f.Mediana = (porCambio[(n-1)/2] + porCambio[n/2]) / 2
	}
	return f
}

// Rendir calcula el cruce. Una suma sin tokens no cuenta: un @N sin gasto no es un cambio con gasto atribuido.
func Rendir(sumas []GastoDeCambio) Rinde {
	var total sumaRinde
	modelos, envios := map[string]*sumaRinde{}, map[string]*sumaRinde{}
	de := func(m map[string]*sumaRinde, nombre string, agente bool) *sumaRinde {
		s := m[nombre]
		if s == nil {
			s = &sumaRinde{fila: FilaRinde{Nombre: nombre, Agente: agente}}
			m[nombre] = s
		}
		return s
	}
	for _, g := range sumas {
		if g.Tokens <= 0 {
			continue
		}
		total.sumar(g)
		de(modelos, g.Modelo, false).sumar(g)
		de(envios, g.Cuenta, g.Agente).sumar(g)
	}
	filas := func(m map[string]*sumaRinde) []FilaRinde {
		out := make([]FilaRinde, 0, len(m))
		for _, s := range m {
			out = append(out, s.cerrar())
		}
		slices.SortFunc(out, func(a, b FilaRinde) int { return strings.Compare(a.Nombre, b.Nombre) })
		return out
	}
	return Rinde{Total: total.cerrar(), Modelos: filas(modelos), Envios: filas(envios)}
}

// CargarRinde lee el gasto de project entre since y until y lo cruza con el índice del tronco.
func CargarRinde(ctx context.Context, q store.Querier, project uuid.UUID, since, until pgtype.Date) (Rinde, error) {
	rows, err := q.TokenUsageByChange(ctx, store.TokenUsageByChangeParams{ProjectID: project, Since: since, Until: until, Tope: TopeGasto})
	if err != nil {
		return Rinde{}, fmt.Errorf("rinde: %w", err)
	}
	sumas := make([]GastoDeCambio, len(rows))
	for i, r := range rows {
		sumas[i] = GastoDeCambio{Cuenta: r.Handle, Agente: r.Kind == "agent", Modelo: r.Model, Cambio: r.ChangeTx, Tokens: r.Tokens,
			Entro: r.Entered, Revertido: r.Reverted}
	}
	out := Rendir(sumas)
	out.Recortado = len(rows) == TopeGasto
	return out, nil
}

var cabeceraRinde = []string{"tabla", "nombre", "cambios_entrados", "revertidos", "tokens_en_cambios", "mediana_tokens_por_cambio",
	"tokens_en_revertidos", "tokens_con_otro_cambio", "tokens_sin_cambio"}

// EscribirRindeCSV escribe el total y las filas por modelo y por quien envió.
func EscribirRindeCSV(w io.Writer, r Rinde) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(cabeceraRinde); err != nil {
		return err
	}
	n := func(v int64) string { return strconv.FormatInt(v, 10) }
	fila := func(tabla string, f FilaRinde) {
		_ = cw.Write([]string{tabla, hojacsv.Celda(f.Nombre), strconv.Itoa(f.Cambios), strconv.Itoa(f.Revertidos), n(f.Tokens), n(f.Mediana),
			n(f.TokensRevertidos), n(f.Otros), n(f.SinCambio)})
	}
	fila("total", r.Total)
	for _, f := range r.Modelos {
		fila("modelo", f)
	}
	for _, f := range r.Envios {
		tabla := "persona"
		if f.Agente {
			tabla = "agente"
		}
		fila(tabla, f)
	}
	cw.Flush()
	return cw.Error()
}

// ServirRindeCSV responde el archivo. nombre sale de los identificadores de la organización y el proyecto y del periodo.
func ServirRindeCSV(w http.ResponseWriter, nombre string, r Rinde, now time.Time) {
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="gasto-%s-%s.csv"`, nombre, now.UTC().Format("20060102")))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Jighub-Truncado", strconv.FormatBool(r.Recortado))
	_, _ = io.WriteString(w, "\xEF\xBB\xBF") // para que Excel lea bien las tildes
	if err := EscribirRindeCSV(w, r); err != nil {
		slog.Error("descarga del gasto interrumpida", "error", err)
	}
}
