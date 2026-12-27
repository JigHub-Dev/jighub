package web

// Las propuestas que alguien paga, en Ajustes → Espacio, con su botón para borrar el contenido.

import (
	"context"
	"net/http"
	"slices"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/proposals"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vadmin"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("POST /ajustes/espacio/propuestas/{id}/borrar", s.acct(s.spacePurge))
		g.HandleFunc("POST /ajustes/espacio/propuestas/{id}/borrar-copia", s.acct(s.spacePurgeEntered))
	})
}

// proposalRows son las filas de lo que paga esa persona (nil: ninguna) o esas organizaciones. El título solo lo ve quien puede
// abrir el proyecto. exempt es lo que no cuenta de lo unido: se descuenta de las unidas, de la más antigua en adelante.
func (s *Server) proposalRows(ctx context.Context, u store.User, person *uuid.UUID, orgs []uuid.UUID, exempt int64) ([]vadmin.EspacioFila, error) {
	rows, err := s.props.Charged(ctx, person, orgs)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(rows, func(a, b store.ListChargedProposalsRow) int { return a.MergedAt.Time.Compare(b.MergedAt.Time) })
	// De cada propuesta, su proyecto y si quien mira lo abre, todas a la vez (db.Juntas).
	type named struct {
		p    store.Project
		org  store.Organization
		open bool
	}
	of := make([]named, len(rows))
	reads := make([]func(context.Context) error, len(rows))
	for i, r := range rows {
		reads[i] = func(ctx context.Context) (err error) {
			p, errP := s.q.GetProjectByID(ctx, r.ProjectID)
			if errP != nil || !s.authz.Can(ctx, authz.ActorOf(u), authz.ProjectRead, authz.ProjectRes(p)) {
				return nil
			}
			of[i].p, of[i].open = p, true
			of[i].org, err = s.q.GetOrg(ctx, p.OrgID)
			return err
		}
	}
	if err := db.Juntas(ctx, reads...); err != nil {
		return nil, err
	}
	out := make([]vadmin.EspacioFila, 0, len(rows))
	for i, r := range rows {
		free := min(r.Entered, exempt)
		exempt -= free
		f := vadmin.EspacioFila{Name: textos.RevisionUnionEspAjena.T(ctx), Detail: textos.RevisionUnionEspContenido.T(ctx), Bytes: r.Bytes - free}
		if p, org := of[i].p, of[i].org; of[i].open {
			n := strconv.Itoa(int(r.Number))
			f.Name, f.Href = org.Slug+"/"+p.Slug+" #"+n, "/"+org.Slug+"/"+p.Slug+"/propuestas/"+n
			f.Detail = r.Title
		}
		switch r.State {
		case proposals.StateMerged:
			switch {
			case r.EnteredPurged && !r.EnteredKept:
				f.Detail += textos.RevisionUnionEspBorrada.T(ctx)
			case free == r.Entered:
				f.Detail += textos.RevisionUnionEspNoCuentan.T(ctx)
			case free == 0:
				f.Detail += textos.RevisionUnionEspEntera.T(ctx)
			default:
				f.Detail += textos.RevisionUnionEspParte.T(ctx)
			}
			if r.Earlier {
				f.PurgeID, f.Earlier = r.ID.String(), true
			}
			if r.EnteredKept {
				f.EnteredID = r.ID.String()
			}
		case proposals.StateClosed:
			f.PurgeID = r.ID.String()
		default:
			f.PurgeID, f.Detail = r.ID.String(), f.Detail+textos.RevisionUnionEspAbierta.T(ctx)
		}
		out = append(out, f)
	}
	return out, nil
}

func (s *Server) spacePurge(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	s.purgeProposal(w, r, u, s.props.Purge, textos.RevisionUnionEspBorradoOk.T(r.Context()))
}

func (s *Server) spacePurgeEntered(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	s.purgeProposal(w, r, u, s.props.PurgeEntered, textos.RevisionUnionEspCopiaBorrada.T(r.Context()))
}

func (s *Server) purgeProposal(w http.ResponseWriter, r *http.Request, u store.User, purge func(context.Context, store.User, uuid.UUID) error, done string) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	err = purge(r.Context(), u, id)
	switch {
	case err == proposals.ErrNotFound:
		s.notFound(w, r)
		return
	case proposals.IsUserError(err):
		s.avisoSet(w, "peligro", proposals.Mensaje(r.Context(), err))
		http.Redirect(w, r, quota.StoragePath, http.StatusSeeOther)
		return
	}
	s.finish(w, r, quota.StoragePath, err, done)
}
