package terminal

// `jh org importar`: monta en esta instalación lo que otra exportó («org exportar» y «org exportar-proyectos»), para mudarse
// entre la nube y una instalación propia en los dos sentidos. Todo pasa por /api/v1 con los permisos de quien lo corre; sin
// --si solo dice qué haría. Lo que no se rehace (miembros, accesos, webhooks, propuestas ya unidas o cerradas) se lista al final.

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"jighub/internal/enclaro"
)

const (
	// mudanzaTope es lo más que jh saca de un zip al disco.
	mudanzaTope = 3 << 30
	// mudanzaEsperaMax es lo más que se espera, en segundos, cuando el servidor pide ir más despacio.
	mudanzaEsperaMax = 120
	mudanzaPlazo     = 30 * time.Minute // por archivo de issues
)

var ordenOrgImportar = orden{ruta: "org importar", args: "<carpeta> <organización>", opts: "[--si] [--completar] [--sin-codigo] [--cuentas ARCHIVO]", n: 2,
	valores: []string{"cuentas"}, marcas: []string{"si", "completar", "sin-codigo"}, hacer: (*peticion).orgImportar,
	ayuda: "Monta en una organización de esta instalación lo que bajaste de otra con «org exportar» y «org exportar-proyectos» en la misma carpeta.\n" +
		"Sin --si solo dice qué haría. Los proyectos nacen privados; los que ya existen no se tocan sin --completar (que además sigue lo que quedó\n" +
		"a medias). El código pide jig y git (--sin-codigo lo salta); trae la historia si el zip la lleva (casilla de la web) y, si no, la última versión.\n" +
		"De los ajustes de cada proyecto monta la revisión, los troncos y las referencias, sin aflojar nada; el resto lo lista.\n" +
		"Las versiones de principal se montan si el zip lleva la historia: sin webhooks ni avisos, sin pisar ninguna y sin programar nada.\n" +
		"Con la historia van también los marcadores, las propuestas (abiertas, unidas y cerradas, cada una como quedó) y lo hablado de cada cambio:\n" +
		"el autor queda como texto («zip:…»), sus reseñas como comentarios\n" +
		"y ningún visto bueno viaja, ni el tuyo cuenta como el de otra persona. Traer propuestas pide mantener el proyecto. Lo que no se monta se nombra.\n" +
		"El reparto de revisiones de cada equipo se pone donde no haya ninguno.\n" +
		"--cuentas es un archivo de líneas origen=destino para meter a la gente en sus equipos y asignarle sus issues (sin avisos). Usa org.profile,\n" +
		"org.properties, org.defaults, " +
		"org.teams, org.announce, crear y ajustar proyectos, entrar cambios e importar issues."}

type mudanzaProyecto struct {
	Slug                string            `json:"nombre_corto"`
	Nombre              string            `json:"nombre"`
	Descripcion         string            `json:"descripcion"`
	Visibilidad         string            `json:"visibilidad"`
	Temas               []string          `json:"temas"`
	Web                 string            `json:"web"`
	Archivado           *string           `json:"archivado"`
	IssuesApagados      bool              `json:"issues_apagados"`
	WikiApagada         bool              `json:"wiki_apagada"`
	DiscusionesApagadas bool              `json:"discusiones_apagadas"`
	Propiedades         map[string]string `json:"propiedades"`

	WikiSoloLectura        bool `json:"wiki_solo_lectura"`
	DiscusionesSoloLectura bool `json:"discusiones_solo_lectura"`
}

// mudanzaDatos es lo que se usa del JSON de «org exportar». Las demás secciones solo se cuentan.
type mudanzaDatos struct {
	Direccion    string `json:"direccion"`
	Organizacion []struct {
		Slug         string `json:"nombre_corto"`
		Nombre       string `json:"nombre"`
		Descripcion  string `json:"descripcion"`
		Web          string `json:"web"`
		Presentacion string `json:"presentacion"`
	} `json:"organizacion"`
	Equipos []struct {
		Slug        string  `json:"nombre_corto"`
		Nombre      string  `json:"nombre"`
		Descripcion string  `json:"descripcion"`
		DentroDe    *string `json:"dentro_de"`
		Miembros    []struct {
			Usuario string `json:"usuario"`
		} `json:"miembros"`
		Reparto *mudanzaReparto `json:"reparto_de_revisiones"`
	} `json:"equipos"`
	Proyectos       []mudanzaProyecto `json:"proyectos"`
	ProyectosNuevos []struct {
		Etiquetas           []map[string]any `json:"etiquetas"`
		IssuesApagados      bool             `json:"issues_apagados"`
		WikiApagada         bool             `json:"wiki_apagada"`
		DiscusionesApagadas bool             `json:"discusiones_apagadas"`
	} `json:"proyectos_nuevos"`
	Propiedades []struct {
		Nombre      string   `json:"nombre"`
		Clase       string   `json:"clase"`
		Valores     []string `json:"valores"`
		Obligatoria bool     `json:"obligatoria"`
		PorOmision  string   `json:"por_omision"`
	} `json:"propiedades"`
	Referencias []struct {
		Prefijo   string `json:"prefijo"`
		Direccion string `json:"direccion"`
	} `json:"referencias_automaticas"`
	Enlaces []struct {
		Rotulo    string `json:"rotulo"`
		Direccion string `json:"direccion"`
	} `json:"enlaces"`
	ParaMiembros []struct {
		Texto string `json:"texto"`
	} `json:"presentacion_para_miembros"`
	Anuncio []struct {
		Texto string     `json:"texto"`
		Hasta *time.Time `json:"hasta"`
	} `json:"anuncio"`
	Discusiones []struct {
		Proyecto string `json:"en_el_proyecto"`
	} `json:"discusiones_de_la_organizacion"`
}

