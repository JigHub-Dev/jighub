// Package autoria es de quién es cada @N, por id de cuenta (docs/CUENTAS-Y-PERMISOS.md, «Autoría de los cambios»). jig guarda nombres como texto y jighub no los
// compara nunca con los de las cuentas: solo enlaza un cambio cuando hay una prueba (lo registró jighub, el token verificado, un
// vínculo explícito o un correo verificado). Las lecturas de actividad y estadísticas van por la vista change_authors.
package autoria

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Fuentes de un enlace (columna `source` de change_authors).
const (
	Jighub    = "jighub"    // lo registró jighub al hacerlo
	Propuesta = "propuesta" // unido desde una propuesta: la propuesta guarda las cuentas
	Token     = "token"     // entró con un token emitido por jighub y jig lo verificó
	Nombre    = "nombre"    // alguien vinculó ese nombre de jig a una cuenta
	Correo    = "correo"    // importado de git con un correo verificado de la cuenta
)

// Cambio es lo que jighub sabe de quién escribió y quién unió un @N. Los ids son nil cuando no hay prueba.
type Cambio struct {
	Autor, Unio *uuid.UUID
	Fuente      string
}

// Registrar anota quién escribió y quién unió el @N de principal que jighub acaba de entrar. uuid.Nil es «nadie».
func Registrar(ctx context.Context, q store.Querier, project uuid.UUID, n uint64, author, merger uuid.UUID) error {
	return RegistrarEnTronco(ctx, q, project, "", n, author, merger)
}

// RegistrarEnTronco es Registrar para el @N de un tronco corto (`propuesta/7@3`): su numeración no es la de principal.
func RegistrarEnTronco(ctx context.Context, q store.Querier, project uuid.UUID, trunk string, n uint64, author, merger uuid.UUID) error {
	if n == 0 {
		return nil
	}
	return q.UpsertChangeAuthorship(ctx, store.UpsertChangeAuthorshipParams{
		ProjectID: project, Trunk: trunk, Tx: int64(n), AuthorID: opt(author), MergerID: opt(merger),
	})
}

// RegistrarImportados anota el correo del autor de git de cada @N importado (txs y emails van a la par).
func RegistrarImportados(ctx context.Context, q store.Querier, project uuid.UUID, txs []int64, emails []string) error {
	if len(txs) == 0 {
		return nil
	}
	return q.AddImportedAuthors(ctx, store.AddImportedAuthorsParams{ProjectID: project, Txs: txs, Emails: emails})
}

// desfase es cuánto se admite que difieran el reloj de jig, que pone la hora del land (truncada al milisegundo), y el de
// PostgreSQL, que sabe desde cuándo tiene alguien un nombre: pueden ser máquinas distintas. jighub ya rechaza tokens con 30 s de
// diferencia; el margen es holgado porque quien queda dentro de más solo puede dejar un cambio sin enlazar, no dárselo a otro.
const desfase = 5 * time.Minute

// Observar mira un registro del tronco al indexarlo. Si entró con un token de jighub (jig marca el responsable como verificado)
// lo enlaza con la única cuenta de ese responsable que ha tenido ese nombre. Un land delegado (`merged_by`) lo registra quien lo
// hizo, y lo traído de git no cuenta: sus trailers pueden decir «verificado» sin que nadie lo haya comprobado aquí.
//
// La hora del land no sirve para elegir entre dos cuentas que tuvieron el mismo nombre: el token lo lleva desde que se pidió, y un
// cambio que espera aprobación entra días después con la identidad de entonces. Con más de una posible no se enlaza.
func Observar(ctx context.Context, q store.Querier, project uuid.UUID, r jigd.Record) error {
	if r.Kind.Type != "land" || r.Declared() || r.Responsible == nil || !r.Responsible.Verified || r.MergedBy != nil && *r.MergedBy != "" || r.Agent == "git" {
		return nil
	}
	kind, raw, _ := strings.Cut(r.Responsible.ID, ":")
	responsible, err := uuid.Parse(raw)
	if err != nil {
		return nil // el responsable no lo asignó jighub
	}
	imported, err := q.IsImportedChange(ctx, store.IsImportedChangeParams{ProjectID: project, Tx: int64(r.Tx)})
	if err != nil || imported {
		return err
	}
	holders, err := q.HandleHolders(ctx, store.HandleHoldersParams{
		Handle: strings.ToLower(root(r.Agent)), Until: pgtype.Timestamptz{Time: r.Time().Add(desfase), Valid: true},
	})
	if err != nil {
		return err
	}
	var authors []uuid.UUID
	for _, id := range holders {
		u, err := q.GetUser(ctx, id)
		if err != nil {
			return err
		}
		if answersFor(u, kind, responsible) {
			authors = append(authors, id)
		}
	}
	if len(authors) != 1 {
		return nil
	}
	return q.InsertTokenAuthorship(ctx, store.InsertTokenAuthorshipParams{ProjectID: project, Tx: int64(r.Tx), AuthorID: &authors[0]})
}

