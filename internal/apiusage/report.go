package apiusage

// Lo que se enseña. Quién puede pedirlo lo decide quien llama (internal/api/uso.go, internal/web/uso_api.go): aquí no hay
// permisos.

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/rls"
	"jighub/internal/store"
)

const (
	// MaxDays es cuántos días se guardan y como mucho se enseñan.
	MaxDays     = 30
	topRoutes   = 10
	maxSubjects = 200
)

// Days ajusta lo pedido a 1..MaxDays; 0 o menos es MaxDays.
func Days(n int) int {
	if n <= 0 || n > MaxDays {
		return MaxDays
	}
	return n
}

// Since es el primer día (UTC) de una ventana de n días que incluye hoy.
func Since(now time.Time, n int) time.Time {
	y, m, d := now.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1-Days(n))
}

func date(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

// Totals son las tres cifras.
type Totals struct{ Requests, Errors, Limited int64 }

// Route es lo de un patrón de ruta.
type Route struct {
	Route string
	Totals
}

// Subject es lo de un token o de una aplicación autorizada por una cuenta.
type Subject struct {
	Kind     string
	ID       uuid.UUID
	Name     string
	ClientID string // solo en una aplicación
	Ended    bool   // un token revocado o vencido
	Totals
	Routes []Route
}

// ByUser es lo de una cuenta (persona o agente) desde since: sus tokens y las aplicaciones que autorizó, de más a menos
// usado. Lo de un token o una aplicación que ya no existe no sale.
func ByUser(ctx context.Context, q store.Querier, user uuid.UUID, since, now time.Time) ([]Subject, error) {
	totals, err := q.ApiUsageTotalsByUser(ctx, store.ApiUsageTotalsByUserParams{UserID: user, Since: date(since), MaxRows: maxSubjects})
	if err != nil || len(totals) == 0 {
		return nil, err
	}
	var tokenIDs, appIDs []uuid.UUID
	for _, t := range totals {
		if t.Kind == KindApp {
			appIDs = append(appIDs, t.SubjectID)
		} else {
			tokenIDs = append(tokenIDs, t.SubjectID)
		}
	}
	found := map[uuid.UUID]Subject{}
	if len(tokenIDs) > 0 {
		names, err := q.ApiUsageTokenNames(ctx, tokenIDs)
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			found[n.ID] = Subject{Kind: KindToken, ID: n.ID, Name: n.Name, Ended: n.RevokedAt.Valid || !n.ExpiresAt.Time.After(now)}
		}
	}
	if len(appIDs) > 0 {
		names, err := q.ApiUsageAppNames(ctx, appIDs)
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			found[n.ID] = Subject{Kind: KindApp, ID: n.ID, Name: n.Name, ClientID: n.ClientID}
		}
	}
	routes, err := q.ApiUsageRoutesByUser(ctx, store.ApiUsageRoutesByUserParams{UserID: user, Since: date(since), Top: topRoutes})
	if err != nil {
		return nil, err
	}
	bySubject := map[uuid.UUID][]Route{}
	for _, x := range routes {
		bySubject[x.SubjectID] = append(bySubject[x.SubjectID], Route{Route: x.Route, Totals: Totals{x.Requests, x.Errors, x.Limited}})
	}
	out := make([]Subject, 0, len(totals))
	for _, t := range totals {
		s, ok := found[t.SubjectID]
		if !ok || s.Kind != t.Kind {
			continue
		}
		s.Totals, s.Routes = Totals{t.Requests, t.Errors, t.Limited}, bySubject[t.SubjectID]
		out = append(out, s)
	}
	return out, nil
}

// App es el total de una aplicación entre todas las personas que la usan.
type App struct {
	Totals
	Users  int64
	Routes []Route
}

// ByApp es el total de la aplicación desde since.
func ByApp(ctx context.Context, q store.Querier, app uuid.UUID, since time.Time) (App, error) {
	t, err := q.ApiUsageOfApp(ctx, store.ApiUsageOfAppParams{AppID: app, Since: date(since)})
	if err != nil {
		return App{}, err
	}
	out := App{Totals: Totals{t.Requests, t.Errors, t.Limited}, Users: t.Users}
	rows, err := q.ApiUsageRoutesOfApp(ctx, store.ApiUsageRoutesOfAppParams{AppID: app, Since: date(since), MaxRows: topRoutes})
	if err != nil {
		return App{}, err
	}
	for _, x := range rows {
		out.Routes = append(out.Routes, Route{Route: x.Route, Totals: Totals{x.Requests, x.Errors, x.Limited}})
	}
	return out, nil
}

// Purge borra lo que ya pasó de MaxDays.
func Purge(ctx context.Context, q store.Querier, now time.Time) (int64, error) {
	return q.PurgeApiUsage(rls.Maintenance(ctx, "uso de la API: retención de todos los titulares"), date(Since(now, MaxDays))) // idioma: no, interno
}
