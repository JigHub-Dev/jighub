package mcpsrv

// Leer y escribir código sin carpeta de jig (read_file, list_files, write_files: GET …/file, GET …/tree y POST …/commits) y los
// enlaces puestos a mano de un cambio o un issue (manual_links). Todo lo decide /api/v1. Quitar una propuesta de su cadena es
// rebase_proposal con unstack.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/firmado"
	"jighub/internal/issues"
	"jighub/internal/md"
	"jighub/internal/notebook"
)

func registerCodeTools(srv *mcp.Server, s *session) {
	addContent(srv, "read_file", "Leer un archivo", "Un archivo (o varios, con paths) en la punta o en un @N, sin carpeta de jig. El @N que dice es el base de write_files. Imágenes de hasta 3 MB llegan como imagen. Los .md y cuadernos llegan como su vista: antes de reescribir uno, léelo con raw=true.", true, s.readFileContent)
	add(srv, "find_files", "Buscar archivos por nombre", "Busca archivos por palabras o patrón (*_test.go) en un proyecto o, sin project, en todos. Después, read_file.", true, s.findFiles)
	add(srv, "related_files", "Archivos que cambian juntos", "Archivos que suelen cambiar junto a los que dices. Míralo antes de entrar tu cambio. Solo principal.", true, s.relatedFiles)
	add(srv, "task_context", "Contexto para una tarea", "Antes de tocar código: con la tarea o las rutas, en una llamada, archivos relevantes, definiciones, quién los cambió y por qué, pruebas, responsables y quién está en ellos.", true, s.taskContext)
	add(srv, "read_many", "Varias lecturas a la vez", "Hasta 10 lecturas de la API en una llamada (ficha, archivos, issues, cambios, símbolos…), cada una con sus permisos. Gasta menos que pedirlas de una en una.", true, s.readMany)
	add(srv, "related_tests", "Pruebas de unos archivos", "Las pruebas que van con lo que vas a tocar, por nombre e importaciones. No ejecuta nada.", true, s.relatedTests)
	add(srv, "list_files", "Listar archivos", "Contenido de una carpeta en la punta o en un @N; con changes, quién y por qué.", true, s.listFiles)
	addCreate(srv, "write_files", "Escribir archivos", "Crea, cambia o borra varios archivos como un solo cambio, sin carpeta de jig. base es el @N en que los leíste. Para cambiar unas líneas usa edits, que gasta mucho menos que content; un diff va en patch. Sin permiso de entrar queda como propuesta. No escribas claves; borra solo lo que te pidieron.", s.writeFiles)
	add(srv, "manual_links", "Enlaces puestos a mano", "Enlaces puestos a mano de un @N, issue o propuesta (di solo uno); target añade, remove quita. Para cambio e issue, link_issue. Añadir pide project.land.", false, s.manageLinks)
}

// ---- leer ----

type readFileInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Path    string `json:"path,omitempty" jsonschema:"ruta del archivo desde la raíz del proyecto"`
	Ref     any    `json:"ref,omitempty" jsonschema:"@N o marcador (verde, v1.0); sin él, la punta"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"tronco de una versión del que leerlo (ref es entonces un @N suyo); sin él, principal"`
	Offset  int    `json:"offset,omitempty" jsonschema:"primera línea que quieres, desde 1"`
	Limit   int    `json:"limit,omitempty" jsonschema:"cuántas líneas como mucho; sin él, las que quepan"`
	Column  int    `json:"column,omitempty" jsonschema:"con offset: para seguir una línea cortada, desde qué carácter de ella (el que dio el aviso)"`
	// Since ahorra volver a leer: el que ya tiene el archivo dice en qué @N lo leyó.
	Since any `json:"unchanged_since,omitempty" jsonschema:"@N en el que ya lo leíste: si el archivo es el mismo, no se repite el contenido"`
	// Proposal lee el archivo como queda con esa propuesta (GET …/proposals/{n}/file).
	Proposal int `json:"proposal,omitempty" jsonschema:"número de una propuesta: el archivo como queda con ella (sin ref ni trunk)"`
	// Paths ahorra una llamada por archivo.
	Paths []string `json:"paths,omitempty" jsonschema:"en vez de path: hasta 10, «ruta» o «ruta:12-30»"`
	textInput
}

// readFilesMax es cuántos archivos admite read_file en una llamada.
const readFilesMax = 10

