package terminal

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// La wiki: listar y buscar páginas, leerlas, escribirlas, borrarlas y restaurarlas. Editar, borrar y volver piden --version,
// la que se leyó: si la página ya va por otra, el servidor no cambia nada. Borrar es recuperable; eliminar para siempre no está.

func ordenesWiki() []orden {
	return []orden{
		{ruta: "pagina historia", args: "<org/proyecto> <página>", opts: optPagina, n: 2, valores: paginadas, hacer: (*peticion).paginaHistoria,
			ayuda: "Las versiones de una página, de la más nueva a la más vieja, con quién y por qué."},
		{ruta: "pagina comparar", args: "<org/proyecto> <página>", opts: "[--de N] [--a M]", n: 2, valores: []string{"de", "a"}, hacer: (*peticion).paginaComparar,
			ayuda: "El diff entre dos versiones. Sin --a, la vigente; sin --de, la anterior a --a: sin nada, lo que cambió la última."},
		{ruta: "pagina rotos", args: "<org/proyecto>", n: 1, hacer: (*peticion).paginasRotos,
			ayuda: "Los enlaces de la wiki que no llevan a ninguna parte: en qué página están y qué dicen."},
		{ruta: "pagina imagenes", args: "<org/proyecto>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).paginaImagenes,
			ayuda: "Las imágenes de la wiki, con la línea que enseña cada una en una página."},
		{ruta: "pagina imagen bajar", args: "<org/proyecto> <id>", opts: "--a ARCHIVO", n: 2, valores: []string{"a"}, hacer: (*peticion).paginaImagenBajar,
			ayuda: "Baja una imagen de la wiki para verla. El id es el que va en «-/imagen/…» («pagina imagenes» los lista). No pisa nada."},
		{ruta: "pagina imagen subir", args: "<org/proyecto> <archivo>", opts: "[--nombre N]", n: 2, valores: []string{"nombre"}, hacer: (*peticion).paginaImagenSubir,
			ayuda: "Sube una imagen a la wiki (JPG, PNG, WebP o GIF de hasta 4 MB) y dice qué escribir en la página."},
		{ruta: "pagina cambios", args: "<org/proyecto>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).paginaCambios,
			ayuda: "Los últimos guardados de toda la wiki, con quién y por qué. Para ver uno: «pagina comparar --a N»."},
		{ruta: "pagina enlazan", args: "<org/proyecto> <página>", n: 2, hacer: (*peticion).paginaEnlazan,
			ayuda: "Qué páginas de la wiki enlazan a esta: míralo antes de renombrarla o borrarla."},
		{ruta: "pagina actualizar-enlaces", args: "<org/proyecto> <página>", n: 2, hacer: (*peticion).paginaActualizarEnlaces,
			ayuda: "Tras renombrar una página: cambia en las demás los enlaces que aún usan su nombre anterior."},
		{ruta: "pagina fijar", args: "<org/proyecto> <página>", n: 2, hacer: (*peticion).paginaFijar,
			ayuda: "Fija una página al principio del índice (caben 10). Lo decide quien mantiene el proyecto."},
		{ruta: "pagina soltar", args: "<org/proyecto> <página>", n: 2, hacer: (*peticion).paginaSoltar,
			ayuda: "Suelta una página fijada: vuelve a su sitio en el índice."},
		{ruta: "pagina importar", args: "<org/proyecto> <carpeta|zip>", n: 2, hacer: (*peticion).paginaImportar,
			ayuda: "Trae a la wiki las páginas .md y sus imágenes de una carpeta o un zip (vale la wiki de GitHub clonada). Lo que ya existe no se toca."},
		{ruta: "pagina descargar", args: "<org/proyecto>", opts: "[--a ARCHIVO.zip]", n: 1, valores: []string{"a"}, hacer: (*peticion).paginaDescargar,
			ayuda: "Baja la wiki entera en un zip: páginas e imágenes."},
		{ruta: "pagina volver", args: "<org/proyecto> <página>", opts: "--a-revision N --version V", n: 2, valores: []string{"a-revision", "version"}, hacer: (*peticion).paginaVolver,
			ayuda: "Vuelve al texto de una versión anterior creando una versión nueva. --version es la vigente que leíste."},
		{ruta: "pagina borrar", args: "<org/proyecto> <página>", opts: "--version V", n: 2, valores: []string{"version"}, hacer: (*peticion).paginaBorrar,
			ayuda: "Borra una página. Se restaura con «pagina restaurar». --version es la que leíste con «pagina ver»."},
		{ruta: "pagina borradas", args: "<org/proyecto>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).paginasBorradas,
			ayuda: "Las páginas borradas que puedes restaurar: las que borró tu cuenta y, si mantienes el proyecto, todas."},
		{ruta: "pagina restaurar", args: "<org/proyecto> <id>", n: 2, hacer: (*peticion).paginaRestaurar,
			ayuda: "Restaura una página borrada, con su historia. El id lo enseña «pagina borradas»."},
	}
}

