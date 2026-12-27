package issueimport

// Importar issues desde un archivo CSV (docs/diseno/importar-issues-csv.md): Jira, Linear, GitHub o una hoja de cálculo.
// El archivo es hostil: se acota antes de partirlo (tamaño, columnas y filas), y lo que no cabe o no se entiende se dice,
// fila por fila; nada se recorta en silencio. Los issues entran por el mismo camino que los de GitHub y GitLab (Manager y
// issues.Service.Import): con turno, avance, cancelación, permiso re-comprobado, sin avisos ni menciones.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/encoding/charmap"
	xunicode "golang.org/x/text/encoding/unicode"

	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/md"
	"jighub/internal/textos"
)

// KindCSV es el origen «archivo CSV».
const KindCSV = "csv"

// Topes de un archivo CSV.
const (
	CSVMaxBytes   = 5 << 20 // el archivo tal como llega
	CSVMaxRows    = 5000    // sin contar el encabezado
	CSVMaxColumns = 200
	csvMaxText    = 8 << 20 // ya convertido a UTF-8
	// CSVMemory es lo que se aparta en tope.Heavy mientras se lee un archivo o se calcula su vista previa.
	CSVMemory = 48 << 20

	csvMaxTitle     = 200 // caracteres; uno más largo se guarda entero en el texto
	csvMaxField     = 500 // bytes de autor, estado e identificador
	csvMaxLabelCell = 2000
	csvMaxLabels    = 50 // por issue
	csvMaxLabelName = 50 // caracteres, el de internal/labels
	csvMaxMilestone = 80 // caracteres, el de un hito
	csvMaxAssignees = 10 // por issue
	// Comentarios de una fila: cuántos, lo que pesan juntos y cuántos motivos se escriben de los que no entran. Cada uno,
	// además, lo mismo que el texto del issue.
	csvMaxComments     = 100
	csvMaxCommentBytes = 256 << 10
	csvMaxRowNotes     = 5
	csvShownPeople     = 100 // asignados distintos que se pueden emparejar a mano
	csvShownNotes      = 100
	csvSample          = 10
	csvShownStates     = 20
	csvShownTypes      = 20
	csvUploadTTL       = time.Hour
	csvUploadsBudget   = 48 << 20 // lo que pueden pesar juntos los archivos a la espera
	// El pie con la procedencia cabe de sobra en esto.
	csvFootRoom = 2 << 10
)

// ErrCSV es un archivo que no se puede usar; su texto dice por qué.
var ErrCSV = errors.New("archivo CSV no válido")

func csvErr(say Frase) error { return newErr(ErrCSV, say) }

// CSVFile es un archivo subido y ya comprobado, a la espera de que se elijan las columnas. No cambia después de leerse.
type CSVFile struct {
	ID        string
	ProjectID uuid.UUID
	ByID      uuid.UUID
	Name      string
	Encoding  string // UTF-8 | UTF-16 | Windows-1252
	Header    []string
	Rows      int // filas con datos
	Empty     int // filas sin nada
	comma     rune
	text      []byte
	at        time.Time
}

// Separator dice con qué se separan las columnas.
func (f *CSVFile) Separator() string { return Frase(f.SeparatorIn).es() }

// SeparatorIn es Separator en la lengua de quien mira.
func (f *CSVFile) SeparatorIn(ctx context.Context) string {
	switch f.comma {
	case ';':
		return textos.IssuesICsvPuntoYComa.T(ctx)
	case '\t':
		return textos.IssuesICsvTabulador.T(ctx)
	}
	return textos.IssuesICsvComa.T(ctx)
}

// ReadCSV comprueba un archivo y lo deja listo para elegir columnas.
func ReadCSV(name string, data []byte) (*CSVFile, error) {
	text, enc, err := decodeCSV(data)
	if err != nil {
		return nil, err
	}
	name = strings.ReplaceAll(cleanLine(Clip(strings.ToValidUTF8(name, ""), 100)), "`", "'")
	if name == "" {
		name = "archivo.csv"
	}
	f := &CSVFile{Name: name, Encoding: enc, comma: sniffComma(text), text: text}
	if err := csvShape(text, byte(f.comma)); err != nil {
		return nil, err
	}
	recs, err := f.records()
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 {
		return nil, csvErr(textos.IssuesICsvVacio.T)
	}
	named := false
	for i, h := range recs[0] {
		h = cleanLine(Clip(h, 200))
		if h == "" {
			h = "Columna " + strconv.Itoa(i+1)
		} else {
			named = true
		}
		f.Header = append(f.Header, h)
	}
	if !named {
		return nil, csvErr(textos.IssuesICsvSinNombres.T)
	}
	for _, r := range recs[1:] {
		if blankRecord(r) {
			f.Empty++
		} else {
			f.Rows++
		}
	}
	if f.Rows == 0 {
		return nil, csvErr(textos.IssuesICsvSoloEncabezado.T)
	}
	return f, nil
}

func decodeCSV(data []byte) ([]byte, string, error) {
	if len(data) > CSVMaxBytes {
		return nil, "", csvErr(say1(textos.IssuesICsvGrande, CSVMaxBytes>>20))
	}
	if bytes.HasPrefix(data, []byte("PK\x03\x04")) {
		return nil, "", csvErr(textos.IssuesICsvEsExcel.T)
	}
	enc := "UTF-8"
	var err error
	switch {
	case bytes.HasPrefix(data, []byte{0xef, 0xbb, 0xbf}):
		data = data[3:]
		if !utf8.Valid(data) {
			return nil, "", csvErr(textos.IssuesICsvNoUTF8.T)
		}
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}), bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		enc = "UTF-16"
		data, err = xunicode.UTF16(xunicode.LittleEndian, xunicode.ExpectBOM).NewDecoder().Bytes(data)
	case !utf8.Valid(data):
		enc = "Windows-1252"
		data, err = charmap.Windows1252.NewDecoder().Bytes(data)
	}
	if err != nil {
		return nil, "", csvErr(textos.IssuesICsvCodificacion.T)
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return nil, "", csvErr(textos.IssuesICsvNoTexto.T)
	}
	if len(data) > csvMaxText {
		return nil, "", csvErr(textos.IssuesICsvTextoGrande.T)
	}
	if bytes.IndexByte(data, '\n') < 0 { // finales de línea de Mac antiguo
		data = bytes.ReplaceAll(data, []byte{'\r'}, []byte{'\n'})
	}
	return data, enc, nil
}

