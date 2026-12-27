package terminal

// Importar issues: de un repositorio público de GitHub, GitLab, Gitea o Forgejo, de un CSV, o el archivo que exportó otra
// instalación de jighub. No hay opción para el token del origen: es una credencial de otro sitio y se usa en la web.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"jighub/internal/terminalid"
)

// maxCSV es el tope del servidor para un CSV.
const maxCSV = 5 << 20

func ordenesImportarIssues() []orden {
	return []orden{
		{ruta: "issue importar", args: "<org/proyecto> <github|gitlab|gitea>", opts: "--repo R [--origen S] [--solo-abiertos]", n: 2,
			valores: []string{"repo", "origen"}, marcas: []string{"solo-abiertos"}, hacer: (*peticion).issueImportar,
			ayuda: "Importa los issues de un repositorio público (dueño/repo o grupo/proyecto; --origen para un GitLab, Gitea o Forgejo propio).\nCorre en segundo plano: míralo con «issue importacion». No admite token: un repositorio privado se importa en la web. Pide ajustar el proyecto."},
		{ruta: "issue importar-csv", args: "<org/proyecto> <archivo>", opts: "[--columnas titulo=C;etiquetas=C...] [--asignar \"Nombre=handle;...\"] [--probar]", n: 2,
			valores: []string{"columnas", "asignar"}, marcas: []string{"probar"}, hacer: (*peticion).issueImportarCSV,
			ayuda: "Importa un CSV («-» lo lee de la entrada). Las columnas se eligen solas por su encabezado; --columnas cambia las que diga:\ntitulo, texto, estado, hito, fecha, autor, id, tipo, etiquetas, cierre, asignados, estimacion, vence, comentarios, padre, bloqueado-por, bloquea (vacío es ninguna).\nCon --probar solo enseña qué pasaría. Míralo antes: una fila ya importada no se vuelve a tocar."},
		{ruta: "issue importacion", args: "<org/proyecto> <id|ultima>", n: 2, hacer: (*peticion).issueImportacion, ayuda: "Cómo va una importación; «ultima» es la más reciente del proyecto."},
		{ruta: "issue importacion-cancelar", args: "<org/proyecto> <id>", n: 2, hacer: (*peticion).issueImportacionCancelar, ayuda: "Para una importación; lo ya importado se queda."},
		{ruta: "issue importar-archivo", args: "<org/proyecto> <archivo.zip>", n: 2, hacer: (*peticion).issueImportarArchivo,
			ayuda: "Sube el archivo de issues que exportó jighub. No escribe nada hasta «issue archivo-confirmar». Pide marcar «importar issues» al aprobar la terminal (jh entrar)\no al crear el token, y que tú (o quien responde por el agente) mantengas el proyecto."},
		ordenIssueExportar, ordenIssueExportacion, ordenIssueExportacionBajar, // exportar_issues.go
		{ruta: "issue archivo", args: "<org/proyecto> <id>", n: 2, hacer: (*peticion).issueArchivo, ayuda: "El estado de un archivo de issues subido."},
		{ruta: "issue archivo-confirmar", args: "<org/proyecto> <id>", n: 2, hacer: (*peticion).issueArchivoConfirmar, ayuda: "Importa un archivo ya comprobado (checked)."},
		{ruta: "issue archivo-descartar", args: "<org/proyecto> <id>", n: 2, hacer: (*peticion).issueArchivoDescartar, ayuda: "Descarta un archivo subido. No deshace una importación hecha."},
	}
}

type importacionJSON struct {
	ID        string   `json:"id"`
	Source    string   `json:"source"`
	Repo      string   `json:"repo"`
	State     string   `json:"state"`
	Queued    bool     `json:"queued"`
	Total     int      `json:"total"`
	Created   int      `json:"created"`
	Updated   int      `json:"updated"`
	Unchanged int      `json:"unchanged"`
	Skipped   int      `json:"skipped"`
	Comments  int      `json:"comments"`
	Relations int      `json:"relations"`
	Pictures  int      `json:"pictures"`
	Files     int      `json:"files"`
	Failed    int      `json:"failed"`
	Errors    []string `json:"errors"`
	Omitted   []string `json:"omitted"`
	// MoreOmitted son los omitidos que ya no caben en la lista.
	MoreOmitted int    `json:"more_omitted"`
	Message     string `json:"message"`
}

