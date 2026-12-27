package terminal

// Organizaciones: lo que la API da y la web enseña en Ajustes. Cambiar miembros, papeles o reglas pide una persona en la web;
// lo único que se hace desde aquí es anular una invitación sin contestar.

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

func ordenesOrganizaciones() []orden {
	return []orden{
		{ruta: "organizaciones", opts: optPagina, valores: paginadas, hacer: (*peticion).organizaciones,
			ayuda: "Las organizaciones de las que eres miembro, con tu papel en cada una."},
		{ruta: "organizacion ver", args: "<organización>", n: 1, hacer: (*peticion).organizacionVer,
			ayuda: "Una organización: nombre, tu papel y, si la mantienes y eres una persona, su plan y lo que usa."},
		{ruta: "organizacion miembros", args: "<organización>", opts: "[--buscar T] [--papel reader|contributor|maintainer|owner] [--tipo person|agent] [--csv] " + optPagina,
			n: 1, valores: append([]string{"buscar", "papel", "tipo"}, paginadas...), marcas: []string{"csv"}, hacer: (*peticion).organizacionMiembros,
			ayuda: "Quién está en la organización, personas y agentes, con su papel. Con --buscar, --papel o --tipo, solo esos.\nCon --csv, la lista entera con los equipos de cada quien: jh organizacion miembros acme --csv > miembros.csv"},
		{ruta: "organizacion invitaciones", args: "<organización>", n: 1, hacer: (*peticion).organizacionInvitaciones,
			ayuda: "Las invitaciones por nombre que nadie ha contestado. Solo para dueños; con un token, permiso de invitar."},
		{ruta: "organizacion invitacion-anular", args: "<organización> <id>", n: 2, hacer: (*peticion).organizacionInvitacionAnular,
			ayuda: "Anula una invitación sin contestar. El id es el que da «organizacion invitaciones»."},
		{ruta: "organizacion externos", args: "<organización>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).organizacionExternos,
			ayuda: "Los colaboradores externos y a qué proyectos llegan. Solo para una persona dueña de la organización."},
		{ruta: "organizacion externo-quitar", args: "<organización> <cuenta>", opts: "[--proyecto P] [--confirmar]", n: 2, valores: []string{"proyecto"}, marcas: []string{"confirmar"}, hacer: (*peticion).organizacionExternoQuitar,
			ayuda: "Quita a un colaborador externo todo lo que tiene en la organización o, con --proyecto, ese acceso. Sin --confirmar solo dice\nqué quitaría. Pide marcar «quitar externos» al aprobar la terminal (jh entrar) o al crear el token, y ser dueño."},
		{ruta: "organizacion proyectos", args: "<organización>", opts: "[--buscar TEXTO] " + optPagina, n: 1, valores: append([]string{"buscar"}, paginadas...), hacer: (*peticion).organizacionProyectos,
			ayuda: "Los proyectos de una organización que puedes ver. --buscar mira nombre, descripción y temas; para filtrar por una propiedad, «propiedad buscar»."},
		{ruta: "organizacion reglas", args: "<organización>", n: 1, hacer: (*peticion).organizacionReglas,
			ayuda: "El mínimo que la organización pide a todos sus proyectos. Se cambia en la web."},
		{ruta: "organizacion privilegios", args: "<organización>", n: 1, hacer: (*peticion).organizacionPrivilegios,
			ayuda: "Lo que pueden los miembros que no son dueños: crear proyectos y equipos y hasta qué visibilidad abrir un proyecto. Se cambia en la web."},
		{ruta: "organizacion incumplimientos", args: "<organización>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).organizacionIncumplimientos,
			ayuda: "Lo que hoy no cumple las reglas de la organización y cómo se arregla. Solo para dueños. Nada se cambia solo."},
	}
}

// sinVerOrganizaciones: el token no lleva «org.read», así que no ver ninguna no dice que no estés en ninguna.
func sinVerOrganizaciones(u cuenta) bool {
	return len(u.Orgs) == 0 && u.Token != nil && !slices.Contains(u.Token.Permissions, "org.read")
}

func (p *peticion) sinOrgRead(base string) string {
	return p.tr("No se puede decir en qué organizaciones estás: esta sesión no lleva el permiso «org.read». Entra de nuevo («") +
		terminalid.Nombre + " entrar " + base + p.tr("») y, en la página que aprueba, marca «Ver tus organizaciones y quiénes son sus miembros».")
}

func (p *peticion) organizaciones() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	vacio := p.tr("No aparece ninguna organización: o no eres miembro de ninguna, o la tuya exige inicio de sesión único (SSO) y falta autorizar este token en la web, en /orgs/<identificador>/autorizaciones.")
	// Sin «org.read» la lista llega vacía seas de las que seas: no se dice que no estás en ninguna.
	if datos, err := p.api(http.MethodGet, "/api/v1/user", nil, nil); err == nil {
		var u cuenta
		if json.Unmarshal(datos, &u) == nil && sinVerOrganizaciones(u) {
			if s, err := p.sesionVigente(""); err == nil {
				vacio = p.sinOrgRead(s.Servidor)
			}
		}
	}
	return listaDeLoMio(p, "/api/v1/orgs", q, vacio, func(o struct {
		Slug string `json:"slug"`
		Name string `json:"name"`
		Role string `json:"role"`
	}) {
		p.di("%s", partes(linea(o.Slug), p.enClaroRol(o.Role), linea(o.Name)))
	})
}