type readFileAnswer struct {
	Path       string `json:"path"`
	Hash       string `json:"hash"`
	Tx         uint64 `json:"tx"`
	Kind       string `json:"kind"`
	Size       int64  `json:"size"`
	Executable bool   `json:"executable"`
	Target     string `json:"target"`
	Encoding   string `json:"encoding"`
	Content    string `json:"content"`
	// De un tramo (archivos grandes): content son las líneas from_line en adelante de total_lines.
	FromLine   int `json:"from_line"`
	TotalLines int `json:"total_lines"`
	// Solo con proposal.
	Version int    `json:"version"`
	BaseTx  uint64 `json:"base_tx"`
}

// codeQuery son los parámetros de las rutas del árbol.
func codeQuery(file, ref, trunk string) string {
	q := url.Values{}
	if trunk != "" {
		q.Set("trunk", trunk)
	}
	if file != "" {
		q.Set("path", file)
	}
	if ref != "" {
		q.Set("ref", ref)
	}
	if len(q) == 0 {
		return ""
	}
	return "?" + q.Encode()
}

// readFileContent es la herramienta read_file: el texto y, detrás, las imágenes leídas.
func (s *session) readFileContent(ctx context.Context, in readFileInput) ([]mcp.Content, error) {
	var img seenImages
	out, err := s.readFileInto(ctx, in, &img)
	if err != nil {
		return nil, err
	}
	return img.content(out), nil
}

// readFile es la lectura en texto, para quien no entrega imágenes.
func (s *session) readFile(ctx context.Context, in readFileInput) (string, error) {
	return s.readFileInto(ctx, in, nil)
}

// readFileInto lee y deja en img las imágenes que van aparte.
func (s *session) readFileInto(ctx context.Context, in readFileInput, img *seenImages) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if len(in.Paths) > 0 {
		return s.readFiles(ctx, base, in, img)
	}
	if strings.Trim(in.Path, "/") == "" {
		return "", errors.New("falta «path», la ruta del archivo (o «paths», varias)")
	}
	ref, err := refArg(in.Ref)
	if err != nil {
		return "", err
	}
	var f readFileAnswer
	route := base + "/file" + codeQuery(in.Path, ref, in.Trunk)
	if in.Proposal != 0 {
		if ref != "" || in.Trunk != "" {
			return "", errors.New("«proposal» no va con ref ni trunk")
		}
		pp, err := proposalPath(in.Project, in.Proposal)
		if err != nil {
			return "", err
		}
		route = pp + "/file" + codeQuery(in.Path, "", "")
	}
	since, err := refArg(in.Since)
	if err != nil {
		return "", err
	}
	if since != "" && in.Proposal != 0 {
		return "", errors.New("«unchanged_since» no va con proposal")
	}
	if err := s.get(ctx, route, &f); err != nil {
		big, ok := s.bigImage(ctx, route, in.Path, err)
		if !ok {
			if in.Proposal != 0 {
				return "", err
			}
			if big, err = s.bigText(ctx, route, in.Path, in.Offset, in.Limit, err); err != nil {
				return "", err
			}
		}
		f = big
	}
	t := newText(ctx, in.textInput)
	same, err := s.unchanged(ctx, base, in.Path, since, in.Trunk, f)
	if err != nil {
		return "", err
	}
	if same {
		t.unchanged(f, since, in.Trunk)
		return t.finish(), nil
	}
	t.readFile(ctx, in, f, textHistoryOutput, img)
	return t.finish(), nil
}

// readPathPattern es «ruta:12» o «ruta:12-30».
var readPathPattern = regexp.MustCompile(`^(.+):([0-9]+)(?:-([0-9]+))?$`)