func (p *peticion) pintarImportacion(v importacionJSON) {
	estado := p.enClaraF(v.State)
	if v.Queued {
		estado += p.tr(" (en cola)")
	}
	p.di("%s  %s %s  %s", linea(v.ID), linea(v.Source), linea(v.Repo), linea(estado))
	total := ""
	if v.Total > 0 {
		total = " de " + n10(uint64(v.Total))
	}
	p.di("Vistos %d%s: %d nuevos, %d puestos al día, %d sin cambios, %d con error; %d comentarios; %d saltados.",
		v.Created+v.Updated+v.Unchanged+v.Failed, total, v.Created, v.Updated, v.Unchanged, v.Failed, v.Comments, v.Skipped)
	if v.Relations > 0 {
		p.di("Relaciones puestas (padre y bloqueos): %d.", v.Relations)
	}
	if v.Pictures > 0 {
		p.di("Imágenes copiadas: %d.", v.Pictures)
	}
	if v.Files > 0 {
		p.di("Archivos adjuntos copiados: %d.", v.Files)
	}
	if v.Message != "" {
		p.di("%s", linea(v.Message))
	}
	for _, e := range v.Errors {
		p.di("  error: %s", linea(e))
	}
	for _, o := range v.Omitted {
		p.di("  fuera: %s", linea(o))
	}
	if v.MoreOmitted > 0 {
		p.di("  … y %d más fuera.", v.MoreOmitted)
	}
	if more := v.Failed - len(v.Errors); more > 0 && len(v.Errors) > 0 {
		p.di("  … y %d errores más.", more)
	}
	if v.State == "running" {
		p.di("Sigue en marcha: «%s issue importacion %s ultima».", terminalid.Nombre, p.args[0])
	}
}

func (p *peticion) issueImportar() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	origen := p.args[1]
	if origen != "github" && origen != "gitlab" && origen != "gitea" {
		return uso("El origen es github, gitlab o gitea; un CSV va con «issue importar-csv».")
	}
	repo := p.valores["repo"]
	if repo == "" {
		return uso("Falta --repo.")
	}
	// Nada que parezca llevar una credencial sale de esta máquina.
	if strings.Contains(repo+p.valores["origen"], "@") || strings.Contains(repo+p.valores["origen"], "token=") {
		return uso("La dirección del origen va sin usuario ni token.")
	}
	in := map[string]any{"source": origen, "repo": repo}
	if s := p.valores["origen"]; s != "" {
		in["server"] = s
	}
	if p.marcas["solo-abiertos"] {
		in["open_only"] = true
	}
	return hecho(p, http.MethodPost, ruta+"/issue-source-imports", nil, in, p.pintarImportacion)
}

var columnasCSV = map[string]string{"titulo": "title", "texto": "body", "estado": "status", "hito": "milestone", "fecha": "date", "autor": "author",
	"id": "id", "tipo": "type", "etiquetas": "labels", "cierre": "closed", "asignados": "assignees", "comentarios": "comments", "estimacion": "estimate", "vence": "due",
	"padre": "parent", "bloqueado-por": "blocked_by", "bloquea": "blocks"}

// columnas traduce --columnas. En las listas, repetir la clave suma columnas.
func columnas(s string) (map[string]any, error) {
	out := map[string]any{}
	for _, par := range strings.Split(s, ";") {
		if strings.TrimSpace(par) == "" {
			continue
		}
		clave, col, ok := strings.Cut(par, "=")
		api := columnasCSV[strings.TrimSpace(clave)]
		if !ok || api == "" {
			return nil, uso("--columnas es como titulo=Summary;etiquetas=Labels.")
		}
		col = strings.TrimSpace(col)
		switch api {
		case "labels", "closed", "assignees", "comments", "estimate", "due", "parent", "blocked_by", "blocks":
			lista, _ := out[api].([]string)
			if lista == nil {
				lista = []string{}
			}
			if col != "" {
				lista = append(lista, col)
			}
			out[api] = lista
		default:
			out[api] = col
		}
	}
	return out, nil
}