// sniffComma mira en el encabezado, fuera de comillas, qué separa las columnas.
func sniffComma(text []byte) rune {
	var commas, semis, tabs int
	quoted := false
scan:
	for _, c := range text {
		switch {
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == ',':
			commas++
		case c == ';':
			semis++
		case c == '\t':
			tabs++
		case c == '\n':
			break scan
		}
	}
	switch {
	case semis > commas && semis >= tabs:
		return ';'
	case tabs > commas && tabs > semis:
		return '\t'
	}
	return ','
}

// csvShape cuenta columnas y filas sin construir nada: una línea de millones de separadores no llega a encoding/csv.
func csvShape(text []byte, comma byte) error {
	fields, rows := 1, 0
	quoted, start, empty := false, true, true
	for i := 0; i < len(text); i++ {
		c := text[i]
		if quoted {
			if c == '"' {
				if i+1 < len(text) && text[i+1] == '"' {
					i++
				} else {
					quoted = false
				}
			}
			continue
		}
		switch {
		case c == '"' && start:
			quoted, start, empty = true, false, false
		case c == comma:
			fields++
			start, empty = true, false
			if fields > CSVMaxColumns {
				return csvErr(say1(textos.IssuesICsvColumnas, CSVMaxColumns))
			}
		case c == '\n':
			if !empty {
				rows++
			}
			fields, start, empty = 1, true, true
		case c == '\r' && i+1 < len(text) && text[i+1] == '\n':
		default:
			start, empty = false, false
		}
	}
	if !empty {
		rows++
	}
	if rows > CSVMaxRows+1 {
		return csvErr(say2(textos.IssuesICsvFilas, rows-1, CSVMaxRows))
	}
	return nil
}

// records parte el archivo. Con las comillas rotas no se sabe dónde acaba cada fila: se rechaza entero, diciendo dónde.
func (f *CSVFile) records() ([][]string, error) {
	rd := csv.NewReader(bytes.NewReader(f.text))
	rd.Comma = f.comma
	rd.FieldsPerRecord = -1
	var out [][]string
	for {
		rec, err := rd.Read()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			var pe *csv.ParseError
			if errors.As(err, &pe) {
				return nil, csvErr(say2(textos.IssuesICsvComillas, pe.StartLine, pe.Line))
			}
			return nil, csvErr(textos.IssuesICsvIlegible.T)
		}
		out = append(out, rec)
	}
}