// mudanzaHechas son las secciones que se montan solas; las demás con filas se dicen para hacerlas a mano.
var mudanzaHechas = []string{"organizacion", "equipos", "proyectos", "proyectos_nuevos", "propiedades", "referencias_automaticas",
	"enlaces", "presentacion_para_miembros", "anuncio", "discusiones_de_la_organizacion"}

type mudanzaInforme struct {
	Aplicado bool     `json:"applied"`
	Plan     []string `json:"plan"`
	Hecho    []string `json:"done"`
	Fallos   []string `json:"failed"`
	AMano    []string `json:"by_hand"`
}

type mudanza struct {
	p       *peticion
	destino string
	base    string // /api/v1/orgs/<destino>
	cuentas map[string]string
	datos   mudanzaDatos
	informe mudanzaInforme

	numerosVistos map[string]mudanzaNumeros // los @N de cada proyecto, calculados una vez
}

func (m *mudanza) apunta(lista *[]string, formato string, a ...any) {
	texto := linea(fmt.Sprintf(formato, a...))
	*lista = append(*lista, texto)
	if !m.p.json() {
		m.p.di("%s", texto)
	}
}

func (m *mudanza) planear(formato string, a ...any) { m.apunta(&m.informe.Plan, formato, a...) }
func (m *mudanza) listo(formato string, a ...any)   { m.apunta(&m.informe.Hecho, formato, a...) }

func (m *mudanza) fallo(que string, err error) {
	m.apunta(&m.informe.Fallos, m.p.tr("No salió %s: %s"), que, err.Error())
}

func (m *mudanza) aMano(formato string, a ...any) {
	m.informe.AMano = append(m.informe.AMano, linea(fmt.Sprintf(formato, a...)))
}

// pedir es p.api que espera cuando el servidor pide ir más despacio.
func (m *mudanza) pedir(metodo, ruta string, cuerpo any) ([]byte, error) {
	return m.pedirCon(metodo, ruta, nil, cuerpo)
}

// pedirCon es pedir con parámetros en la dirección.
func (m *mudanza) pedirCon(metodo, ruta string, q url.Values, cuerpo any) ([]byte, error) {
	for intento := 0; ; intento++ {
		datos, err := m.p.api(metodo, ruta, q, cuerpo)
		var f *falla
		if errors.As(err, &f) && f.estado == http.StatusTooManyRequests && intento < 5 && f.espera <= mudanzaEsperaMax {
			if err := m.p.e.Dormir(m.p.ctx, time.Duration(max(f.espera, 5))*time.Second); err != nil {
				return nil, err
			}
			continue
		}
		return datos, err
	}
}

// paso hace una escritura y la apunta. Un 409 es que ya estaba.
func (m *mudanza) paso(que, metodo, ruta string, cuerpo any) bool {
	datos, err := m.pedir(metodo, ruta, cuerpo)
	var f *falla
	switch {
	case err == nil && quedaPedido(datos):
		m.aMano(m.p.tr("%s: queda pedido, porque da accesos; acéptalo en la ficha del equipo."), que)
	case err == nil:
		m.listo("%s", que)
	case errors.As(err, &f) && f.estado == http.StatusConflict:
		m.listo(m.p.tr("%s: ya estaba"), que)
	default:
		m.fallo(que, err)
		return false
	}
	return true
}

// quedaPedido dice si el servidor apuntó una petición en vez de hacerlo (un agente al sumar a un equipo).
func quedaPedido(datos []byte) bool {
	var r struct {
		Status string `json:"status"`
	}
	return json.Unmarshal(datos, &r) == nil && r.Status == "pending"
}

// mudanzaTramo dice si v sirve como un tramo de una ruta o de un nombre de archivo.
func mudanzaTramo(v string) bool {
	return v != "" && v != "." && v != ".." && !strings.ContainsAny(v, `/\?#%`)
}

// mudanzaArchivo es el JSON de la organización de la carpeta: si hay varios, el de nombre más nuevo.
func mudanzaArchivo(dir string) (string, error) {
	entradas, err := os.ReadDir(dir)
	if err != nil {
		return "", uso("«" + linea(dir) + "» tiene que ser una carpeta con lo que bajaste.")
	}
	elegido := ""
	for _, e := range entradas { // vienen en orden
		if n := e.Name(); strings.HasPrefix(n, "organizacion-") && strings.HasSuffix(n, ".json") {
			elegido = n
		}
	}
	if elegido == "" {
		return "", uso("En «" + linea(dir) + "» no hay ningún organizacion-….json: bájalo con «jh org exportar».")
	}
	return filepath.Join(dir, elegido), nil
}

// mudanzaZipDe es el zip de ese proyecto en la carpeta; vacío si no está.
func mudanzaZipDe(dir, origen, slug string) string {
	for _, n := range []string{"proyecto-" + origen + "-" + slug + ".zip", slug + ".zip"} {
		ruta := filepath.Join(dir, n)
		if st, err := os.Stat(ruta); err == nil && st.Mode().IsRegular() {
			return ruta
		}
	}
	return ""
}

func mudanzaCuentas(texto string) (map[string]string, error) {
	out := map[string]string{}
	for l := range strings.Lines(texto) {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		de, a, ok := strings.Cut(l, "=")
		de, a = strings.TrimSpace(de), strings.TrimSpace(a)
		if !ok || de == "" || !mudanzaTramo(a) {
			return nil, uso("--cuentas lleva una línea origen=destino por persona.")
		}
		out[de] = a
	}
	return out, nil
}

// mudanzaContenido es lo que trae el zip de un proyecto.
type mudanzaContenido struct {
	historia, codigo         bool
	issues, paginas          int
	propuestas, conversacion int
	versiones                int
	tableros                 bool // de una exportación anterior: se ignoran
}