type vistaCSVJSON struct {
	Header    []string            `json:"header"`
	Columns   map[string][]string `json:"columns"`
	Problem   string              `json:"problem"`
	Ready     int                 `json:"ready"`
	Closed    int                 `json:"closed"`
	Comments  int                 `json:"comments"`
	Relations int                 `json:"relations"`
	Failed    int                 `json:"failed_count"`
	Rows      []filaCSVJSON       `json:"failed"`
	Notes     []filaCSVJSON       `json:"notes"`
	Assignees []struct {
		Name   string `json:"name"`
		Handle string `json:"handle"`
	} `json:"assignees"`
}

type filaCSVJSON struct {
	Row    int    `json:"row"`
	Reason string `json:"reason"`
}

func (p *peticion) pintarVistaCSV(v vistaCSVJSON) {
	p.di("Columnas del archivo: %s", linea(strings.Join(v.Header, "; ")))
	for _, k := range []string{"titulo", "texto", "estado", "hito", "fecha", "autor", "id", "tipo", "etiquetas", "cierre", "asignados", "estimacion", "vence", "comentarios", "padre", "bloqueado-por", "bloquea"} {
		if c := v.Columns[columnasCSV[k]]; len(c) > 0 {
			p.di("  %s=%s", k, linea(strings.Join(c, ", ")))
		}
	}
	if v.Problem != "" {
		p.di("No se puede importar así: %s", linea(v.Problem))
		return
	}
	p.di("Entrarían %d (%d cerrados) con %d comentarios; %d filas no.", v.Ready, v.Closed, v.Comments, v.Failed)
	if v.Relations > 0 {
		p.di("Relaciones entre esas filas (padre y bloqueos): %d.", v.Relations)
	}
	for _, f := range v.Rows {
		p.di("  fila %d: %s", f.Row, linea(f.Reason))
	}
	for _, f := range v.Notes {
		p.di("  aviso, fila %d: %s", f.Row, linea(f.Reason))
	}
	for _, a := range v.Assignees {
		quien := arroba(a.Handle)
		if quien == "" {
			quien = p.tr("sin asignar")
		}
		p.di("  asignado «%s»: %s", linea(a.Name), quien)
	}
}

func (p *peticion) issueImportarCSV() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	datos, err := p.leerArchivo(p.args[1], maxCSV)
	if err != nil {
		return err
	}
	nombre := filepath.Base(p.args[1])
	if p.args[1] == "-" {
		nombre = "issues.csv"
	}
	in := map[string]any{"source": "csv", "file": map[string]any{"name": nombre, "content": []byte(datos)}}
	if s, ok := p.valores["columnas"]; ok {
		c, err := columnas(s)
		if err != nil {
			return err
		}
		in["columns"] = c
	}
	if s, ok := p.valores["asignar"]; ok {
		pares := map[string]string{}
		for _, par := range strings.Split(s, ";") {
			if strings.TrimSpace(par) == "" {
				continue
			}
			de, a, ok := strings.Cut(par, "=")
			if !ok || strings.TrimSpace(de) == "" {
				return uso("--asignar es como \"Nombre del archivo=handle;Otro=handle\".")
			}
			pares[strings.TrimSpace(de)] = strings.TrimSpace(a)
		}
		in["assignees"] = pares
	}
	if p.marcas["probar"] {
		return hecho(p, http.MethodPost, ruta+"/issue-source-imports/preview", nil, in, p.pintarVistaCSV)
	}
	return hecho(p, http.MethodPost, ruta+"/issue-source-imports", nil, in, p.pintarImportacion)
}

