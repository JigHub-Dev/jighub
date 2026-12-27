package api

// Un fallo al leer no se presenta como «no hay»: o se contesta que no se pudo, o la respuesta dice en `incomplete` qué le falta.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/proposals"
	"jighub/internal/store"
)

// sinLeer contesta 500 si err es un fallo al buscar lo que pide la ruta: un «no existe» sería mentira. Sin filas, o con un
// nombre que la base no admite, devuelve false y sigue el «no existe» de siempre.
func sinLeer(w http.ResponseWriter, r *http.Request, err error) bool {
	var pg *pgconn.PgError
	if err == nil || errors.Is(err, pgx.ErrNoRows) || errors.As(err, &pg) && strings.HasPrefix(pg.Code, "22") {
		return false
	}
	slog.ErrorContext(r.Context(), "API: no se pudo leer lo pedido", "ruta", r.URL.Path, "error", err)
	fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer lo que pides. Vuelve a intentarlo en un momento.")
	return true
}

// falta apunta en incomplete la parte de la respuesta que no se pudo leer.
func falta(ctx context.Context, incomplete *[]string, part string, err error) {
	if err == nil {
		return
	}
	slog.ErrorContext(ctx, "API: respuesta sin una parte", "parte", part, "error", err)
	*incomplete = append(*incomplete, part)
}

// mergeDone dice en qué quedó «unir», por si no se puede contar lo demás.
func mergeDone(held bool, tx uint64) string {
	if held {
		return "La unión quedó pedida y espera una aprobación"
	}
	return "La propuesta se unió en @" + strconv.FormatUint(tx, 10)
}

// releida lee la propuesta que se acaba de escribir. Si no se puede, contesta con hecho, lo que sí quedó escrito: una ficha
// en blanco se tomaría por la propuesta. Con falso ya contestó.
func (a *API) releida(w http.ResponseWriter, r *http.Request, p store.Project, number int, hecho string) (proposals.Proposal, bool) {
	out, err := a.prop.Props.Get(r.Context(), p, number)
	if err != nil {
		slog.ErrorContext(r.Context(), "API: no se pudo releer una propuesta tras escribir", "proyecto", p.Slug, "propuesta", number, "error", err)
		fail(w, http.StatusInternalServerError, "server_error",
			hecho+", pero no se pudo leer de vuelta: mira la propuesta #"+strconv.Itoa(number)+" antes de repetirlo.")
		return out, false
	}
	return out, true
}
