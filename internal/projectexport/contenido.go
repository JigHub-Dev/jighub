package projectexport

// Lo que entra en el archivo, en orden: código, issues, propuestas, versiones, wiki y el índice. Todo se lee por páginas y se
// escribe según llega.

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	"jighub/internal/idioma"
	"jighub/internal/issuefile"
	"jighub/internal/releases"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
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
type Skipped struct {
	Why string
	Say textos.EntregaAFrase // Why en los dos idiomas, si se tiene
}

// In es el porqué en el idioma de ctx.
func (e *Skipped) In(ctx context.Context) string {
	if e.Say != nil {
		return e.Say(ctx)
	}
	return e.Why
}

func (e *Skipped) Error() string { return e.Why }

// Never es lo que ninguna exportación lleva. El índice lo repite entero, en español; el LEEME, en el idioma de quien lo pide.
var Never = func() []string {
	out := make([]string, len(neverTexts))
	for i, t := range neverTexts {
		out[i] = t.En(idioma.ES)
	}
	return out
}()

var neverTexts = []idioma.Texto{
	textos.EntregaANuncaSecretos,
	textos.EntregaANuncaCorreos,
	textos.EntregaANuncaSeguridad,
	textos.EntregaANuncaOcultos,
	textos.EntregaANuncaBorrado,
	textos.EntregaANuncaTroncos,
	textos.EntregaANuncaOtros,
	textos.EntregaANuncaDiscusiones,
	textos.EntregaANuncaPropuestas,
	textos.EntregaANuncaVersiones,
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
	Releases    []indexEntry      `json:"versiones"`
	Changes     *changeCounts     `json:"cambios,omitempty"`
	Wiki        []indexEntry      `json:"wiki"`
	Suggested   int               `json:"sugerencias_a_la_wiki,omitempty"`
	Left        int               `json:"archivos_dejados,omitempty"`   // los de dejado/, con su índice
	Proofs      int               `json:"pruebas_de_pedidos,omitempty"` // las de dejado/pruebas.json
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
	said  map[string]textos.EntregaAFrase // las notas en los dos idiomas, por su texto en español

	wantHistory bool // se marcó la casilla de la historia

	talk      []talkText // los textos con imágenes o archivos de la discusión que se está escribiendo
	talkBytes int64      // lo que suman los copiados
	talkLeft  int        // los que no caben
}

func (w *writing) note(format string, a ...any) { w.notes = append(w.notes, fmt.Sprintf(format, a...)) }

// noteT es note con la frase en los dos idiomas: se guarda y se da a los programas en español, y el LEEME la traduce.
func (w *writing) noteT(f textos.EntregaAFrase) {
	w.notes = append(w.notes, w.sayT(f))
}

