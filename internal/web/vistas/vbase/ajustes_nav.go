package vbase

import (
	"context"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
)

// Los ajustes se agrupan en secciones por lo que la persona quiere hacer. Cada página conserva su dirección y sus
// permisos: aquí solo se ordena la lista de las que ya se ven.

type ajGrupo struct {
	nombre                  idioma.Texto
	paginas, raras, peligro []string
}

// AjSeccion es una sección tal como la ve quien está mirando.
type AjSeccion struct {
	Nombre                  string
	Paginas, Raras, Peligro []ui.TabItem
	Activa, EnAvanzado      bool
}

// Href es la primera página de la sección.
func (s AjSeccion) Href() string {
	for _, l := range [][]ui.TabItem{s.Paginas, s.Raras, s.Peligro} {
		if len(l) > 0 {
			return l[0].Href
		}
	}
	return ""
}

func (s AjSeccion) total() int { return len(s.Paginas) + len(s.Raras) + len(s.Peligro) }

func (s AjSeccion) todas() []ui.TabItem {
	out := append([]ui.TabItem{}, s.Paginas...)
	out = append(out, s.Raras...)
	return append(out, s.Peligro...)
}

// ordenar reparte las páginas visibles en los grupos. Una página que ningún grupo nombra queda en «Avanzado» del último:
// ningún ajuste se pierde.
func ordenar(ctx context.Context, grupos []ajGrupo, visibles []ui.TabItem, activa string) []AjSeccion {
	porClave := make(map[string]ui.TabItem, len(visibles))
	for _, it := range visibles {
		porClave[it.Key] = it
	}
	usadas := map[string]bool{}
	toma := func(claves []string) (out []ui.TabItem, esta bool) {
		for _, k := range claves {
			it, ok := porClave[k]
			if !ok {
				continue
			}
			usadas[k] = true
			out = append(out, it)
			esta = esta || k == activa
		}
		return out, esta
	}
	var secciones []AjSeccion
	for _, g := range grupos {
		s := AjSeccion{Nombre: g.nombre.T(ctx)}
		var a, b, c bool
		s.Paginas, a = toma(g.paginas)
		s.Raras, b = toma(g.raras)
		s.Peligro, c = toma(g.peligro)
		s.Activa, s.EnAvanzado = a || b || c, b
		if s.total() > 0 {
			secciones = append(secciones, s)
		}
	}
	for _, it := range visibles {
		if usadas[it.Key] || len(secciones) == 0 {
			continue
		}
		u := &secciones[len(secciones)-1]
		u.Raras = append(u.Raras, it)
		if it.Key == activa {
			u.Activa, u.EnAvanzado = true, true
		}
	}
	return secciones
}

var gruposCuenta = []ajGrupo{
	{nombre: textos.AjustesSecPerfil, paginas: []string{"perfil"}, raras: []string{"patrocinio", "bloqueados"}},
	{nombre: textos.AjustesSecSeguridad, paginas: []string{"seguridad", "dos-pasos", "sesiones"}, raras: []string{"sso", "registro"}},
	{nombre: textos.AjustesSecAvisos, paginas: []string{"avisos", "telefono"}},
	{nombre: textos.AjustesSecAgentes, paginas: []string{"agentes", "conectar"}},
	{nombre: textos.AjustesSecAccesos, paginas: []string{"maquinas", "tokens", "aplicaciones"}, raras: []string{"accesos", "desarrollador"}},
	{nombre: textos.AjustesSecTrabajo, paginas: []string{"respuestas", "autoria", "espacio"}},
	{nombre: textos.AjustesSecCuenta, paginas: []string{"datos"}, peligro: []string{"nombre"}},
}