func blankRecord(r []string) bool {
	for _, c := range r {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

// cleanLine deja un texto en una línea, sin caracteres de control ni los que cambian la dirección de la escritura.
func cleanLine(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
			return -1
		case unicode.IsControl(r):
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func cleanText(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

// ---------- columnas ----------

// CSVMapping dice qué columna (desde 0) es cada cosa; -1 es ninguna.
type CSVMapping struct {
	Title, Body, Status, Milestone, Date, Author, ID int
	Type                                             int
	Labels                                           []int
	// Closed son las columnas de la fecha de cierre (Linear trae «Completed» y «Canceled»): vale la primera con dato.
	Closed, Assignees, Comments []int
	// Estimates son las columnas de la estimación (puntos o talla); vale la primera con dato. Es una lista, y no una columna
	// suelta, porque el valor cero de un número sería la columna 0.
	Estimates []int
	// Dues son las columnas de la fecha límite; vale la primera con dato.
	Dues []int
	// Parents son las columnas del padre (vale la primera que nombre otra fila); Blockers, quién bloquea a la fila; Blocks,
	// a quién bloquea ella (csv_relaciones.go).
	Parents, Blockers, Blocks []int
	// People es lo que quien importa emparejó a mano: asignado tal como viene en el archivo → handles de aquí (vacío: se
	// queda como texto). Lo que no está aquí solo se asigna si es, entero, el handle de un miembro.
	People map[string]string
}

// CSVMaxPeople es cuántos asignados distintos se enseñan para emparejar.
const CSVMaxPeople = csvShownPeople

// Encabezados habituales de Jira, Linear, GitHub y hojas de cálculo, en orden de preferencia.
var (
	csvTitleNames     = []string{"summary", "title", "título", "titulo", "asunto", "subject", "name"}
	csvBodyNames      = []string{"description", "body", "descripción", "descripcion", "cuerpo"}
	csvStatusNames    = []string{"status", "state", "estado"}
	csvLabelNames     = []string{"labels", "label", "etiquetas", "tags"}
	csvMilestoneNames = []string{"fix version/s", "fix versions", "fix version", "milestone", "milestone title", "milestonetitle", "project milestone", "hito", "cycle name", "sprint"}
	csvDateNames      = []string{"created", "created at", "createdat", "created_at", "creation date", "creado_utc", "fecha de creación", "fecha de creacion", "fecha", "date"}
	// «Issue Type» es Jira; «Work Item Type», Azure DevOps; «Tracker», Redmine; «tipo», la descarga en CSV de jighub.
	csvTypeNames   = []string{"issue type", "issuetype", "issue_type", "work item type", "tipo de issue", "tipo_issue", "tipo", "type", "tracker"}
	csvAuthorNames = []string{"reporter", "creator", "author", "author.login", "user.login", "autor"}
	csvIDNames     = []string{"issue key", "key", "id", "number", "issue id", "número", "numero"}
	// Jira pone «Resolved»; Linear, «Completed» y «Canceled»; GitHub, «closedAt». «Closed» a secas suele ser un sí o no.
	csvClosedNames   = []string{"resolved", "resolution date", "resolved at", "closed at", "closedat", "closed_at", "closed date", "completed", "completed at", "canceled", "canceled at", "cancelled at", "cerrado_utc", "fecha de cierre"}
	csvAssigneeNames = []string{"assignee", "assignees", "assignee.login", "assigned to", "asignado", "asignados", "asignado a"}
	// Jira pone «Story Points» (o «Custom field (Story Points)»); Linear, «Estimate»; «estimacion», la descarga en CSV de jighub.
	csvEstimateNames = []string{"estimacion", "estimación", "estimate", "story points", "story point estimate", "custom field (story points)", "custom field (story point estimate)", "points", "puntos"}
	// Jira y Linear ponen «Due date»; «vence», la descarga en CSV de jighub.
	csvDueNames = []string{"vence", "due date", "due_date", "duedate", "due", "fecha límite", "fecha limite", "fecha de vencimiento", "target date"}
	// Jira repite «Comment», una columna por comentario. «Comments» en plural suele ser la cuenta.
	csvCommentNames = []string{"comment", "comentario"}
)

// Propose elige las columnas por sus encabezados.
func (f *CSVFile) Propose() CSVMapping {
	first := func(names []string) int {
		for _, n := range names {
			for i, h := range f.Header {
				if strings.EqualFold(h, n) {
					return i
				}
			}
		}
		return -1
	}
	m := CSVMapping{
		Title: first(csvTitleNames), Body: first(csvBodyNames), Status: first(csvStatusNames), Milestone: first(csvMilestoneNames),
		Date: first(csvDateNames), Author: first(csvAuthorNames), ID: first(csvIDNames),
		Type: first(csvTypeNames),
	}
	all := func(names []string) (out []int) {
		for i, h := range f.Header {
			if slices.Contains(names, strings.ToLower(h)) {
				out = append(out, i)
			}
		}
		return out
	}
	m.Labels = all(csvLabelNames) // Jira repite la columna Labels, una por etiqueta
	m.Closed, m.Assignees, m.Comments = all(csvClosedNames), all(csvAssigneeNames), all(csvCommentNames)
	m.Estimates = all(csvEstimateNames)
	m.Dues = all(csvDueNames)
	m.Parents, m.Blockers, m.Blocks = all(csvParentNames), all(csvBlockerNames), all(csvBlocksNames)
	return m
}

// ---------- la descarga de jighub ----------

// csvOwnHeader son encabezados que juntos solo pone la descarga en CSV de la lista de issues de jighub.
var csvOwnHeader = []string{"numero", "titulo", "estado", "clase", "columna", "creado_utc", "cerrado_utc", "direccion"}

// ownDownload devuelve dónde están «clase» y «columna» si el archivo es la descarga de jighub; ok es false con cualquier otro.
func (f *CSVFile) ownDownload() (class, column int, ok bool) {
	at := map[string]int{}
	for i, h := range f.Header {
		at[strings.ToLower(h)] = i
	}
	for _, n := range csvOwnHeader {
		if _, has := at[n]; !has {
			return -1, -1, false
		}
	}
	return at["clase"], at["columna"], true
}

// csvUnquote quita la comilla que la descarga pone delante de lo que una hoja de cálculo leería como fórmula.
func csvUnquote(s string) string {
	if len(s) > 1 && s[0] == '\'' && strings.IndexByte("=+-@\t\r", s[1]) >= 0 {
		return s[1:]
	}
	return s
}

// ---------- filas ----------

type csvRow struct {
	num                                 int // como la ve una hoja de cálculo: el encabezado es la 1
	bad                                 string
	source                              string // clave para no duplicar (issue_imports.source)
	title, body, status, author, origin string
	kind                                string // el tipo de issue que dice el archivo
	class, column                       string // clase, solo en la descarga de jighub, y columna del tablero
	priority                            string // la prioridad que dice el archivo; queda en la nota al pie
	attachments                         string // enlaces a los adjuntos, uno por línea (csv_jira.go)
	estimate                            *int32 // en puntos; nil: sin estimar
	due                                 string // fecha límite AAAA-MM-DD; vacía: sin ella
	open                                bool
	reason                              string
	labels                              []string
	milestone                           string
	created                             time.Time // cero: sin fecha
	closed                              time.Time // cero: sin fecha de cierre
	assignees                           []string  // como vienen en el archivo
	comments                            []csvComment
	notes                               []string // lo que no entra de una fila que sí entra
	said                                sayings  // bad y notes en la lengua de quien mira
	moreNotes                           int
	links                               []csvLink         // relaciones con otras filas
	people                              map[string]string // CSVMapping.People
}

type csvComment struct {
	num    int // cuál de la fila es, desde 1: con él se reconoce
	author string
	body   string
	at     time.Time // cero: sin fecha
}

func (r *csvRow) note(why Frase) {
	if len(r.notes) < csvMaxRowNotes {
		r.notes = append(r.notes, r.said.add(why))
	} else {
		r.moreNotes++
	}
}

// splitPeople parte una celda de asignados por «;», «|», saltos de línea y comas pegadas («ana,bea»). Con espacio tras la
// coma no se parte: «Pérez, Juan» es una persona y no dos.
func splitPeople(v string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(v, func(r rune) bool { return r == ';' || r == '|' || r == '\n' || r == '\r' }) {
		list := []string{part}
		if !strings.Contains(part, ", ") && !strings.Contains(part, " ,") {
			list = strings.Split(part, ",")
		}
		for _, p := range list {
			if p = cleanLine(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

// SplitHandles parte lo que se escribe a mano al emparejar: uno o varios handles.
func SplitHandles(v string) []string {
	return strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ';' || unicode.IsSpace(r) })
}

// splitComment entiende la celda de Jira, «fecha;autor;texto». Si no empieza por una fecha, toda la celda es el texto.
func splitComment(cell string, monthFirst bool, now time.Time) (author, body string, at time.Time) {
	if p := strings.SplitN(cell, ";", 3); len(p) == 3 {
		if t, ok := parseCSVDate(strings.TrimSpace(p[0]), monthFirst, now); ok {
			return Clip(cleanLine(p[1]), maxName), cleanText(p[2]), t
		}
	}
	return "", cleanText(cell), time.Time{}
}

type csvTable struct {
	rows          []csvRow
	unknownStates []string
	monthFirst    bool
	slashDates    bool // hay fechas como 03/04/2024
	ambiguous     bool // y ninguna dice si va primero el día o el mes
	links         int  // relaciones entre filas
}

var (
	slashDate = regexp.MustCompile(`^(\d{1,2})[/.\-](\d{1,2})[/.\-](\d{4}|\d{2})(?:[ T](\d{1,2}):(\d{2})(?::(\d{2}))?(?: ?([AaPp])\.?[Mm]\.?)?)?$`)
	globalID  = regexp.MustCompile(`^(?:[A-Za-z][A-Za-z0-9]{0,15}-[0-9]+|https?://.+)$`)
)

var csvDateLayouts = []string{
	time.RFC3339Nano, "2006-01-02T15:04:05Z0700", "2006-01-02T15:04:05", "2006-01-02 15:04:05 -0700", "2006-01-02 15:04:05 MST",
	"2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02", "2006/01/02 15:04", "2006/01/02",
	"2/Jan/06 3:04 PM", "2/Jan/06 15:04", "2/Jan/2006 3:04 PM", "2/Jan/2006 15:04", "2/Jan/06", "2/Jan/2006",
	"Jan 2, 2006", "January 2, 2006", "2 Jan 2006", "Mon Jan 02 2006 15:04:05 GMT-0700",
}

// parseCSVDate entiende una fecha; sin zona es UTC.
func parseCSVDate(s string, monthFirst bool, now time.Time) (time.Time, bool) {
	if i := strings.Index(s, " ("); i > 0 && strings.HasSuffix(s, ")") { // Linear: «… GMT+0000 (GMT)»
		s = s[:i]
	}
	var t time.Time
	ok := false
	if m := slashDate.FindStringSubmatch(s); m != nil {
		a, _ := strconv.Atoi(m[1])
		b, _ := strconv.Atoi(m[2])
		y, _ := strconv.Atoi(m[3])
		if len(m[3]) == 2 {
			y += 2000
		}
		day, month := a, b
		if monthFirst {
			day, month = b, a
		}
		h, _ := strconv.Atoi(m[4])
		mi, _ := strconv.Atoi(m[5])
		sec, _ := strconv.Atoi(m[6])
		if m[7] != "" {
			if h < 1 || h > 12 {
				return t, false
			}
			h %= 12
			if strings.EqualFold(m[7], "p") {
				h += 12
			}
		}
		t = time.Date(y, time.Month(month), day, h, mi, sec, 0, time.UTC)
		ok = t.Day() == day && int(t.Month()) == month && h < 24 && mi < 60 && sec < 60
	} else {
		for _, l := range csvDateLayouts {
			if v, err := time.Parse(l, s); err == nil {
				t, ok = v.UTC(), true
				break
			}
		}
	}
	if !ok || t.Year() < 1970 || t.After(now.Add(48*time.Hour)) {
		return time.Time{}, false
	}
	return t, true
}

var (
	csvOpenStates = []string{"", "open", "opened", "to do", "todo", "backlog", "in progress", "in review", "triage", "unstarted", "started", "reopened", "new", "ready", "blocked",
		"selected for development", "in development", "abierto", "abierta", "pendiente", "en curso", "en progreso", "nuevo", "nueva"}
	csvDoneStates = []string{"closed", "done", "resolved", "complete", "completed", "fixed", "shipped", "released", "merged",
		"cerrado", "cerrada", "hecho", "hecha", "resuelto", "resuelta", "terminado", "terminada", "completado", "completada"}
	csvDroppedStates = []string{"canceled", "cancelled", "won't do", "wont do", "won't fix", "wont fix", "wontfix", "duplicate", "declined", "rejected", "not planned", "not_planned",
		"invalid", "cannot reproduce", "cancelado", "cancelada", "descartado", "descartada", "duplicado", "duplicada"}
)

// csvState traduce un estado de origen. known es false con uno que no se conoce, que entra abierto.
func csvState(s string) (open bool, reason string, known bool) {
	s = strings.ReplaceAll(strings.ToLower(s), "’", "'")
	// Así escribe los cerrados la descarga de jighub: «Cerrado · resuelto», «Cerrado · duplicado de #3».
	if why, ok := strings.CutPrefix(s, "cerrado · "); ok {
		switch {
		case why == "resuelto":
			return false, issues.Resolved, true
		case why == "no se hará", strings.HasPrefix(why, "duplicado"):
			return false, issues.NotPlanned, true
		}
	}
	switch {
	case slices.Contains(csvDoneStates, s):
		return false, issues.Resolved, true
	case slices.Contains(csvDroppedStates, s):
		return false, issues.NotPlanned, true
	}
	return true, "", slices.Contains(csvOpenStates, s)
}

// table convierte el archivo en filas según las columnas elegidas.
func (f *CSVFile) table(m CSVMapping, now time.Time) (csvTable, error) {
	var t csvTable
	if m.Title < 0 || m.Title >= len(f.Header) {
		return t, csvErr(textos.IssuesICsvEligeTitulo.T)
	}
	recs, err := f.records()
	if err != nil {
		return t, err
	}
	classAt, columnAt, ours := f.ownDownload()
	cell := func(r []string, col int) string {
		if col < 0 || col >= len(r) {
			return ""
		}
		if ours {
			return csvUnquote(r[col])
		}
		return r[col]
	}
	// El orden de día y mes se decide mirando toda la columna.
	var dayHigh, monthHigh bool
	look := func(v string) {
		if s := slashDate.FindStringSubmatch(strings.TrimSpace(v)); s != nil {
			t.slashDates = true
			a, _ := strconv.Atoi(s[1])
			b, _ := strconv.Atoi(s[2])
			dayHigh = dayHigh || a > 12
			monthHigh = monthHigh || b > 12
		}
	}
	for _, r := range recs[1:] {
		look(cell(r, m.Date))
		for _, col := range m.Closed {
			look(cell(r, col))
		}
		for _, col := range m.Dues {
			look(cell(r, col))
		}
		for _, col := range m.Comments {
			date, _, _ := strings.Cut(cell(r, col), ";")
			look(date)
		}
	}
	t.monthFirst = monthHigh && !dayHigh
	t.ambiguous = t.slashDates && !monthHigh && !dayHigh
	seen := map[string]int{}
	unknown := map[string]bool{}
	var refs []csvRefs // en el orden de t.rows
	priorityAt := slices.IndexFunc(f.Header, func(h string) bool { return strings.EqualFold(h, "priority") || strings.EqualFold(h, "prioridad") })
	resolutionAt := slices.IndexFunc(f.Header, func(h string) bool { return strings.EqualFold(h, "resolution") || strings.EqualFold(h, "resolución") })
	for n, r := range recs[1:] {
		if blankRecord(r) {
			continue
		}
		row := csvRow{num: n + 2, open: true, attachments: csvAttachments(f, r)}
		fail := func(why Frase) {
			if row.bad == "" {
				row.bad = row.said.add(why)
			}
		}
		if len(r) > len(f.Header) && !blankRecord(r[len(f.Header):]) {
			fail(textos.IssuesICsvMasCeldas.T)
		}
		title := cleanLine(cell(r, m.Title))
		body := cleanText(cell(r, m.Body))
		row.status = cleanLine(cell(r, m.Status))
		if p := cleanLine(cell(r, priorityAt)); len(p) <= csvMaxField && !strings.EqualFold(p, "no priority") && !strings.EqualFold(p, "none") {
			row.priority = p
		}
		row.author = cleanLine(cell(r, m.Author))
		row.origin = cleanLine(cell(r, m.ID))
		row.kind = issues.CleanTypeName(cell(r, m.Type))
		if ours {
			row.class = strings.ToLower(cleanLine(cell(r, classAt)))
			switch strings.ToLower(cleanLine(cell(r, columnAt))) {
			case "en curso":
				row.column = "doing"
			case "para revisar":
				row.column = "review"
			}
		}
		for _, field := range []struct {
			name idioma.Texto
			v    string
		}{{textos.IssuesICsvElAutor, row.author}, {textos.IssuesICsvElEstado, row.status}, {textos.IssuesICsvElIdentificador, row.origin}} {
			if len(field.v) > csvMaxField {
				name := field.name
				fail(func(ctx context.Context) string { return textos.IssuesICsvCampoGrande.T(ctx, name.T(ctx), csvMaxField) })
			}
		}
		rawDate := cleanLine(cell(r, m.Date))
		if title == "" {
			fail(textos.IssuesICsvSinTitulo.T)
		}
		if len(title)+len(body) > conv.MaxBody-csvFootRoom {
			fail(say1(textos.IssuesICsvTituloYTexto, (conv.MaxBody-csvFootRoom)>>10))
		}
		var key string
		switch {
		case row.origin == "":
			key = "texto\x00" + title + "\x00" + body + "\x00" + rawDate
		case globalID.MatchString(row.origin): // ABC-12 o una dirección: basta
			key = "id\x00" + row.origin
		default: // un número suelto se repite entre hojas distintas
			key = "id\x00" + row.origin + "\x00" + title
		}
		sum := sha256.Sum256([]byte(key))
		row.source = "csv:" + hex.EncodeToString(sum[:20])
		if row.bad == "" {
			if prev, ok := seen[row.source]; ok {
				fail(say1(textos.IssuesICsvRepetida, prev))
			}
		}
		if row.bad == "" {
			if runes := []rune(title); len(runes) > csvMaxTitle {
				body = strings.TrimSpace("Título completo: " + title + "\n\n" + body)
				title = strings.TrimSpace(string(runes[:csvMaxTitle]))
			}
			row.title, row.body = title, body
		} else {
			row.title = Clip(title, 200)
		}
		for _, col := range m.Closed {
			v := cleanLine(cell(r, col))
			if v == "" {
				continue
			}
			when, ok := parseCSVDate(v, t.monthFirst, now)
			if !ok {
				fail(say1(textos.IssuesICsvFechaCierre, Clip(v, 60)))
			}
			row.closed = when
			break
		}
		if row.bad == "" {
			var known bool
			row.open, row.reason, known = csvState(row.status)
			if !known && len(unknown) < csvShownStates && !unknown[row.status] {
				unknown[row.status] = true
				t.unknownStates = append(t.unknownStates, row.status)
			}
			// Sin estado, una fecha de cierre ya dice que está cerrado. Con un estado abierto, manda el estado.
			if row.status == "" && !row.closed.IsZero() {
				row.open, row.reason = false, issues.Resolved
			}
			if !row.open && csvDropped(cleanLine(cell(r, resolutionAt))) {
				row.reason = issues.NotPlanned
			}
			if row.open {
				row.closed = time.Time{}
				if row.column == "" { // «In Progress», «In Review»… de Jira o Linear
					row.column = labelColumns[strings.ToLower(row.status)]
				}
			}
		}
		for _, col := range m.Estimates {
			v := cleanLine(cell(r, col))
			if v == "" {
				continue
			}
			if n, ok := issues.EstimateValue(v); ok {
				points := int32(n)
				row.estimate = &points
			} else {
				row.note(say1(textos.IssuesICsvEstimacion, Clip(v, 20)))
			}
			break
		}
		for _, col := range m.Dues {
			v := cleanLine(cell(r, col))
			if v == "" {
				continue
			}
			// Una fecha límite puede estar lejos en el futuro, al contrario que las de apertura y cierre.
			if when, ok := parseCSVDate(v, t.monthFirst, now.AddDate(50, 0, 0)); ok {
				row.due = when.Format(time.DateOnly)
			} else {
				row.note(say1(textos.IssuesICsvFechaLimite, Clip(v, 20)))
			}
			break
		}
		for _, col := range m.Assignees {
			for _, name := range splitPeople(cell(r, col)) {
				if ours {
					name = strings.TrimSuffix(name, " (agente)")
				}
				switch {
				case slices.Contains(row.assignees, name):
				case len(name) > maxName:
					fail(say1(textos.IssuesICsvAsignadoGrande, maxName))
				case len(row.assignees) >= csvMaxAssignees:
					fail(say1(textos.IssuesICsvMuchosAsignados, csvMaxAssignees))
				default:
					row.assignees = append(row.assignees, name)
				}
			}
		}
		num, size := 0, 0
		for _, col := range m.Comments {
			raw := cell(r, col)
			if strings.TrimSpace(raw) == "" {
				continue
			}
			num++
			author, text, at := splitComment(raw, t.monthFirst, now)
			skip := func(why Frase) {
				n := num
				row.note(func(ctx context.Context) string { return textos.IssuesICsvComentario.T(ctx, n, why(ctx)) })
			}
			switch {
			case text == "":
				skip(textos.IssuesICsvSinTexto.T)
			case len(text) > conv.MaxBody-csvFootRoom:
				skip(say1(textos.IssuesICsvPasaKiB, (conv.MaxBody-csvFootRoom)>>10))
			case len(row.comments) >= csvMaxComments:
				skip(say1(textos.IssuesICsvMaxComentarios, csvMaxComments))
			case size+len(text) > csvMaxCommentBytes:
				skip(say1(textos.IssuesICsvComentariosGrandes, csvMaxCommentBytes>>10))
			default:
				size += len(text)
				row.comments = append(row.comments, csvComment{num: num, author: author, body: text, at: at})
			}
		}
		for _, col := range m.Labels {
			v := cell(r, col)
			if len(v) > csvMaxLabelCell {
				fail(say1(textos.IssuesICsvEtiquetasGrandes, csvMaxLabelCell))
				break
			}
			for _, l := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ';' || r == '|' || r == '\n' }) {
				l = cleanLine(l)
				switch {
				case l == "" || slices.Contains(row.labels, l):
				case utf8.RuneCountInString(l) > csvMaxLabelName:
					fail(say1(textos.IssuesICsvEtiquetaLarga, csvMaxLabelName))
				case len(row.labels) >= csvMaxLabels:
					fail(say1(textos.IssuesICsvMuchasEtiquetas, csvMaxLabels))
				default:
					row.labels = append(row.labels, l)
				}
			}
		}
		row.milestone = cleanLine(cell(r, m.Milestone))
		if utf8.RuneCountInString(row.milestone) > csvMaxMilestone {
			fail(say1(textos.IssuesICsvHitoLargo, csvMaxMilestone))
			row.milestone = ""
		}
		if rawDate != "" {
			v, ok := parseCSVDate(rawDate, t.monthFirst, now)
			if !ok {
				fail(say1(textos.IssuesICsvFecha, Clip(rawDate, 60)))
			}
			row.created = v
		}
		if row.bad == "" {
			seen[row.source] = row.num
		}
		refs = append(refs, f.refsOf(&row, m, func(col int) string { return cell(r, col) }))
		t.rows = append(t.rows, row)
	}
	t.linkRows(refs)
	return t, nil
}

// ---------- vista previa ----------

// CSVFailure es una fila que no entrará y por qué.
type CSVFailure struct {
	Row    int
	Reason string
}

// CSVSample es una fila tal como entrará.
type CSVSample struct {
	Row                                          int
	Title, Body, Labels, Milestone, Date, Author string
	Origin                                       string
	Open                                         bool
	Closed, Assignees, Estimate, Due             string
	Comments                                     int
}

// CSVPerson es un asignado del archivo y cuántas filas lo llevan.
type CSVPerson struct {
	Name string
	Rows int
}

// CSVPreview es lo que pasaría al importar con unas columnas.
type CSVPreview struct {
	Ready, Closed int
	Failed        []CSVFailure
	Sample        []CSVSample
	UnknownStates []string
	DateNote      string
	// Types son los tipos distintos de las filas que entrarán (como mucho csvShownTypes); OtherTyped, las filas con otros.
	Types      []CSVType
	OtherTyped int
	// Comments es cuántos comentarios entrarán. Notes, lo que no entra de filas que sí entran (como mucho csvShownNotes,
	// de NotesTotal). People, los asignados distintos (como mucho csvShownPeople; OtherPeople, las veces que salen otros).
	Comments    int
	Notes       []CSVFailure
	NotesTotal  int
	People      []CSVPerson
	OtherPeople int
	// Relations es cuántas relaciones (padre y bloqueos) hay entre filas que entrarán.
	Relations int
	said      sayings
}

// Said es s, un Reason o la DateNote de la vista previa, en la lengua de quien mira.
func (p CSVPreview) Said(ctx context.Context, s string) string { return p.said.in(ctx, s) }

func (p *CSVPreview) keep(from sayings, s string) {
	if f, ok := from[s]; ok {
		p.said.add(f)
	}
}

// CSVType es un tipo de issue del archivo y cuántas filas lo llevan.
type CSVType struct {
	Name string
	Rows int
}

// Preview calcula la vista previa. No mira lo que ya hay en el proyecto.
func (f *CSVFile) Preview(m CSVMapping, now time.Time) (CSVPreview, error) {
	t, err := f.table(m, now)
	if err != nil {
		return CSVPreview{}, err
	}
	p := CSVPreview{UnknownStates: t.unknownStates, Relations: t.links}
	switch {
	case t.ambiguous:
		p.DateNote = p.said.add(textos.IssuesICsvFechasDMA.T)
	case t.slashDates && t.monthFirst:
		p.DateNote = p.said.add(textos.IssuesICsvFechasMDA.T)
	case t.slashDates:
		p.DateNote = p.said.add(textos.IssuesICsvFechasDMA.T)
	}
	for _, r := range t.rows {
		if r.bad != "" {
			p.Failed = append(p.Failed, CSVFailure{Row: r.num, Reason: r.bad})
			p.keep(r.said, r.bad)
			continue
		}
		p.Ready++
		if !r.open {
			p.Closed++
		}
		p.Comments += len(r.comments)
		p.NotesTotal += len(r.notes) + r.moreNotes
		for _, why := range r.notes {
			if len(p.Notes) < csvShownNotes {
				p.Notes = append(p.Notes, CSVFailure{Row: r.num, Reason: why})
				p.keep(r.said, why)
			}
		}
		for _, name := range r.assignees {
			at := slices.IndexFunc(p.People, func(x CSVPerson) bool { return x.Name == name })
			switch {
			case at >= 0:
				p.People[at].Rows++
			case len(p.People) < csvShownPeople:
				p.People = append(p.People, CSVPerson{Name: name, Rows: 1})
			default:
				p.OtherPeople++
			}
		}
		if r.kind != "" {
			at := slices.IndexFunc(p.Types, func(x CSVType) bool { return strings.EqualFold(x.Name, r.kind) })
			switch {
			case at >= 0:
				p.Types[at].Rows++
			case len(p.Types) < csvShownTypes:
				p.Types = append(p.Types, CSVType{Name: r.kind, Rows: 1})
			default:
				p.OtherTyped++
			}
		}
		if len(p.Sample) < csvSample {
			s := CSVSample{Row: r.num, Title: r.title, Body: shorten(r.body, 200), Labels: strings.Join(r.labels, ", "), Milestone: r.milestone,
				Author: r.author, Origin: r.origin, Open: r.open, Assignees: strings.Join(r.assignees, ", "), Comments: len(r.comments), Due: r.due}
			if r.estimate != nil {
				s.Estimate = strconv.Itoa(int(*r.estimate))
			}
			if !r.created.IsZero() {
				s.Date = r.created.Format("2006-01-02")
			}
			if !r.closed.IsZero() {
				s.Closed = r.closed.Format("2006-01-02")
			}
			p.Sample = append(p.Sample, s)
		}
	}
	return p, nil
}

func shorten(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// ---------- el origen ----------

// csvSource es el Provider de un archivo con sus columnas ya elegidas.
type csvSource struct {
	name string
	rows []csvRow
	now  func() time.Time
}

// Source prepara la importación del archivo con esas columnas.
func (f *CSVFile) Source(m CSVMapping, now func() time.Time) (Provider, error) {
	t, err := f.table(m, now())
	if err != nil {
		return nil, err
	}
	for n := range t.rows {
		t.rows[n].people = m.People
	}
	return &csvSource{name: f.Name, rows: t.rows, now: now}, nil
}

func (c *csvSource) Origin() Origin {
	return Origin{Kind: KindCSV, Name: "CSV", Repo: c.name, Source: KindCSV, Label: "CSV",
		UserURL: func(string) string { return "" }, IssueURL: func(int) string { return "" }}
}
func (c *csvSource) Authenticated() bool             { return false }
func (c *csvSource) Requests() int                   { return 0 }
func (c *csvSource) Limits() Limits                  { return DefaultLimits }
func (c *csvSource) Oversized() int                  { return 0 }
func (c *csvSource) Check(context.Context) error     { return nil }
func (c *csvSource) Count(context.Context, bool) int { return len(c.rows) }

func (c *csvSource) Comments(context.Context, Issue) ([]Comment, error) { return nil, nil }

func (c *csvSource) Issues(ctx context.Context, _ bool, fn func(Issue) error) error {
	for n := range c.rows {
		// No espera a nadie, así que cede el turno de vez en cuando para que otra importación avance.
		if n > 0 && n%200 == 0 {
			l := leaseOf(ctx)
			l.drop()
			if err := l.hold(ctx); err != nil {
				return err
			}
		}
		r := &c.rows[n]
		i := Issue{Number: r.num, Title: r.title, Body: r.body, Open: r.open, Reason: r.reason, Type: r.kind, csv: r}
		i.CreatedAt = r.created
		if i.CreatedAt.IsZero() {
			i.CreatedAt = r.closed
		}
		if i.CreatedAt.IsZero() {
			i.CreatedAt = c.now().UTC()
		}
		i.UpdatedAt = i.CreatedAt
		if !r.closed.IsZero() {
			closed := r.closed
			i.ClosedAt = &closed
			if closed.After(i.UpdatedAt) {
				i.UpdatedAt = closed
			}
		}
		for _, l := range r.labels {
			i.Labels = append(i.Labels, issues.ImportLabel{Name: l})
		}
		if r.milestone != "" {
			i.Milestone = &issues.ImportMilestone{Title: r.milestone}
		}
		if err := fn(i); err != nil {
			return err
		}
	}
	return nil
}

// codeSpan pone un dato del archivo como código: ahí no hay enlaces, menciones ni formato.
func codeSpan(s string) string { return "`" + strings.ReplaceAll(s, "`", "'") + "`" }

// csvInput es lo que se guarda de una fila. El autor es quien importa; el del origen va escrito en el texto.
func csvInput(ctx context.Context, file string, i Issue, by string) (issues.ImportInput, error) {
	r := i.csv
	body, err := md.Neutralize(ctx, r.body)
	if err != nil {
		return issues.ImportInput{}, err // sin neutralizar no se guarda
	}
	foot := "Importado de un archivo CSV (" + codeSpan(file) + ", fila " + strconv.Itoa(r.num) + ")."
	if r.origin != "" {
		foot += " Identificador en el origen: " + codeSpan(r.origin) + "."
	}
	if r.author != "" {
		foot += " Autor en el origen: " + codeSpan(r.author) + "."
	}
	if r.status != "" {
		foot += " Estado en el origen: " + codeSpan(r.status) + "."
	}
	if r.priority != "" {
		foot += " Prioridad en el origen: " + codeSpan(r.priority) + "."
	}
	if r.kind != "" {
		foot += " Tipo en el origen: " + codeSpan(r.kind) + "."
	}
	if !r.created.IsZero() {
		foot += " Abierto allí el " + r.created.Format("2006-01-02") + "."
	}
	if !r.closed.IsZero() {
		foot += " Cerrado allí el " + r.closed.Format("2006-01-02") + "."
	}
	if len(r.assignees) > 0 {
		names := make([]string, len(r.assignees))
		for n, a := range r.assignees {
			names[n] = codeSpan(a)
		}
		foot += " Asignado en el origen: " + strings.Join(names, ", ") + "."
	}
	if body != r.body {
		foot += " Los `#N` y `@usuario` del texto original son del origen: aquí no enlazan a nada."
	}
	text := "*" + foot + "*"
	if body != "" {
		text = body + "\n\n---\n\n" + text
	}
	if list := "\n\nAdjuntos en el origen:\n" + r.attachments; r.attachments != "" && len(text)+len(list) <= conv.MaxBody {
		text += list
	}
	if len(text) > conv.MaxBody {
		say := say1(textos.IssuesICsvTextoConNota, int(conv.MaxBody>>10))
		return issues.ImportInput{}, &bilingual{say, &plainErr{msg: say.es()}}
	}
	in := issues.ImportInput{
		Source: r.source, SourceNumber: 1, SourceUpdated: i.UpdatedAt, Title: i.Title, Body: text, Author: by, Open: i.Open,
		CreatedAt: i.CreatedAt, Labels: i.Labels, Milestone: i.Milestone, Type: i.Type, By: by, Estimate: r.estimate, Due: r.due, Kind: r.class, Column: r.column,
	}
	if !in.Open {
		in.Reason, in.ClosedBy, in.ClosedAt = i.Reason, by, i.ClosedAt
	}
	// El autor de cada comentario es quien importa; el del origen y su fecha van escritos. Sin fecha, detrás del anterior.
	last := i.CreatedAt
	for _, c := range r.comments {
		body, err := md.Neutralize(ctx, c.body)
		if errors.Is(err, md.ErrUnreadable) {
			r.note(say1(textos.IssuesICsvComentarioIlegible, c.num))
			continue
		} else if err != nil {
			return issues.ImportInput{}, err
		}
		head := "Comentario importado de un archivo CSV."
		if c.author != "" {
			head += " Autor en el origen: " + codeSpan(c.author) + "."
		}
		at := c.at
		if at.IsZero() {
			at = last.Add(time.Microsecond)
		} else {
			head += " Escrito allí el " + at.Format("2006-01-02") + "."
		}
		if body != c.body {
			head += " Los `#N` y `@usuario` del texto original son del origen: aquí no enlazan a nada."
		}
		text := "*" + head + "*\n\n" + body
		if len(text) > conv.MaxBody {
			r.note(say2(textos.IssuesICsvComentarioConNota, c.num, int(conv.MaxBody>>10)))
			continue
		}
		last = at
		in.Comments = append(in.Comments, issues.ImportComment{SourceID: int64(c.num), Author: by, Body: text, CreatedAt: at})
	}
	return in, nil
}

// ---------- archivos a la espera ----------

// KeepCSV guarda en memoria un archivo a la espera de sus columnas y devuelve su id. Cada persona tiene uno; si entre todos
// pesan demasiado, se olvidan los más antiguos. Si el servidor se reinicia, hay que volver a subirlo.
func (m *Manager) KeepCSV(f *CSVFile, project, by uuid.UUID) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.uploads == nil {
		m.uploads = map[string]*CSVFile{}
	}
	kept := *f
	kept.ID, kept.ProjectID, kept.ByID, kept.at = uuid.NewString(), project, by, m.Now()
	total := len(kept.text)
	for id, o := range m.uploads {
		if o.ByID == by || kept.at.Sub(o.at) > csvUploadTTL {
			delete(m.uploads, id)
			continue
		}
		total += len(o.text)
	}
	for total > csvUploadsBudget && len(m.uploads) > 0 {
		var oldest *CSVFile
		for _, o := range m.uploads {
			if oldest == nil || o.at.Before(oldest.at) {
				oldest = o
			}
		}
		total -= len(oldest.text)
		delete(m.uploads, oldest.ID)
	}
	m.uploads[kept.ID] = &kept
	return kept.ID
}

// CSVUpload devuelve un archivo a la espera, solo a quien lo subió y en su proyecto.
func (m *Manager) CSVUpload(id string, project, by uuid.UUID) (*CSVFile, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.uploads[id]
	if !ok || f.ProjectID != project || f.ByID != by || m.Now().Sub(f.at) > csvUploadTTL {
		return nil, false
	}
	return f, true
}

// DropCSV olvida un archivo.
func (m *Manager) DropCSV(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.uploads, id)
}
