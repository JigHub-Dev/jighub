package projectexport

// Lo que entra en el archivo, en orden: código, issues, propuestas, versiones, wiki y el índice. Todo se lee por páginas y se
// escribe según llega.

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/issuefile"
	"jighub/internal/releases"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/wiki"
)

// Las entradas del zip que otros miran.
const (
	ReadmeName = "LEEME.md"
	IndexName  = "indice.json"
)

const (
	proposalsPage = 100
	commentsPage  = 100
	releasesPage  = 100
)

// CodeSink recibe los archivos del código. write escribe el contenido y devuelve cuántos bytes.
type CodeSink interface {
	Dir(name string) error
	File(name string, size int64, exec bool, write func(io.Writer) (int64, error)) error
	Symlink(name, target string) error
}

// CodeSource escribe en out, bajo prefix, los archivos de la punta de principal de p y devuelve su @N. Si no puede darlos
// enteros devuelve un *Skipped antes de escribir nada.
type CodeSource func(ctx context.Context, p store.Project, prefix string, out CodeSink) (uint64, error)

// Skipped es una parte que no va, con el porqué que se le enseña a quien pidió el archivo.
type Skipped struct{ Why string }

func (e *Skipped) Error() string { return e.Why }

// Never es lo que ninguna exportación lleva. El índice lo repite entero.
var Never = []string{
	"Secretos, variables, tokens, llaves de cualquier clase y webhooks.",
	"Correos de las cuentas, miembros, equipos, accesos y roles.",
	"Reportes y avisos de seguridad, resultados de análisis y secretos detectados.",
	"El texto de lo oculto por moderación, aunque tú puedas verlo en la web.",
	"Lo borrado, las versiones anteriores de los textos (menos las de las páginas de la wiki), los borradores de revisión sin enviar y los borradores de versión de otras personas.",
	"El código de los otros troncos y las etiquetas de jig (los marcadores de la web van, como lista).",
	"Filtros, paquetes (sus archivos se bajan con `jh paquete bajar`), fragmentos, sitio web, tareas y resultados de CI.",
	"De las discusiones: las ocultas, quién votó, las reacciones y la línea de tiempo.",
	"De los tableros: los que no puedes ver, las tarjetas de otros proyectos, los borradores, las tarjetas archivadas, la descripción, las vistas y las reglas.",
	"De las propuestas: las versiones anteriores, las reacciones, las imágenes y la línea de tiempo, menos las revisiones enviadas.",
	"De las versiones: los archivos que genera jighub a partir del código y los contadores de descargas.",
}

type built struct {
	notes []string
	refs  []uuid.UUID // los otros proyectos que el archivo puede nombrar
}

type indexEntry struct {
	Name  string `json:"nombre"`
	Title string `json:"titulo,omitempty"`
	Path  string `json:"ruta"`
}

type index struct {
	Format      string            `json:"formato"`
	Version     int               `json:"version"`
	CreatedAt   time.Time         `json:"creado"`
	Project     string            `json:"proyecto"`
	By          string            `json:"exportado_por"`
	CodeTx      uint64            `json:"codigo_en,omitempty"`
	CodeFiles   int               `json:"archivos_de_codigo"`
	History     CodeHistory       `json:"historia_del_codigo"`
	Links       []string          `json:"enlaces_simbolicos,omitempty"`
	Issues      *issuefile.Counts `json:"issues,omitempty"`
	Proposals   []indexEntry      `json:"propuestas"`
	Discussions []indexEntry      `json:"discusiones"`
	Boards      []indexEntry      `json:"tableros"`
	Releases    []indexEntry      `json:"versiones"`
	Changes     *changeCounts     `json:"cambios,omitempty"`
	Wiki        []indexEntry      `json:"wiki"`
	Notes       []string          `json:"recortado"`
	Never       []string          `json:"nunca_va"`
}

type writing struct {
	s     *Service
	b     *bundle
	max   Limits
	id    uuid.UUID
	p     store.Project
	u     store.User
	idx   index
	notes []string

	wantHistory bool // se marcó la casilla de la historia

	talk      []talkText // los textos con imágenes o archivos de la discusión que se está escribiendo
	talkBytes int64      // lo que suman los copiados
	talkLeft  int        // los que no caben
}

func (w *writing) note(format string, a ...any) { w.notes = append(w.notes, fmt.Sprintf(format, a...)) }

