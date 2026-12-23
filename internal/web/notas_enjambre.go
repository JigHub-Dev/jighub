package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Notas del enjambre en la web (docs/diseno/NOTAS-DEL-ENJAMBRE.md): las ven los miembros; quien puede entrar cambios escribe,
// retira y borra cualquiera, y es el único sitio donde se fijan. Los formularios piden una persona con sesión: con un token en
// la petición no se toca nada desde aquí (para eso está la API, que distingue las de cada agente).

// SwarmNotesVM es el dato de la página «Notas para agentes».
type SwarmNotesVM struct {
	Page
	Base         string // /org/proyecto
	Notes        []SwarmNoteRow
	Search, Path string
	All          bool
	CanWrite     bool
}

// SwarmNoteRow es una nota y cómo está.
type SwarmNoteRow struct {
	issues.SwarmNote
	State string
}

// swarmNotePerson dice si quien mira puede escribir, fijar y quitar notas desde la web.
func (s *Server) swarmNotePerson(ctx context.Context, ref ProjectRef, u *store.User) bool {
	if u == nil || u.Kind == "agent" {
		return false
	}
	if a, has := ctxActor(ctx); has && a.Token != nil {
		return false
	}
	return s.isMember(ctx, ref.Project, u) && s.can(ctx, u, authz.ProjectLand, ref)
}

func (s *Server) swarmNotesPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	if !s.isMember(ctx, ref.Project, u) {
		s.notFound(w, r)
		return
	}
	pg, err := s.dbPage(ctx, ref, u, "issues", "Notas para agentes", Crumb{Label: "Notas para agentes"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	q := r.URL.Query()
	f := issues.SwarmNoteFilter{Search: q.Get("q"), Path: q.Get("ruta"), All: q.Get("todas") != ""}
	list, err := s.issues.SwarmNotes(ctx, convProject(ref), f)
	if errors.Is(err, issues.ErrSwarmNotePath) {
		pg.Flash, pg.FlashKind = flashTexts["nota-ruta"][1], flashTexts["nota-ruta"][0]
		list, err = nil, nil
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las notas", err.Error())
		return
	}
	vm := SwarmNotesVM{Page: pg, Base: ref.Base(), Search: f.Search, Path: f.Path, All: f.All, CanWrite: s.swarmNotePerson(ctx, ref, u)}
	now := s.issues.Now()
	for _, n := range list {
		vm.Notes = append(vm.Notes, SwarmNoteRow{SwarmNote: n, State: n.State(now)})
	}
	s.render(w, r, http.StatusOK, swarmNotesView(vm))
}

// swarmNoteDone vuelve a la página con lo que pasó.
func (s *Server) swarmNoteDone(w http.ResponseWriter, r *http.Request, ref ProjectRef, code string, err error) {
	switch {
	case errors.Is(err, issues.ErrSwarmNoteText), errors.Is(err, issues.ErrSwarmNoteWhy):
		code = "nota-texto"
	case errors.Is(err, issues.ErrSwarmNotePath):
		code = "nota-ruta"
	case errors.Is(err, issues.ErrSwarmNoteDays):
		code = "nota-dias"
	case errors.Is(err, issues.ErrSwarmNoteLimit):
		code = "nota-tope"
	case errors.Is(err, issues.ErrNoSwarmNote), errors.Is(err, issues.ErrSwarmNoteRetired):
		code = "nota-no"
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, "No pudimos guardar la nota", err.Error())
		return
	}
	s.done(w, r, ref, code, "")
}

func (s *Server) swarmNoteCreate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	if !s.swarmNotePerson(ctx, ref, &u) {
		s.done(w, r, ref, "nopuedes", "")
		return
	}
	days, err := strconv.Atoi(r.PostFormValue("dias"))
	if err != nil {
		days = -1
		if r.PostFormValue("dias") == "" {
			days = 0
		}
	}
	_, _, err = s.issues.AddSwarmNote(ctx, convProject(ref), issues.SwarmWriter{User: u.ID, Name: u.Handle, Owner: u.ID},
		issues.SwarmNoteInput{Text: r.PostFormValue("texto"), Path: r.PostFormValue("ruta"), Days: days})
	s.swarmNoteDone(w, r, ref, "nota-guardada", err)
}

// swarmNoteAct hace algo con la nota de la ruta.
func (s *Server) swarmNoteAct(code string, do func(context.Context, *http.Request, ProjectRef, uuid.UUID, uuid.UUID) error) writeFn {
	return func(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
		ctx := r.Context()
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil {
			s.notFound(w, r)
			return
		}
		if !s.swarmNotePerson(ctx, ref, &u) {
			s.done(w, r, ref, "nopuedes", "")
			return
		}
		s.swarmNoteDone(w, r, ref, code, do(ctx, r, ref, id, u.ID))
	}
}

func (s *Server) swarmNotePin(ctx context.Context, _ *http.Request, ref ProjectRef, id, person uuid.UUID) error {
	return s.issues.PinSwarmNote(ctx, convProject(ref), id, person, true)
}

func (s *Server) swarmNoteUnpin(ctx context.Context, _ *http.Request, ref ProjectRef, id, person uuid.UUID) error {
	return s.issues.PinSwarmNote(ctx, convProject(ref), id, person, false)
}

func (s *Server) swarmNoteRetire(ctx context.Context, r *http.Request, ref ProjectRef, id, person uuid.UUID) error {
	return s.issues.RetireSwarmNote(ctx, convProject(ref), id, issues.SwarmHand{User: person}, r.PostFormValue("motivo"))
}

func (s *Server) swarmNoteDelete(ctx context.Context, _ *http.Request, ref ProjectRef, id, person uuid.UUID) error {
	return s.issues.DeleteSwarmNote(ctx, convProject(ref), id, issues.SwarmHand{User: person})
}

func init() {
	for k, v := range map[string][2]string{
		"nota-guardada": {"ok", "Nota guardada: la recibirá quien trabaje ahí."},
		"nota-fijada":   {"ok", "Nota fijada: no caduca y se entrega la primera."},
		"nota-suelta":   {"ok", "Nota soltada."},
		"nota-retirada": {"ok", "Retirada: ya no se entrega."},
		"nota-borrada":  {"ok", "Nota borrada."},
		"nota-texto":    {"aviso", "Escribe una o dos frases (hasta 400 caracteres; el motivo, hasta 200)."},
		"nota-ruta":     {"aviso", "La ruta es la de un archivo o carpeta del proyecto, relativa y sin «..»."},
		"nota-dias":     {"aviso", "Una nota dura de 1 a 180 días."},
		"nota-tope":     {"aviso", "Hay demasiadas notas vigentes: borra o retira las que ya no sirvan."},
		"nota-no":       {"aviso", "Esa nota ya no está o ya estaba retirada."},
	} {
		flashTexts[k] = v
	}
}