// recursosDelPlan dice con palabras cada recurso de «usage»; uno que no esté aquí sale con su clave.
var recursosDelPlan = map[string]string{
	"members":         "miembros e invitaciones pendientes",
	"projects":        "proyectos",
	"agents":          "agentes",
	"tokens_per_user": "tokens vigentes por cuenta",
	"storage_mb":      "espacio en MB",
	"audit_days":      "días de auditoría guardados",
	"runs_month":      "ejecuciones de este mes",
}

func (p *peticion) organizacionVer() error {
	ruta, err := p.rutaOrg("")
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(o struct {
		Slug string `json:"slug"`
		Name string `json:"name"`
		Role string `json:"role"`
		Plan *struct {
			Name     string `json:"name"`
			Status   string `json:"status"`
			Enforced bool   `json:"enforced"`
		} `json:"plan"`
		Usage map[string]struct {
			Used  *int `json:"used"`
			Limit *int `json:"limit"`
			Over  bool `json:"over_quota"`
		} `json:"usage"`
		Discussions string `json:"discussions_project"`
	}) {
		p.di("%s", partes(linea(o.Slug), linea(o.Name), p.enClaroRol(o.Role)))
		if o.Plan != nil {
			topes := p.tr("sin topes aplicados")
			if o.Plan.Enforced {
				topes = p.tr("con topes")
			}
			p.di("Plan: %s (%s, %s)", p.tr(linea(o.Plan.Name)), p.enClaraF(o.Plan.Status), topes)
		}
		for _, k := range slices.Sorted(maps.Keys(o.Usage)) {
			u := o.Usage[k]
			usado, tope, sobra := p.tr("sin dato"), p.tr("sin límite"), ""
			if u.Used != nil {
				usado = n10(uint64(max(*u.Used, 0)))
			}
			if u.Limit != nil {
				palabra := "límite "
				if k == "audit_days" { // el tope es de consulta: lo guardado no se borra
					palabra = "se pueden consultar "
				}
				tope = p.tr(palabra) + n10(uint64(max(*u.Limit, 0)))
			}
			if u.Over {
				sobra = p.tr("pasado del límite")
			}
			nombre := p.tr(recursosDelPlan[k])
			if nombre == "" {
				nombre = linea(k)
			}
			p.di("  %s", partes(nombre+": "+usado, tope, sobra))
		}
		if o.Discussions != "" {
			p.di("Sus discusiones están en %s/%s.", linea(o.Slug), linea(o.Discussions))
		}
	})
}

func (p *peticion) organizacionMiembros() error {
	if p.marcas["csv"] {
		ruta, err := p.rutaOrg("/members-export")
		if err != nil {
			return err
		}
		q := url.Values{}
		p.filtroDeMiembros(q)
		datos, err := p.api(http.MethodGet, ruta, q, nil)
		if err != nil {
			return err
		}
		_, err = io.WriteString(p.out, limpiar(string(datos)))
		return err
	}
	ruta, err := p.rutaOrg("/members")
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	p.filtroDeMiembros(q)
	return lista(p, ruta, q, "No hay miembros que cumplan eso.", func(m struct {
		Handle string `json:"handle"`
		Name   string `json:"display_name"`
		Kind   string `json:"kind"`
		Role   string `json:"role"`
	}) {
		p.di("%s", partes("@"+linea(m.Handle), linea(m.Kind), p.enClaroRol(m.Role), linea(m.Name)))
	})
}

func (p *peticion) filtroDeMiembros(q url.Values) {
	for opcion, campo := range map[string]string{"buscar": "q", "papel": "role", "tipo": "kind"} {
		if v := p.valores[opcion]; v != "" {
			q.Set(campo, v)
		}
	}
}

func (p *peticion) organizacionInvitaciones() error {
	ruta, err := p.rutaOrg("/invitations")
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(rows []struct {
		ID      string    `json:"id"`
		Handle  string    `json:"handle"`
		Role    string    `json:"role"`
		Expires time.Time `json:"expires_at"`
	}) {
		if len(rows) == 0 {
			p.di("No hay invitaciones sin contestar.")
		}
		for _, i := range rows {
			p.di("%s", partes(linea(i.ID), "@"+linea(i.Handle), p.enClaroRol(i.Role), "vence "+i.Expires.Format("2006-01-02")))
		}
	})
}

func (p *peticion) organizacionInvitacionAnular() error {
	id := p.args[1]
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/?#%") {
		return uso("El id es el que da «organizacion invitaciones».")
	}
	ruta, err := p.rutaOrg("/invitations/" + url.PathEscape(id))
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Anulada.") })
}

