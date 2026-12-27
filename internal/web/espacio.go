package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/espacio"
	"jighub/internal/jigd"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
)

// Ajustes → Espacio: cuánto ocupa cada proyecto y cada versión, de mayor a menor, con dónde liberarlo (docs/CUENTAS-Y-PERMISOS.md,
// «Espacio por dueño»).

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET "+quota.StoragePath, s.acct(s.spaceView))
	})
}

// spaceAccount arma un tope para quien mira. only, si no es nil, son las organizaciones cuyas filas se pueden nombrar.
func (s *Server) spaceAccount(ctx context.Context, u store.User, o espacio.Owner, only []uuid.UUID) (vadmin.EspacioCuenta, []string, error) {
	ov, err := s.space.Overview(ctx, o)
	if err != nil {
		return vadmin.EspacioCuenta{}, nil, err
	}
	used := ov.Used()
	size := func(n int64) string { return textos.OrgCTamano(ctx, quota.Size(n)) }
	c := vadmin.EspacioCuenta{Total: size(used), Stale: ov.Stale, NoRepos: ov.WithoutRepos, Percent: ov.Percent()}
	if ov.Limit != nil {
		c.HasLimit = true
		c.Total = textos.OrgCEspacioDe.T(ctx, c.Total, size(*ov.Limit))
		switch {
		case used >= *ov.Limit:
			c.Kind, c.Aviso = "peligro", textos.OrgCEspacioLleno.T(ctx)
		case c.Percent >= 80:
			c.Kind, c.Aviso = "aviso", textos.OrgCEspacioPoco.T(ctx)
		}
	}
	actor := authz.ActorOf(u)
	projects := map[uuid.UUID]store.Project{}
	slugs := map[uuid.UUID]string{}
	var orgSlugs []string
	// Las organizaciones, y lo que quien mira puede en cada proyecto, se leen a la vez (db.Juntas): las idas a la base no
	// crecen con los proyectos.
	ids := ov.Orgs
	if only != nil {
		ids = slices.DeleteFunc(slices.Clone(ids), func(id uuid.UUID) bool { return !slices.Contains(only, id) })
	}
	orgRows := make([]store.Organization, len(ids))
	var reads []func(context.Context) error
	for i, id := range ids {
		reads = append(reads, func(ctx context.Context) (err error) { orgRows[i], err = s.q.GetOrg(ctx, id); return err })
	}
	if err := db.Juntas(ctx, reads...); err != nil {
		return vadmin.EspacioCuenta{}, nil, err
	}
	for i, id := range ids {
		slugs[id] = orgRows[i].Slug
		orgSlugs = append(orgSlugs, orgRows[i].Slug)
	}
	type permitted struct {
		full        store.Project
		read, erase bool
	}
	seen := make([]permitted, len(ov.Projects))
	reads = nil
	for i, p := range ov.Projects {
		if slugs[p.OrgID] == "" {
			continue
		}
		reads = append(reads, func(ctx context.Context) error {
			full, err := s.q.GetProjectByID(ctx, p.ID)
			if err != nil {
				return err
			}
			seen[i].full = full
			seen[i].read = s.authz.Can(ctx, actor, authz.ProjectRead, authz.ProjectRes(full))
			seen[i].erase = seen[i].read && !ov.WithoutRepos && s.authz.Can(ctx, actor, authz.ProjectDelete, authz.ProjectRes(full))
			return nil
		})
	}
	if err := db.Juntas(ctx, reads...); err != nil {
		return vadmin.EspacioCuenta{}, nil, err
	}
	var shown int64
	repo := quota.Code
	if ov.Stale { // sin jig, la copia para `git clone` va junta con el código
		repo = quota.Repos
	}
	for i, p := range ov.Projects {
		if !seen[i].read {
			continue
		}
		projects[p.ID] = seen[i].full
		if ov.WithoutRepos {
			continue
		}
		f := vadmin.EspacioFila{Name: p.OrgSlug + "/" + p.Slug, Href: "/" + p.OrgSlug + "/" + p.Slug, Detail: textos.OrgCCodigoHistorial.T(ctx), Bytes: p.Bytes - p.Mirror, Class: repo}
		if seen[i].erase {
			f.Action, f.ActionHref = textos.OrgCBorrarProyecto.T(ctx), f.Href+"/ajustes/avanzado#bor-t"
		}
		shown += f.Bytes
		c.Filas = append(c.Filas, f)
		if p.Mirror > 0 {
			shown += p.Mirror
			c.Filas = append(c.Filas, vadmin.EspacioFila{Name: f.Name, Href: f.Href, Detail: textos.ProyectoBaseAEspCopiaGit.T(ctx) + ". " + textos.EspacioCopiaGitSeLibera.T(ctx),
				Bytes: p.Mirror, Action: f.Action, ActionHref: f.ActionHref, Class: quota.GitCopy})
		}
		if n := p.Uploads(); n > 0 {
			shown += n
			c.Filas = append(c.Filas, vadmin.EspacioFila{Name: f.Name, Href: f.Href, Detail: textos.OrgCSubidasSinEntrar.T(ctx), Bytes: n, Class: quota.Uploads})
		}
	}
	for _, rel := range ov.Releases {
		p, ok := projects[rel.ProjectID]
		if !ok {
			continue
		}
		base := "/" + slugs[p.OrgID] + "/" + p.Slug
		href := base + "/versiones/" + rel.Tag
		shown += rel.Bytes
		c.Filas = append(c.Filas, vadmin.EspacioFila{Name: slugs[p.OrgID] + "/" + p.Slug + " " + rel.Tag, Href: href,
			Detail: textos.OrgCArchivosVersion.T(ctx, rel.Files), Bytes: rel.Bytes, Action: textos.OrgCVerVersion.T(ctx), ActionHref: href, Class: quota.Files})
	}
	for _, k := range ov.Packages {
		p, ok := projects[k.ProjectID]
		if !ok {
			continue
		}
		href := "/" + slugs[p.OrgID] + "/" + p.Slug + "/paquetes/" + k.Format + "/" + url.PathEscape(k.Name)
		shown += k.Bytes
		c.Filas = append(c.Filas, vadmin.EspacioFila{Name: "@" + slugs[p.OrgID] + "/" + k.Name, Href: href,
			Detail: textos.OrgCVersionesPaquete.T(ctx, k.Versions), Bytes: k.Bytes, Action: textos.OrgCVerPaquete.T(ctx), ActionHref: href, Class: quota.Files})
	}
	for _, run := range ov.Runs {
		p, ok := projects[run.ProjectID]
		if !ok || run.Bytes == 0 {
			continue
		}
		href := "/" + slugs[p.OrgID] + "/" + p.Slug + "/tareas/ejecuciones"
		shown += run.Bytes
		c.Filas = append(c.Filas, vadmin.EspacioFila{Name: slugs[p.OrgID] + "/" + p.Slug, Href: href,
			Detail: textos.OrgCRegistrosSalidas.T(ctx, textos.OrgCEjecucionesTareas.T(ctx, run.Runs)),
			Bytes:  run.Bytes, Action: textos.OrgCVerEjecuciones.T(ctx), ActionHref: href, Class: quota.Runs})
	}
	if only == nil || !o.Person { // en el espacio de quien creó una organización ajena, lo suyo va en «El resto»
		var person *uuid.UUID
		if o.Person {
			person = &u.ID
		}
		filas, err := s.proposalRows(ctx, u, person, ov.Orgs, ov.Other.Exempt)
		if err != nil {
			return vadmin.EspacioCuenta{}, nil, err
		}
		if ov.Other.Merged > 0 && ov.ExemptMax > 0 {
			c.Unidas = textos.OrgCPropuestasUnidas.T(ctx, size(ov.Other.Merged), size(ov.Other.Exempt), size(ov.ExemptMax))
		}
		for _, f := range filas {
			f.Class = quota.Proposals
			shown += f.Bytes
			c.Filas = append(c.Filas, f)
		}
		for _, f := range []vadmin.EspacioFila{
			{Name: textos.OrgCConversacionNotas.T(ctx), Detail: textos.OrgCConversacionDet.T(ctx), Bytes: ov.Other.Texts},
			{Name: textos.OrgCImagenesIssues.T(ctx), Detail: textos.OrgCImagenesIssuesDet.T(ctx), Bytes: ov.Other.Images},
			{Name: textos.OrgCPortadasWiki.T(ctx), Detail: textos.OrgCPortadasWikiDet.T(ctx), Bytes: ov.Other.Covers},
			{Name: textos.OrgCImagenesApps.T(ctx), Detail: textos.OrgCImagenesAppsDet.T(ctx), Bytes: ov.Other.Logos},
			{Name: textos.OrgCFotosPerfil.T(ctx), Detail: textos.OrgCFotosPerfilDet.T(ctx), Bytes: ov.Other.Photos},
			{Name: textos.OrgCComprobaciones.T(ctx), Detail: textos.OrgCComprobacionesDet.T(ctx), Bytes: ov.Other.Checks},
			{Name: textos.OrgCCopiasBorrados.T(ctx), Detail: textos.OrgCCopiasBorradosDet.T(ctx), Bytes: ov.Backups, Class: quota.Copies},
		} {
			if f.Bytes > 0 {
				shown += f.Bytes
				c.Filas = append(c.Filas, f)
			}
		}
	}
	sort.SliceStable(c.Filas, func(i, j int) bool { return c.Filas[i].Bytes > c.Filas[j].Bytes })
	rest := max(used-shown, 0)
	if rest > 0 {
		c.Otros = size(rest)
	}
	// Cerca del tope o pasado: qué lo ocupa, por clase, y cómo bajarlo. Solo lo de las filas que ve; lo demás, junto.
	if c.Kind != "" {
		by := map[quota.Class]int64{quota.Rest: rest}
		for _, f := range c.Filas {
			by[f.Class] += f.Bytes
		}
		var uses []quota.Use
		for class := quota.Rest; class <= quota.Copies; class++ {
			uses = append(uses, quota.Use{Class: class, Bytes: by[class]})
		}
		c.Lower = quota.UseLines(ctx, uses)
	}
	return c, orgSlugs, nil
}