// answersFor dice si un token de u llevaría ese responsable: la persona responde por sí misma; un agente, por quien lo tiene.
func answersFor(u store.User, kind string, responsible uuid.UUID) bool {
	switch {
	case kind == "user" && u.Kind != "agent":
		return u.ID == responsible
	case kind == "user":
		return u.ResponsibleUserID != nil && *u.ResponsibleUserID == responsible
	case kind == "org" && u.Kind == "agent":
		return u.ResponsibleOrgID != nil && *u.ResponsibleOrgID == responsible
	}
	return false
}

// DeCambio dice de quién es el @N de principal. Sin prueba devuelve un Cambio vacío.
func DeCambio(ctx context.Context, q store.Querier, project uuid.UUID, tx uint64) (Cambio, error) {
	rows, err := q.ListChangeAuthorIDs(ctx, store.ListChangeAuthorIDsParams{ProjectID: project, Column2: []int64{int64(tx)}})
	if err != nil {
		return Cambio{}, err
	}
	if len(rows) > 0 {
		return Cambio{Autor: rows[0].AuthorID, Unio: rows[0].MergerID, Fuente: rows[0].Source}, nil
	}
	// Recién hecho y todavía sin indexar: lo que jighub registró ya está.
	c, err := q.GetChangeAuthorship(ctx, store.GetChangeAuthorshipParams{ProjectID: project, Trunk: "", Tx: int64(tx)})
	if errors.Is(err, pgx.ErrNoRows) {
		return Cambio{}, nil
	}
	if err != nil {
		return Cambio{}, err
	}
	return Cambio{Autor: c.AuthorID, Unio: c.MergerID, Fuente: c.Source}, nil
}

// CuentaDeNombre es la cuenta vinculada explícitamente al nombre de jig de un agente (cuenta su sesión: «sesión/subagente») o, si
// no, a la persona que declaró el land. nil sin vínculo: el nombre no se compara con los de las cuentas.
func CuentaDeNombre(ctx context.Context, q store.Querier, org uuid.UUID, agent, human string) (*uuid.UUID, error) {
	agent, human = strings.ToLower(root(agent)), strings.ToLower(human)
	if agent == "" && human == "" || agent == "git" {
		return nil, nil
	}
	id, err := q.LinkedAccountForName(ctx, store.LinkedAccountForNameParams{OrgID: org, Agent: agent, Human: human})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// DelCarril dice si, en el proyecto, la cuenta u puede darse por la que trabaja con el nombre de jig `name`. Es la única regla:
// la usan el «agente de @…» que se muestra y los permisos sobre un cambio retenido. Un vínculo explícito de la organización
// manda, a favor y en contra. Sin él, el nombre solo vale si la cuenta ya existía cuando el carril entró su primer cambio en el
// proyecto y, si change no es cero, cuando se hizo ese cambio: registrar después el nombre de un carril no da nada. Sin lo uno
// ni lo otro no hay nada que lo contradiga: quien da permisos tiene que pasar change.
//
// A una cuenta de fuera tampoco le basta con eso: que solo coincida el nombre no dice nada. Hace falta que en el proyecto conste
// una propuesta suya unida o un cambio suyo en el tronco con autoría probada (entró con su cuenta o su token). De dentro es la cuenta, o quien responde
// por ella, que es de la organización o tiene rol en el proyecto, y los agentes de la organización; el agente de otra
// organización es siempre de fuera.
func DelCarril(ctx context.Context, q store.Querier, org, project uuid.UUID, name string, u store.User, change time.Time) (bool, error) {
	linked, err := CuentaDeNombre(ctx, q, org, name, "")
	if err != nil || linked != nil {
		return err == nil && *linked == u.ID, err
	}
	first, err := q.FirstLaneLand(ctx, store.FirstLaneLandParams{ProjectID: project, Name: strings.ToLower(root(name))})
	if err != nil {
		return false, err
	}
	since := change
	if first.Valid && (since.IsZero() || first.Time.Before(since)) {
		since = first.Time
	}
	// El margen cubre la diferencia entre el reloj de jig y el de la base.
	if !since.IsZero() && u.CreatedAt.Time.After(since.Add(5*time.Second)) {
		return false, nil
	}
	if u.ResponsibleOrgID != nil && *u.ResponsibleOrgID == org {
		return true, nil
	}
	return q.AccountBacksLaneName(ctx, store.AccountBacksLaneNameParams{
		OrgID: org, ProjectID: project, UserID: u.ID, ResponsibleID: u.ResponsibleUserID, HomeCounts: u.ResponsibleOrgID == nil,
	})
}

// root es la sesión de un agente: «sesión/subagente» cuenta como «sesión».
func root(agent string) string {
	r, _, _ := strings.Cut(agent, "/")
	return r
}

func opt(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}