// mudanzaSinTableros son las secciones del JSON de una exportación anterior con tableros de planificación.
var mudanzaSinTableros = []string{"tableros", "tarjetas_de_tableros"}

func mudanzaMirar(z *zip.Reader) mudanzaContenido {
	var c mudanzaContenido
	for _, f := range z.File {
		switch {
		case f.Name == "historia.bundle":
			c.historia, c.codigo = true, true
		case strings.HasPrefix(f.Name, "codigo/"):
			c.codigo = true
		case strings.HasPrefix(f.Name, "tableros/"):
			c.tableros = true
		}
	}
	var indice struct {
		Issues *struct {
			Issues int `json:"issues"`
		} `json:"issues"`
		Propuestas  []json.RawMessage `json:"propuestas"`
		Discusiones []json.RawMessage `json:"discusiones"`
		Versiones   []json.RawMessage `json:"versiones"`
		Wiki        []json.RawMessage `json:"wiki"`
	}
	if datos, err := mudanzaLeer(z, "indice.json", 64<<20); err == nil && json.Unmarshal(datos, &indice) == nil {
		if indice.Issues != nil {
			c.issues = indice.Issues.Issues
		}
		c.propuestas, c.conversacion, c.versiones, c.paginas = len(indice.Propuestas), len(indice.Discusiones), len(indice.Versiones), len(indice.Wiki)
	}
	return c
}

// mudanzaLeer lee una entrada del zip; nil sin error si no está.
func mudanzaLeer(z *zip.Reader, nombre string, tope int64) ([]byte, error) {
	for _, f := range z.File {
		if f.Name != nombre {
			continue
		}
		in, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer in.Close()
		datos, err := io.ReadAll(io.LimitReader(in, tope+1))
		if err == nil && int64(len(datos)) > tope {
			err = fmt.Errorf("«%s» pesa demasiado: el tope es %d MiB", nombre, tope>>20)
		}
		return datos, err
	}
	return nil, nil
}

func mudanzaExtraer(f *zip.File, destino string, modo fs.FileMode) error {
	in, err := f.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(destino, os.O_WRONLY|os.O_CREATE|os.O_EXCL, modo)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(in, mudanzaTope+1))
	if errCierra := out.Close(); err == nil {
		err = errCierra
	}
	if err == nil && n > mudanzaTope {
		err = fmt.Errorf("el archivo pesa demasiado: el tope es %d GiB", mudanzaTope>>30)
	}
	return err
}

// mudanzaRutaSegura: dentro de la carpeta y sin tocar ninguna «.git», que git obedecería.
func mudanzaRutaSegura(rel string) bool {
	if !filepath.IsLocal(filepath.FromSlash(rel)) || strings.ContainsRune(rel, '\\') {
		return false
	}
	for parte := range strings.SplitSeq(rel, "/") {
		limpia := strings.Map(func(r rune) rune {
			if unicode.Is(unicode.Cf, r) {
				return -1
			}
			return r
		}, parte)
		limpia = strings.TrimRight(limpia, ". ")
		if strings.EqualFold(limpia, ".git") || strings.EqualFold(limpia, "git~1") {
			return false
		}
	}
	return true
}

// mudanzaArbol escribe en dir lo que el zip trae bajo prefijo y dice cuántos archivos quedaron fuera.
func mudanzaArbol(z *zip.Reader, prefijo, dir string) (escritos, fuera int, err error) {
	var total uint64
	for _, f := range z.File {
		rel, ok := strings.CutPrefix(f.Name, prefijo)
		if !ok || rel == "" || strings.HasSuffix(rel, "/") {
			continue
		}
		if !mudanzaRutaSegura(rel) {
			fuera++
			continue
		}
		if f.UncompressedSize64 > mudanzaTope-total {
			return escritos, fuera, fmt.Errorf("el código pesa demasiado: el tope es %d GiB", mudanzaTope>>30)
		}
		total += f.UncompressedSize64
		destino := filepath.Join(dir, filepath.FromSlash(rel))
		modo := fs.FileMode(0o644)
		if f.Mode()&0o111 != 0 {
			modo = 0o755
		}
		if err := os.MkdirAll(filepath.Dir(destino), 0o755); err != nil {
			fuera++
			continue
		}
		if err := mudanzaExtraer(f, destino, modo); errors.Is(err, fs.ErrExist) {
			fuera++ // dos nombres que en este disco son el mismo
			continue
		} else if err != nil {
			return escritos, fuera, err
		}
		escritos++
	}
	return escritos, fuera, nil
}

// mudanzaRepo deja en tmp un repositorio de git con el código del zip: con su historia si la trae y, si no, la última versión
// en una sola confirmación. dir vacío: no había nada que subir.
func (m *mudanza) mudanzaRepo(z *zip.Reader, tmp, motivo string) (dir string, historia bool, fuera int, err error) {
	env := []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_AUTHOR_NAME=jighub", "GIT_AUTHOR_EMAIL=mudanza@jighub.invalid",
		"GIT_COMMITTER_NAME=jighub", "GIT_COMMITTER_EMAIL=mudanza@jighub.invalid"}
	dir = filepath.Join(tmp, "repo")
	for _, f := range z.File {
		if f.Name != "historia.bundle" {
			continue
		}
		if err = mudanzaExtraer(f, filepath.Join(tmp, "historia.bundle"), 0o600); err != nil {
			return "", true, 0, err
		}
		_, err = gitCon(m.p.ctx, tmp, env, "", "clone", "-q", "-b", "main", "historia.bundle", "repo")
		return dir, true, 0, err
	}
	n, fuera, err := mudanzaArbol(z, "codigo/", dir)
	if err != nil || n == 0 {
		return "", false, fuera, err
	}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main", "--object-format=sha1"},
		{"-c", "core.autocrlf=false", "add", "-A", "-f"},
		{"-c", "commit.gpgsign=false", "commit", "-q", "--no-verify", "-m", motivo},
	} {
		if _, err = gitCon(m.p.ctx, dir, env, "", args...); err != nil {
			return "", false, fuera, err
		}
	}
	return dir, false, fuera, nil
}