func paginasCuenta(ctx context.Context) []ui.TabItem {
	return []ui.TabItem{
		{Key: "perfil", Label: textos.CuentasEntrarPerfil.T(ctx), Href: "/ajustes/perfil"},
		{Key: "nombre", Label: textos.AjustesCambiarUsuario.T(ctx), Href: "/ajustes/nombre"},
		{Key: "seguridad", Label: textos.CuentasEntrarSeguridad.T(ctx), Href: "/ajustes/seguridad"},
		{Key: "dos-pasos", Label: textos.CuentasEntrarDosPasosMiga.T(ctx), Href: "/ajustes/dos-pasos"},
		{Key: "sesiones", Label: textos.CuentasEntrarSesiones.T(ctx), Href: "/ajustes/sesiones"},
		{Key: "registro", Label: textos.CuentasEntrarRegistro.T(ctx), Href: "/ajustes/registro"},
		{Key: "tokens", Label: "Tokens", Href: "/ajustes/tokens"},
		{Key: "accesos", Label: textos.CuentasEntrarTabMisAccesos.T(ctx), Href: "/ajustes/accesos"},
		{Key: "sso", Label: textos.CuentasEntrarTabSSOTokens.T(ctx), Href: "/ajustes/sso"},
		{Key: "espacio", Label: textos.CuentasEntrarTabEspacio.T(ctx), Href: "/ajustes/espacio"},
		{Key: "agentes", Label: textos.ComunAgentes.T(ctx), Href: "/ajustes/agentes"},
		{Key: "maquinas", Label: textos.CuentasEntrarTabMaquinas.T(ctx), Href: "/ajustes/maquinas"},
		{Key: "conectar", Label: textos.CuentasEntrarTabConectar.T(ctx), Href: "/ajustes/conectar"},
		{Key: "autoria", Label: textos.CuentasEntrarTabAutoria.T(ctx), Href: "/ajustes/autoria"},
		{Key: "aplicaciones", Label: textos.CuentasEntrarTabAplicaciones.T(ctx), Href: "/ajustes/aplicaciones"},
		{Key: "desarrollador", Label: textos.CuentasEntrarTabDesarrollador.T(ctx), Href: "/ajustes/desarrollador/aplicaciones"},
		{Key: "avisos", Label: textos.CuentasEntrarTabAvisos.T(ctx), Href: "/ajustes/avisos"},
		{Key: "telefono", Label: textos.CuentasEntrarTabTelefono.T(ctx), Href: "/ajustes/telefono"},
		{Key: "respuestas", Label: textos.CuentasEntrarTabRespuestas.T(ctx), Href: "/ajustes/respuestas"},
		{Key: "bloqueados", Label: textos.CuentasEntrarTabBloqueados.T(ctx), Href: "/ajustes/bloqueados"},
		{Key: "patrocinio", Label: textos.CuentasEntrarTabPatrocinio.T(ctx), Href: "/ajustes/patrocinio"},
		{Key: "datos", Label: textos.CuentasEntrarTabTusDatos.T(ctx), Href: "/ajustes/datos"},
	}
}

// SeccionesCuenta son las de la cuenta, con la de `activa` marcada.
func SeccionesCuenta(ctx context.Context, activa string) []AjSeccion {
	return ordenar(ctx, gruposCuenta, paginasCuenta(ctx), activa)
}

// ---- buscador ----

// ajEntrada es un ajuste que el buscador conoce: en qué página está, su ancla y con qué palabras se le busca.
type ajEntrada struct {
	pagina, ancla string
	titulo        idioma.Texto
	mas           string // sinónimos, en los dos idiomas
	soloDueno     bool   // la página no se lo enseña a quien no puede tocar el acceso
}

// AjHallazgo es un resultado del buscador. Sin texto salen todos los que quien mira puede abrir: de ahí los toma ⌘K.
type AjHallazgo struct {
	Titulo, Donde, Href string
	Pagina              string // la clave de la página donde está
	Mas                 string // sinónimos del ajuste
	Suelto              bool   // un ajuste dentro de la página, no la página entera
}

var sinTildes = strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n")

func llano(s string) string { return sinTildes.Replace(strings.ToLower(s)) }

func buscarAjustes(ctx context.Context, q string, secciones []AjSeccion, entradas []ajEntrada, dueno bool) []AjHallazgo {
	palabras := strings.Fields(llano(q))
	casa := func(partes ...string) bool {
		todo := llano(strings.Join(partes, " "))
		for _, p := range palabras {
			if !strings.Contains(todo, p) {
				return false
			}
		}
		return true
	}
	var out []AjHallazgo
	for _, s := range secciones {
		for _, p := range s.todas() {
			donde := s.Nombre + " · " + p.Label
			if casa(p.Label, s.Nombre) {
				out = append(out, AjHallazgo{Titulo: p.Label, Donde: s.Nombre, Href: p.Href, Pagina: p.Key})
			}
			for _, e := range entradas {
				if e.pagina != p.Key || (e.soloDueno && !dueno) || !casa(e.titulo.En(idioma.EN), e.titulo.En(idioma.ES), e.mas) {
					continue
				}
				href := p.Href
				if e.ancla != "" {
					href += "#" + e.ancla
				}
				out = append(out, AjHallazgo{Titulo: e.titulo.T(ctx), Donde: donde, Href: href, Pagina: p.Key, Mas: e.mas, Suelto: true})
			}
		}
	}
	return out
}

// BuscarEnCuenta busca entre los ajustes de la cuenta.
func BuscarEnCuenta(ctx context.Context, q string) []AjHallazgo {
	return buscarAjustes(ctx, q, SeccionesCuenta(ctx, ""), indiceCuenta, false)
}
