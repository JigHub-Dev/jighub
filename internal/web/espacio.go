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
	"jighub/internal/espacio"
	"jighub/internal/jigd"
	"jighub/internal/quota"
	"jighub/internal/store"
)

// Ajustes → Espacio: cuánto ocupa cada proyecto y cada versión, de mayor a menor, con dónde liberarlo (docs/CUENTAS-Y-PERMISOS.md,
// «Espacio por dueño»).

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET "+quota.StoragePath, s.acct(s.spaceView))
	})
}

// EspacioVM es la pantalla: el espacio de la persona y, aparte, el de las organizaciones que posee y gastan de otro tope.
type EspacioVM struct {
	Page
	Cuentas []EspacioCuenta
}

// EspacioCuenta es un tope con lo que lo gasta.
type EspacioCuenta struct {
	ID, Title, Note string
	// Total es «1,2 GB de 5 GB», o solo lo que ocupa si no hay tope.
	Total          string
	HasLimit       bool
	Percent        int
	Kind, Aviso    string // aviso o peligro al acercarse al tope
	Stale, NoRepos bool
	Filas          []EspacioFila
	// Otros es lo que gasta del mismo tope y quien mira no puede abrir.
	Otros string
	// Unidas dice cuánto de lo que entró con propuestas unidas no cuenta.
	Unidas string
}

// Bar es el valor de la barra, de 0 a 100.
func (c EspacioCuenta) Bar() int { return min(c.Percent, 100) }

// State es la clase de la barra (facturacion.css).
func (c EspacioCuenta) State() string {
	switch {
	case c.Percent >= 95:
		return "sobre"
	case c.Percent >= 80:
		return "cerca"
	}
	return ""
}

// EspacioFila es un proyecto (código e historial), una versión (sus adjuntos) u otra clase de archivos (sin enlace).
type EspacioFila struct {
	Name, Detail, Href string
	Bytes              int64
	Action, ActionHref string
	// PurgeID es la propuesta cuyo contenido puede borrar quien mira. Con Earlier está unida y solo se borra lo que no entró.
	PurgeID string
	Earlier bool
	// EnteredID es la unida de la que quien mira puede borrar además la copia de lo que entró.
	EnteredID string
}

// Size escribe lo que ocupa.
func (f EspacioFila) Size() string { return quota.Size(f.Bytes) }

