package web

// «Traer lo nuevo» de un derivado: la frase de la portada, la pantalla que enseña lo que entraría y el botón que lo entra como un
// cambio normal (internal/proposals/aldia.go). Escribir en el derivado y leer el original se deciden con los datos del momento, al
// pintar y otra vez justo antes de entrar.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
)

var errNoOrigin = errString(proposals.ErrNoOrigin.Msg)

// pullOrigin es el original del que u puede traer a p; si no, nil, sin distinguir por qué.
func (s *Server) pullOrigin(ctx context.Context, p store.Project, u *store.User) (*store.Project, *store.Organization) {
	return s.props.PullOrigin(ctx, p, func(ctx context.Context, _ authz.Action, o store.Project) bool { return s.canViewThere(ctx, o, u) })
}

// originAhead completa la portada del derivado: cuántos cambios va por delante el original. Quien llama ya comprobó que u lo ve.
// Si algo falla, la portada se queda sin la frase.
func (s *Server) originAhead(ctx context.Context, ref vbase.ProjectRef, o store.Project, u *store.User, ov *vbase.OriginVM) {
	if !proposals.Pullable(ref.Project, o) {
		return
	}
	writes := u != nil && !ref.Project.ArchivedAt.Valid && s.can(ctx, u, authz.ProjectLand, ref)
	// Solo quien puede escribir apunta de paso lo que se aprobó: mirar la portada, menos aún sin cuenta, no escribe nada.
	var st proposals.PullState
	var err error
	if writes {
		st, err = s.props.Synced(ctx, ref.Project, o)
	} else {
		st.Synced, err = s.props.SyncedNow(ctx, ref.Project, o)
	}
	if err != nil {
		slog.WarnContext(ctx, "no se pudo saber hasta dónde está al día un derivado", "proyecto", ref.Project.ID, "error", err)
		return
	}
	if st.Synced == 0 {
		return
	}
	lr, err := s.jd.Log(ctx, o.JigdProject, 0, 0, 1)
	if err != nil || lr.Tip <= st.Synced {
		return
	}
	ov.Ahead = int(lr.Tip - st.Synced)
	if writes {
		ov.PullHref = ref.Base() + "/traer"
	}
}

func (s *Server) pullForm(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	ctx := r.Context()
	if ref.Project.ArchivedAt.Valid || !s.can(ctx, u, authz.ProjectLand, ref) {
		s.fail(w, r, http.StatusForbidden, textos.ProyectoVariosTraerNoPuedes.T(ctx), textos.ProyectoVariosTraerPermiso.T(ctx))
		return
	}
	vm := vbase.PullVM{Ref: ref, ReviewHeld: s.reviewHeld(ctx, ref)}
	vm.Page = s.lite(w, r, ref, u, "comunidad", textos.ProyectoVariosTraerTitulo.T(ctx), vbase.Crumb{Label: textos.ProyectoVariosDerivados.T(ctx), Href: ref.Base() + "/derivados"}, vbase.Crumb{Label: textos.ProyectoVariosTraerTitulo.T(ctx)})
	status := http.StatusOK
	if o, org := s.pullOrigin(ctx, ref.Project, u); o != nil {
		vm.OriginName, vm.OriginHref = org.Slug+"/"+o.Slug, "/"+org.Slug+"/"+o.Slug
		until, _ := strconv.ParseUint(strings.TrimPrefix(strings.TrimSpace(r.URL.Query().Get("hasta")), "@"), 10, 64)
		pull, err := s.props.PreviewPull(ctx, ref.Project, *o, until)
		vm.Pull = pull
		vm.MotiveRefs = s.conv.Autolinks(ctx, o.ID) // los motivos son del original
		vm.Pull.Changes, vm.De, vm.Signed = s.signPull(rls.WithOrg(ctx, o.OrgID), o.ID, pull.Changes)
		switch {
		case proposals.IsUserError(err):
			vm.Problem, status = idioma.Mensaje(ctx, err), http.StatusUnprocessableEntity
		case err != nil:
			s.logErr(r, err)
			s.jigdFail(w, r, err)
			return
		}
		for _, c := range pull.Config {
			lines, added, removed, hidden := diffOf(ctx, strings.ReplaceAll(c.Before, "\r\n", "\n"), strings.ReplaceAll(c.After, "\r\n", "\n"))
			vm.Config = append(vm.Config, vbase.PullConfigVM{Path: c.Path, Lines: lines, Hidden: hidden,
				Cut: hidden > 0 || added+removed == 0 && len(lines) > 0}) // sin comparar llega como un aviso de una línea
		}
		// Aviso antes de pulsar. Quien decide es jig al entrar, con su política de ese momento.
		paths := make([]string, 0, len(pull.Files))
		for _, f := range pull.Files {
			paths = append(paths, f.Path, f.OldPath)
		}
		zones := s.askZones(ctx, ref.Project, paths, zoneAskTime)
		for _, path := range paths {
			if n := zones.Note(path); n != nil {
				vm.Zones = appendNew(vm.Zones, n.Zones...)
				vm.ZonePaths = appendNew(vm.ZonePaths, path)
			}
		}
		vm.ZoneUnsure = zones.Unsure(textos.ProyectoVariosLoQueEntra.T(ctx))
	}
	s.render(w, r, status, vbase.PullView(vm))
}