// otra es una copia de la petición para correr otra orden con esos argumentos, recogiendo en JSON lo que diga.
func (m *mudanza) otra(salida *bytes.Buffer, args []string, valores map[string]string) *peticion {
	una := *m.p
	e := *m.p.e
	e.Salida = salida
	una.e, una.out, una.args, una.marcas = &e, salida, args, map[string]bool{"json": true}
	if s, ok := m.p.valores["servidor"]; ok {
		valores["servidor"] = s
	}
	una.valores = valores
	return &una
}

func (m *mudanza) codigo(slug string, z *zip.Reader) {
	ref := m.destino + "/" + slug
	ya, err := m.p.buscarProyecto(m.destino, slug)
	if err != nil || ya == nil {
		m.fallo("el código de "+ref, errors.Join(err, errors.New("no se pudo leer el proyecto")))
		return
	}
	vacio, err := m.p.proyectoVacio(*ya)
	if err != nil {
		m.fallo("el código de "+ref, err)
		return
	}
	if !vacio {
		m.listo(m.p.tr("%s: ya tenía código, no se toca"), ref)
		return
	}
	tmp, err := os.MkdirTemp("", "jh-mudanza-*")
	if err != nil {
		m.fallo("el código de "+ref, err)
		return
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	dir, historia, fuera, err := m.mudanzaRepo(z, tmp, m.p.tr("Código traído de ")+m.datos.Direccion+"/"+slug)
	if err != nil {
		m.fallo("el código de "+ref, err)
		return
	}
	if fuera > 0 {
		m.aMano(m.p.tr("%s: %d archivos del código no se pudieron escribir aquí (nombre que no cabe en este disco o que toca .git)."), ref, fuera)
	}
	if dir == "" {
		return
	}
	var salida bytes.Buffer
	if err := m.otra(&salida, []string{dir}, map[string]string{"dueno": m.destino, "nombre": slug}).subirRepo(); err != nil {
		m.fallo("el código de "+ref, err)
		return
	}
	var v vistaSubida
	_ = json.Unmarshal(salida.Bytes(), &v)
	if v.Subida.Excluidos > 0 {
		m.aMano(m.p.tr("%s: %d archivos no entraron al subir el código (claves o demasiado grandes)."), ref, v.Subida.Excluidos)
	}
	if historia {
		m.listo(m.p.tr("%s: código con su historia"), ref)
	} else {
		m.listo(m.p.tr("%s: última versión del código, en un solo cambio"), ref)
	}
}

// mudanzaZipIssues rehace el archivo de issues que la exportación del proyecto lleva descomprimido en issues/.
func mudanzaZipIssues(z *zip.Reader, out io.Writer) error {
	zw := zip.NewWriter(out)
	for _, f := range z.File {
		nombre, ok := strings.CutPrefix(f.Name, "issues/")
		if !ok || nombre == "" {
			continue
		}
		in, err := f.Open()
		if err != nil {
			return err
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: nombre, Method: f.Method, Modified: f.Modified})
		if err == nil {
			_, err = io.Copy(w, io.LimitReader(in, mudanzaTope))
		}
		_ = in.Close()
		if err != nil {
			return err
		}
	}
	return zw.Close()
}

// esperarIssues pregunta por el archivo subido mientras siga en ese estado.
func (m *mudanza) esperarIssues(ruta string, x archivoIssuesJSON, estado string) (archivoIssuesJSON, error) {
	for esperado := time.Duration(0); x.State == estado; esperado += pasoExportacion {
		if esperado >= mudanzaPlazo {
			return x, errors.New("sigue en marcha: míralo con «issue archivo»")
		}
		if err := m.p.e.Dormir(m.p.ctx, pasoExportacion); err != nil {
			return x, err
		}
		datos, err := m.pedir(http.MethodGet, ruta, nil)
		if err != nil {
			return x, err
		}
		x = archivoIssuesJSON{}
		if json.Unmarshal(datos, &x) != nil {
			return x, noSeEntiende()
		}
	}
	return x, nil
}