// readFiles lee varios archivos en una respuesta, del mismo @N. Uno que no existe se dice y se sigue.
func (s *session) readFiles(ctx context.Context, base string, in readFileInput, img *seenImages) (string, error) {
	if in.Path != "" || in.Offset != 0 || in.Limit != 0 || in.Column != 0 || in.Proposal != 0 {
		return "", errors.New("«paths» no va con path, offset, limit, column ni proposal: el tramo va en cada ruta («ruta:12-30»)")
	}
	if len(in.Paths) > readFilesMax {
		return "", errors.New("«paths» admite hasta " + strconv.Itoa(readFilesMax) + " archivos")
	}
	ref, err := refArg(in.Ref)
	if err != nil {
		return "", err
	}
	since, err := refArg(in.Since)
	if err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	read := 0
	for i, p := range in.Paths {
		one := in
		one.Path, one.Paths = p, nil
		if m := readPathPattern.FindStringSubmatch(p); m != nil {
			from, _ := strconv.Atoi(m[2])
			to := from
			if m[3] != "" {
				to, _ = strconv.Atoi(m[3])
			}
			if from < 1 || to < from {
				return "", errors.New("el tramo de cada ruta va de menor a mayor, como «ruta:12-30»")
			}
			one.Path, one.Offset, one.Limit = m[1], from, to-from+1
		}
		room := textHistoryOutput - t.b.Len()
		if i > 0 && room < textHistoryOutput/10 {
			t.line("\nNo caben más: pide aparte %s.", t.path(strings.Join(in.Paths[i:], ", ")))
			break
		}
		if i > 0 {
			s.drop() // lo apartado para el archivo anterior
			t.line("")
		}
		var f readFileAnswer
		route := base + "/file" + codeQuery(one.Path, ref, in.Trunk)
		if err := s.get(ctx, route, &f); err != nil {
			big, ok := s.bigImage(ctx, route, one.Path, err)
			if !ok {
				big, err = s.bigText(ctx, route, one.Path, one.Offset, one.Limit, err)
				ok = err == nil
			}
			if !ok {
				var refused *apiError
				if !errors.As(err, &refused) || refused.Status != http.StatusNotFound && refused.Status != http.StatusUnprocessableEntity {
					return "", err
				}
				t.line("%s: %s", t.path(one.Path), refused.Message)
				continue
			}
			f = big
		}
		read++
		if ref == "" && f.Tx > 0 {
			ref = strconv.FormatUint(f.Tx, 10) // lo que entre mientras tanto no mezcla dos puntas
		}
		same, err := s.unchanged(ctx, base, one.Path, since, in.Trunk, f)
		if err != nil {
			return "", err
		}
		if same {
			t.unchanged(f, since, in.Trunk)
			continue
		}
		t.readFile(ctx, one, f, room, img)
	}
	if read == 0 {
		return "", errors.New(t.finish())
	}
	return t.finish(), nil
}

// unchanged dice si path es en `since` el mismo que ya se leyó en f. Que entonces no existiera (o no cupiera) es que cambió; los
// demás fallos salen. El permiso lo mira la API en las dos lecturas.
func (s *session) unchanged(ctx context.Context, base, path, since, trunk string, f readFileAnswer) (bool, error) {
	if since == "" || f.Hash == "" {
		return false, nil
	}
	var old readFileAnswer
	route := base + "/file" + codeQuery(path, since, trunk)
	err := s.get(ctx, route, &old)
	if err != nil { // de uno grande basta una línea: trae la huella
		old, err = s.bigText(ctx, route, path, 1, 1, err)
	}
	if err != nil {
		var refused *apiError
		if errors.As(err, &refused) && (refused.Status == http.StatusNotFound || refused.Status == http.StatusUnprocessableEntity) {
			return false, nil
		}
		return false, err
	}
	return old.Hash == f.Hash && old.Executable == f.Executable && old.Kind == f.Kind, nil
}

// unchanged es la respuesta corta de un archivo que no cambió desde el @N que se dijo.
func (t *text) unchanged(f readFileAnswer, since, trunk string) {
	base := ""
	if trunk == "" || trunk == "principal" {
		base = " Para escribirlo, base=" + strconv.FormatUint(f.Tx, 10) + "."
	}
	t.line("%s en @%d: sin cambios desde @%s (%d bytes), no se repite.%s", t.path(f.Path), f.Tx, t.inline(since, 64), f.Size, base)
}

// bigReadLines son las líneas que se piden de un archivo de más de 2 MiB cuando no se dice limit.
const bigReadLines = 2000

// bigText pide por líneas lo que la API no junta en una respuesta (err es su «too_large»); de otro fallo, o de una imagen,
// devuelve err tal cual.
func (s *session) bigText(ctx context.Context, route, file string, offset, limit int, err error) (readFileAnswer, error) {
	var f readFileAnswer
	var refused *apiError
	if !errors.As(err, &refused) || refused.Code != "too_large" {
		return f, err
	}
	switch strings.ToLower(path.Ext(file)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return f, err
	}
	from, count := max(offset, 1), limit
	if count <= 0 || count > bigReadLines {
		count = bigReadLines
	}
	err = s.get(ctx, route+"&lines="+strconv.Itoa(from)+"-"+strconv.Itoa(from+count-1), &f)
	return f, err
}