type paginaWiki struct {
	ID      string `json:"id"`
	Slug    string `json:"slug"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	Snippet string `json:"snippet"`
	Rev     int    `json:"rev"`
	By      string `json:"by"`
	URL     string `json:"url"`
	Pinned  bool   `json:"pinned"`
	// Headings es el índice de títulos de la página, si es larga.
	Headings []struct {
		ID   string `json:"id"`
		Text string `json:"text"`
		Sub  bool   `json:"sub"`
	} `json:"headings"`
}

func (p *peticion) wikiRuta() (string, error) {
	base, err := p.proyecto(0)
	return base + "/wiki", err
}

// paginaRuta es la de la página del segundo argumento (su dirección).
func (p *peticion) paginaRuta() (string, error) {
	base, err := p.wikiRuta()
	if err != nil {
		return "", err
	}
	if slices.Contains([]string{"", ".", ".."}, p.args[1]) {
		return "", uso("Esa página no vale.")
	}
	return base + "/pages/" + url.PathEscape(p.args[1]), nil
}

func (p *peticion) paginas() error {
	base, err := p.wikiRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	ruta, vacio := base+"/pages", p.tr("La wiki no tiene páginas.")
	if v := p.valores["carpeta"]; v != "" {
		q.Set("folder", v)
		vacio = p.tr("No hay páginas en esa carpeta.")
	}
	if v := p.valores["buscar"]; v != "" {
		ruta, vacio = base+"/search", p.tr("Ninguna página coincide.")
		q.Set("q", v)
	}
	return lista(p, ruta, q, vacio, func(w paginaWiki) {
		fijada := ""
		if w.Pinned {
			fijada = "fijada"
		}
		p.di("%s", partes(linea(w.Slug), linea(w.Title), arroba(w.By), fijada))
		p.cuerpo(w.Snippet)
	})
}

// buscarWiki es «buscar-wiki»: las wikis de todos tus proyectos a la vez.
func (p *peticion) buscarWiki() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	q.Set("q", p.args[0])
	if v := p.valores["organizacion"]; v != "" {
		q.Set("org", v)
	}
	type hallada struct {
		paginaWiki
		Org     string `json:"org"`
		Project string `json:"project"`
	}
	return lista(p, "/api/v1/search/wiki", q, "Ninguna página coincide en tus proyectos.", func(w hallada) {
		p.di("%s", partes(linea(w.Org)+"/"+linea(w.Project), linea(w.Slug), linea(w.Title)))
		p.cuerpo(w.Snippet)
	})
}

func (p *peticion) paginaVer() error {
	ruta, err := p.paginaRuta()
	if err != nil {
		return err
	}
	if v, ok := p.valores["revision"]; ok {
		n, err := numero(v, "--revision")
		if err != nil {
			return err
		}
		ruta += "/versions/" + n10(n)
	}
	var q url.Values
	if v := p.valores["apartado"]; v != "" {
		if _, ok := p.valores["revision"]; ok {
			return uso("--apartado es de la versión vigente: va sin --revision.")
		}
		q = url.Values{"section": {v}}
	}
	destino, guardar := p.valores["a"]
	if guardar && destino == "" {
		return uso("Falta el archivo de --a.")
	}
	datos, err := p.api(http.MethodGet, ruta, q, nil)
	if err != nil {
		return err
	}
	// Se guarda antes de enseñar nada: si no se puede, la orden falla (también con --json).
	if guardar {
		var w paginaWiki
		if json.Unmarshal(datos, &w) != nil {
			return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
		}
		if err := escribirPagina(destino, w.Body); err != nil {
			return err
		}
	}
	return pintarRespuesta(p, datos, func(w paginaWiki) {
		p.di("%s", partes(linea(w.Title), "versión "+strconv.Itoa(w.Rev), arroba(w.By)))
		if w.URL != "" {
			p.di("%s", linea(w.URL))
		}
		if len(w.Headings) > 0 {
			p.di("En esta página:")
			for _, h := range w.Headings {
				sangria := ""
				if h.Sub {
					sangria = "  "
				}
				p.di("  %s%s", sangria, partes(linea(h.Text), "#"+linea(h.ID)))
			}
		}
		if !guardar {
			p.cuerpo(w.Body)
			return
		}
		p.di("Texto guardado en %s.", linea(destino))
	})
}

// escribirPagina deja el texto tal cual, para editarlo y devolverlo, en un archivo nuevo: no pisa nada.
func escribirPagina(destino, texto string) error {
	f, err := os.OpenFile(destino, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err == nil {
		_, err = f.WriteString(texto)
		if cerrar := f.Close(); err == nil {
			err = cerrar
		}
		if err != nil {
			_ = os.Remove(destino) // lo creó esta orden: a medias estorbaría al repetirla
		}
	}
	if err == nil {
		return nil
	}
	motivo := linea(err.Error())
	switch {
	case errors.Is(err, fs.ErrExist):
		motivo = "ya existe y no se pisa"
	case errors.Is(err, fs.ErrNotExist):
		motivo = "no existe la carpeta"
	case errors.Is(err, fs.ErrPermission):
		motivo = "no hay permiso para escribir ahí"
	}
	return fallo(salidaOtro, "No se guardó en "+linea(destino)+": "+motivo+".")
}

func (p *peticion) paginaCrear() error {
	base, err := p.wikiRuta()
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", true)
	if err != nil {
		return err
	}
	if p.valores["titulo"] == "" {
		return uso("Falta --titulo.")
	}
	in := map[string]any{"title": p.valores["titulo"], "body": texto, "note": p.valores["nota"]}
	return hecho(p, http.MethodPost, base+"/pages", nil, in, func(w paginaWiki) {
		p.di("Página creada: %s", linea(w.URL))
		p.paraDeshacer("pagina borrar", p.args[0], w.Slug, "--version", strconv.Itoa(w.Rev))
	})
}

func (p *peticion) paginaEditar() error {
	ruta, err := p.paginaRuta()
	if err != nil {
		return err
	}
	v, err := numero(p.valores["version"], "--version")
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", false)
	if err != nil {
		return err
	}
	anadir, err := p.texto("anadir", false)
	if err != nil {
		return err
	}
	titulo := p.valores["titulo"]
	trozo, err := p.paginaTrozo()
	if err != nil {
		return err
	}
	apartado := p.valores["apartado"]
	switch {
	case apartado != "" && (texto == "" || anadir != "" || trozo != nil):
		return uso("Con --apartado, el texto nuevo del apartado va en --texto o --texto-de, sin --anadir ni --buscar.")
	case trozo != nil && (texto != "" || anadir != ""):
		return uso("--buscar y --por cambian un trozo: van sin --texto ni --anadir.")
	case texto != "" && anadir != "":
		return uso("Usa --texto (la página entera) o --anadir (solo lo del final), no los dos.")
	case texto == "" && anadir == "" && titulo == "" && trozo == nil:
		return uso("Di qué cambiar: --titulo, --texto, --texto-de, --anadir, --anadir-de o --buscar con --por.")
	}
	actual, err := p.paginaActual(ruta)
	if err != nil {
		return err
	}
	in := map[string]any{"base_rev": v, "page_id": actual.ID, "note": p.valores["nota"]}
	if texto != "" {
		in["body"] = texto
	}
	if anadir != "" {
		in["append"] = anadir
	}
	if trozo != nil {
		in["edits"] = []any{trozo}
	}
	if apartado != "" {
		in["section"] = apartado
	}
	if titulo != "" {
		in["title"] = titulo
	}
	return p.conflictoPagina(hecho(p, http.MethodPatch, ruta, nil, in, func(w paginaWiki) {
		p.di("Guardada, versión %d: %s", w.Rev, linea(w.URL))
		if w.Slug != "" && w.Slug != p.args[1] {
			p.di("Su dirección es ahora %s (la anterior sigue llevando a ella). Las páginas que la enlazan siguen con el nombre viejo:", linea(w.Slug))
			p.di("  pagina actualizar-enlaces %s %s", linea(p.args[0]), linea(w.Slug))
		}
	}))
}

// conflictoPagina añade a un choque de versiones de una página cómo ver qué cambió y seguir.
func (p *peticion) conflictoPagina(err error) error {
	f, ok := err.(*falla)
	if ok && f.estado == http.StatusConflict && strings.Contains(string(f.json), `"version_changed"`) {
		f.msg += p.tr("\nQué cambió: pagina comparar ") + linea(p.args[0]) + " " + linea(p.args[1]) + " --de " + linea(p.valores["version"]) +
			p.tr(". Después léela («pagina ver») y repite con la --version de ahora.")
	}
	return err
}

// paginaTrozo es el cambio de --buscar y --por; nil si no se pidió ninguno.
func (p *peticion) paginaTrozo() (map[string]any, error) {
	buscar, hayBuscar := p.valores["buscar"]
	por, hayPor := p.valores["por"]
	if !hayBuscar && !hayPor {
		if p.marcas["todas"] {
			return nil, uso("--todas va con --buscar y --por.")
		}
		return nil, nil
	}
	if !hayBuscar || !hayPor || buscar == "" {
		return nil, uso(`Falta --buscar (el texto que hay) o --por (el que queda; "" lo quita).`)
	}
	s, err := p.sesionVigente("")
	if err != nil {
		return nil, err
	}
	for _, secreto := range []string{s.Token, s.Refresco} {
		if len(secreto) >= 8 && strings.Contains(por, secreto) {
			return nil, uso("--por lleva el token de tu sesión: no se envía.")
		}
	}
	cambio := map[string]any{"old": buscar, "new": por}
	if p.marcas["todas"] {
		cambio["all"] = true
	}
	return cambio, nil
}

// paginaActual lee la página antes de escribir en ella: el servidor pide además cuál es, por si cambió de dirección.
func (p *peticion) paginaActual(ruta string) (paginaWiki, error) {
	var actual paginaWiki
	datos, err := p.api(http.MethodGet, ruta, nil, nil)
	if err != nil {
		return actual, err
	}
	if json.Unmarshal(datos, &actual) != nil || actual.ID == "" {
		return actual, fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	return actual, nil
}

func (p *peticion) paginaHistoria() error {
	ruta, err := p.paginaRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	type version struct {
		Rev  int       `json:"rev"`
		Note string    `json:"note"`
		By   string    `json:"by"`
		At   time.Time `json:"at"`
		Kept bool      `json:"kept"`
	}
	return lista(p, ruta+"/history", q, "Sin versiones.", func(v version) {
		perdido := ""
		if !v.Kept {
			perdido = p.tr("(texto no conservado)")
		}
		p.di("%s", partes("versión "+strconv.Itoa(v.Rev), fecha(v.At), arroba(v.By), p.notaDeWiki(v.Note), perdido))
	})
}

func (p *peticion) paginaVolver() error {
	ruta, err := p.paginaRuta()
	if err != nil {
		return err
	}
	rev, err := numero(p.valores["a-revision"], "--a-revision")
	if err != nil {
		return err
	}
	v, err := numero(p.valores["version"], "--version")
	if err != nil {
		return err
	}
	actual, err := p.paginaActual(ruta)
	if err != nil {
		return err
	}
	in := map[string]any{"rev": rev, "base_rev": v, "page_id": actual.ID}
	return p.conflictoPagina(hecho(p, http.MethodPost, ruta+"/restore", nil, in, func(w paginaWiki) { p.di("Guardada, versión %d: %s", w.Rev, linea(w.URL)) }))
}

func (p *peticion) paginaBorrar() error {
	ruta, err := p.paginaRuta()
	if err != nil {
		return err
	}
	v, err := numero(p.valores["version"], "--version")
	if err != nil {
		return err
	}
	actual, err := p.paginaActual(ruta)
	if err != nil {
		return err
	}
	q := url.Values{"page_id": {actual.ID}, "base_rev": {n10(v)}}
	return p.conflictoPagina(hecho(p, http.MethodDelete, ruta, q, nil, func(struct{}) {
		p.di("Borrada. Para restaurarla: pagina restaurar %s %s", linea(p.args[0]), linea(actual.ID))
	}))
}

func (p *peticion) paginasBorradas() error {
	base, err := p.wikiRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	type borrada struct {
		ID        string    `json:"id"`
		Slug      string    `json:"slug"`
		Title     string    `json:"title"`
		DeletedAt time.Time `json:"deleted_at"`
		DeletedBy string    `json:"deleted_by"`
	}
	return lista(p, base+"/deleted", q, "No hay páginas borradas que puedas restaurar.", func(b borrada) {
		p.di("%s", partes(linea(b.ID), linea(b.Slug), linea(b.Title), arroba(b.DeletedBy), fecha(b.DeletedAt)))
	})
}

func (p *peticion) paginaRestaurar() error {
	base, err := p.wikiRuta()
	if err != nil {
		return err
	}
	id, err := p.idArg(1)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, base+"/deleted/"+id+"/restore", nil, nil, func(w paginaWiki) { p.di("Restaurada: %s", linea(w.URL)) })
}