func (m *mudanza) issues(slug, ruta string, z *zip.Reader) {
	ref := m.destino + "/" + slug
	que := m.p.tr("los issues de ") + ref
	datos, err := mudanzaLeer(z, "issues/manifest.json", 1<<20)
	if err != nil {
		m.fallo(que, err)
		return
	}
	var manifiesto struct {
		Conteos struct {
			Issues    int `json:"issues"`
			Etiquetas int `json:"etiquetas"`
			Hitos     int `json:"hitos"`
		} `json:"conteos"`
	}
	if datos == nil || json.Unmarshal(datos, &manifiesto) != nil {
		return
	}
	if manifiesto.Conteos.Issues+manifiesto.Conteos.Etiquetas+manifiesto.Conteos.Hitos == 0 {
		return
	}
	tmp, err := os.CreateTemp("", "jh-issues-*.zip")
	if err != nil {
		m.fallo(que, err)
		return
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	err = mudanzaZipIssues(z, tmp)
	if errCierra := tmp.Close(); err == nil {
		err = errCierra
	}
	if err != nil {
		m.fallo(que, err)
		return
	}
	var salida bytes.Buffer
	err = m.otra(&salida, []string{ref, tmp.Name()}, map[string]string{}).issueImportarArchivo()
	var f *falla
	if errors.As(err, &f) && f.estado == http.StatusConflict {
		m.listo(m.p.tr("%s: no se importan los issues: %s"), ref, f.msg)
		return
	}
	if err != nil {
		m.fallo(que, err)
		return
	}
	var x archivoIssuesJSON
	if json.Unmarshal(salida.Bytes(), &x) != nil || !mudanzaTramo(x.ID) {
		m.fallo(que, noSeEntiende())
		return
	}
	archivo := ruta + "/issue-imports/" + x.ID
	if x, err = m.esperarIssues(archivo, x, "uploaded"); err == nil && x.State == "checked" {
		if datos, err = m.pedir(http.MethodPost, archivo+"/confirm", nil); err == nil {
			x = archivoIssuesJSON{}
			if json.Unmarshal(datos, &x) != nil {
				err = noSeEntiende()
			} else {
				x, err = m.esperarIssues(archivo, x, "confirmed")
			}
		}
	}
	switch {
	case err != nil:
		m.fallo(que, err)
	case x.State != "done":
		m.fallo(que, errors.New("quedaron en «"+enclaro.M(x.State)+"» "+x.Error))
	default:
		m.listo("%s: %d issues y %d comentarios", ref, x.Issues, x.Comments)
		m.asignados(slug, archivo, z)
	}
}

func (m *mudanza) wiki(slug, ruta string, z *zip.Reader) {
	ref := m.destino + "/" + slug
	que := m.p.tr("la wiki de ") + ref
	datos, err := mudanzaLeer(z, "wiki/paginas.json", 64<<20)
	if err != nil || datos == nil {
		if err != nil {
			m.fallo(que, err)
		}
		return
	}
	var paginas []struct {
		Slug   string `json:"direccion"`
		Titulo string `json:"titulo"`
		Ruta   string `json:"ruta"`
	}
	if json.Unmarshal(datos, &paginas) != nil || len(paginas) == 0 {
		return
	}
	hay, _, err := enteras[struct {
		Slug string `json:"slug"`
	}](m.p, ruta+"/wiki/pages")
	if err != nil {
		m.fallo(que, err)
		return
	}
	existe := map[string]bool{}
	for _, h := range hay {
		existe[h.Slug] = true
	}
	var textos [][2]string      // título y texto de las que faltan
	var antes []mudanzaHistoria // en el mismo orden: sus versiones
	for _, pg := range paginas {
		if existe[pg.Slug] || !strings.HasPrefix(pg.Ruta, "wiki/") {
			continue
		}
		cuerpo, err := mudanzaLeer(z, pg.Ruta, 1<<20)
		if err != nil || cuerpo == nil {
			m.fallo("la página «"+pg.Titulo+"» de "+ref, errors.Join(err, errors.New("no está en el zip")))
			continue
		}
		textos = append(textos, [2]string{pg.Titulo, string(cuerpo)})
		h, err := mudanzaHistoriaWiki(z, pg.Slug)
		if err != nil {
			m.fallo("la historia de «"+pg.Titulo+"» de "+ref, err)
		}
		antes = append(antes, h)
	}
	// Solo se suben las imágenes que nombran las páginas que se van a crear: repetir no las duplica.
	var cambios []string
	for _, f := range z.File {
		viejo, ok := strings.CutPrefix(f.Name, "wiki/-/imagen/")
		marca := "-/imagen/" + viejo
		if !ok || viejo == "" || !slices.ContainsFunc(textos, func(t [2]string) bool { return strings.Contains(t[1], marca) }) &&
			!slices.ContainsFunc(antes, func(h mudanzaHistoria) bool { return h.nombra(marca) }) {
			continue
		}
		imagen, err := mudanzaLeer(z, f.Name, 8<<20)
		if err != nil {
			m.fallo("una imagen de "+que, err)
			continue
		}
		respuesta, err := m.pedir(http.MethodPost, ruta+"/wiki/images", map[string]string{"name": "imagen", "content_base64": base64.StdEncoding.EncodeToString(imagen)})
		var nueva struct {
			ID string `json:"id"`
		}
		if err != nil || json.Unmarshal(respuesta, &nueva) != nil || !mudanzaTramo(nueva.ID) {
			m.fallo("una imagen de "+que, errors.Join(err, errors.New("no se subió")))
			continue
		}
		cambios = append(cambios, marca, "-/imagen/"+nueva.ID)
	}
	nombres := strings.NewReplacer(cambios...)
	for i, t := range textos {
		if len(antes[i].older) > 0 {
			m.paginaConHistoria(ref, ruta, t[0], nombres.Replace(t[1]), antes[i], nombres)
			continue
		}
		m.paso(ref+m.p.tr(": página «")+t[0]+"»", http.MethodPost, ruta+"/wiki/pages",
			map[string]string{"title": t[0], "body": nombres.Replace(t[1]), "note": m.p.tr("Traída de otra instalación")})
	}
}

// proyecto monta uno: lo crea si falta y le pone lo que traiga su zip.
func (m *mudanza) proyecto(x mudanzaProyecto, zipRuta string) {
	ref := m.destino + "/" + x.Slug
	ruta := "/api/v1/projects/" + url.PathEscape(m.destino) + "/" + url.PathEscape(x.Slug)
	ya, err := m.p.buscarProyecto(m.destino, x.Slug)
	if err != nil {
		m.fallo("el proyecto "+ref, err)
		return
	}
	if ya != nil && !m.p.marcas["completar"] {
		m.listo(m.p.tr("%s: ya existe y no se toca (con --completar se le añade lo que falte)"), ref)
		return
	}
	if ya == nil && !m.paso(ref+": creado, privado", http.MethodPost, m.base+"/projects/empty",
		map[string]any{"slug": x.Slug, "name": x.Nombre, "description": x.Descripcion, "visibility": "private"}) {
		return
	}
	// Encendidas mientras se llenan; al final quedan como estaban.
	_, _ = m.pedir(http.MethodPatch, ruta, map[string]any{"sections": map[string]bool{"issues": true, "wiki": true, "discussions": true}})
	if zipRuta == "" {
		m.aMano(m.p.tr("%s: no hay zip en la carpeta, va sin código, issues ni wiki (jh org exportar-proyectos)."), ref)
	} else if z, err := zip.OpenReader(zipRuta); err != nil {
		m.fallo("abrir el zip de "+ref, err)
	} else {
		defer z.Close()
		if !m.p.marcas["sin-codigo"] {
			m.codigo(x.Slug, &z.Reader)
		}
		m.issues(x.Slug, ruta, &z.Reader)
		m.wiki(x.Slug, ruta, &z.Reader)
		m.discusiones(x.Slug, ruta, &z.Reader)
		m.ajustes(x.Slug, ruta, &z.Reader)
		m.versiones(x.Slug, ruta, &z.Reader)
		m.marcadores(x.Slug, ruta, &z.Reader)
		m.propuestas(x.Slug, ruta, &z.Reader)
		m.cambios(x.Slug, ruta, &z.Reader)
		m.noViaja(x.Slug, &z.Reader)
	}
	if len(x.Temas) > 0 || x.Web != "" {
		m.paso(ref+": temas y web", http.MethodPatch, ruta+"/presentation", map[string]any{"topics": append([]string{}, x.Temas...), "homepage": x.Web})
	}
	if len(x.Propiedades) > 0 {
		m.paso(ref+": propiedades", http.MethodPatch, ruta+"/properties", map[string]any{"properties": x.Propiedades})
	}
	secciones := map[string]bool{"issues": !x.IssuesApagados, "wiki": !x.WikiApagada, "discussions": !x.DiscusionesApagadas}
	if x.WikiSoloLectura { // va al final: hasta aquí se estuvo llenando
		secciones["wiki_read_only"] = true
	}
	if x.DiscusionesSoloLectura {
		secciones["discussions_read_only"] = true
	}
	m.paso(ref+": secciones", http.MethodPatch, ruta, map[string]any{"sections": secciones})
}

// organizacion monta lo que va antes de los proyectos: página, propiedades, referencias y equipos.
func (m *mudanza) organizacion() {
	o := m.datos.Organizacion[0]
	links := []map[string]string{}
	for _, l := range m.datos.Enlaces {
		links = append(links, map[string]string{"label": l.Rotulo, "url": l.Direccion})
	}
	pagina := map[string]any{"name": o.Nombre, "description": o.Descripcion, "website": o.Web, "links": links}
	if o.Presentacion != "" {
		pagina["readme"] = o.Presentacion
	}
	if len(m.datos.ParaMiembros) > 0 {
		pagina["member_readme"] = m.datos.ParaMiembros[0].Texto
	}
	m.paso(m.p.tr("la página de la organización"), http.MethodPatch, m.base+"/profile", pagina)
	for _, x := range m.datos.Propiedades {
		m.paso(m.p.tr("la propiedad ")+x.Nombre, http.MethodPost, m.base+"/properties",
			map[string]any{"name": x.Nombre, "type": x.Clase, "options": x.Valores, "required": x.Obligatoria, "default": x.PorOmision})
	}
	for _, x := range m.datos.Referencias {
		m.paso(m.p.tr("la referencia ")+x.Prefijo, http.MethodPost, m.base+"/autolinks", map[string]string{"prefix": x.Prefijo, "url_template": x.Direccion})
	}
	for _, x := range m.datos.Equipos {
		if mudanzaTramo(x.Slug) {
			m.paso(m.p.tr("el equipo ")+x.Slug, http.MethodPost, m.base+"/teams", map[string]string{"slug": x.Slug, "name": x.Nombre, "description": x.Descripcion})
		}
	}
	for _, x := range m.datos.Equipos {
		if !mudanzaTramo(x.Slug) {
			continue
		}
		equipo := m.base + "/teams/" + url.PathEscape(x.Slug)
		if x.DentroDe != nil && *x.DentroDe != "" {
			m.paso(m.p.tr("colgar el equipo ")+x.Slug+" de "+*x.DentroDe, http.MethodPatch, equipo, map[string]string{"parent": *x.DentroDe})
		}
		var sinCuenta []string
		for _, quien := range x.Miembros {
			if a, ok := m.cuentas[quien.Usuario]; ok {
				m.paso(a+m.p.tr(" en el equipo ")+x.Slug, http.MethodPut, equipo+"/members/"+url.PathEscape(a), nil)
			} else {
				sinCuenta = append(sinCuenta, quien.Usuario)
			}
		}
		if len(sinCuenta) > 0 {
			m.aMano(m.p.tr("Equipo %s: suma a %s (o di quién es cada quien con --cuentas)."), x.Slug, strings.Join(sinCuenta, ", "))
		}
		if x.Reparto != nil {
			m.reparto(x.Slug, equipo, *x.Reparto)
		}
	}
}

// mudanzaReparto es cómo reparte un equipo lo que se le pide revisar.
type mudanzaReparto struct {
	Forma   string `json:"forma"`
	Cuantas int    `json:"a_cuantas"`
}

// reparto pone el reparto de revisiones en un equipo que no tenga ninguno. No da poder: no cambia quién puede revisar,
// aprobar ni unir. El que ya haya en el destino no se pisa.
func (m *mudanza) reparto(slug, ruta string, r mudanzaReparto) {
	que := m.p.tr("el reparto de revisiones del equipo ") + slug
	if (r.Forma != "turno" && r.Forma != "carga") || r.Cuantas < 1 {
		m.aMano(m.p.tr("%s: no se entiende el del archivo; ponlo tú."), que)
		return
	}
	var hay struct {
		ReviewAssignment mudanzaRepartoAPI `json:"review_assignment"`
	}
	if !m.leerAjuste(que, ruta, &hay) {
		return
	}
	quiero := mudanzaRepartoAPI{Method: r.Forma, Count: r.Cuantas}
	switch hay.ReviewAssignment.Method {
	case quiero.Method:
		if hay.ReviewAssignment.Count == quiero.Count {
			m.listo(m.p.tr("%s: ya estaba"), que)
			return
		}
	case "", "off":
		m.ajuste(que, http.MethodPatch, ruta, map[string]any{"review_assignment": quiero})
		return
	}
	m.aMano(m.p.tr("%s: aquí ya reparte de otra forma y se deja (venía por %s, a %d)."), que, r.Forma, r.Cuantas)
}

type mudanzaRepartoAPI struct {
	Method string `json:"method"`
	Count  int    `json:"count"`
}

// despues es lo que necesita que los proyectos ya estén.
func (m *mudanza) despues() {
	if len(m.datos.ProyectosNuevos) > 0 {
		x := m.datos.ProyectosNuevos[0]
		apagadas := []string{}
		for nombre, apagada := range map[string]bool{"issues": x.IssuesApagados, "wiki": x.WikiApagada, "discussions": x.DiscusionesApagadas} {
			if apagada {
				apagadas = append(apagadas, nombre)
			}
		}
		slices.Sort(apagadas)
		cuerpo := map[string]any{"sections_off": apagadas}
		if len(x.Etiquetas) > 0 {
			cuerpo["labels"] = x.Etiquetas
		}
		m.paso(m.p.tr("con qué nacen los proyectos nuevos"), http.MethodPut, m.base+"/new-projects", cuerpo)
	}
	if len(m.datos.Discusiones) > 0 {
		m.paso(m.p.tr("las discusiones de la organización"), http.MethodPut, m.base+"/discussions-project", map[string]string{"project": m.datos.Discusiones[0].Proyecto})
	}
	if len(m.datos.Anuncio) > 0 {
		if a := m.datos.Anuncio[0]; a.Hasta != nil && a.Hasta.After(m.p.e.Ahora()) {
			dias := int(math.Ceil(a.Hasta.Sub(m.p.e.Ahora()).Hours() / 24))
			m.paso(m.p.tr("el anuncio a los miembros"), http.MethodPut, m.base+"/announcement", map[string]any{"text": a.Texto, "days": min(max(dias, 1), 30)})
		}
	}
}

// restos apunta lo que viene en el JSON y no se monta solo.
func (m *mudanza) restos(crudo []byte) {
	var secciones map[string]json.RawMessage
	if json.Unmarshal(crudo, &secciones) != nil {
		return
	}
	var nombres []string
	for nombre := range secciones {
		nombres = append(nombres, nombre)
	}
	slices.Sort(nombres)
	for _, nombre := range nombres {
		var filas []json.RawMessage
		if slices.Contains(mudanzaHechas, nombre) || nombre == "recortado" || json.Unmarshal(secciones[nombre], &filas) != nil || len(filas) == 0 {
			continue
		}
		que := m.p.tr("Sin montar, está en el JSON")
		if slices.Contains(mudanzaSinTableros, nombre) {
			que = m.p.tr("Se ignora, porque jighub ya no tiene tableros de planificación")
		}
		m.aMano("%s: %s (%d).", que, strings.ReplaceAll(nombre, "_", " "), len(filas))
	}
	var recortado struct {
		Recortado []string `json:"recortado"`
	}
	if json.Unmarshal(crudo, &recortado) == nil && len(recortado.Recortado) > 0 {
		m.aMano(m.p.tr("La exportación venía recortada en: %s."), strings.Join(recortado.Recortado, ", "))
	}
	m.aMano("%s", m.p.tr("Secretos, webhooks, tokens y llaves no viajan: créalos aquí. A la gente, invítala."))
	m.aMano("%s", m.p.tr("Los paquetes no van en la exportación: bájalos con «paquete bajar» y publícalos aquí."))
}

// mirar dice qué se haría con cada proyecto, y si alguno trae código.
func (m *mudanza) mirar(zips map[string]string) (conCodigo bool) {
	m.planear(m.p.tr("Organización %s: página, %d propiedades, %d referencias y %d equipos."), m.destino, len(m.datos.Propiedades), len(m.datos.Referencias), len(m.datos.Equipos))
	for _, x := range m.datos.Proyectos {
		ref := m.destino + "/" + x.Slug
		que := m.p.tr("se crea, privado")
		if ya, err := m.p.buscarProyecto(m.destino, x.Slug); err != nil {
			que = m.p.tr("no se pudo mirar")
		} else if ya != nil && m.p.marcas["completar"] {
			que = m.p.tr("ya existe: se le añade lo que falte y se le ponen temas, propiedades y secciones")
		} else if ya != nil {
			m.planear(m.p.tr("%s: ya existe, no se toca."), ref)
			continue
		}
		c := mudanzaContenido{}
		var sinMontar []string
		conAjustes := false
		if z, err := zip.OpenReader(zips[x.Slug]); err == nil {
			c = mudanzaMirar(&z.Reader)
			sinMontar, conAjustes = mudanzaSinMontar(&z.Reader)
			_ = z.Close()
		}
		codigo := m.p.tr("sin código")
		switch {
		case m.p.marcas["sin-codigo"]:
			codigo = m.p.tr("sin código (--sin-codigo)")
		case c.historia:
			codigo, conCodigo = m.p.tr("código con su historia"), true
		case c.codigo:
			codigo, conCodigo = m.p.tr("última versión del código"), true
		}
		m.planear(m.p.tr("%s: %s; %s, %d issues, %d páginas de wiki."), ref, que, codigo, c.issues, c.paginas)
		if zips[x.Slug] == "" {
			m.planear(m.p.tr("%s: no hay zip suyo en la carpeta."), ref)
		}
		if conAjustes {
			m.planear(m.p.tr("%s: de sus ajustes, la revisión de propuestas, los troncos y las referencias, sin aflojar nada de lo que haya."), ref)
		}
		if c.tableros {
			m.aMano(m.p.tr("%s: se ignora la carpeta tableros/ de su zip: jighub ya no tiene tableros de planificación."), ref)
		}
		if len(sinMontar) > 0 {
			m.aMano(m.p.tr("%s: en su ajustes.json y sin montar: %s."), ref, strings.Join(sinMontar, ", "))
		}
		if c.conversacion > 0 {
			m.planear(m.p.tr("%s: %d discusiones, con el autor como texto y sin avisos."), ref, c.conversacion)
		}
		switch {
		case c.propuestas == 0:
		case c.historia:
			m.planear(m.p.tr("%s: %d propuestas: se montan como quedaron, con el autor como texto, sin avisos ni vistos buenos."), ref, c.propuestas)
		default:
			m.aMano(m.p.tr("%s: %d propuestas no se montan porque el zip no lleva la historia del código; quedan en el zip."), ref, c.propuestas)
		}
		switch {
		case c.versiones == 0:
		case c.historia:
			m.planear(m.p.tr("%s: %d versiones: las de principal que falten se montan sin avisar a nadie; las programadas quedan en borrador."), ref, c.versiones)
		default:
			m.aMano(m.p.tr("%s: %d versiones no se montan porque el zip no lleva la historia del código; quedan en el zip."), ref, c.versiones)
		}
		if x.Visibilidad != "private" {
			m.aMano(m.p.tr("%s era %s: cambia su visibilidad cuando lo hayas revisado."), ref, m.p.enClaroVisibilidad(x.Visibilidad))
		}
		if x.Archivado != nil {
			m.aMano(m.p.tr("%s estaba archivado: archívalo cuando lo hayas revisado."), ref)
		}
	}
	return conCodigo
}

func (p *peticion) orgImportar() error {
	dir, destino := p.args[0], p.args[1]
	if !mudanzaTramo(destino) || !reProyecto.MatchString(destino+"/x") {
		return uso("La organización se escribe con su nombre corto.")
	}
	archivo, err := mudanzaArchivo(dir)
	if err != nil {
		return err
	}
	f, err := abrir(archivo)
	if err != nil {
		return err
	}
	crudo, err := io.ReadAll(io.LimitReader(f, topeExportacionOrg+1))
	_ = f.Close()
	if err != nil || len(crudo) > topeExportacionOrg {
		return fallo(salidaOtro, "No se pudo leer "+linea(archivo)+".")
	}
	m := &mudanza{p: p, destino: destino, base: "/api/v1/orgs/" + url.PathEscape(destino), cuentas: map[string]string{},
		informe: mudanzaInforme{Plan: []string{}, Hecho: []string{}, Fallos: []string{}, AMano: []string{}}}
	if json.Unmarshal(crudo, &m.datos) != nil || len(m.datos.Organizacion) == 0 || !mudanzaTramo(m.datos.Organizacion[0].Slug) {
		return uso(linea(archivo) + " no es la exportación entera de una organización (sin --secciones).")
	}
	if ruta, ok := p.valores["cuentas"]; ok {
		texto, err := p.leerArchivo(ruta, maxTexto)
		if err != nil {
			return err
		}
		if m.cuentas, err = mudanzaCuentas(texto); err != nil {
			return err
		}
	}
	zips := map[string]string{}
	for _, x := range m.datos.Proyectos {
		if !reProyecto.MatchString(destino + "/" + x.Slug) {
			return uso(linea(archivo) + " trae un proyecto con un nombre que no sirve: " + linea(x.Slug))
		}
		zips[x.Slug] = mudanzaZipDe(dir, m.datos.Organizacion[0].Slug, x.Slug)
	}
	// La organización se crea en la web: aquí solo se mira que esté y se pueda leer.
	if _, err := m.pedir(http.MethodGet, m.base, nil); err != nil {
		return err
	}
	conCodigo := m.mirar(zips)
	aplicar := p.marcas["si"]
	if conCodigo {
		t, err := p.dondeRecibe()
		if err == nil {
			err = p.entraJig(t)
		}
		if err != nil && aplicar {
			return fallo(salidaOtro, "No se puede subir el código, así que no se montó nada: "+err.Error()+"\nO repite con --sin-codigo.")
		}
		if err != nil {
			m.planear(p.tr("Aviso: ahora no se podría subir el código: %s"), err.Error())
		}
	}
	if aplicar {
		m.informe.Aplicado = true
		m.organizacion()
		for _, x := range m.datos.Proyectos {
			if p.ctx.Err() != nil {
				return p.ctx.Err()
			}
			m.proyecto(x, zips[x.Slug])
		}
		m.despues()
	}
	m.restos(crudo)
	if p.json() {
		salida, err := json.Marshal(m.informe)
		if err != nil {
			return err
		}
		if err := escribeJSON(p.e.Salida, p.ocultos, salida); err != nil {
			return fallo(salidaOtro, err.Error())
		}
	} else {
		if len(m.informe.AMano) > 0 {
			p.di("Queda a mano:")
			for _, x := range m.informe.AMano {
				p.di("  %s", x)
			}
		}
		if !aplicar {
			p.di("No se cambió nada. Para hacerlo, repite con --si.")
		}
	}
	if len(m.informe.Fallos) > 0 {
		return fallo(salidaOtro, fmt.Sprintf("Fallaron %d pasos: corrige y repite con --si --completar.", len(m.informe.Fallos)))
	}
	return nil
}
