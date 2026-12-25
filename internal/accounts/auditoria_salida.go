package accounts

// La exportación de la auditoría en CSV o en JSON Lines, igual en la web y en la API.

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"strconv"
	"time"

	"jighub/internal/hojacsv"
	"jighub/internal/store"
)

// AuditContentType es el tipo de una exportación en ese formato (csv o jsonl).
func AuditContentType(format string) string {
	if format == "jsonl" {
		return "application/x-ndjson; charset=utf-8"
	}
	return "text/csv; charset=utf-8"
}

// Write escribe en w las filas de la exportación y devuelve cuántas fueron. flush (puede ser nil) se llama cada 500.
func (x *AuditExport) Write(ctx context.Context, w io.Writer, format string, flush func()) (int, error) {
	var emit func(store.SearchAuditRow) error
	finish := func() error { return nil }
	if format == "jsonl" {
		enc := json.NewEncoder(w)
		emit = func(a store.SearchAuditRow) error {
			return enc.Encode(AuditLine{ID: a.ID, At: a.At.Time, Org: a.OrgSlug, Actor: a.ActorHandle, ActorKind: a.ActorKind, Action: a.Action,
				ResourceKind: a.ResourceKind, ResourceID: a.ResourceID, Result: a.Result, IP: a.Ip, Detail: a.Detail, OnBehalfOf: a.OnBehalfOf, TokenID: a.TokenID}.Record())
		}
	} else {
		if _, err := w.Write([]byte("\xEF\xBB\xBF")); err != nil { // para que Excel lea bien las tildes
			return 0, err
		}
		cw := csv.NewWriter(w)
		if err := cw.Write([]string{"id", "fecha_utc", "organizacion", "actor", "tipo_de_actor", "accion", "recurso_tipo", "recurso_id", "resultado", "ip", "detalle"}); err != nil {
			return 0, err
		}
		emit = func(a store.SearchAuditRow) error {
			return cw.Write([]string{strconv.FormatInt(a.ID, 10), a.At.Time.UTC().Format(time.RFC3339), hojacsv.Celda(a.OrgSlug), hojacsv.Celda(a.ActorHandle), a.ActorKind, a.Action,
				hojacsv.Celda(a.ResourceKind), hojacsv.Celda(a.ResourceID), a.Result, hojacsv.Celda(a.Ip), hojacsv.Celda(string(a.Detail))})
		}
		finish = func() error { cw.Flush(); return cw.Error() }
	}
	n := 0
	err := x.Each(ctx, func(a store.SearchAuditRow) error {
		if err := emit(a); err != nil {
			return err
		}
		if n++; n%500 == 0 && flush != nil {
			if err := finish(); err != nil {
				return err
			}
			flush()
		}
		return nil
	})
	if err != nil {
		return n, err
	}
	return n, finish()
}
