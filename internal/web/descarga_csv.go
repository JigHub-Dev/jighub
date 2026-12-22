package web

// Lo común de «Descargar CSV» (docs/diseno/CSV-DE-ISSUES-Y-TABLEROS.md): la lista de issues y los tableros.

import (
	"encoding/csv"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/issues"
	"jighub/internal/obs"
	"jighub/internal/store"
	"jighub/internal/tope"
)

const (
	csvRowCap    = 5000 // filas de un archivo
	csvPerMinute = 10   // descargas por persona y minuto, en cada pantalla
)

// csvText es un texto escrito por una persona en una celda: solo lo que se ve y sin que la hoja de cálculo lo tome por fórmula.
// El orden importa: un carácter invisible delante de un «=» se quita antes de mirar por dónde empieza.
func csvText(s string) string {
	clean, _ := issues.VisibleLine(s)
	return csvCell(clean)
}

// csvThrottled responde 429 si esa persona ya pidió demasiadas descargas.
func (s *Server) csvThrottled(w http.ResponseWriter, r *http.Request, lim *windowLimiter, u store.User) bool {
	ok, retry := lim.allow(u.ID.String())
	if ok {
		return false
	}
	obs.CountRateLimited(obs.LimiterCSV)
	tope.SetRetryAfter(w.Header(), retry)
	s.fail(w, r, http.StatusTooManyRequests, "Demasiadas descargas seguidas",
		fmt.Sprintf("Se permiten %d por minuto. Espera un momento y vuelve a intentarlo.", csvPerMinute))
	return true
}

// csvDownload es un archivo que se está enviando.
type csvDownload struct {
	cw      *csv.Writer
	columns int
	total   int // cuántas filas cumplen lo pedido, contando las que no caben
	rows    int
}

// startCSV manda las cabeceras y la primera línea. Desde aquí ya no se puede responder un error: ver broken.
func startCSV(w http.ResponseWriter, name string, header []string, total int) *csvDownload {
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.csv"`, name, time.Now().UTC().Format("20060102")))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Jighub-Filas", strconv.Itoa(min(total, csvRowCap)))
	h.Set("X-Jighub-Truncado", strconv.FormatBool(total > csvRowCap))
	_, _ = w.Write([]byte("\xEF\xBB\xBF")) // para que Excel lea bien las tildes
	d := &csvDownload{cw: csv.NewWriter(w), columns: len(header), total: total}
	_ = d.cw.Write(header)
	return d
}

// write añade una fila; pasado el tope no hace nada.
func (d *csvDownload) write(row []string) {
	if d.rows >= csvRowCap {
		return
	}
	d.rows++
	_ = d.cw.Write(row)
}

// note es una línea que no es un dato: va en la segunda columna, con las demás vacías.
func (d *csvDownload) note(text string) {
	row := make([]string, d.columns)
	row[min(1, d.columns-1)] = text
	_ = d.cw.Write(row)
}

// broken deja dicho dentro del archivo que está incompleto, para que no pase por entero.
func (d *csvDownload) broken(r *http.Request, err error) {
	slog.ErrorContext(r.Context(), "descarga CSV interrumpida", "ruta", r.URL.Path, "filas", d.rows, "error", err)
	d.note("Interrumpido: el archivo está incompleto. Vuelve a descargarlo.")
	d.cw.Flush()
}

func (d *csvDownload) finish(r *http.Request) {
	if d.total > csvRowCap {
		d.note(fmt.Sprintf("Cortado: el archivo trae las primeras %d filas de %d. Estrecha el filtro para bajar el resto.", csvRowCap, d.total))
	}
	d.cw.Flush()
	if err := d.cw.Error(); err != nil {
		slog.ErrorContext(r.Context(), "descarga CSV interrumpida", "ruta", r.URL.Path, "filas", d.rows, "error", err)
	}
}

// csvCutNotice es lo que dice la pantalla cuando el archivo no cabe entero.
func csvCutNotice(total int) string {
	return fmt.Sprintf("El CSV trae las primeras %d filas de %d; estrecha el filtro para bajar el resto.", csvRowCap, total)
}