// readFile escribe un archivo leído: la cabecera, las líneas pedidas (hasta `room` bytes) y por dónde seguir. Una imagen va a img.
func (t *text) readFile(ctx context.Context, in readFileInput, f readFileAnswer, room int, img *seenImages) {
	mode := ""
	if f.Executable {
		mode = ", ejecutable"
	}
	if in.Proposal != 0 {
		t.line("%s como queda con la propuesta #%d, versión %d, sobre @%d (%d bytes%s). No es el tronco: no lo uses de base para write_files.", t.path(f.Path), in.Proposal, f.Version, f.BaseTx, f.Size, mode)
	} else if in.Trunk != "" && in.Trunk != "principal" { // write_files escribe en principal: su base no es de aquí
		t.line("%s en %s@%d (%d bytes%s).", t.path(f.Path), t.inline(in.Trunk, 80), f.Tx, f.Size, mode)
	} else {
		t.line("%s en @%d (%d bytes%s). Para escribirlo, base=%d.", t.path(f.Path), f.Tx, f.Size, mode, f.Tx)
	}
	if f.Target != "" {
		t.open()
		t.line("Enlace simbólico a %s", t.path(f.Target))
		t.close()
		return
	}
	if data, mime, width, height, ok := f.image(); ok {
		t.image(img, data, mime, width, height)
		return
	}
	if f.Encoding == "base64" {
		t.line("Es binario o texto que no está en UTF-8: el contenido no va. Para tenerlo: «jh archivo ver %s %s --a ARCHIVO».", t.inline(in.Project, 140), t.path(f.Path))
		return
	}
	if f.Content == "" && f.FromLine == 0 {
		t.line("Está vacío.")
		return
	}
	body := f.Content
	if !t.raw {
		ext := strings.ToLower(path.Ext(f.Path))
		if md.IsFile(f.Path) {
			ext = ".md"
		}
		if f.FromLine > 0 && (ext == ".md" || ext == ".ipynb") {
			t.line("Es tan grande que va por tramos, y su vista no se calcula a trozos: pide raw=true.")
			return
		}
		switch ext {
		case ".md":
			clean, removed, ok := issues.VisibleText(ctx, body)
			if !ok { // sin saber qué enseña la web no va nada
				t.line("No se pudo comprobar qué enseña la web de este archivo: pide raw=true.")
				return
			}
			body, t.removed = clean, t.removed || removed
			t.line("Markdown como lo enseña su vista; con raw=true, el archivo tal cual.")
		case ".ipynb":
			if nb, err := notebook.Parse([]byte(body)); err == nil {
				t.open()
				t.notebook(nb)
				t.close()
				return
			}
		}
		if clean, removed := md.CopyableText(body); removed {
			body, t.removed = clean, true
		}
	}
	lines := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
	// De un archivo grande llega solo un tramo: skipped son las líneas de delante que no vinieron.
	skipped, total := 0, len(lines)
	if f.FromLine > 0 {
		skipped, total = f.FromLine-1, f.TotalLines
	}
	from := max(in.Offset, 1)
	if from > total {
		t.line("Tiene %d líneas: no hay línea %d.", total, from)
		return
	}
	if in.Column > 0 {
		t.lineRest(in, f, []rune(lines[from-1-skipped]), from, total)
		return
	}
	// Las líneas van sin sangrar, para poder devolverlas en write_files.
	end, size, cut := from-1, 0, false
	last := skipped + len(lines)
	if in.Limit > 0 && in.Limit < last-from+1 {
		last = from - 1 + in.Limit
	}
	t.open()
	for ; end < last; end++ {
		l := lines[end-skipped]
		if size+len(l) > room {
			if end >= from {
				break
			}
			l, cut = clip(l, room/4), true // una línea que no cabe sola
		}
		size += len(l) + 1
		t.line("%s", l)
	}
	t.close()
	t.line("Líneas %d a %d de %d.", from, end, total)
	if cut {
		t.line("La línea %d va cortada: no reescribas el archivo a partir de esta lectura. El resto de ella, con %s.", from, lineRestArgs(in, f, from, room/4))
	}
	if end < total && in.Proposal != 0 {
		t.line("Sigue con offset=%d y proposal=%d (si la versión ya no es la %d, empieza de nuevo).", end+1, in.Proposal, f.Version)
	} else if end < total && in.Trunk != "" && in.Trunk != "principal" {
		t.line("Sigue con offset=%d, ref=%d y trunk=%q.", end+1, f.Tx, in.Trunk)
	} else if end < total {
		t.line("Sigue con offset=%d y ref=%d.", end+1, f.Tx)
	} else if !strings.HasSuffix(f.Content, "\n") {
		t.line("El archivo no termina en salto de línea.")
	}
}

// lineRestArgs son los argumentos de read_file que siguen la línea line desde el carácter column, en la misma versión.
func lineRestArgs(in readFileInput, f readFileAnswer, line, column int) string {
	at := "ref=" + strconv.FormatUint(f.Tx, 10)
	switch {
	case in.Proposal != 0:
		at = "proposal=" + strconv.Itoa(in.Proposal)
	case in.Trunk != "" && in.Trunk != "principal":
		at += " trunk=" + strconv.Quote(in.Trunk)
	}
	return "path=" + strconv.Quote(f.Path) + " offset=" + strconv.Itoa(line) + " column=" + strconv.Itoa(column) + " " + at
}