// spaceAccount arma un tope para quien mira. only, si no es nil, son las organizaciones cuyas filas se pueden nombrar.
func (s *Server) spaceAccount(ctx context.Context, u store.User, o espacio.Owner, only []uuid.UUID) (EspacioCuenta, []string, error) {
	ov, err := s.space.Overview(ctx, o)
	if err != nil {
		return EspacioCuenta{}, nil, err
	}
	used := ov.Used()
	c := EspacioCuenta{Total: quota.Size(used), Stale: ov.Stale, NoRepos: ov.WithoutRepos, Percent: ov.Percent()}
	if ov.Limit != nil {
		c.HasLimit = true
		c.Total += " de " + quota.Size(*ov.Limit)
		switch {
		case used >= *ov.Limit:
			c.Kind, c.Aviso = "peligro", "Está en el tope: no entran cambios ni adjuntos nuevos. Se puede leer, descargar y borrar."
		case c.Percent >= 80:
			c.Kind, c.Aviso = "aviso", "Queda poco sitio. En el tope no entran cambios ni adjuntos nuevos."
		}
	}
	actor := authz.ActorOf(u)
	projects := map[uuid.UUID]store.Project{}
	slugs := map[uuid.UUID]string{}
	var orgSlugs []string
	for _, id := range ov.Orgs {
		if only != nil && !slices.Contains(only, id) {
			continue
		}
		org, err := s.q.GetOrg(ctx, id)
		if err != nil {
			return EspacioCuenta{}, nil, err
		}
		slugs[id] = org.Slug
		orgSlugs = append(orgSlugs, org.Slug)
	}
	var shown int64
	for _, p := range ov.Projects {
		if slugs[p.OrgID] == "" {
			continue
		}
		full, err := s.q.GetProjectByID(ctx, p.ID)
		if err != nil {
			return EspacioCuenta{}, nil, err
		}
		if !s.authz.Can(ctx, actor, authz.ProjectRead, authz.ProjectRes(full)) {
			continue
		}
		projects[p.ID] = full
		if ov.WithoutRepos {
			continue
		}
		f := EspacioFila{Name: p.OrgSlug + "/" + p.Slug, Href: "/" + p.OrgSlug + "/" + p.Slug, Detail: "Código e historial", Bytes: p.Bytes}
		if s.authz.Can(ctx, actor, authz.ProjectDelete, authz.ProjectRes(full)) {
			f.Action, f.ActionHref = "Borrar proyecto", f.Href+"/ajustes/avanzado#bor-t"
		}
		shown += f.Bytes
		c.Filas = append(c.Filas, f)
		if n := p.Uploads(); n > 0 {
			shown += n
			c.Filas = append(c.Filas, EspacioFila{Name: f.Name, Href: f.Href, Detail: "Subidas que todavía no entraron", Bytes: n})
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
		c.Filas = append(c.Filas, EspacioFila{Name: slugs[p.OrgID] + "/" + p.Slug + " " + rel.Tag, Href: href,
			Detail: plural(rel.Files, "archivo de la versión", "archivos de la versión"), Bytes: rel.Bytes, Action: "Ver versión", ActionHref: href})
	}
	for _, k := range ov.Packages {
		p, ok := projects[k.ProjectID]
		if !ok {
			continue
		}
		href := "/" + slugs[p.OrgID] + "/" + p.Slug + "/paquetes/" + k.Format + "/" + url.PathEscape(k.Name)
		shown += k.Bytes
		c.Filas = append(c.Filas, EspacioFila{Name: "@" + slugs[p.OrgID] + "/" + k.Name, Href: href,
			Detail: plural(k.Versions, "versión de paquete", "versiones de paquete"), Bytes: k.Bytes, Action: "Ver paquete", ActionHref: href})
	}
	for _, run := range ov.Runs {
		p, ok := projects[run.ProjectID]
		if !ok || run.Bytes == 0 {
			continue
		}
		href := "/" + slugs[p.OrgID] + "/" + p.Slug + "/tareas/ejecuciones"
		shown += run.Bytes
		c.Filas = append(c.Filas, EspacioFila{Name: slugs[p.OrgID] + "/" + p.Slug, Href: href,
			Detail: plural(run.Runs, "ejecución de tareas", "ejecuciones de tareas") + ": archivos, registros y salidas",
			Bytes:  run.Bytes, Action: "Ver ejecuciones", ActionHref: href})
	}
	if only == nil || !o.Person { // en el espacio de quien creó una organización ajena, lo suyo va en «El resto»
		var person *uuid.UUID
		if o.Person {
			person = &u.ID
		}
		filas, err := s.proposalRows(ctx, u, person, ov.Orgs, ov.Other.Exempt)
		if err != nil {
			return EspacioCuenta{}, nil, err
		}
		if ov.Other.Merged > 0 && ov.ExemptMax > 0 {
			c.Unidas = "Propuestas unidas: " + quota.Size(ov.Other.Merged) + " de archivos que entraron, " + quota.Size(ov.Other.Exempt) +
				" no cuentan. Dejan de contar hasta " + quota.Size(ov.ExemptMax) + " en total; lo que pase de ahí sigue contando."
		}
		for _, f := range filas {
			shown += f.Bytes
			c.Filas = append(c.Filas, f)
		}
		for _, f := range []EspacioFila{
			{Name: "Conversación y notas", Detail: "Comentarios, issues, notas de incidente y de versión", Bytes: ov.Other.Texts},
			{Name: "Fragmentos", Detail: "Tus fragmentos sueltos, sus versiones y sus comentarios", Bytes: ov.Other.Snippets},
			{Name: "Imágenes y archivos en issues", Detail: "Los que tú o tus agentes pegasteis o importasteis, en cualquier proyecto; se van al eliminar para siempre el texto", Bytes: ov.Other.Images},
			{Name: "Portadas y wiki", Detail: "Las imágenes de portada de los proyectos y las de sus wikis", Bytes: ov.Other.Covers},
			{Name: "Imágenes de aplicaciones", Detail: "Logos y capturas de las aplicaciones registradas", Bytes: ov.Other.Logos},
			{Name: "Fotos de perfil", Detail: "La tuya, las de tus agentes y las imágenes de tu diseño", Bytes: ov.Other.Photos},
			{Name: "Comprobaciones de CI y análisis", Detail: "Los estados reportados y su historial se liberan al borrar el proyecto; un informe de análisis, también al borrarlo", Bytes: ov.Other.Checks},
			{Name: "Copias de proyectos borrados", Detail: "Cuentan hasta que caducan; todavía no se pueden vaciar antes", Bytes: ov.Backups},
		} {
			if f.Bytes > 0 {
				shown += f.Bytes
				c.Filas = append(c.Filas, f)
			}
		}
	}
	sort.SliceStable(c.Filas, func(i, j int) bool { return c.Filas[i].Bytes > c.Filas[j].Bytes })
	if rest := used - shown; rest > 0 {
		c.Otros = quota.Size(rest)
	}
	return c, orgSlugs, nil
}

func (s *Server) spaceAccounts(ctx context.Context, u store.User) ([]EspacioCuenta, error) {
	mine := espacio.Person(u.ID)
	own, names, err := s.spaceAccount(ctx, u, mine, nil)
	if err != nil {
		return nil, err
	}
	own.ID, own.Title = "mio", "Tu espacio"
	if len(names) > 0 {
		own.Note = "Lo gastan juntos: " + strings.Join(names, ", ") + "."
	}
	out := []EspacioCuenta{own}

	orgs, err := s.q.ListOrgsForUser(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	var owners []espacio.Owner
	owned := map[espacio.Owner][]store.ListOrgsForUserRow{}
	for _, org := range orgs {
		if org.Role != string(authz.RoleOwner) {
			continue
		}
		o, err := s.space.OwnerOf(ctx, org.ID)
		if err != nil {
			return nil, err
		}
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
		c.ID, c.Title = o.ID.String(), "Espacio de "+strings.Join(labels, ", ")
		if o.Person {
			c.Note = "Sale del espacio de quien creó la organización."
		}
		out = append(out, c)
	}
	return out, nil
}

func (s *Server) spaceView(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	vm := EspacioVM{Page: s.pageFor(w, r, u, "Espacio", "ajustes", Crumb{Label: "Ajustes", Href: "/ajustes/perfil"}, Crumb{Label: "Espacio"})}
	var err error
	if vm.Cuentas, err = s.spaceAccounts(r.Context(), u); err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tu espacio", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	s.render(w, r, http.StatusOK, spacePage(vm))
}

// noRoom es el aviso completo cuando jig rechaza un cambio porque no cabe: cuánto ocupa el dueño, qué pesa y cómo salir. Vacío si
// el error es de otra cosa.
func (s *Server) noRoom(ctx context.Context, err error, org, viewer uuid.UUID) string {
	var je *jigd.Error
	if !errors.As(err, &je) || je.Code != "QuotaExceeded" {
		return ""
	}
	if why := s.space.Explain(ctx, org, viewer, 0); why != "" {
		return "No entró. " + why
	}
	return ""
}