// build escribe en out el archivo de p tal como lo ve u.
func (s *Service) build(ctx context.Context, out io.Writer, id uuid.UUID, p store.Project, u store.User, history bool) (built, error) {
	org, err := s.Q.OrgByID(ctx, p.OrgID)
	if err != nil {
		return built{}, err
	}
	lim := s.max()
	at := s.now().UTC()
	w := &writing{s: s, b: newBundle(out, lim.ArchiveBytes, at), max: lim, id: id, p: p, u: u, wantHistory: history,
		idx: index{Format: "jighub-proyecto", Version: 1, CreatedAt: at, Project: org.Slug + "/" + p.Slug, By: u.Handle,
			Proposals: []indexEntry{}, Releases: []indexEntry{}, Wiki: []indexEntry{}, Discussions: []indexEntry{}, Boards: []indexEntry{}}}
	refs, err := w.all(ctx)
	if w.b.cw.over {
		return built{}, errTooBig
	}
	if err != nil {
		return built{}, err
	}
	return built{notes: w.notes, refs: refs}, nil
}

func (w *writing) all(ctx context.Context) ([]uuid.UUID, error) {
	if err := w.code(ctx); err != nil {
		return nil, fmt.Errorf("código: %w", err)
	}
	refs, err := w.issues(ctx)
	if err != nil {
		return nil, fmt.Errorf("issues: %w", err)
	}
	if err := w.proposals(ctx); err != nil {
		return nil, fmt.Errorf("propuestas: %w", err)
	}
	if err := w.changes(ctx); err != nil {
		return nil, fmt.Errorf("cambios: %w", err)
	}
	if err := w.releases(ctx); err != nil {
		return nil, fmt.Errorf("versiones: %w", err)
	}
	if err := w.wiki(ctx); err != nil {
		return nil, fmt.Errorf("wiki: %w", err)
	}
	if err := w.discussions(ctx); err != nil {
		return nil, fmt.Errorf("discusiones: %w", err)
	}
	if err := w.boards(ctx); err != nil {
		return nil, fmt.Errorf("tableros: %w", err)
	}
	if err := w.rest(ctx); err != nil {
		return nil, fmt.Errorf("marcadores, incidentes y portada: %w", err)
	}
	if err := w.settings(ctx); err != nil {
		return nil, fmt.Errorf("ajustes: %w", err)
	}
	// La última: lo que ocupe no quita sitio a lo demás.
	if err := w.history(ctx); err != nil {
		return nil, fmt.Errorf("historia: %w", err)
	}
	w.idx.Notes, w.idx.Never = append([]string{}, w.notes...), Never
	if err := w.b.json(IndexName, w.idx); err != nil {
		return nil, err
	}
	if err := w.b.text(ReadmeName, readme(w.idx)); err != nil {
		return nil, err
	}
	return refs, w.b.zw.Close()
}

// ---------- código ----------

type codeSink struct {
	b        *bundle
	files    int
	links    []string
	nLinks   int
	rejected int
}

// Dir no escribe nada: las carpetas salen de las rutas de los archivos.
func (c *codeSink) Dir(string) error { return nil }

func (c *codeSink) File(name string, size int64, exec bool, write func(io.Writer) (int64, error)) error {
	out, _, ok, err := c.b.create(name, zip.Deflate, exec)
	if err != nil {
		return err
	}
	if !ok {
		c.rejected++
		return nil
	}
	n, err := write(out)
	if err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("%s: llegaron %d bytes y el árbol decía %d", name, n, size)
	}
	c.files++
	return nil
}

// Symlink deja el destino como texto: un enlace dentro de un zip puede apuntar fuera de donde se descomprime.
func (c *codeSink) Symlink(name, target string) error {
	out, actual, ok, err := c.b.create(name, zip.Deflate, false)
	if err != nil {
		return err
	}
	if !ok {
		c.rejected++
		return nil
	}
	if _, err := io.WriteString(out, target); err != nil {
		return err
	}
	c.nLinks++
	if len(c.links) < 1000 {
		c.links = append(c.links, actual)
	}
	return nil
}

func (w *writing) code(ctx context.Context) error {
	if w.s.Code == nil {
		w.note("El código no va: este servidor no puede leerlo.")
		return nil
	}
	sink := &codeSink{b: w.b}
	tx, err := w.s.Code(ctx, w.p, "codigo", sink)
	var skip *Skipped
	if errors.As(err, &skip) {
		w.note("El código no va: %s", skip.Why)
		return nil
	}
	if err != nil {
		return err
	}
	w.idx.CodeTx, w.idx.CodeFiles, w.idx.Links = tx, sink.files, sink.links
	if sink.nLinks > 0 {
		w.note("Enlaces simbólicos que van como archivo de texto con su destino: %d.", sink.nLinks)
	}
	if sink.rejected > 0 {
		w.note("Archivos del código que no van porque su nombre no puede ir en un zip: %d.", sink.rejected)
	}
	return nil
}

// ---------- issues ----------