// lineRest escribe lo que sigue de una línea que no cupo.
func (t *text) lineRest(in readFileInput, f readFileAnswer, line []rune, number, total int) {
	if in.Column >= len(line) {
		t.line("La línea %d tiene %d caracteres: no hay nada desde el %d.", number, len(line), in.Column)
		return
	}
	end := min(in.Column+restChunk, len(line))
	t.open()
	t.line("%s", string(line[in.Column:end]))
	t.close()
	t.line("Trozo de la línea %d, caracteres %d a %d de %d: no reescribas el archivo a partir de esta lectura.", number, in.Column+1, end, len(line))
	switch {
	case end < len(line):
		t.line("Sigue con %s.", lineRestArgs(in, f, number, end))
	case number < total:
		t.line("Fin de la línea. Las siguientes, con offset=%d.", number+1)
	}
}

// listFilesPage es cuántas entradas de una carpeta pide list_files de una vez.
const listFilesPage = 1000

type listFilesInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Path    string `json:"path,omitempty" jsonschema:"carpeta; sin ella, la raíz"`
	Ref     any    `json:"ref,omitempty" jsonschema:"@N o marcador (verde, v1.0); sin él, la punta"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"tronco de una versión que mirar (ref es entonces un @N suyo); sin él, principal"`
	After   string `json:"after,omitempty" jsonschema:"para seguir: el nombre que dijo la respuesta anterior (con su ref)"`
	Changes bool   `json:"changes,omitempty" jsonschema:"true: con cada entrada, quién hizo su último cambio y por qué (solo principal)"`
	textInput
}

func (s *session) listFiles(ctx context.Context, in listFilesInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var tree struct {
		Tx      uint64  `json:"tx"`
		Total   *int    `json:"total"`
		Next    *string `json:"next"`
		Entries []struct {
			Path   string `json:"path"`
			Kind   string `json:"kind"`
			Size   int64  `json:"size"`
			LastTx uint64 `json:"last_tx"`
			Files  int    `json:"files"`
			Last   *struct {
				Agent  string `json:"agent"`
				Human  string `json:"human"`
				Motive string `json:"motive"`
				firmado.Otros
			} `json:"last_change"`
		} `json:"entries"`
	}
	ref, err := refArg(in.Ref)
	if err != nil {
		return "", err
	}
	query := codeQuery(strings.Trim(in.Path, "/"), ref, in.Trunk)
	// Por tramos: una carpeta de decenas de miles no se trae entera para escribir una página.
	more := url.Values{"limit": {strconv.Itoa(listFilesPage)}}
	if in.After != "" {
		more.Set("after", in.After)
	}
	if in.Changes {
		more.Set("changes", "true")
	}
	sep := "?"
	if query != "" {
		sep = "&"
	}
	query += sep + more.Encode()
	if err := s.get(ctx, base+"/tree"+query, &tree); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	total := len(tree.Entries)
	if tree.Total != nil {
		total = *tree.Total
	}
	if len(tree.Entries) == 0 {
		t.line("@%d: nada que listar (%d entradas).", tree.Tx, total)
		return t.finish(), nil
	}
	t.line("@%d, %d entradas:", tree.Tx, total)
	end := 0
	t.open()
	for ; end < len(tree.Entries) && t.b.Len() < textHistoryOutput; end++ {
		e := tree.Entries[end]
		why := ""
		if c := e.Last; c != nil {
			who := c.Junto(c.Agent)
			if c.Human != "" && c.Human != c.Agent {
				who += " de " + c.Human
			}
			why = ": " + t.inline(who, 200) + ", " + t.inline(c.Motive, 200)
		}
		if e.Kind == "dir" {
			count := "archivos"
			if e.Files == 1 {
				count = "archivo"
			}
			t.line("- %s/ (%d %s, @%d)%s", t.path(e.Path), e.Files, count, e.LastTx, why)
			continue
		}
		kind := ""
		if e.Kind == "symlink" {
			kind = ", enlace simbólico"
		}
		t.line("- %s (%d bytes, @%d%s)%s", t.path(e.Path), e.Size, e.LastTx, kind, why)
	}
	t.close()
	switch {
	case end < len(tree.Entries):
		t.line("Sigue con after=%q y ref=%d.", path.Base(tree.Entries[end-1].Path), tree.Tx)
	case tree.Next != nil:
		t.line("Sigue con after=%q y ref=%d.", *tree.Next, tree.Tx)
	}
	return t.finish(), nil
}

// ---- escribir ----