// importacionRuta es la de la importación que nombran los dos argumentos.
func (p *peticion) importacionRuta() (string, error) {
	ruta, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	id := p.args[1]
	if id == "ultima" {
		id = "latest"
	} else if id, err = p.idArg(1); err != nil {
		return "", err
	}
	return ruta + "/issue-source-imports/" + id, nil
}

func (p *peticion) issueImportacion() error {
	ruta, err := p.importacionRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, p.pintarImportacion)
}

func (p *peticion) issueImportacionCancelar() error {
	ruta, err := p.importacionRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, p.pintarImportacion)
}

type archivoIssuesJSON struct {
	ID       string `json:"id"`
	State    string `json:"state"`
	Error    string `json:"error"`
	Source   string `json:"source"`
	Issues   int    `json:"issues"`
	Comments int    `json:"comments"`
}

func (p *peticion) pintarArchivoIssues(v archivoIssuesJSON) {
	p.di("%s  %s  %d issues, %d comentarios  %s", linea(v.ID), p.enClaraF(v.State), v.Issues, v.Comments, linea(v.Source))
	if v.Error != "" {
		p.di("%s", linea(v.Error))
	}
}

// issueImportarArchivo sube el zip tal cual, sin cargarlo en memoria.
func (p *peticion) issueImportarArchivo() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	f, err := abrir(p.args[1])
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return uso("«" + linea(p.args[1]) + "» tiene que ser un archivo con contenido.")
	}
	s, err := p.sesionVigente("")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(p.ctx, plazoBajada)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.Servidor+ruta+"/issue-imports", io.LimitReader(f, st.Size()))
	if err != nil || req.URL.User != nil || req.URL.Scheme+"://"+strings.ToLower(req.URL.Host) != s.Servidor {
		return fallo(salidaOtro, "No se pudo armar la petición a ese servidor.")
	}
	req.ContentLength = st.Size()
	req.Header.Set("Authorization", "Bearer "+s.Token)
	req.Header.Set("User-Agent", agenteHTTP())
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/zip")
	req.Header.Set("Expect", "100-continue") // lo que se va a rechazar se sabe antes de mandar el archivo
	cliente := clienteHTTP(s.Servidor, p.e.Transporte)
	cliente.Timeout = 0 // manda el plazo del contexto
	r, err := mandar(ctx, cliente, claseSubida, req, p.tr("La subida se cortó. No se sabe si llegó: compruébalo antes de repetir."))
	if err != nil {
		return err
	}
	res := r.abierta
	defer res.Body.Close()
	if res.StatusCode >= http.StatusMultipleChoices {
		return errorAPI(r)
	}
	datos, err := io.ReadAll(io.LimitReader(res.Body, maxRespuesta))
	if err != nil {
		return fallo(salidaServidor, "La respuesta del servidor se cortó.")
	}
	if res.StatusCode != http.StatusCreated {
		return errorAPI(&respuesta{estado: res.StatusCode, datos: datos, cab: res.Header})
	}
	if !json.Valid(datos) {
		return fallo(salidaServidor, "No entendimos la respuesta del servidor.")
	}
	return pintarRespuesta(p, datos, p.pintarArchivoIssues)
}

// archivoIssuesRuta es la del archivo de issues que nombran los dos argumentos.
func (p *peticion) archivoIssuesRuta() (string, error) {
	ruta, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	id, err := p.idArg(1)
	if err != nil {
		return "", err
	}
	return ruta + "/issue-imports/" + id, nil
}

func (p *peticion) issueArchivo() error {
	ruta, err := p.archivoIssuesRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, p.pintarArchivoIssues)
}

func (p *peticion) issueArchivoConfirmar() error {
	ruta, err := p.archivoIssuesRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/confirm", nil, nil, p.pintarArchivoIssues)
}

func (p *peticion) issueArchivoDescartar() error {
	ruta, err := p.archivoIssuesRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Descartado.") })
}
