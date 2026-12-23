package web

// «Para después»: guardar una discusión o una página de la wiki para leerla luego, y la lista propia (conv/para_despues.go).
// La primera parte de la ruta de la lista es «avisos»: en modo cloud ya corre viendo todas las organizaciones (rls.go).

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

const savedLaterPath = "/avisos/para-despues"

func init() {
	// Es de quien llama y no cambia el proyecto: vale también archivado.
	archivedWrites = append(archivedWrites, "POST /{org}/{proj}/para-despues")
}

type savedLaterVM struct {
	Page Page
	Rows []savedLaterRow
}

type savedLaterRow struct {
	What, Title, Href, Project, Action, Field, Value string
	At                                               time.Time
}

// savedLaterDo: campos discusion (su número) o pagina (su dirección), accion = guardar | quitar y volver = lista.
func (s *Server) savedLaterDo(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	kind, key, section, back := conv.SavedDiscussion, formVal(r, "discusion"), secciones.Discussions, ref.Base()+"/discusiones/"
	if page := formVal(r, "pagina"); page != "" {
		kind, key, section, back = conv.SavedWikiPage, page, secciones.Wiki, ref.Base()+"/wiki/"
	}
	if key == "" || secciones.Off(ref.Project, section) {
		s.notFound(w, r)
		return
	}
	on := r.PostFormValue("accion") != "quitar"
	to := back + url.PathEscape(key)
	if r.PostFormValue("volver") == "lista" {
		to = savedLaterPath
	}
	err := s.conv.SaveLater(r.Context(), ref.Project.ID, u.ID, kind, key, on)
	if errors.Is(err, conv.ErrSavedLaterMissing) {
		s.notFound(w, r)
		return
	}
	if errors.Is(err, conv.ErrSavedLaterFull) {
		s.avisoSet(w, "aviso", capitalize(err.Error())+".")
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	msg := "Guardada para después."
	if !on {
		msg = "Quitada de «Para después»."
	}
	s.finish(w, r, to, err, msg)
}

// savedLater dice si quien mira la tiene guardada; si no se puede leer, el botón ofrece guardar (que es idempotente).
func (s *Server) savedLater(ctx context.Context, ref ProjectRef, u *store.User, kind, key string) bool {
	if u == nil {
		return false
	}
	on, err := s.conv.IsSavedLater(ctx, ref.Project.ID, u.ID, kind, key)
	if err != nil {
		slog.WarnContext(ctx, "no se pudo leer «para después»", "error", err)
	}
	return on
}

func (s *Server) savedLaterPage(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	rows, err := s.savedLaterRows(ctx, u)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer lo que guardaste", err.Error())
		return
	}
	vm := savedLaterVM{Rows: rows}
	vm.Page = s.liteUser(w, r, &u, "avisos", "Para después", Crumb{Label: "Avisos", Href: "/avisos"}, Crumb{Label: "Para después"})
	s.render(w, r, http.StatusOK, savedLaterView(vm))
}

// savedLaterRows deja fuera lo de proyectos que ya no puede leer, lo apartado y lo de secciones apagadas.
func (s *Server) savedLaterRows(ctx context.Context, u store.User) ([]savedLaterRow, error) {
	items, err := s.conv.MySavedLater(ctx, u.ID)
	if err != nil || len(items) == 0 {
		return nil, err
	}
	ids := make([]uuid.UUID, len(items))
	for i, x := range items {
		ids[i] = x.Project
	}
	visible, err := s.authz.VisibleAmong(ctx, actorOf(&u), ids)
	if err != nil {
		return nil, err
	}
	orgs, err := s.orgsOf(ctx, visible)
	if err != nil {
		return nil, err
	}
	refs := map[uuid.UUID]ProjectRef{}
	for _, p := range visible {
		if org, ok := orgs[p.OrgID]; ok && s.can(ctx, &u, authz.ProjectRead, ProjectRef{Org: org, Project: p}) {
			refs[p.ID] = ProjectRef{Org: org, Project: p}
		}
	}
	var out []savedLaterRow
	for _, x := range items {
		ref, ok := refs[x.Project]
		if !ok || !conv.SavedLaterShown(ref.Project, x.Kind) {
			continue
		}
		row := savedLaterRow{Title: x.Title, Project: ui.FullName(ref.Org.Slug, ref.Project.Slug), Action: ref.Base() + "/para-despues", At: x.At}
		if x.Kind == conv.SavedWikiPage {
			row.What, row.Href, row.Field, row.Value = "Wiki", ref.Base()+"/wiki/"+x.Slug, "pagina", x.Slug
		} else {
			n := strconv.Itoa(int(x.Number))
			row.What, row.Href, row.Field, row.Value = "Discusión #"+n, ref.Base()+"/discusiones/"+n, "discusion", n
		}
		out = append(out, row)
	}
	return out, nil
}
