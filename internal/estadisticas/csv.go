package estadisticas

import (
	"encoding/csv"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Las cifras de los cambios como CSV. Lleva lo mismo que la página y la API para quien las calculó: sin Cifras.Miembro no hay
// filas de persona ni columna de choques.

var cabeceraCSV = []string{"tabla", "nombre", "entraron", "en_verde", "sin_probar", "revertidos", "mediana_segundos_hasta_verde", "choques"}

// celda deja un texto en una sola línea, sin lo que no se ve, y sin que una hoja de cálculo lo tome por fórmula. Se limpia
// antes de mirar por dónde empieza: un carácter invisible delante de un «=» no lo esconde.
func celda(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\r' || r == '\n' || r == 0x2028 || r == 0x2029:
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s))
	if s != "" && strings.ContainsRune("=+-@", rune(s[0])) {
		return "'" + s
	}
	return s
}

// EscribirCSV escribe el total, los lands por día y las filas por agente, persona y carpeta. Las filas de día solo llevan
// cuántos entraron.
func EscribirCSV(w io.Writer, c Cifras, now time.Time) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(cabeceraCSV); err != nil {
		return err
	}
	fila := func(tabla, nombre string, f Fila, choques bool) {
		verde, sinProbar, mediana, choco := "", "", "", ""
		if c.HayCorridas {
			verde, sinProbar = strconv.Itoa(f.EnVerde), strconv.Itoa(f.SinProbar)
		}
		if f.Medidos > 0 {
			mediana = strconv.FormatInt(int64(f.Mediana/time.Second), 10)
		}
		if choques {
			choco = strconv.Itoa(f.Choques)
		}
		_ = cw.Write([]string{tabla, celda(nombre), strconv.Itoa(f.Entraron), verde, sinProbar, strconv.Itoa(f.Revertidos), mediana, choco})
	}
	fila("total", "", c.Total, c.ConChoques())
	for _, d := range LandsPorDia(c.Desde, now, c.PorDia) {
		_ = cw.Write([]string{"dia", d.Dia.UTC().Format(time.DateOnly), strconv.Itoa(d.Lands), "", "", "", "", ""})
	}
	for _, f := range c.Agentes.Filas {
		fila("agente", f.Nombre, f, c.ConChoques())
	}
	if c.Miembro {
		for _, f := range c.Personas.Filas {
			fila("persona", f.Nombre, f, false)
		}
	}
	for _, f := range c.Ruta.Filas {
		fila("carpeta", f.Nombre, f, c.ConChoques())
	}
	cw.Flush()
	return cw.Error()
}

// ServirCSV responde el archivo. nombre sale de los identificadores de la organización y el proyecto.
func ServirCSV(w http.ResponseWriter, nombre string, c Cifras, now time.Time) {
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="estadisticas-%s-%s.csv"`, nombre, now.UTC().Format("20060102")))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Jighub-Truncado", strconv.FormatBool(c.Recortado))
	_, _ = io.WriteString(w, "\xEF\xBB\xBF") // para que Excel lea bien las tildes
	if err := EscribirCSV(w, c, now); err != nil {
		slog.Error("descarga de estadísticas interrumpida", "error", err)
	}
}