func (s *Server) spaceAccounts(ctx context.Context, u store.User) ([]vadmin.EspacioCuenta, error) {
	mine := espacio.Person(u.ID)
	own, names, err := s.spaceAccount(ctx, u, mine, nil)
	if err != nil {
		return nil, err
	}
	own.ID, own.Title = "mio", textos.OrgCTuEspacio.T(ctx)
	if len(names) > 0 {
		own.Note = textos.OrgCLoGastanJuntos.T(ctx, strings.Join(names, ", "))
	}
	out := []vadmin.EspacioCuenta{own}

	orgs, err := s.q.ListOrgsForUser(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	var owners []espacio.Owner
	owned := map[espacio.Owner][]store.ListOrgsForUserRow{}
	orgs = slices.DeleteFunc(orgs, func(o store.ListOrgsForUserRow) bool { return o.Role != string(authz.RoleOwner) })
	ids := make([]uuid.UUID, len(orgs))
	for i, org := range orgs {
		ids[i] = org.ID
	}
	of, err := s.space.OwnersOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i, org := range orgs {
		o := of[i]
		if o == mine {
			continue
		}
		if owned[o] == nil {
			owners = append(owners, o)
		}
		owned[o] = append(owned[o], org)
	}
	for _, o := range owners {
		var ids []uuid.UUID
		var labels []string
		for _, org := range owned[o] {
			ids = append(ids, org.ID)
			labels = append(labels, org.Slug)
		}
		c, _, err := s.spaceAccount(ctx, u, o, ids)
		if err != nil {
			return nil, err
		}
		c.ID, c.Title = o.ID.String(), textos.OrgCEspacioDeOrgs.T(ctx, strings.Join(labels, ", "))
		if o.Person {
			c.Note = textos.OrgCSaleDelEspacio.T(ctx)
		}
		out = append(out, c)
	}
	return out, nil
}

func (s *Server) spaceView(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	vm := vadmin.EspacioVM{Page: s.pageFor(w, r, u, textos.OrgAStorage.T(r.Context()), "ajustes", vbase.Crumb{Label: textos.ComunAjustes.T(r.Context()), Href: "/ajustes/perfil"}, vbase.Crumb{Label: textos.OrgAStorage.T(r.Context())})}
	var err error
	if vm.Cuentas, err = s.spaceAccounts(r.Context(), u); err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.OrgCNoLeimosEspacio.T(r.Context()), textos.OrgCFalloReintenta.T(r.Context()))
		return
	}
	s.render(w, r, http.StatusOK, vadmin.SpacePage(vm))
}

// noRoom es el aviso completo cuando jig rechaza un cambio porque no cabe: cuánto ocupa el dueño, qué pesa y cómo salir. Vacío si
// el error es de otra cosa.
func (s *Server) noRoom(ctx context.Context, err error, org, viewer uuid.UUID) string {
	var je *jigd.Error
	if !errors.As(err, &je) || je.Code != "QuotaExceeded" {
		return ""
	}
	if why := s.space.ExplainIn(ctx, org, viewer, 0); why != "" {
		return textos.OrgCNoEntro.T(ctx) + " " + why
	}
	return ""
}