func (p *peticion) organizacionExternos() error {
	ruta, err := p.rutaOrg("/outside-collaborators")
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta, q, "No hay colaboradores externos.", func(x struct {
		Handle      string `json:"handle"`
		Kind        string `json:"kind"`
		Responsible string `json:"responsible"`
		Disabled    bool   `json:"disabled"`
		Access      []struct {
			Project   string     `json:"project"`
			Role      string     `json:"role"`
			ExpiresAt *time.Time `json:"expires_at"`
		} `json:"access"`
	}) {
		responde, estado := "", ""
		if x.Responsible != "" {
			responde = "responde @" + linea(x.Responsible)
		}
		if x.Disabled {
			estado = "cuenta desactivada"
		}
		var accesos []string
		for _, a := range x.Access {
			t := linea(a.Project) + " (" + p.enClaroRol(a.Role)
			if a.ExpiresAt != nil {
				t += ", hasta " + fecha(*a.ExpiresAt)
			}
			accesos = append(accesos, t+")")
		}
		p.di("%s", partes("@"+linea(x.Handle), linea(x.Kind), responde, estado, strings.Join(accesos, ", ")))
	})
}

func (p *peticion) organizacionProyectos() error {
	ruta, err := p.rutaOrg("/projects")
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	vacio := p.tr("No ves ningún proyecto de esa organización.")
	if v := p.valores["buscar"]; v != "" {
		q.Set("q", v)
		vacio = p.tr("Ningún proyecto que veas coincide.")
	}
	return lista(p, ruta, q, vacio, func(x struct {
		Org         string `json:"org"`
		Slug        string `json:"slug"`
		Description string `json:"description"`
		Visibility  string `json:"visibility"`
		Role        string `json:"role"`
	}) {
		p.di("%s", partes(linea(x.Org)+"/"+linea(x.Slug), p.enClaroVisibilidad(x.Visibility), p.enClaroRol(x.Role), linea(x.Description)))
	})
}

type reglasOrgJSON struct {
	MaxVisibility string `json:"max_visibility"`
	RequireReview bool   `json:"require_review"`
	MaxTokenDays  *int   `json:"max_token_days"`
	StrongAuth    bool   `json:"require_strong_auth"`
	OwnDomain     bool   `json:"require_verified_domain"`
	MinApprovals  int    `json:"min_approvals"`
	Dismiss       bool   `json:"dismiss_on_push"`
	Resolved      bool   `json:"require_resolved"`
	SessionHours  int    `json:"session_max_hours"`
	MailOwnDomain bool   `json:"verified_domain_email_only"`
}

func horasDeSesion(h int) string {
	if h <= 0 {
		return "sin límite"
	}
	return n10(uint64(h)) + " horas"
}

func diasDeToken(d *int) string {
	if d == nil {
		return "sin tope"
	}
	return n10(uint64(max(*d, 0))) + " días"
}

func (p *peticion) organizacionReglas() error {
	ruta, err := p.rutaOrg("/rules")
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(x reglasOrgJSON) {
		p.di("Visibilidad máxima: %s", linea(x.MaxVisibility))
		p.di("Revisión exigida: %s", siNo(x.RequireReview))
		if x.MinApprovals > 0 {
			p.di("Vistos buenos para unir, en todos los proyectos: %d", x.MinApprovals)
		}
		p.di("El visto bueno cae con una versión nueva: %s", siNo(x.Dismiss))
		p.di("Conversaciones resueltas para unir: %s", siNo(x.Resolved))
		p.di("Vida máxima de un token: %s", p.enUnidad(diasDeToken(x.MaxTokenDays)))
		p.di("Segundo paso o passkey obligatorio: %s", siNo(x.StrongAuth))
		p.di("Miembros solo de sus dominios verificados: %s", siNo(x.OwnDomain))
		p.di("Duración máxima de la sesión web: %s", p.enUnidad(horasDeSesion(x.SessionHours)))
		p.di("Avisos por correo solo a sus dominios verificados: %s", siNo(x.MailOwnDomain))
	})
}

func (p *peticion) organizacionIncumplimientos() error {
	ruta, err := p.rutaOrg("/rules/violations")
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta, q, "Todo cumple las reglas de la organización.", func(v struct {
		Rule      string     `json:"rule"`
		Kind      string     `json:"kind"`
		Project   string     `json:"project"`
		Handle    string     `json:"handle"`
		Name      string     `json:"name"`
		ExpiresAt *time.Time `json:"expires_at"`
		Blocked   bool       `json:"blocked"`
		Count     int        `json:"count"`
		Fix       string     `json:"fix"`
	}) {
		quien, cuantos, fin, estado := "", "", "", ""
		if v.Handle != "" {
			quien = "@" + linea(v.Handle)
		}
		if v.Count > 0 {
			cuantos = n10(uint64(v.Count))
		}
		if v.ExpiresAt != nil {
			fin = "vence " + fecha(*v.ExpiresAt)
		}
		if v.Blocked {
			estado = "bloqueado"
		}
		p.di("%s", partes(linea(v.Rule), linea(v.Kind), linea(v.Project), quien, linea(v.Name), cuantos, fin, estado))
		if v.Fix != "" {
			p.di("  %s", linea(v.Fix))
		}
	})
}