type writeFileIn struct {
	Path          string  `json:"path" jsonschema:"ruta desde la raíz del proyecto"`
	Content       *string `json:"content,omitempty" jsonschema:"contenido completo del archivo, en texto"`
	ContentBase64 *string `json:"content_base64,omitempty" jsonschema:"contenido completo en base64, para binarios; en vez de content"`
	Delete        bool    `json:"delete,omitempty" jsonschema:"true: borrarlo, sin content"`
	Executable    bool    `json:"executable,omitempty"`
	// Edits ahorra mandar el archivo entero para cambiar unas líneas.
	Edits []writeEdit `json:"edits,omitempty" jsonschema:"en vez de content: cambiar trozos del archivo, en orden"`
}

type writeEdit struct {
	Old string `json:"old" jsonschema:"texto que hay ahora, tal cual y con su sangría; tiene que aparecer una sola vez"`
	New string `json:"new" jsonschema:"texto que queda en su lugar; vacío lo quita"`
	All bool   `json:"all,omitempty" jsonschema:"true: cambiar todas las veces que aparezca"`
}

type writeFilesInput struct {
	idemInput
	Project string        `json:"project" jsonschema:"org/proyecto"`
	Base    uint64        `json:"base,omitempty" jsonschema:"el @N en el que leíste los archivos (lo da read_file); se puede omitir si todos van con edits"`
	Motive  string        `json:"motive" jsonschema:"por qué, en una línea: queda en la historia"`
	Notes   string        `json:"notes,omitempty" jsonschema:"notas largas del cambio, en Markdown"`
	Files   []writeFileIn `json:"files,omitempty"`
	// Patch y DryRun: ver parche_aplicar.go de la API.
	Patch        string   `json:"patch,omitempty" jsonschema:"un diff unificado que aplicar en vez de files"`
	DryRun       bool     `json:"dry_run,omitempty" jsonschema:"con patch: solo dice qué cambiaría, sin escribir"`
	AllowSecrets []string `json:"allow_secrets,omitempty" jsonschema:"rutas tomadas por claves que no lo son; si .env, .pem, .key y similares entran lo decide la regla [scan] de jig.toml"`
	// AllowMassDelete: ver move_files.
	AllowMassDelete bool     `json:"allow_mass_delete,omitempty" jsonschema:"confirma un borrado que jig frenó por grande (mass_delete)"`
	Replace         []string `json:"replace,omitempty" jsonschema:"rutas donde confirmas reemplazar casi todo lo que había (likely_clobber)"`
}

func (s *session) writeFiles(ctx context.Context, in writeFilesInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if len(in.Files) == 0 && in.Patch == "" {
		return "", errors.New("di en «files» qué escribir o borrar, o da un «patch»")
	}
	if len(in.Files) > 0 && in.Patch != "" {
		return "", errors.New("«patch» o «files», no los dos")
	}
	body := map[string]any{"base_tx": in.Base, "motive": in.Motive}
	if in.Patch == "" {
		body["files"] = in.Files
	} else {
		body["patch"] = in.Patch
	}
	if in.DryRun {
		body["dry_run"] = true
	}
	if in.Notes != "" {
		body["notes"] = in.Notes
	}
	if len(in.AllowSecrets) > 0 {
		body["allow_secrets"] = in.AllowSecrets
	}
	if in.AllowMassDelete {
		body["allow_mass_delete"] = true
	}
	if len(in.Replace) > 0 {
		body["replace"] = in.Replace
	}
	var out struct {
		Tx           uint64   `json:"tx"`
		URL          string   `json:"url"`
		Pending      bool     `json:"pending_approval"`
		Approval     string   `json:"approval"`
		Proposal     int      `json:"proposal"`
		Already      bool     `json:"already_open"`
		Next         string   `json:"next"`
		CheckSkipped string   `json:"check_skipped"`
		Warnings     []string `json:"warnings"`
		writeNotices
		patchPreviewOut
	}
	if err := s.post(ctx, base+"/commits", body, &out); err != nil {
		// La API nombra su campo y su ruta; aquí el parámetro es «base» y el @N se pide con herramientas.
		var refused *apiError
		if errors.As(err, &refused) && refused.Code == "base_required" {
			return "", errors.New("No se escribió nada: falta «base», el @N en el que leíste los archivos. Lo dice read_file al leerlos («base=N»); " +
				"si solo creas archivos nuevos, vale la punta: el primer @N de list_changes. Repite write_files con base.")
		}
		return "", writeFailure(ctx, err)
	}
	t := newText(ctx, textInput{})
	if out.DryRun {
		t.patchPreview(out.patchPreviewOut)
		return t.finish(), nil
	}
	switch {
	case out.Proposal > 0:
		if out.Already {
			t.line("Ya estaba abierta con esto mismo: no se abrió otra.")
		}
		t.line("No entró al tronco: quedó como propuesta #%d. %s", out.Proposal, out.URL)
		t.line("%s", proposalFollow(out.Proposal))
	case out.Pending:
		t.line("No entró todavía: retenido por la aprobación %s, entra cuando la aprueben. %s", t.inline(out.Approval, 20), out.URL)
		if out.Next != "" { // nombra zonas, que son texto del proyecto
			t.open()
			t.line("%s", t.inline(out.Next, 800))
			t.close()
		}
	default:
		t.line("Entró @%d. %s", out.Tx, out.URL)
	}
	// Los avisos citan rutas y texto del proyecto.
	if out.CheckSkipped != "" || len(out.Warnings) > 0 {
		t.open()
		if out.CheckSkipped != "" {
			t.line("Sin comprobación previa: %s", t.inline(sinCheck(out.CheckSkipped), 300))
		}
		for _, w := range out.Warnings {
			t.line("Aviso: %s", t.inline(w, 300))
		}
		t.close()
	}
	out.lines(t)
	return t.finish(), nil
}