// issues mete el archivo de «Exportar issues» descomprimido en issues/.
func (w *writing) issues(ctx context.Context) ([]uuid.UUID, error) {
	if w.s.Issues == nil {
		w.note("Los issues, las etiquetas y los hitos no van: este servidor no puede exportarlos.")
		return nil, nil
	}
	if secciones.Off(w.p, secciones.Issues) {
		w.note("La sección Issues está apagada: sus issues van igual.")
	}
	tmp, err := os.CreateTemp(w.s.dir(), w.id.String()+"-issues-*.part")
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	counts, refs, left, err := w.s.Issues.Write(ctx, tmp, w.p, w.u)
	if errors.Is(err, issuefile.ErrTooBig) {
		w.note("Los issues, las etiquetas y los hitos no van: %s", err.Error())
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	size, err := tmp.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(tmp, size)
	if err != nil {
		return nil, err
	}
	// Los comentarios van primero: dicen qué está oculto, y sus imágenes tampoco salen.
	hidden := map[string]bool{}
	for _, f := range zr.File {
		if f.Name == issuefile.CommentsName {
			if err := w.entry(f, hidden); err != nil {
				return nil, err
			}
		}
	}
	for _, f := range zr.File {
		if f.Name == issuefile.CommentsName {
			continue
		}
		// `imagenes/<comentario>_<imagen>`.
		if rest, ok := strings.CutPrefix(f.Name, issuefile.ImagesDir); ok {
			if comment, _, _ := strings.Cut(rest, "_"); hidden[comment] {
				continue
			}
		}
		if err := w.entry(f, nil); err != nil {
			return nil, err
		}
	}
	if len(hidden) > 0 {
		w.note("Comentarios de issues ocultos por moderación, que van sin texto: %d.", len(hidden))
	}
	if left > 0 {
		w.note("Imágenes de issues que no van porque pesan más de lo que se admite: %d.", left)
	}
	w.idx.Issues = &counts
	return refs, nil
}

// entry copia una entrada del archivo de issues. Con hidden no nil son los comentarios: se anota ahí lo oculto y se le quita
// el texto.
func (w *writing) entry(f *zip.File, hidden map[string]bool) error {
	in, err := f.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	out, _, ok, err := w.b.create("issues/"+f.Name, zip.Deflate, false)
	if err != nil || !ok {
		return err
	}
	if hidden == nil {
		_, err = io.Copy(out, in)
		return err
	}
	br := bufio.NewReader(in)
	for {
		line, rerr := br.ReadBytes('\n')
		if len(line) > 0 {
			var c issuefile.Comment
			if err := json.Unmarshal(line, &c); err != nil {
				return err
			}
			if c.Hidden != nil {
				hidden[c.ID] = true
				c.Body, c.Reactions, c.EditedAt = "", nil, nil
				if line, err = json.Marshal(c); err != nil {
					return err
				}
				line = append(line, '\n')
			}
			if _, err := out.Write(line); err != nil {
				return err
			}
		}
		if errors.Is(rerr, io.EOF) {
			return nil
		}
		if rerr != nil {
			return rerr
		}
	}
}

// ---------- propuestas ----------

type proposalDoc struct {
	Number     int32      `json:"numero"`
	Title      string     `json:"titulo"`
	State      string     `json:"estado"`
	Draft      bool       `json:"borrador,omitempty"`
	Trunk      string     `json:"tronco"`
	Rev        int32      `json:"version"`
	Author     string     `json:"autor"`
	AuthorKind string     `json:"clase_de_autor"`
	CreatedAt  time.Time  `json:"creada"`
	UpdatedAt  time.Time  `json:"actualizada"`
	MergedTx   *int64     `json:"unida_en,omitempty"`
	MergedBy   string     `json:"unida_por,omitempty"`
	MergedAt   *time.Time `json:"unida,omitempty"`
	ClosedBy   string     `json:"cerrada_por,omitempty"`
	Reason     string     `json:"motivo_de_cierre,omitempty"`
	ClosedAt   *time.Time `json:"cerrada,omitempty"`
	Note       string     `json:"nota_de_la_version,omitempty"`
	BaseTx     int64      `json:"base,omitempty"`
	Files      []fileDoc  `json:"archivos"`
	proposalExtra
}

// proposalExtra es lo que cuelga de la propuesta: cadena, reparto, etiquetas, responsables y enlaces dentro del proyecto (los
// que van a otro proyecto no salen: quien exporta puede no verlo).
type proposalExtra struct {
	Below     *int32    `json:"encima_de,omitempty"`
	Depends   []int32   `json:"depende_de,omitempty"`
	Split     *string   `json:"grupo_de_reparto,omitempty"`
	Labels    []string  `json:"etiquetas,omitempty"`
	Assignees []string  `json:"responsables,omitempty"`
	Links     []linkDoc `json:"enlaces,omitempty"`
}

type linkDoc struct {
	Rel  string `json:"relacion"`
	Kind string `json:"clase"`
	Key  string `json:"clave"`
}

const proposalExtraQuery = `SELECT jsonb_build_object('encima_de', p.below_number, 'depende_de', p.depends_on, 'grupo_de_reparto', p.split_group,
	'etiquetas', COALESCE((SELECT jsonb_agg(l.name ORDER BY lower(l.name)) FROM label_applications a JOIN labels l ON l.id = a.label_id
		WHERE a.project_id = p.project_id AND a.subject_kind = 'proposal' AND a.subject_key = p.number::text), '[]'::jsonb),
	'responsables', COALESCE((SELECT jsonb_agg(r.name ORDER BY r.name) FROM proposal_assignees r
		WHERE r.project_id = p.project_id AND r.number = p.number AND NOT EXISTS (SELECT 1 FROM users u
			WHERE u.id = r.user_id AND (u.deleted_at IS NOT NULL OR u.quarantined_at IS NOT NULL))), '[]'::jsonb),
	'enlaces', COALESCE((SELECT jsonb_agg(jsonb_build_object('relacion', k.rel, 'clase', k.target_kind, 'clave', k.target_key) ORDER BY k.id)
		FROM conv_links k WHERE k.project_id = p.project_id AND k.target_project_id = p.project_id
			AND k.subject_kind = 'proposal' AND k.subject_key = p.number::text), '[]'::jsonb))
	FROM proposals p WHERE p.id = $1`

type fileDoc struct {
	Path    string `json:"ruta"`
	OldPath string `json:"ruta_anterior,omitempty"`
	Op      string `json:"cambio"`
	Binary  bool   `json:"binario,omitempty"`
	Added   int32  `json:"lineas_nuevas"`
	Removed int32  `json:"lineas_quitadas"`
}

type commentDoc struct {
	ID         string     `json:"id"`
	Role       string     `json:"papel"`
	Thread     string     `json:"hilo,omitempty"`
	Author     string     `json:"autor,omitempty"`
	AuthorKind string     `json:"clase_de_autor,omitempty"`
	Body       string     `json:"texto,omitempty"`
	Path       string     `json:"archivo,omitempty"`
	Side       string     `json:"lado,omitempty"`
	Line       int32      `json:"linea,omitempty"`
	CreatedAt  time.Time  `json:"creado"`
	EditedAt   *time.Time `json:"editado,omitempty"`
	ResolvedBy string     `json:"resuelto_por,omitempty"`
	Deleted    bool       `json:"borrado,omitempty"`
	Hidden     bool       `json:"oculto,omitempty"`
}

// reviewDoc es historia: nada de revisiones.jsonl vale como visto bueno al montar el proyecto en otro sitio.
type reviewDoc struct {
	Kind   string          `json:"que"`
	Author string          `json:"autor"`
	At     time.Time       `json:"fecha"`
	Data   json.RawMessage `json:"datos"`
}

func when(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}

func val[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}

// proposals lee en una foto (REPEATABLE READ): conversación y diff de cada propuesta quedan coherentes entre sí.
func (w *writing) proposals(ctx context.Context) error {
	tx, err := w.s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := store.New(tx)
	var after, hidden int32
	var diffs int64
	total, cut := 0, 0
	for {
		rows, err := q.ExportProjectProposals(ctx, store.ExportProjectProposalsParams{ProjectID: w.p.ID, AfterNumber: after, MaxRows: proposalsPage})
		if err != nil {
			return err
		}
		for _, r := range rows {
			after = r.Number
			if total >= w.max.Proposals {
				w.note("Solo van las primeras %d propuestas.", w.max.Proposals)
				goto done
			}
			total++
			dir := "propuestas/" + strconv.Itoa(int(r.Number))
			doc := proposalDoc{Number: r.Number, Title: r.Title, State: r.State, Draft: r.Draft, Trunk: r.Trunk, Rev: r.Rev,
				Author: r.AuthorName, AuthorKind: r.AuthorKind, CreatedAt: r.CreatedAt.Time.UTC(), UpdatedAt: r.UpdatedAt.Time.UTC(),
				MergedTx: r.MergedTx, MergedBy: val(r.MergedByName), MergedAt: when(r.MergedAt), ClosedBy: val(r.ClosedBy),
				Reason: val(r.CloseReason), ClosedAt: when(r.ClosedAt), Files: []fileDoc{}}
			var changes []store.ListProposalChangesRow
			rev, err := q.GetProposalRevision(ctx, store.GetProposalRevisionParams{ProposalID: r.ID, Rev: r.Rev})
			switch {
			case err == nil:
				doc.Note, doc.BaseTx = rev.Note, rev.BaseTx
				if changes, err = q.ListProposalChanges(ctx, rev.ID); err != nil {
					return err
				}
			case !errors.Is(err, pgx.ErrNoRows):
				return err
			}
			var size int64
			for _, c := range changes {
				doc.Files = append(doc.Files, fileDoc{Path: c.Path, OldPath: c.OldPath, Op: c.Op, Binary: c.IsBinary, Added: c.Added, Removed: c.Removed})
				size += int64(len(c.Diff))
			}
			var extra []byte
			if err := tx.QueryRow(ctx, proposalExtraQuery, r.ID).Scan(&extra); err != nil {
				return err
			}
			if err := json.Unmarshal(extra, &doc.proposalExtra); err != nil {
				return err
			}
			if err := w.b.json(dir+"/propuesta.json", doc); err != nil {
				return err
			}
			switch {
			case size == 0:
			case diffs+size > w.max.DiffBytes:
				cut++
			default:
				diffs += size
				if err := w.diff(dir+"/cambios.diff", changes); err != nil {
					return err
				}
			}
			n, err := w.conversation(ctx, q, dir, r.Number)
			if err != nil {
				return err
			}
			hidden += n
			w.idx.Proposals = append(w.idx.Proposals, indexEntry{Name: "#" + strconv.Itoa(int(r.Number)), Title: r.Title, Path: dir + "/"})
		}
		if len(rows) < proposalsPage {
			break
		}
	}
done:
	if cut > 0 {
		w.note("Propuestas sin su diff porque entre todos pasan de %d MiB: %d.", w.max.DiffBytes>>20, cut)
	}
	if hidden > 0 {
		w.note("Comentarios de propuestas ocultos por moderación, que van sin texto: %d.", hidden)
	}
	return nil
}

func (w *writing) diff(name string, changes []store.ListProposalChangesRow) error {
	out, _, ok, err := w.b.create(name, zip.Deflate, false)
	if err != nil || !ok {
		return err
	}
	for _, c := range changes {
		if c.Diff == "" {
			continue
		}
		old := c.OldPath
		if old == "" {
			old = c.Path
		}
		head := ""
		if !strings.HasPrefix(c.Diff, "--- ") && !strings.HasPrefix(c.Diff, "diff ") {
			head = "--- a/" + old + "\n+++ b/" + c.Path + "\n"
		}
		if _, err := io.WriteString(out, "diff --git a/"+old+" b/"+c.Path+"\n"+head+strings.TrimSuffix(c.Diff, "\n")+"\n"); err != nil {
			return err
		}
	}
	return nil
}

// comments escribe en comentarios.jsonl la conversación de un sujeto; devuelve cuántos van ocultos.
func (w *writing) comments(ctx context.Context, q *store.Queries, dir, kind, key string) (hidden int32, err error) {
	enc, err := w.b.lines(dir + "/comentarios.jsonl")
	if err != nil {
		return 0, err
	}
	at := pgtype.Timestamptz{InfinityModifier: pgtype.NegativeInfinity, Valid: true}
	var last uuid.UUID
	for {
		rows, err := q.ExportProjectComments(ctx, store.ExportProjectCommentsParams{ProjectID: w.p.ID, SubjectKind: kind, SubjectKey: key,
			AfterAt: at, AfterID: last, MaxRows: commentsPage})
		if err != nil {
			return 0, err
		}
		for _, c := range rows {
			at, last = c.CreatedAt, c.ID
			out := commentDoc{ID: c.ID.String(), Role: c.Role, CreatedAt: c.CreatedAt.Time.UTC()}
			if c.ThreadID != nil {
				out.Thread = c.ThreadID.String()
			}
			switch {
			case c.DeletedAt.Valid: // el hueco del que cuelgan las respuestas: ni autor ni texto
				out.Deleted = true
			default:
				out.Author, out.AuthorKind, out.EditedAt = c.AuthorName, c.AuthorKind, when(c.EditedAt)
				out.Path, out.Side, out.Line = val(c.AnchorPath), val(c.AnchorSide), val(c.AnchorLine)
				if c.ResolvedAt.Valid {
					out.ResolvedBy = val(c.ResolvedBy)
				}
				if c.Hidden {
					out.Hidden, out.EditedAt = true, nil
					hidden++
				} else {
					out.Body = c.Body
					if kind == "discussion" && strings.Contains(c.Body, "-/") {
						w.talk = append(w.talk, talkText{comment: c.ID, body: c.Body})
					}
				}
			}
			if err := enc.Encode(out); err != nil {
				return 0, err
			}
		}
		if len(rows) < commentsPage {
			return hidden, nil
		}
	}
}

// conversation escribe los comentarios y las revisiones de una propuesta; devuelve cuántos van ocultos.
func (w *writing) conversation(ctx context.Context, q *store.Queries, dir string, number int32) (int32, error) {
	key := strconv.Itoa(int(number))
	hidden, err := w.comments(ctx, q, dir, "proposal", key)
	if err != nil {
		return 0, err
	}
	enc, err := w.b.lines(dir + "/revisiones.jsonl")
	if err != nil {
		return 0, err
	}
	var after int64
	for {
		rows, err := q.ExportProjectReviewEvents(ctx, store.ExportProjectReviewEventsParams{ProjectID: w.p.ID, SubjectKey: key, AfterID: after, MaxRows: commentsPage})
		if err != nil {
			return 0, err
		}
		for _, e := range rows {
			after = e.ID
			data := json.RawMessage(e.Data)
			if !json.Valid(data) {
				data = json.RawMessage("{}")
			}
			if err := enc.Encode(reviewDoc{Kind: e.Kind, Author: e.ActorName, At: e.CreatedAt.Time.UTC(), Data: data}); err != nil {
				return 0, err
			}
		}
		if len(rows) < commentsPage {
			return hidden, nil
		}
	}
}

// ---------- versiones ----------

type releaseDoc struct {
	Tag         string     `json:"etiqueta"`
	Title       string     `json:"titulo"`
	Trunk       string     `json:"tronco"`
	Tx          int64      `json:"cambio"`
	PrevTag     string     `json:"anterior,omitempty"`
	Draft       bool       `json:"borrador,omitempty"`
	Prerelease  bool       `json:"previa,omitempty"`
	By          string     `json:"autor"`
	CreatedAt   time.Time  `json:"creada"`
	PublishedAt *time.Time `json:"publicada,omitempty"`
	Base        int64      `json:"base,omitempty"` // el @N de principal del que nace su tronco
	PrevTrunk   string     `json:"tronco_del_anterior,omitempty"`
	Latest      bool       `json:"marcada_como_ultima,omitempty"`
	// Una versión retirada no se puede leer como buena: va su marca. ScheduledAt es cuándo se publicará un borrador.
	WithdrawnAt     *time.Time      `json:"retirada,omitempty"`
	WithdrawnReason string          `json:"motivo_de_retirada,omitempty"`
	ScheduledAt     *time.Time      `json:"publicacion_programada,omitempty"`
	ScheduledCloses bool            `json:"cierra_su_hito_al_publicarse,omitempty"`
	Attachments     []attachmentDoc `json:"adjuntos"`
}

type attachmentDoc struct {
	Name   string `json:"nombre"`
	Size   int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
	Path   string `json:"ruta,omitempty"` // vacío: no va en el archivo
}

func (w *writing) releases(ctx context.Context) error {
	at := pgtype.Timestamptz{InfinityModifier: pgtype.NegativeInfinity, Valid: true}
	var last uuid.UUID
	var used int64
	total := 0
	for {
		rows, err := w.s.Q.ExportProjectReleases(ctx, store.ExportProjectReleasesParams{ProjectID: w.p.ID, Viewer: w.u.ID,
			AfterAt: at, AfterID: last, MaxRows: releasesPage})
		if err != nil {
			return err
		}
		for _, r := range rows {
			at, last = r.CreatedAt, r.ID
			if total >= w.max.Releases {
				w.note("Solo van las primeras %d versiones.", w.max.Releases)
				return w.drafts(ctx)
			}
			total++
			if err := w.release(ctx, r, &used); err != nil {
				return err
			}
		}
		if len(rows) < releasesPage {
			return w.drafts(ctx)
		}
	}
}

func (w *writing) drafts(ctx context.Context) error {
	n, err := w.s.Q.CountOthersDraftReleases(ctx, store.CountOthersDraftReleasesParams{ProjectID: w.p.ID, Viewer: w.u.ID})
	if err != nil {
		return err
	}
	if n > 0 {
		w.note("Borradores de versión de otras personas, que no van: %d.", n)
	}
	return nil
}

func (w *writing) release(ctx context.Context, r store.Release, used *int64) error {
	doc := releaseDoc{Tag: r.Tag, Title: r.Title, Trunk: r.Trunk, Tx: r.Tx, PrevTag: r.PrevTag, Draft: r.State == "draft",
		Prerelease: r.Prerelease, By: r.CreatedBy, CreatedAt: r.CreatedAt.Time.UTC(), PublishedAt: when(r.PublishedAt), Attachments: []attachmentDoc{},
		Base: r.BaseTx, Latest: r.LatestMarkedAt.Valid, WithdrawnAt: when(r.WithdrawnAt), WithdrawnReason: r.WithdrawnReason, ScheduledAt: when(r.PublishAt),
		ScheduledCloses: r.PublishAt.Valid && r.PublishCloseMilestone}
	if r.PrevTag != "" {
		doc.PrevTrunk = r.PrevTrunk
	}
	atts, err := w.s.Q.ListReleaseAttachments(ctx, r.ID)
	if err != nil {
		return err
	}
	for _, a := range atts {
		entry := attachmentDoc{Name: a.Name, Size: a.Size, SHA256: a.Sha256}
		path, why, err := w.attachment(ctx, r, a.Name, a.Size, used)
		if err != nil {
			return err
		}
		if why != "" {
			w.note("No va el adjunto «%s» de la versión %s: %s.", a.Name, r.Tag, why)
		}
		entry.Path = path
		doc.Attachments = append(doc.Attachments, entry)
	}
	base := "versiones/" + r.Tag
	if err := w.b.json(base+".json", doc); err != nil {
		return err
	}
	if err := w.b.text(base+".md", r.NotesMd); err != nil {
		return err
	}
	w.idx.Releases = append(w.idx.Releases, indexEntry{Name: r.Tag, Title: r.Title, Path: base + ".json"})
	return nil
}

// attachment copia un adjunto si cabe. why dice por qué no va.
func (w *writing) attachment(ctx context.Context, r store.Release, name string, size int64, used *int64) (path, why string, err error) {
	switch {
	case w.s.Releases == nil:
		return "", "este servidor no puede leerlo", nil
	case size > w.max.AttachmentBytes:
		return "", fmt.Sprintf("pasa de %d MiB", w.max.AttachmentBytes>>20), nil
	case *used+size > w.max.AttachmentsBytes:
		return "", fmt.Sprintf("los adjuntos juntos pasarían de %d MiB", w.max.AttachmentsBytes>>20), nil
	}
	f, _, err := w.s.Releases.OpenAttachment(ctx, releases.Release{ID: r.ID}, name)
	switch {
	case errors.Is(err, releases.ErrNotFound):
		return "", "se quitó de la versión mientras se preparaba el archivo", nil
	case releases.IsUserError(err):
		return "", "no está en el disco de jighub", nil
	case err != nil:
		return "", "", err // un fallo al leer no es un adjunto que falte
	}
	defer f.Close()
	// Sin comprimir: casi todos son binarios ya comprimidos.
	out, actual, ok, err := w.b.create("versiones/adjuntos/"+r.Tag+"/"+strings.ReplaceAll(name, "/", "_"), zip.Store, false)
	if err != nil {
		return "", "", err
	}
	if !ok {
		return "", "su nombre no puede ir en un zip", nil
	}
	n, err := io.Copy(out, f)
	if err != nil {
		return "", "", err
	}
	*used += n
	return actual, "", nil
}

// ---------- wiki ----------

type pageDoc struct {
	Number    int32     `json:"numero"`
	Slug      string    `json:"direccion"`
	Title     string    `json:"titulo"`
	Path      string    `json:"ruta"`
	UpdatedAt time.Time `json:"actualizada"`
	By        string    `json:"autor"`
}

func (w *writing) wiki(ctx context.Context) error {
	if w.s.Wiki == nil {
		w.note("La wiki no va: este servidor no puede leerla.")
		return nil
	}
	if secciones.Off(w.p, secciones.Wiki) {
		w.note("La sección Wiki está apagada: sus páginas van igual.")
	}
	who := wiki.Who{User: w.u, Actor: authz.ActorOf(w.u)}
	items, err := w.s.Wiki.List(ctx, w.p, who)
	if err != nil {
		return err
	}
	pages, hidden := []pageDoc{}, 0
	var history wikiHistory
	for _, it := range items {
		if it.Hidden {
			hidden++
			continue
		}
		page, _, err := w.s.Wiki.Get(ctx, w.p, who, it.Slug)
		if errors.Is(err, wiki.ErrNotFound) { // cambió mientras se exportaba
			continue
		}
		if err != nil {
			return err
		}
		if page.Hidden || page.ID == uuid.Nil {
			continue
		}
		out, actual, ok, err := w.b.create("wiki/"+page.Slug+".md", zip.Deflate, false)
		if err != nil {
			return err
		}
		if !ok {
			w.note("No va la página de la wiki «%s»: su dirección no puede ser un nombre de archivo.", page.Title)
			continue
		}
		if _, err := io.WriteString(out, page.Body); err != nil {
			return err
		}
		pages = append(pages, pageDoc{Number: page.Number, Slug: page.Slug, Title: page.Title, Path: actual, UpdatedAt: page.UpdatedAt.UTC(), By: page.By})
		w.idx.Wiki = append(w.idx.Wiki, indexEntry{Name: page.Slug, Title: page.Title, Path: actual})
		if err := w.wikiVersions(ctx, who, page, &history); err != nil {
			return err
		}
	}
	if history.cut > 0 {
		w.note("Páginas de la wiki cuya historia no va entera porque entre todas pasa de %d versiones o de %d MiB: %d.",
			w.max.WikiVersions, w.max.WikiHistoryBytes>>20, history.cut)
	}
	if hidden > 0 {
		w.note("Páginas de la wiki ocultas por moderación, que no van: %d.", hidden)
	}
	if err := w.b.json("wiki/paginas.json", pages); err != nil {
		return err
	}
	images, err := w.s.Wiki.Images(ctx, w.p, who)
	if err != nil {
		return err
	}
	var used int64
	left := 0
	for _, img := range images {
		if used+img.Bytes > w.max.WikiImagesBytes {
			left++
			continue
		}
		_, data, err := w.s.Wiki.Image(ctx, w.p, who, img.ID)
		if errors.Is(err, wiki.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		// La misma ruta relativa que usan las páginas (wiki.ImagePath).
		out, _, ok, err := w.b.create("wiki/"+wiki.ImagePath(img.ID), zip.Store, false)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if _, err := out.Write(data); err != nil {
			return err
		}
		used += int64(len(data))
	}
	if left > 0 {
		w.note("Imágenes de la wiki que no van porque entre todas pasan de %d MiB: %d.", w.max.WikiImagesBytes>>20, left)
	}
	return nil
}

// ---------- índice ----------

func readme(x index) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Exportación de %s\n\nPreparada el %s UTC por %s.\n\n", x.Project, x.CreatedAt.Format("2006-01-02 15:04"), x.By)
	b.WriteString("## Qué hay\n\n")
	if x.CodeTx > 0 {
		fmt.Fprintf(&b, "- `codigo/`: %d archivos de principal en @%d.\n", x.CodeFiles, x.CodeTx)
	}
	if x.Issues != nil {
		fmt.Fprintf(&b, "- `issues/`: %d issues y %d comentarios, con etiquetas, hitos y línea de tiempo (JSON por líneas).\n", x.Issues.Issues, x.Issues.Comments)
	}
	fmt.Fprintf(&b, "- `propuestas/`: %d propuestas; cada carpeta lleva `propuesta.json`, `comentarios.jsonl`, `revisiones.jsonl` (revisiones y vistos buenos, como historia: en otro sitio no aprueban nada) y, si hay, `cambios.diff`.\n", len(x.Proposals))
	fmt.Fprintf(&b, "- `versiones/`: %d versiones (`.json` y notas en `.md`), con sus adjuntos en `versiones/adjuntos/`.\n", len(x.Releases))
	fmt.Fprintf(&b, "- `wiki/`: %d páginas en Markdown; `wiki/historial/` lleva las versiones de cada una (JSON por líneas, la más nueva primero).\n", len(x.Wiki))
	fmt.Fprintf(&b, "- `discusiones/`: %d discusiones; cada carpeta lleva `discusion.json` y `comentarios.jsonl`, donde el texto de la discusión es el de papel `description`; las imágenes y archivos que enlazan, en `discusiones/-/`.\n", len(x.Discussions))
	fmt.Fprintf(&b, "- `tableros/`: las tarjetas de este proyecto en %d tableros de la organización, con sus campos.\n", len(x.Boards))
	if x.History.Included {
		fmt.Fprintf(&b, "- `%s`: la historia del código hasta @%d, para Git.\n", x.History.File, x.History.Tip)
	}
	if c := x.Changes; c != nil {
		fmt.Fprintf(&b, "- `cambios/`: lo dicho de los cambios ya dentro: `registro.jsonl` (%d cambios con su motivo y sus notas), `revisiones.jsonl` (%d), `peticiones.jsonl` (%d) y, de los %d cambios comentados, `cambios/N/comentarios.jsonl`. Solo están los archivos que tienen algo.\n",
			c.Logged, c.Reviews, c.Requests, c.Commented)
	}
	b.WriteString("- `ajustes.json`: cómo está configurado (datos, secciones, reglas, participación, propuestas, troncos, agentes, entornos, referencias automáticas, respuestas guardadas, issues que se repiten y automatizaciones).\n- `despliegues.json`: qué @N se desplegó en cada entorno, cuándo y quién lo pidió (solo si hubo alguno).\n")
	b.WriteString("- `marcadores.jsonl`, `incidentes/notas.jsonl` y `portada`: los marcadores con su motivo, las notas de los incidentes y la imagen de portada (solo si los hay).\n")
	b.WriteString("- `indice.json`: esto mismo para leerlo con un programa.\n\n")
	b.WriteString("El código y los textos van tal como están, incluidas las rutas que `jig.toml` marca `[export] private` y cualquier clave que alguien haya escrito dentro. Revísalo antes de pasárselo a nadie.\n\n")
	if h := x.History; h.Included {
		fmt.Fprintf(&b, "## La historia del código\n\n`%s` es un `git bundle` con la rama principal, una confirmación por cada @N. Para abrirlo:\n\n```sh\n%s\n```\n\n%s\n\n", h.File, h.Open, h.Contents)
	} else {
		fmt.Fprintf(&b, "## La historia del código no va\n\n%s\n\n`codigo/` es solo la punta, sin historia. Para llevártela:\n\n```sh\n%s\n```\n\n%s\n\n%s\n\n%s\n\n",
			h.Why, h.Command, h.Where, h.Result, h.Private)
	}
	b.WriteString("## Lo que se recortó en este archivo\n\n")
	if len(x.Notes) == 0 {
		b.WriteString("Nada: cupo todo lo que esta exportación incluye.\n")
	}
	for _, n := range x.Notes {
		b.WriteString("- " + n + "\n")
	}
	b.WriteString("\n## Lo que nunca va\n\n")
	for _, n := range x.Never {
		b.WriteString("- " + n + "\n")
	}
	return b.String()
}