// pullAllowed es la comprobación que se repite justo antes de entrar: la sesión, y lo demás como en la API (PullStill).
func (s *Server) pullAllowed(r *http.Request, ref vbase.ProjectRef, u store.User, origin store.Project) func(context.Context) error {
	return func(ctx context.Context) error {
		now, ok := s.currentUser(r)
		if !ok || now.ID != u.ID {
			return errString(textos.ProyectoVariosTraerSesion.T(ctx))
		}
		return s.props.PullStill(ctx, ref.Project.ID, origin.ID, u.ID, func(ctx context.Context, act authz.Action, p store.Project) bool {
			there := rls.WithOrg(ctx, p.OrgID)
			return s.authz.Recheck(there, &u.ID, act, authz.ProjectRes(p)) == nil && s.can(there, &now, act, vbase.ProjectRef{Org: ref.Org, Project: p})
		})
	}
}

func (s *Server) pullPost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	to := ref.Base() + "/traer"
	if !s.formOrFail(w, r) {
		return
	}
	o, org := s.pullOrigin(ctx, ref.Project, &u)
	if o == nil {
		s.finish(w, r, to, errNoOrigin, "")
		return
	}
	from, e1 := strconv.ParseUint(formVal(r, "desde"), 10, 64)
	until, e2 := strconv.ParseUint(formVal(r, "hasta"), 10, 64)
	if e1 != nil || e2 != nil || until <= from {
		s.finish(w, r, to, errString(textos.ProyectoVariosTraerMirarOtra.T(ctx)), "")
		return
	}
	agent, human := s.webIdentity(ctx, u)
	out, err := s.props.BringUpstream(ctx, ref.Project, *o, org.Slug+"/"+o.Slug, proposals.PullOrder{
		By: u, Actor: authz.ActorOf(u), Agent: agent, Human: human, From: from, To: until, IP: clientIP(r),
		Allowed:      s.pullAllowed(r, ref, u, *o),
		AllowSecrets: allowedSecrets(r),
		WithConfig:   formVal(r, "con_jig") == "1",
		Hold: func(ctx context.Context, bytes int64) (func(bool), error) {
			done, err := s.space.HoldLand(ctx, ref.Org.ID, ref.Project.ID, bytes)
			if err != nil {
				_, msg := s.uploadSpaceMessage(ctx, r, ref, u, true, bytes, err)
				return nil, errString(msg)
			}
			return done, nil
		},
	})
	if s.claveStop(w, r, ref, &u, err, textos.ProyectoVariosTraerTitulo.T(ctx), to) {
		return
	}
	var said errString
	switch {
	case errors.As(err, &said):
		s.finish(w, r, to, said, "")
		return
	case tope.RetryIn(err) > 0:
		s.finish(w, r, to, err, "")
		return
	case proposals.IsUserError(err):
		s.finish(w, r, to, errString(idioma.Mensaje(ctx, err)), "")
		return
	case err != nil:
		s.logErr(r, err)
		s.jigdFail(w, r, err)
		return
	}
	// La punta se movió y se va a la página del cambio nuevo: con lo guardado diría que «todavía no existe».
	s.cache.drop("status:"+jigKey(ref.Project), "refresh:"+jigKey(ref.Project))
	left := ""
	if len(out.Excluded) > 0 {
		left = textos.ProyectoVariosTraerDejoFuera.T(ctx, strings.Join(out.Excluded, ", "))
	}
	switch {
	case out.Nothing:
		s.finish(w, r, ref.Base(), nil, textos.ProyectoVariosTraerYaEstaba.T(ctx, until)+left)
	case out.Approval != "":
		s.finish(w, r, ref.Base()+"/aprobaciones", nil, textos.ProyectoVariosTraerEsperaZona.T(ctx)+left)
	default:
		s.finish(w, r, ref.Base()+"/cambio/"+strconv.FormatUint(out.Tx, 10), nil, textos.ProyectoVariosTraerEntro.T(ctx)+left)
	}
}

// signPull titula lo que vendría del original y dice, de lo que allí se unió desde una propuesta, quién lo propuso y quién lo
// unió. Devuelve una copia: lo que se trae no se toca.
func (s *Server) signPull(ctx context.Context, origin uuid.UUID, changes []jigd.Record) ([]jigd.Record, map[uint64]vbase.DeLaPropuesta, map[uint64]string) {
	changes = slices.Clone(changes)
	from := titleListed(ctx, s, origin, changes, recordTx, recordMotive)
	signed := map[uint64]string{}
	autoria.Firmar(ctx, s.q, origin, changes, func(c *jigd.Record) uint64 { return c.Tx }, func(c *jigd.Record, f autoria.Firma) {
		signed[c.Tx] = f.Autor
		if a := textos.ProyectoBaseAAparte(ctx, f.UnidaPor, f.Con, f.AprobadaPorSugerencia); a != "" {
			signed[c.Tx] += " (" + a + ")"
		}
	})
	return changes, from, signed
}