// sinCheck dice en palabras por qué entró sin comprobación previa; un motivo que no conoce sale tal cual.
func sinCheck(reason string) string {
	switch reason {
	case "no_check_declared":
		return "el proyecto no declara ningún check en su jig.toml."
	case "host_only":
		return "el servidor de esta instalación no ejecuta código."
	case "server_exec_off":
		return "la ejecución en el servidor está apagada para este proyecto."
	}
	return reason
}

// proposalFollow dice qué hacer con la propuesta que salió de una herramienta que quería escribir: repetirla igual devuelve la misma.
func proposalFollow(number int) string {
	n := strconv.Itoa(number)
	return "Síguela con get_review (proposal=" + n + ", missing) o wait_for. Para cambiarla no repitas esta herramienta con otros cambios: usa propose_change con proposal=" + n + ", version=1, base_tx y files (el cambio entero)."
}

// writeFailure añade al fallo de una escritura qué archivos lo causaron y en qué punta está el tronco (error.details).
func writeFailure(ctx context.Context, err error) error {
	var refused *apiError
	if !errors.As(err, &refused) {
		return err
	}
	type problem struct {
		Path string   `json:"path"`
		Why  string   `json:"why"`
		Txs  []uint64 `json:"txs"`
	}
	var d struct {
		Tip       uint64    `json:"tip"`
		Problems  []problem `json:"problems"`
		Conflicts []problem `json:"conflicts"`
		Paths     []string  `json:"paths"`
	}
	if len(refused.Details) == 0 || json.Unmarshal(refused.Details, &d) != nil {
		return err
	}
	t := newText(ctx, textInput{})
	t.line("No se escribió nada (%s): %s", refused.Code, refused.Message)
	if len(d.Problems)+len(d.Conflicts)+len(d.Paths) > 0 {
		t.open()
		for _, p := range append(d.Problems, d.Conflicts...) {
			if t.b.Len() >= textHistoryOutput {
				break
			}
			txs := ""
			for _, n := range p.Txs {
				txs += " @" + strconv.FormatUint(n, 10)
			}
			if txs != "" {
				txs = " (lo cambió" + txs + ")"
			}
			where := ""
			if p.Path != "" { // lo hallado en el motivo, la tarea o las notas no es de ningún archivo
				where = t.path(p.Path) + ": "
			}
			t.line("- %s%s%s", where, t.inline(p.Why, 300), txs)
		}
		for _, p := range d.Paths {
			if t.b.Len() >= textHistoryOutput {
				break
			}
			t.line("- %s", t.path(p))
		}
		t.close()
	}
	switch {
	case len(d.Paths) == 0:
	case refused.Code == "likely_clobber":
		t.line("Si de verdad las reemplazas, repite con replace y esas rutas.")
	default:
		t.line("Si esas rutas no llevan claves, repite con allow_secrets y esas rutas; si las llevan, quítalas.")
	}
	if d.Tip > 0 {
		t.line("La punta del tronco es @%d: vuelve a leer los archivos con read_file y repite con base=%d (en move_files y restore_file, base_tx).", d.Tip, d.Tip)
	}
	return errors.New(t.finish())
}

// ---- enlaces puestos a mano ----

type manageLinksInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Change   uint64 `json:"change,omitempty" jsonschema:"número del cambio @N"`
	Issue    int    `json:"issue,omitempty" jsonschema:"número de issue"`
	Proposal int    `json:"proposal,omitempty" jsonschema:"número de propuesta"`
	Target   string `json:"target,omitempty" jsonschema:"para añadir: @12, #7 o proyecto@3 (de la misma organización)"`
	Rel      string `json:"rel,omitempty" jsonschema:"al añadir: relates (por defecto), fixes o follows"`
	Remove   int64  `json:"remove,omitempty" jsonschema:"para quitar: el id que da la lista"`
	textInput
}

func (s *session) manageLinks(ctx context.Context, in manageLinksInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	named := 0
	for _, set := range []bool{in.Change > 0, in.Issue > 0, in.Proposal > 0} {
		if set {
			named++
		}
	}
	if named != 1 {
		return "", errors.New("di exactamente uno: change, issue o proposal")
	}
	if in.Target != "" && in.Remove != 0 {
		return "", errors.New("target añade y remove quita: uno cada vez")
	}
	if in.Remove < 0 {
		return "", errors.New("«remove» es el id que da la lista")
	}
	what, route := "@"+strconv.FormatUint(in.Change, 10), base+"/changes/"+strconv.FormatUint(in.Change, 10)+"/links"
	switch {
	case in.Issue > 0:
		what, route = "#"+strconv.Itoa(in.Issue), base+"/issues/"+strconv.Itoa(in.Issue)+"/links"
	case in.Proposal > 0:
		what, route = "la propuesta "+strconv.Itoa(in.Proposal), base+"/proposals/"+strconv.Itoa(in.Proposal)+"/links"
	}
	var got struct {
		Links []struct {
			ID       int64  `json:"id"`
			Rel      string `json:"rel"`
			Incoming bool   `json:"incoming"`
			Ref      string `json:"ref"`
			Title    string `json:"title"`
		} `json:"links"`
	}
	switch {
	case in.Target != "":
		err = s.post(ctx, route, map[string]any{"target": in.Target, "rel": in.Rel}, &got)
	case in.Remove > 0:
		err = s.call(ctx, http.MethodDelete, route+"/"+strconv.FormatInt(in.Remove, 10), nil, &got)
	default:
		err = s.get(ctx, route, &got)
	}
	if err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	switch {
	case in.Target != "":
		t.line("%s", s.dice("Enlazado."))
	case in.Remove > 0:
		t.line("%s", s.dice("Enlace quitado."))
	}
	if len(got.Links) == 0 {
		t.line(s.dice("%s no tiene enlaces puestos a mano."), what)
		return t.finish(), nil
	}
	t.line(s.dice("Enlaces de %s:"), what)
	t.open()
	for _, l := range got.Links {
		from := ""
		if l.Incoming {
			from = " (puesto desde el otro lado: se quita desde allí)"
		}
		t.line("- [%d] %s %s %s%s", l.ID, t.inline(l.Rel, 20), t.inline(l.Ref, 120), t.inline(l.Title, 200), from)
	}
	t.close()
	return t.finish(), nil
}

// notebookRunes es el tope de texto de un cuaderno entero.
const notebookRunes = 40_000

// cellCost es lo que gasta del tope cada celda o salida aunque venga vacía.
const cellCost = 100

// notebook escribe un cuaderno como su vista: las celdas y sus salidas de texto, con un solo tope para todo el archivo.
func (t *text) notebook(nb *notebook.Notebook) {
	t.line("Cuaderno: van sus celdas y salidas de texto, como en la vista; los metadatos, el HTML y las imágenes no (raw=true: el archivo).")
	left, short := notebookRunes, false
	write := func(s string, markdown bool) bool {
		if left <= 0 {
			return false
		}
		short = short || utf8.RuneCountInString(s) > left
		if markdown {
			t.markdown(s, left)
		} else {
			t.code(s, left)
		}
		left -= cellCost + utf8.RuneCountInString(s)
		return true
	}
	all := nb.Total <= len(nb.Cells)
cells:
	for i, c := range nb.Cells {
		if left <= 0 {
			all = false
			break
		}
		kind := map[string]string{"markdown": "texto", "code": "código"}[c.Type]
		if kind == "" {
			kind = "sin formato"
		}
		t.line("[celda %d: %s]", i+1, kind)
		write(c.Source, c.Type == "markdown")
		for _, o := range c.Outputs {
			out := "(salida que no va aquí)"
			switch o.Kind {
			case notebook.OutText:
				out = o.Text
			case notebook.OutError:
				out = o.Name + ": " + o.Value + "\n" + o.Text
			}
			if !write(out, false) {
				all = false
				break cells
			}
		}
	}
	if !all || short {
		t.line("(el resto del cuaderno no va: ábrelo en el enlace o pide raw=true)")
	}
}