// sayT guarda cómo se dice f en el LEEME y da su español, que es lo que va al índice.
func (w *writing) sayT(f textos.EntregaAFrase) string {
	es := f.ES()
	if w.said == nil {
		w.said = map[string]textos.EntregaAFrase{}
	}
	w.said[es] = f
	return es
}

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
			Proposals: []indexEntry{}, Releases: []indexEntry{}, Wiki: []indexEntry{}, Discussions: []indexEntry{}}}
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
		return nil, fmt.Errorf("código: %w", err) // idioma: no (registro)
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
	if err := w.left(ctx); err != nil {
		return nil, fmt.Errorf("lo dejado en pedidos: %w", err) // idioma: no (registro)
	}
	if err := w.proofs(ctx); err != nil {
		return nil, fmt.Errorf("pruebas de pedidos: %w", err) // idioma: no (registro)
	}
	if err := w.rest(ctx); err != nil {
		return nil, fmt.Errorf("marcadores, incidentes y portada: %w", err) // idioma: no (registro)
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
	if err := w.b.text(ReadmeName, readme(idioma.Con(ctx, w.u.Language), w.idx, w.said)); err != nil {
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
		return fmt.Errorf("%s: llegaron %d bytes y el árbol decía %d", name, n, size) // idioma: no (registro)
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
	if err := w.leftOut(ctx); err != nil {
		return err
	}
	if w.s.Code == nil {
		w.noteT(textos.EntregaACodigoNoServidor.T)
		return nil
	}
	sink := &codeSink{b: w.b}
	tx, err := w.s.Code(ctx, w.p, "codigo", sink)
	var skip *Skipped
	if errors.As(err, &skip) {
		w.noteT(func(ctx context.Context) string { return textos.EntregaACodigoNoPorque.T(ctx, skip.In(ctx)) })
		return nil
	}
	if err != nil {
		return err
	}
	w.idx.CodeTx, w.idx.CodeFiles, w.idx.Links = tx, sink.files, sink.links
	if sink.nLinks > 0 {
		w.noteT(func(ctx context.Context) string { return textos.EntregaAEnlacesSimbolicos.T(ctx, sink.nLinks) })
	}
	if sink.rejected > 0 {
		w.noteT(func(ctx context.Context) string { return textos.EntregaANombreNoZip.T(ctx, sink.rejected) })
	}
	return nil
}

// leftOut escribe lo que la subida del código dejó fuera (ruta y motivo, lo que mandó `jh`): quien exporta es el dueño.
func (w *writing) leftOut(ctx context.Context) error {
	row, err := store.New(w.s.Pool).GetUploadExcluded(ctx, w.p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var files []struct {
		Path string `json:"path"`
		Why  string `json:"why"`
	}
	if err := json.Unmarshal(row.Files, &files); err != nil {
		return err
	}
	doc := leftOutDoc{Total: int(row.Total), Files: []leftOutFile{}}
	for _, f := range files {
		doc.Files = append(doc.Files, leftOutFile{Path: f.Path, Why: f.Why})
	}
	return w.b.json(LeftOutName, doc)
}

// ---------- issues ----------

// issues mete el archivo de «Exportar issues» descomprimido en issues/.
func (w *writing) issues(ctx context.Context) ([]uuid.UUID, error) {
	if w.s.Issues == nil {
		w.noteT(textos.EntregaAIssuesNoServidor.T)
		return nil, nil
	}
	if secciones.Off(w.p, secciones.Issues) {
		w.noteT(textos.EntregaAIssuesApagada.T)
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
		w.noteT(func(ctx context.Context) string {
			return textos.EntregaAIssuesNoPorque.T(ctx, textos.EntregaAMensaje(ctx, err))
		})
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
		w.noteT(func(ctx context.Context) string { return textos.EntregaAIssuesOcultos.T(ctx, len(hidden)) })
	}
	if left > 0 {
		w.noteT(func(ctx context.Context) string { return textos.EntregaAIssuesImagenes.T(ctx, left) })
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

// LeftOutName es la lista de los archivos del código que no llegaron a subir.
const LeftOutName = "codigo-excluido.json"

type leftOutDoc struct {
	Total int           `json:"total"`
	Files []leftOutFile `json:"archivos"`
}

type leftOutFile struct {
	Path string `json:"ruta"`
	Why  string `json:"motivo"`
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
				w.noteT(func(ctx context.Context) string { return textos.EntregaASoloPropuestas.T(ctx, w.max.Proposals) })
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
			case len(changes) == 0:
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
		w.noteT(func(ctx context.Context) string {
			return textos.EntregaAPropuestasSinDiff.T(ctx, w.max.DiffBytes>>20, int(cut))
		})
	}
	if hidden > 0 {
		w.noteT(func(ctx context.Context) string { return textos.EntregaAPropuestasOcultos.T(ctx, int(hidden)) })
	}
	return nil
}

func (w *writing) diff(name string, changes []store.ListProposalChangesRow) error {
	out, _, ok, err := w.b.create(name, zip.Deflate, false)
	if err != nil || !ok {
		return err
	}
	for _, c := range changes {
		if _, err := io.WriteString(out, gitDiff(c)); err != nil {
			return err
		}
	}
	return nil
}

// emptyHash es el SHA-256 de un archivo vacío.
var emptyHash = func() string { h := sha256.Sum256(nil); return hex.EncodeToString(h[:]) }()

// gitDiff es el cambio de un archivo con las cabeceras de git, como proposals.Patch: así lo que se crea, se borra o se mueve
// vuelve a leerse como tal. Lo que no tiene texto guardado sale como binario, que no se aplica a medias.
func gitDiff(c store.ListProposalChangesRow) string {
	old := c.Path
	if c.Op == "rename" && c.OldPath != "" {
		old = c.OldPath
	}
	quoted := func(prefix, path string) string {
		if strings.Contains(path, " ") {
			return prefix + path + "\t"
		}
		return prefix + path
	}
	from, to := quoted("a/", old), quoted("b/", c.Path)
	mode := "100644"
	if c.Executable {
		mode = "100755"
	}
	s := "diff --git a/" + old + " b/" + c.Path + "\n"
	switch c.Op {
	case "add":
		s += "new file mode " + mode + "\n"
		from = "/dev/null"
	case "delete":
		s += "deleted file mode " + mode + "\n"
		to = "/dev/null"
	case "rename":
		s += "rename from " + old + "\nrename to " + c.Path + "\n"
	}
	empty := func(h string) bool { return h == "" || h == emptyHash }
	switch {
	case c.IsBinary || (c.Diff == "" && c.BaseHash != c.NewHash && !(empty(c.BaseHash) && empty(c.NewHash))):
		s += "Binary files " + strings.TrimSuffix(from, "\t") + " and " + strings.TrimSuffix(to, "\t") + " differ\n"
	case c.Diff != "":
		if !strings.HasPrefix(c.Diff, "--- ") && !strings.HasPrefix(c.Diff, "diff ") {
			s += "--- " + from + "\n+++ " + to + "\n"
		}
		s += strings.TrimSuffix(c.Diff, "\n") + "\n"
	}
	return s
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
					if (kind == "discussion" || kind == "land") && strings.Contains(c.Body, "-/") {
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
				w.noteT(func(ctx context.Context) string { return textos.EntregaASoloVersiones.T(ctx, w.max.Releases) })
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
		w.noteT(func(ctx context.Context) string { return textos.EntregaABorradoresOtros.T(ctx, int(n)) })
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
		if why != nil {
			w.noteT(func(ctx context.Context) string { return textos.EntregaAAdjuntoFuera.T(ctx, a.Name, r.Tag, why(ctx)) })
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
func (w *writing) attachment(ctx context.Context, r store.Release, name string, size int64, used *int64) (path string, why textos.EntregaAFrase, err error) {
	switch {
	case w.s.Releases == nil:
		return "", textos.EntregaAServidorNoLee.T, nil
	case size > w.max.AttachmentBytes:
		return "", func(ctx context.Context) string { return textos.EntregaAPasaDe.T(ctx, w.max.AttachmentBytes>>20) }, nil
	case *used+size > w.max.AttachmentsBytes:
		return "", func(ctx context.Context) string { return textos.EntregaAJuntosPasan.T(ctx, w.max.AttachmentsBytes>>20) }, nil
	}
	f, _, err := w.s.Releases.OpenAttachment(ctx, releases.Release{ID: r.ID}, name)
	switch {
	case errors.Is(err, releases.ErrNotFound):
		return "", textos.EntregaASeQuito.T, nil
	case releases.IsUserError(err):
		return "", textos.EntregaANoEstaEnDisco.T, nil
	case err != nil:
		return "", nil, err // un fallo al leer no es un adjunto que falte
	}
	defer f.Close()
	// Sin comprimir: casi todos son binarios ya comprimidos.
	out, actual, ok, err := w.b.create("versiones/adjuntos/"+r.Tag+"/"+strings.ReplaceAll(name, "/", "_"), zip.Store, false)
	if err != nil {
		return "", nil, err
	}
	if !ok {
		return "", textos.EntregaANombreNoPuedeZip.T, nil
	}
	n, err := io.Copy(out, f)
	if err != nil {
		return "", nil, err
	}
	*used += n
	return actual, nil, nil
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
		w.noteT(textos.EntregaAWikiNoServidor.T)
		return nil
	}
	if secciones.Off(w.p, secciones.Wiki) {
		w.noteT(textos.EntregaAWikiApagada.T)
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
			w.noteT(func(ctx context.Context) string { return textos.EntregaAWikiPaginaFuera.T(ctx, page.Title) })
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
		w.noteT(func(ctx context.Context) string {
			return textos.EntregaAWikiHistoriaCorta.T(ctx, w.max.WikiVersions, w.max.WikiHistoryBytes>>20, history.cut)
		})
	}
	if hidden > 0 {
		w.noteT(func(ctx context.Context) string { return textos.EntregaAWikiOcultas.T(ctx, hidden) })
	}
	if err := w.b.json("wiki/paginas.json", pages); err != nil {
		return err
	}
	if err := w.wikiSuggestions(ctx, who, pages); err != nil {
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
		w.noteT(func(ctx context.Context) string {
			return textos.EntregaAWikiImagenes.T(ctx, w.max.WikiImagesBytes>>20, left)
		})
	}
	return nil
}

// ---------- índice ----------

func readme(ctx context.Context, x index, said map[string]textos.EntregaAFrase) string {
	var b strings.Builder
	b.WriteString(textos.EntregaALeemeTitulo.T(ctx, x.Project, x.CreatedAt.Format("2006-01-02 15:04"), x.By))
	b.WriteString(textos.EntregaALeemeQueHay.T(ctx))
	if x.CodeTx > 0 {
		b.WriteString(textos.EntregaALeemeCodigo.T(ctx, x.CodeFiles, x.CodeTx))
	}
	if x.Issues != nil {
		b.WriteString(textos.EntregaALeemeIssues.T(ctx, x.Issues.Issues, x.Issues.Comments))
	}
	b.WriteString(textos.EntregaALeemePropuestas.T(ctx, len(x.Proposals)))
	b.WriteString(textos.EntregaALeemeVersiones.T(ctx, len(x.Releases)))
	b.WriteString(textos.EntregaALeemeWiki.T(ctx, len(x.Wiki)))
	if x.Suggested > 0 {
		b.WriteString(textos.EntregaBLeemeSugerencias.T(ctx, x.Suggested))
	}
	b.WriteString(textos.EntregaALeemeDiscusion.T(ctx, len(x.Discussions)))
	if x.Left > 0 {
		b.WriteString(textos.EntregaALeemeDejado.T(ctx, x.Left))
	}
	if x.Proofs > 0 {
		b.WriteString(textos.EntregaALeemeDejadoPruebas.T(ctx, x.Proofs))
	}
	if x.History.Included {
		b.WriteString(textos.EntregaALeemeHistoria.T(ctx, x.History.File, x.History.Tip))
	}
	if c := x.Changes; c != nil {
		b.WriteString(textos.EntregaALeemeCambiosA.T(ctx, c.Logged, c.Reviews))
		b.WriteString(textos.EntregaALeemeCambiosB.T(ctx, c.Requests, c.Commented))
	}
	b.WriteString(textos.EntregaALeemeAjustes.T(ctx))
	b.WriteString(textos.EntregaALeemeMarcas.T(ctx))
	b.WriteString(textos.EntregaALeemeIndice.T(ctx))
	b.WriteString(textos.EntregaALeemeOjo.T(ctx))
	tr := func(s string) string {
		if f, ok := said[s]; ok {
			return f(ctx)
		}
		return s
	}
	if h := x.History; h.Included {
		b.WriteString(textos.EntregaALeemeConHistoria.T(ctx, h.File, h.Open, tr(h.Contents)))
	} else {
		b.WriteString(textos.EntregaALeemeSinHistoria.T(ctx, tr(h.Why), h.Command))
		fmt.Fprintf(&b, "%s\n\n%s\n\n%s\n\n", tr(h.Where), tr(h.Result), tr(h.Private))
	}
	b.WriteString(textos.EntregaALeemeRecortado.T(ctx))
	if len(x.Notes) == 0 {
		b.WriteString(textos.EntregaALeemeNada.T(ctx))
	}
	for _, n := range x.Notes {
		if f, ok := said[n]; ok {
			n = f(ctx)
		}
		b.WriteString("- " + n + "\n")
	}
	b.WriteString(textos.EntregaALeemeNunca.T(ctx))
	for _, n := range neverTexts {
		b.WriteString("- " + n.T(ctx) + "\n")
	}
	return b.String()
}

type suggestionDoc struct {
	Number    int32      `json:"numero"`
	Page      string     `json:"pagina,omitempty"` // vacío: propone una página nueva que no existe
	Title     string     `json:"titulo"`
	Body      string     `json:"texto,omitempty"`
	Note      string     `json:"nota,omitempty"`
	By        string     `json:"autor"`
	State     string     `json:"estado"`
	Reason    string     `json:"respuesta,omitempty"`
	DecidedBy string     `json:"resuelta_por,omitempty"`
	DecidedAt *time.Time `json:"resuelta,omitempty"`
	At        time.Time  `json:"escrita"`
}

// wikiSuggestions escribe lo que propusieron a la wiki quienes no la editan: es lo único de la wiki que no está en sus
// páginas. Solo van las de páginas que también van (las de una oculta o borrada llevan copias de su texto).
func (w *writing) wikiSuggestions(ctx context.Context, who wiki.Who, pages []pageDoc) error {
	if who.User.ID == uuid.Nil || who.Actor.IsAnonymous() {
		return nil
	}
	list, err := w.s.Wiki.Suggestions(ctx, w.p, who, "")
	if err != nil {
		return err
	}
	exported := map[string]bool{}
	for _, p := range pages {
		exported[p.Slug] = true
	}
	var out *json.Encoder
	for _, it := range list {
		if it.Gone || it.Withheld || it.Slug == "" && !it.New || it.Slug != "" && !exported[it.Slug] {
			continue
		}
		one, err := w.s.Wiki.Suggestion(ctx, w.p, who, it.Number)
		if errors.Is(err, wiki.ErrNoSuggestion) { // cambió mientras se exportaba
			continue
		}
		if err != nil {
			return err
		}
		if out == nil {
			if out, err = w.b.lines("wiki/sugerencias.jsonl"); err != nil {
				return err
			}
		}
		doc := suggestionDoc{Number: one.Number, Page: one.Slug, Title: one.Title, Body: one.Body, Note: one.Note, By: one.By,
			State: one.State, Reason: one.Reason, DecidedBy: one.DecidedBy, DecidedAt: one.DecidedAt, At: one.At.UTC()}
		if err := out.Encode(doc); err != nil {
			return err
		}
		w.idx.Suggested++
	}
	return nil
}
