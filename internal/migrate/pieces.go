package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/escritura"
	"jighub/internal/issueimport"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/md"
	"jighub/internal/motivo"
	"jighub/internal/reglaclaves"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// Las piezas que no son el código. Todas son idempotentes: lo que ya está en el proyecto se cuenta como «ya estaba» y no se toca (en
// jighub alguien pudo editarlo), y lo que no se pudo traer o enlazar queda anotado en migration_notes con su porqué.

func (r *runner) addNote(ctx context.Context, piece, ref, message, body, link string) {
	err := r.s.Q.AddMigrationNote(ctx, store.AddMigrationNoteParams{MigrationID: r.m.ID, Piece: piece, Ref: ref, Message: motivo.Limpio(message), Body: clip(body, 100000), Url: link})
	if err != nil {
		slog.Warn("migrar: no se pudo anotar", "migración", r.m.ID, "referencia", ref, "error", err)
		r.s.note(ctx, r.m.ID, "No se pudo anotar «%s».", ref) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// label es el nombre del origen para la persona.
func (r *runner) label() string {
	switch r.m.Provider {
	case "github":
		return "GitHub"
	case "gitlab":
		return "GitLab"
	case "gitea":
		return "Gitea/Forgejo"
	case "bitbucket":
		return "Bitbucket"
	case ProviderFile:
		return "otro sitio" // se lee «en otro sitio», «de otro sitio» // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	return r.m.Provider
}

// ---- etiquetas ----

var hexColor = regexp.MustCompile(`^[0-9a-f]{6}$`)

func normColor(c string) string {
	c = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(c), "#"))
	if !hexColor.MatchString(c) {
		return "6b7280"
	}
	return c
}

// labelIDs devuelve el id de cada etiqueta de origen en el proyecto, creándola con su color y su descripción si no está. El nombre se
// compara sin distinguir mayúsculas contra las del proyecto y las heredadas de la organización. created cuenta las que creó.
func (r *runner) labelIDs(ctx context.Context, in []Label) (ids []uuid.UUID, created int, err error) {
	if r.labelCache == nil {
		have, err := r.s.Labels.Effective(ctx, r.cp)
		if err != nil {
			return nil, 0, err
		}
		r.labelCache = map[string]uuid.UUID{}
		for _, l := range have {
			r.labelCache[strings.ToLower(l.Name)] = l.ID
		}
	}
	seen := map[uuid.UUID]bool{}
	for _, l := range in {
		name := issues.CleanLabelName(l.Name)
		if name == "" {
			continue
		}
		id, ok := r.labelCache[strings.ToLower(name)]
		if !ok {
			desc := strings.TrimSpace(l.Description)
			if utf8.RuneCountInString(desc) > 200 {
				desc = string([]rune(desc)[:200])
			}
			made, err := r.s.Labels.Create(ctx, r.cp, false, labels.Input{Name: name, Color: normColor(l.Color), Description: desc})
			if err != nil {
				if errors.Is(err, labels.ErrTaken) { // otra sesión la creó entre una consulta y otra
					r.labelCache = nil
					return r.labelIDs(ctx, in)
				}
				return nil, created, err
			}
			id = made.ID
			r.labelCache[strings.ToLower(name)] = id
			created++
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids, created, nil
}

func (r *runner) labelsPiece(ctx context.Context, pr *progress) error {
	return r.prov.Labels(ctx, func(l Label) error {
		if pr.total >= issueimport.DefaultLimits.Labels {
			return overLimit("solo se traen %d etiquetas", pr.total) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		}
		l.Name, l.Color, l.Description = issueimport.Clip(l.Name, 200), issueimport.Clip(l.Color, 10), issueimport.Clip(l.Description, 1000)
		pr.total++
		_, n, err := r.labelIDs(ctx, []Label{l})
		switch {
		case err == nil && n > 0:
			pr.created++
		case err == nil:
			pr.existing++
		case errors.Is(err, labels.ErrName), errors.Is(err, labels.ErrColor), errors.Is(err, labels.ErrDesc):
			pr.failed++
			r.addNote(ctx, PieceLabels, l.Name, "jighub no admite esa etiqueta: "+err.Error(), "", "") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		default:
			return err
		}
		return pr.tick(ctx)
	})
}

// ---- hitos ----

func (r *runner) milestonesPiece(ctx context.Context, pr *progress) error {
	return r.prov.Milestones(ctx, func(m Milestone) error {
		if pr.total >= issueimport.DefaultLimits.Milestones {
			return overLimit("solo se traen %d hitos", pr.total) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		}
		m.Title, m.Description = issueimport.Clip(m.Title, 500), issueimport.Clip(m.Description, maxBodyText)
		pr.total++
		created, err := r.s.Issues.EnsureMilestone(ctx, r.cp, issues.ImportMilestone{Title: m.Title, Description: m.Description, Due: m.Due, Closed: m.Closed,
			CreatedAt: m.CreatedAt, ClosedAt: m.ClosedAt}, r.by)
		switch {
		case err != nil:
			return err
		case created:
			pr.created++
		default:
			pr.existing++
		}
		return pr.tick(ctx)
	})
}

// ---- issues ----

func (r *runner) issuesPiece(ctx context.Context, pr *progress) error {
	ii, ok := r.prov.(IssueImporter)
	if !ok {
		return &failure{code: "issues", permanent: true, msg: "Este origen todavía no sabe traer issues."} // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	apply := func(x IssueProgress) {
		pr.total, pr.created, pr.existing, pr.failed = x.Total, x.Created, x.Unchanged+x.Updated, x.Failed
		pr.detail = ""
		if x.Skipped > 0 {
			pr.detail = fmt.Sprintf("%d de la lista eran pull requests: se traen en su paso", x.Skipped) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
			if x.SkippedNote != "" {
				pr.detail = x.SkippedNote
			}
		}
		pr.flush(ctx, false)
	}
	env := IssueEnv{Project: r.cp, IncludeClosed: r.m.IncludeClosed, By: r.by, Manager: r.s.IssueMgr, Check: r.canceled}
	if r.user != nil {
		env.ByID = *r.user
	}
	res, err := ii.ImportIssues(ctx, env, apply)
	pr.total, pr.created, pr.existing, pr.failed = res.Total, res.Created, res.Unchanged+res.Updated, res.Failed
	if res.Skipped > 0 { // el aviso de progreso solo sale cada segundo: una importación corta lo dejaría sin decir
		pr.detail = fmt.Sprintf("%d de la lista eran pull requests: se traen en su paso", res.Skipped) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		if res.SkippedNote != "" {
			pr.detail = res.SkippedNote
		}
	}
	if r.m.Provider == "gitlab" && r.m.TokenSealed == nil && res.Total > 0 {
		if pr.detail != "" {
			pr.detail += "; "
		}
		pr.detail += "Sin token, GitLab no da los comentarios" // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	if res.Relations > 0 {
		if pr.detail != "" {
			pr.detail += "; "
		}
		pr.detail += fmt.Sprintf("%d %s entre issues", res.Relations, pluralWord(res.Relations, "relación", "relaciones")) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	if res.Pictures > 0 {
		if pr.detail != "" {
			pr.detail += "; "
		}
		pr.detail += fmt.Sprintf("%d %s", res.Pictures, pluralWord(res.Pictures, "imagen copiada", "imágenes copiadas")) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	if res.Files > 0 {
		if pr.detail != "" {
			pr.detail += "; "
		}
		pr.detail += fmt.Sprintf("%d %s", res.Files, pluralWord(res.Files, "archivo copiado", "archivos copiados")) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	r.noteLeft(ctx, PieceIssues, res.Left)
	for _, e := range res.Errors {
		ref, msg, _ := strings.Cut(e, ": ")
		r.addNote(ctx, PieceIssues, ref, "No se pudo traer: "+msg, "", "") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	for _, e := range res.Omitted {
		r.addNote(ctx, PieceIssues, "", "Quedó fuera: "+e, "", "") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	return err
}

// ---- versiones ----

var tagRE = regexp.MustCompile(`[^a-z0-9._-]`)

// NormalizeTag deja el nombre de una versión como lo admite el marcador de jig: minúsculas, números y «._-», empezando por una letra
// (si no, se le antepone «v») y de hasta 64 caracteres. «V1.0-RC1» queda «v1.0-rc1»; «2024.1» queda «v2024.1».
func NormalizeTag(t string) string {
	t = tagRE.ReplaceAllString(strings.ToLower(strings.TrimSpace(t)), "-")
	if t == "" {
		return ""
	}
	if t[0] < 'a' || t[0] > 'z' {
		t = "v" + t
	}
	if len(t) > 64 {
		t = t[:64]
	}
	return t
}

// index arma, la primera vez que hace falta, la tabla de SHA a @N: los del espejo de jig y, por encima, los del origen que guardó la
// importación del proyecto (tras una fusión, el espejo ya no tiene los mismos SHA que el origen).
func (r *runner) index(ctx context.Context) (*CommitIndex, error) {
	if r.ix != nil {
		return r.ix, nil
	}
	if r.s.Mirror == nil {
		return nil, &failure{code: "sin-espejo", permanent: true, msg: "jighub no tiene conexión con jigd para ubicar los commits."} // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	ix, err := BuildIndex(ctx, r.s.Mirror, r.proj.JigdProject)
	if err != nil {
		return nil, err
	}
	imported, err := r.s.Q.ListSourceCommits(ctx, r.proj.ID)
	if err != nil {
		return nil, err
	}
	var newest int64
	for _, c := range imported {
		ix.Add(c.Sha, Place{Tx: uint64(c.Tx), Exact: c.Exact})
		if c.Exact && c.Tx > newest {
			newest, r.tipSHA = c.Tx, c.Sha
		}
	}
	r.ix = ix
	return ix, nil
}

// place es dónde quedó un commit del origen. La historia subida solo trae la línea principal: la primera vez que falta uno se
// lee la del origen para saber con qué @N llegó lo de las ramas fusionadas.
func (r *runner) place(ctx context.Context, ix *CommitIndex, sha string) (Place, error) {
	if at := ix.Find(sha); at.Tx != 0 || sha == "" || r.walked {
		return at, nil
	}
	h, ok := r.prov.(HistoryReader)
	if !ok || r.tipSHA == "" {
		return Place{}, nil
	}
	parents := map[string][]string{}
	err := h.History(ctx, r.tipSHA, func(c string, p []string) { parents[c] = p })
	var wait *WaitError
	switch {
	case errors.As(err, &wait), errors.Is(err, issueimport.ErrBudget), ctx.Err() != nil:
		return Place{}, err
	case err != nil: // con lo leído se sitúa lo que se pueda; el resto queda como antes, sin @N
		r.s.note(ctx, r.m.ID, "No se pudo leer toda la historia de git del origen: %s", oneLine(err.Error())) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	r.walked = true
	// Se guarda, como hace la importación desde git: al reanudar tras una espera no se vuelve a leer la historia.
	if shas, txs := ix.AddBranches(r.tipSHA, parents); len(shas) > 0 {
		if err := r.s.Q.AddSourceCommits(ctx, store.AddSourceCommitsParams{ProjectID: r.proj.ID, Shas: shas, Txs: txs, Exacts: make([]bool, len(shas))}); err != nil {
			return Place{}, err
		}
	}
	return ix.Find(sha), nil
}

func short(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

func fmtDay(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02")
}

// releaseNotes son las notas de origen con sus referencias neutralizadas y una nota al pie con el origen.
func (r *runner) releaseNotes(rel Release, tag string) (string, error) {
	body, err := md.Neutralize(context.Background(), strings.ReplaceAll(rel.Body, "\r\n", "\n"))
	if err != nil {
		return "", err // sin neutralizar no se guarda
	}
	body = strings.TrimSpace(body)
	foot := "Importada de " + r.label() // idioma: no (contenido importado que se guarda en el proyecto)
	if rel.URL != "" {
		foot = "Importada de [" + r.m.Source + " " + escMD(rel.Tag) + "](" + rel.URL + ")" // idioma: no (contenido importado que se guarda en el proyecto)
	}
	if rel.Author != "" {
		foot += ", publicada por " + escMD(rel.Author) // idioma: no (contenido importado que se guarda en el proyecto)
	}
	if d := fmtDay(when(rel)); d != "" {
		foot += " el " + d // idioma: no (contenido importado que se guarda en el proyecto)
	}
	foot += "."
	if tag != rel.Tag {
		foot += " La etiqueta era `" + rel.Tag + "`; jig pide minúsculas, así que quedó `" + tag + "`." // idioma: no (contenido importado que se guarda en el proyecto)
	}
	if body == "" {
		return "*" + foot + "*", nil
	}
	return body + "\n\n---\n\n*" + foot + "*", nil
}

// escMD escapa lo que rompería un texto de enlace o de énfasis en markdown.
func escMD(s string) string {
	return strings.NewReplacer(`\`, `\\`, "[", `\[`, "]", `\]`, "*", `\*`, "_", `\_`, "`", "\\`", "<", `\<`).Replace(s)
}

func (r *runner) releasesPiece(ctx context.Context, pr *progress) error {
	ix, err := r.index(ctx)
	if err != nil {
		return err
	}
	who := trunks.Actor{Kind: "user", ID: r.user, Name: r.by, ResponsibleID: r.user}
	att := r.newFiles(who)
	building := &sync.Mutex{}     // los zip y tar.gz de lo traído se construyen de uno en uno
	released := map[string]bool{} // las etiquetas con versión en el origen
	err = r.prov.Releases(ctx, func(rel Release) error {
		pr.total++
		released[rel.Tag] = true
		tag := NormalizeTag(rel.Tag)
		unlink := func(why string) error {
			pr.unlinked++
			if n := len(rel.Files) + rel.FilesOver; n > 0 && att.fetch != nil {
				att.left += n
				why += fmt.Sprintf(" Sus adjuntos (%d) no se trajeron.", n) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
			}
			notes, err := r.releaseNotes(rel, tag)
			if err != nil {
				return err
			}
			r.addNote(ctx, PieceReleases, rel.Tag, why, notes, rel.URL)
			return pr.tick(ctx)
		}
		switch {
		case rel.Draft:
			return unlink("Es un borrador en " + r.label() + ": no tiene versión publicada que migrar. Sus notas quedan aquí.") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		case tag == "":
			return unlink("El nombre de la etiqueta no sirve como marcador de jig.") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		}
		if have, err := r.s.Releases.Get(ctx, r.proj.ID, tag); err == nil {
			pr.existing++
			// Una migración cortada a medias deja la versión creada y sin todos sus adjuntos.
			if ours(have, rel) {
				if err := r.pack(ctx, have, building); err != nil {
					return err
				}
				if err := att.bring(ctx, have, rel); err != nil {
					return err
				}
				if err := r.noteFiles(ctx, who, have); err != nil {
					return err
				}
			}
			pr.detail = att.detail()
			return pr.tick(ctx)
		} else if !errors.Is(err, releases.ErrNotFound) {
			return err
		}
		at, err := r.place(ctx, ix, rel.CommitSHA)
		if err != nil {
			return err
		}
		switch {
		case rel.CommitSHA == "":
			return unlink(r.label() + " no dijo a qué commit apunta la etiqueta «" + rel.Tag + "»: la versión queda sin marcador.") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		case at.Tx == 0:
			why := "La etiqueta apunta al commit " + short(rel.CommitSHA) + ", que no aparece en el tronco de jig" // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
			if ix.Missing > 0 {
				why += fmt.Sprintf(" (el espejo git de jig no había exportado %d cambios)", ix.Missing) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
			}
			return unlink(why + ": la versión queda sin marcador.") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		}
		// Un marcador en la fusión diría que la versión tiene lo que además había en el tronco: queda como borrador, con sus notas
		// y sus adjuntos, y quien mantiene decide si la publica ahí.
		draft := ""
		if !at.Exact {
			draft = fmt.Sprintf("La etiqueta apunta al commit %s, de una rama que llegó al tronco de jig en @%d. El contenido de @%d no es el de la etiqueta: la versión queda como borrador, sin marcador.", // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
				short(rel.CommitSHA), at.Tx, at.Tx)
		}
		title := strings.TrimSpace(rel.Title)
		if title == "" {
			title = rel.Tag
		}
		if len([]rune(title)) > 200 {
			title = string([]rune(title)[:200])
		}
		notes, nerr := r.releaseNotes(rel, tag)
		if nerr != nil {
			return nerr
		}
		if draft != "" {
			notes += "\n\n> " + draft
		}
		made, err := r.s.Releases.Create(ctx, r.proj, r.cp, who, ix.Tip(), releases.Input{Tag: tag, Title: title, Notes: clip(notes, 100000), Tx: at.Tx,
			Prerelease: rel.Prerelease, Publish: draft == "", Imported: true, CreatedAt: rel.CreatedAt, PublishedAt: rel.PublishedAt})
		switch {
		case err == nil:
			if draft == "" {
				pr.created++
			} else {
				pr.unlinked++
				r.addNote(ctx, PieceReleases, rel.Tag, draft, "", rel.URL)
			}
			if err := r.pack(ctx, made, building); err != nil {
				return err
			}
			if err := att.bring(ctx, made, rel); err != nil {
				return err
			}
			if err := r.noteFiles(ctx, who, made); err != nil {
				return err
			}
			pr.detail = att.detail()
			return pr.tick(ctx)
		case releases.IsUserError(err), trunks.IsUserError(err):
			return unlink(err.Error())
		}
		return err
	})
	pr.detail = att.detail()
	if err != nil {
		return err
	}
	return r.plainTags(ctx, pr, ix, who, released)
}

// plainTags pone como marcadores las etiquetas de git que no tienen versión en el origen.
func (r *runner) plainTags(ctx context.Context, pr *progress, ix *CommitIndex, who trunks.Actor, released map[string]bool) error {
	lister, ok := r.prov.(TagLister)
	if !ok {
		return nil
	}
	tags, err := lister.Tags(ctx)
	if errors.Is(err, issueimport.ErrLimit) && !errors.Is(err, issueimport.ErrBudget) {
		r.addNote(ctx, PieceReleases, "etiquetas", "Quedó fuera: "+oneLine(err.Error()), "", "") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		return nil
	} else if err != nil {
		return err
	}
	want := map[string]uint64{}
	source := map[string]string{} // nombre aquí → nombre en el origen
	for _, name := range slices.Sorted(maps.Keys(tags)) {
		if released[name] {
			continue
		}
		at, err := r.place(ctx, ix, tags[name])
		if err != nil {
			return err
		}
		tag := NormalizeTag(name)
		why := ""
		switch {
		case tag == "" || trunks.ValidMarkerName(tag) != nil:
			why = "El nombre no sirve como marcador de jig." // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		case at.Tx == 0:
			why = "Apunta al commit " + short(tags[name]) + ", que no está en el tronco de jig." // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		case !at.Exact:
			why = fmt.Sprintf("Apunta al commit %s, de una rama que llegó al tronco de jig en @%d: un marcador ahí no sería ese contenido.", short(tags[name]), at.Tx) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		case source[tag] != "":
			why = "Su nombre queda igual que el de «" + source[tag] + "», que ya tiene el marcador." // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		default:
			want[tag], source[tag] = at.Tx, name
			continue
		}
		r.addNote(ctx, PieceReleases, "etiqueta "+name, why, "", "") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	put, had := 0, 0
	for chunk := range slices.Chunk(slices.Sorted(maps.Keys(want)), 100) {
		if err := r.canceled(ctx); err != nil {
			return err
		}
		part := map[string]uint64{}
		for _, tag := range chunk {
			part[tag] = want[tag]
		}
		n, have, refused, err := r.s.Releases.ImportTags(ctx, r.proj, who, part)
		if err != nil {
			return err
		}
		put, had = put+n, had+have
		for tag, why := range refused {
			r.addNote(ctx, PieceReleases, "etiqueta "+source[tag], oneLine(why.Error()), "", "") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		}
	}
	if put+had > 0 {
		if pr.detail != "" {
			pr.detail += "; "
		}
		pr.detail += fmt.Sprintf("%d %s", put+had, pluralWord(put+had, "etiqueta sin versión como marcador", "etiquetas sin versión como marcadores")) // idioma: no (nota guardada de la migración)
	}
	return nil
}

// pack deja pedidos el zip y el tar.gz de una versión traída que no los tenga: crearla publicada no los construye.
func (r *runner) pack(ctx context.Context, rel releases.Release, line *sync.Mutex) error {
	if rel.Draft {
		return nil
	}
	have, err := r.s.Releases.Assets(ctx, rel.ID)
	if err != nil {
		return err
	}
	if len(have) >= len(releases.Formats) && !slices.ContainsFunc(have, func(a releases.Asset) bool { return a.State != "ready" }) {
		return nil
	}
	return r.s.Releases.StartBuildInLine(r.proj, rel, r.s.Releases.Mtime(ctx, r.proj.ID, rel.Tx), line)
}

// ---- pull requests ----

// kindOffset separa los ids de los comentarios de un mismo pull request cuando se guardan como comentarios de un issue: los ids de
// reseñas y de comentarios de línea no tienen por qué ser distintos de los de la conversación.
func kindOffset(kind string) int64 {
	switch kind {
	case CommentReview:
		return 1 << 50
	case CommentLine:
		return 2 << 50
	}
	return 0
}

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func (r *runner) person(login string) string {
	if login == "" {
		return r.label()
	}
	return strings.ToLower(r.m.Provider) + ":" + login
}

// noReviewText es el cuerpo de una aprobación o petición de cambios que no escribió nada.
const noReviewText = "Sin comentario." // idioma: no (contenido importado que se guarda en el proyecto)

func verdictText(v string) string {
	switch v {
	case "approved":
		return "aprobó" // idioma: no (contenido importado que se guarda en el proyecto)
	case "changes_requested":
		return "pidió cambios" // idioma: no (contenido importado que se guarda en el proyecto)
	}
	return "comentó" // idioma: no (contenido importado que se guarda en el proyecto)
}

// commentBody arma un comentario importado: una línea de procedencia con enlace al original y el texto con sus referencias neutralizadas.
func (r *runner) commentBody(c Comment) (string, error) {
	return r.commentText(c, "")
}

// commentText es commentBody con el trozo de diff comentado delante del texto.
func (r *runner) commentText(c Comment, quote string) (string, error) {
	who := escMD(c.Author)
	if who == "" {
		who = r.label()
	}
	var head string
	switch c.Kind {
	case CommentReview:
		head = "*Reseña de " + who + ": " + verdictText(c.Verdict) // idioma: no (contenido importado que se guarda en el proyecto)
	case CommentLine:
		where := c.Path
		if c.Line > 0 {
			where += fmt.Sprintf(":%d", c.Line)
		}
		head = "*Comentario de " + who + " sobre `" + strings.ReplaceAll(where, "`", "'") + "`" // idioma: no (contenido importado que se guarda en el proyecto)
	default:
		head = "*Comentario de " + who // idioma: no (contenido importado que se guarda en el proyecto)
	}
	head += " en " + r.label() // idioma: no (contenido importado que se guarda en el proyecto)
	if c.URL != "" {
		head += " · [ver el original](" + c.URL + ")" // idioma: no (contenido importado que se guarda en el proyecto)
	}
	head += "*"
	body, err := md.Neutralize(context.Background(), strings.ReplaceAll(c.Body, "\r\n", "\n"))
	if err != nil {
		return "", err
	}
	if quote != "" {
		head += "\n\n" + quote
	}
	return head + "\n\n" + strings.TrimSpace(body), nil
}

// quotedLines son las últimas líneas del trozo de diff que un comentario de línea comentaba.
func quotedLines(hunk string) string {
	hunk = strings.TrimRight(strings.ReplaceAll(hunk, "\r\n", "\n"), "\n")
	if hunk == "" {
		return ""
	}
	lines := strings.Split(hunk, "\n")
	lines = lines[max(0, len(lines)-6):]
	for i := range lines {
		lines[i] = issueimport.Clip(lines[i], 400)
	}
	text := strings.Join(lines, "\n")
	fence := "```"
	for strings.Contains(text, fence) {
		fence += "`"
	}
	return fence + "diff\n" + text + "\n" + fence
}

// commentBodies son los comentarios ya armados y recortados: el pintor se llama antes de escribir nada. Los de línea llevan
// citado lo que comentaban, salvo los que quedan anclados al diff (anchors), las respuestas y lo que no se puede citar (quotable).
func (r *runner) commentBodies(ctx context.Context, comments []Comment, anchors map[int64]*conv.CommentAnchor) ([]string, error) {
	out := make([]string, len(comments))
	var rule *reglaclaves.Rule // se pregunta a jig solo si hay algo que citar
	for i, c := range comments {
		quote := ""
		if c.Kind == CommentLine && c.ReplyTo == 0 && anchors[c.ID] == nil && c.Hunk != "" {
			if rule == nil {
				asked := reglaclaves.For(ctx, r.s.Mirror, r.proj.JigdProject)
				rule = &asked
			}
			if quotable(*rule, c.Path, c.Hunk) {
				quote = quotedLines(c.Hunk)
			}
		}
		text, err := r.commentText(c, quote)
		if err != nil {
			return nil, err
		}
		out[i] = issues.TrimBody(text)
	}
	return out, nil
}

// quotable dice si el trozo de diff de un archivo se puede citar en un comentario. Es código: con las reglas `[scan]` escritas
// no se cita lo que no entraría en el proyecto, ni lo que pediría confirmarse, que aquí no hay quién confirme. Sin reglas, todo.
func quotable(rule reglaclaves.Rule, p, hunk string) bool {
	if rule.Blocks(p) || rule.AsksName(p) {
		return false
	}
	if !rule.AsksContent(p) {
		return true
	}
	var code strings.Builder
	for l := range strings.SplitSeq(hunk, "\n") {
		if l != "" && !strings.HasPrefix(l, "@@") {
			l = l[1:] // la marca de diff
		}
		code.WriteString(l + "\n")
	}
	line, _ := escritura.SecretLine(p, []byte(code.String()), rule.Except(p))
	return line == 0
}

const refsNote = " Los `#N` y `@usuario` del texto original son de %s: aquí no enlazan a nada." // idioma: no (contenido importado que se guarda en el proyecto)

// anchorsOf sitúa en el diff de @tx los comentarios de línea: por el número y el texto de lo que comentaban. El que no
// aparece tal cual (la línea cambió después en el mismo pull request) se queda fuera del diff, con su trozo citado.
func (r *runner) anchorsOf(ctx context.Context, tx uint64, comments []Comment) map[int64]*conv.CommentAnchor {
	out := map[int64]*conv.CommentAnchor{}
	diffs := map[string]string{}
	for _, c := range comments {
		if c.Kind != CommentLine || c.ReplyTo != 0 || c.Path == "" || c.Hunk == "" || c.HunkLine < 1 || r.s.Mirror == nil {
			continue
		}
		diff, seen := diffs[c.Path]
		if !seen {
			var d jigd.Diff
			if err := r.s.Mirror.Call(ctx, "diff", map[string]any{"project": r.proj.JigdProject, "tx": tx, "path": c.Path}, &d); err == nil {
				for _, f := range d.Files {
					if f.Path == c.Path {
						diff = f.Diff
					}
				}
			}
			diffs[c.Path] = diff
		}
		if diff == "" {
			continue
		}
		side := "new"
		if c.Side == "LEFT" {
			side = "old"
		}
		start := 0
		if c.HunkStart > 0 && c.HunkStart < c.HunkLine {
			start = c.HunkStart
		}
		was, err := conv.RangeFromDiff(c.Hunk, side, start, c.HunkLine, 3)
		if err != nil && start > 0 {
			start = 0
			was, err = conv.RangeFromDiff(c.Hunk, side, 0, c.HunkLine, 3)
		}
		if err != nil {
			continue
		}
		line, ok := conv.Relocate(diff, &conv.CommentAnchor{Tx: tx, Path: c.Path, Side: side, Start: start, Line: c.HunkLine, Ctx: was})
		if !ok {
			continue
		}
		if start > 0 {
			start += line - c.HunkLine
		}
		now, err := conv.RangeFromDiff(diff, side, start, line, 3)
		if err != nil {
			continue
		}
		out[c.ID] = &conv.CommentAnchor{Tx: tx, Path: c.Path, Side: side, Start: start, Line: line, Ctx: now}
	}
	return out
}

// pullBody arma la descripción: el título en negrita, el texto con sus referencias neutralizadas y una nota al pie con el origen.
func (r *runner) pullBody(pr PullRequest, extra string) (string, error) {
	orig := strings.ReplaceAll(pr.Body, "\r\n", "\n")
	body, err := md.Neutralize(context.Background(), orig)
	if err != nil {
		return "", err
	}
	var foot strings.Builder
	link := r.m.Source + pr.Display()
	if pr.URL != "" {
		foot.WriteString("Importado de [" + escMD(link) + "](" + pr.URL + ")") // idioma: no (contenido importado que se guarda en el proyecto)
	} else {
		foot.WriteString("Importado de " + escMD(link)) // idioma: no (contenido importado que se guarda en el proyecto)
	}
	if pr.Author != "" {
		foot.WriteString(", abierto por " + escMD(pr.Author)) // idioma: no (contenido importado que se guarda en el proyecto)
	}
	foot.WriteString(" en " + r.label() + " el " + fmtDay(pr.CreatedAt)) // idioma: no (contenido importado que se guarda en el proyecto)
	switch {
	case pr.Merged:
		foot.WriteString(", unido el " + fmtDay(pr.MergedAt)) // idioma: no (contenido importado que se guarda en el proyecto)
	case !pr.ClosedAt.IsZero():
		foot.WriteString(", cerrado sin unir el " + fmtDay(pr.ClosedAt)) // idioma: no (contenido importado que se guarda en el proyecto)
	}
	if pr.HeadRef != "" && pr.BaseRef != "" {
		foot.WriteString(" (rama `" + strings.ReplaceAll(pr.HeadRef, "`", "'") + "` hacia `" + strings.ReplaceAll(pr.BaseRef, "`", "'") + "`)") // idioma: no (contenido importado que se guarda en el proyecto)
	}
	foot.WriteString(".")
	if body != orig {
		foot.WriteString(fmt.Sprintf(refsNote, r.label()))
	}
	if extra != "" {
		foot.WriteString(" " + extra)
	}
	head := "**" + escMD(strings.TrimSpace(pr.Title)) + "**"
	if strings.TrimSpace(body) == "" {
		return head + "\n\n*" + foot.String() + "*", nil
	}
	return head + "\n\n" + strings.TrimSpace(body) + "\n\n---\n\n*" + foot.String() + "*", nil
}

func (r *runner) pullsPiece(ctx context.Context, pr *progress) error {
	ix, err := r.index(ctx)
	if err != nil {
		return err
	}
	err = r.prov.PullRequests(ctx, func(p PullRequest) error {
		if pr.created+pr.unlinked+pr.failed >= maxPulls {
			return overLimit("una migración trae como mucho %d %s (vuelve a migrar para seguir)", maxPulls, PullWord(r.m.Provider)) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		}
		p.Title, p.Body, p.Author = issueimport.Clip(p.Title, 1000), issueimport.Clip(p.Body, maxBodyText), issueimport.Clip(p.Author, 100)
		pr.total++
		var at Place
		if p.Merged {
			var err error
			if at, err = r.place(ctx, ix, p.MergeSHA); err != nil {
				return err
			}
		}
		var res pullResult
		var err error
		if at.Tx != 0 {
			res, err = r.importMerged(ctx, p, at)
		} else {
			res, err = r.importAsIssue(ctx, p, "", nil)
		}
		if err != nil {
			var we *WaitError
			var pe *PermanentError
			if errors.As(err, &we) || errors.As(err, &pe) || errors.Is(err, issueimport.ErrBudget) || ctx.Err() != nil {
				return err
			}
			pr.failed++
			r.addNote(ctx, PiecePulls, p.Display(), "No se pudo traer: "+oneLine(issueimport.Reason(err)), "", p.URL) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
			return pr.tick(ctx)
		}
		switch {
		case res.unchanged:
			pr.existing++
		case res.created && res.unlinked != "":
			pr.unlinked++
			r.addNote(ctx, PiecePulls, p.Display(), res.unlinked, "", p.URL)
		case res.created:
			pr.created++
		default:
			pr.existing++
		}
		return pr.tick(ctx)
	})
	if err == nil {
		err = r.openPulls(ctx, pr, ix)
	}
	if r.m.Provider == "gitlab" && r.m.TokenSealed == nil && pr.total > 0 {
		pr.detail = "Sin token, GitLab no da los comentarios" // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	return err
}

type pullResult struct {
	created   bool
	unchanged bool
	unlinked  string // por qué no quedó enlazado a un @N
}

// importMerged cuelga el pull request unido del @N en el que llegó al tronco (si su commit de fusión es de una rama fusionada después, lo
// dice): su descripción es la del cambio (si el cambio no tenía una; si la tenía, entra como
// comentario), sus etiquetas se aplican al cambio y su conversación va a la del cambio, con las fechas y los autores de origen.
func (r *runner) importMerged(ctx context.Context, p PullRequest, at Place) (pullResult, error) {
	source, tx := r.m.Source, at.Tx
	through := ""
	if !at.Exact {
		through = fmt.Sprintf("Su commit de fusión %s está en una rama que llegó al tronco en @%d.", short(p.MergeSHA), tx) // idioma: no (contenido importado que se guarda en el proyecto)
	}
	st, err := r.s.Q.GetPullImport(ctx, store.GetPullImportParams{ProjectID: r.proj.ID, Source: source, SourceNumber: int32(p.Number)})
	known := err == nil
	if err != nil && !isNoRows(err) {
		return pullResult{}, err
	}
	if known && st.Proposal != nil {
		r.noteOpenProposal(ctx, p, *st.Proposal)
		return pullResult{unchanged: true}, nil
	}
	if known && !p.UpdatedAt.After(st.SourceUpdatedAt.Time) {
		r.pullAssets(ctx, p.Number, int(st.Tx), 0) // lo que la vez anterior no se pudo copiar
		return pullResult{unchanged: true}, nil
	}
	comments, err := r.conversationOf(ctx, p)
	if err != nil {
		return pullResult{}, err
	}
	labelIDs, _, err := r.labelIDs(ctx, p.Labels)
	if err != nil {
		return pullResult{}, err
	}
	key := fmt.Sprint(tx)
	author := r.person(p.Author)
	var res pullResult
	var description string
	if !known {
		text, err := r.pullBody(p, through)
		if err != nil {
			return pullResult{}, err
		}
		description = issues.TrimBody(text)
	}
	anchors := r.anchorsOf(ctx, tx, comments)
	texts, err := r.commentBodies(ctx, comments, anchors)
	if err != nil {
		return pullResult{}, err
	}
	err = r.s.inTx(ctx, func(q *store.Queries) error {
		res = pullResult{created: !known}
		if !known {
			d, err := q.EnsureDescription(ctx, store.EnsureDescriptionParams{ProjectID: r.proj.ID, SubjectKind: "land", SubjectKey: key})
			if err != nil {
				return err
			}
			body := description
			if d.Body == "" {
				if err := q.SetImportedDescription(ctx, store.SetImportedDescriptionParams{ID: d.ID, Body: body, AuthorName: author, CreatedAt: tstz(p.CreatedAt)}); err != nil {
					return err
				}
			} else if _, err := q.InsertImportedConvComment(ctx, store.InsertImportedConvCommentParams{ProjectID: r.proj.ID, SubjectKind: "land", SubjectKey: key,
				AuthorName: author, Body: body, CreatedAt: tstz(p.CreatedAt)}); err != nil {
				return err
			}
			if err := q.InsertPullImport(ctx, store.InsertPullImportParams{ProjectID: r.proj.ID, Source: source, SourceNumber: int32(p.Number), Tx: int64(tx),
				Title: clip(strings.TrimSpace(p.Title), 300), SourceUpdatedAt: tstz(p.UpdatedAt), ImportedBy: r.by}); err != nil {
				return err
			}
		} else if err := q.TouchPullImport(ctx, store.TouchPullImportParams{ProjectID: r.proj.ID, Source: source, SourceNumber: int32(p.Number), SourceUpdatedAt: tstz(p.UpdatedAt), ImportedBy: r.by}); err != nil {
			return err
		}
		for _, id := range labelIDs {
			if _, err := q.ApplyLabel(ctx, store.ApplyLabelParams{LabelID: id, ProjectID: r.proj.ID, SubjectKind: "land", SubjectKey: key, AppliedBy: author}); err != nil {
				return err
			}
		}
		done := map[string]bool{}
		threads := map[int64]uuid.UUID{} // comentario de línea del origen → el de aquí que abre su hilo
		rows, err := q.ListPullImportedComments(ctx, store.ListPullImportedCommentsParams{ProjectID: r.proj.ID, Source: source, SourceNumber: int32(p.Number)})
		if err != nil {
			return err
		}
		for _, d := range rows {
			done[fmt.Sprintf("%s/%d", d.Kind, d.SourceCommentID)] = true
			if d.Kind == CommentLine {
				threads[d.SourceCommentID] = d.CommentID
			}
		}
		for i, c := range comments {
			if done[fmt.Sprintf("%s/%d", c.Kind, c.ID)] || strings.TrimSpace(c.Body) == "" {
				continue
			}
			in := store.InsertImportedPullCommentParams{ProjectID: r.proj.ID, SubjectKey: key, AuthorName: r.person(c.Author), Body: texts[i], CreatedAt: tstz(c.CreatedAt)}
			root, reply := threads[c.ReplyTo]
			if reply && c.Kind == CommentLine {
				in.ThreadID = &root
			} else if a := anchors[c.ID]; a != nil && c.Kind == CommentLine {
				at, line, ctxJSON := int64(a.Tx), int32(a.Line), []byte(nil)
				if ctxJSON, err = json.Marshal(a.Ctx); err != nil {
					return err
				}
				in.AnchorTx, in.AnchorPath, in.AnchorSide, in.AnchorLine, in.AnchorCtx = &at, &a.Path, &a.Side, &line, ctxJSON
				if a.Start > 0 {
					start := int32(a.Start)
					in.AnchorStart = &start
				}
			}
			comment, err := q.InsertImportedPullComment(ctx, in)
			if err != nil {
				return err
			}
			if c.Kind == CommentLine {
				if reply {
					threads[c.ID] = root
				} else {
					threads[c.ID] = comment
				}
			}
			if err := q.InsertPullImportComment(ctx, store.InsertPullImportCommentParams{ProjectID: r.proj.ID, Source: source, SourceNumber: int32(p.Number),
				Kind: c.Kind, SourceCommentID: c.ID, CommentID: comment}); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		r.pullAssets(ctx, p.Number, int(tx), 0)
	}
	return res, err
}

// importAsIssue guarda como issue cerrado el pull request que no tiene un @N al que colgar: el cerrado sin unir, y el unido cuyo commit no
// está en el tronco. Un pull request no es una propuesta de jighub: una propuesta necesita su parche contra un @N y una cuenta, y de un
// pull request cerrado el origen ya no entrega ninguna de las dos cosas de forma fiable.
// conversationOf lee la conversación de un pull request. Si no cabe entera se guardan las primeras intervenciones y queda anotado.
func (r *runner) conversationOf(ctx context.Context, p PullRequest) ([]Comment, error) {
	comments, err := r.prov.Conversation(ctx, p.Number)
	if errors.Is(err, issueimport.ErrLimit) && !errors.Is(err, issueimport.ErrBudget) { // con el tope global no se guarda a medias
		r.addNote(ctx, PiecePulls, p.Display(), "Quedó fuera: "+oneLine(err.Error()), "", p.URL) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		return comments, nil
	}
	return comments, err
}

// openWhy, si no está vacío, es de uno abierto que no se pudo traer como propuesta: entra como issue abierto, y dice por qué.
// read, si no es nil, es su conversación ya leída: de la lista del repositorio solo se puede sacar una vez.
func (r *runner) importAsIssue(ctx context.Context, p PullRequest, openWhy string, read []Comment) (pullResult, error) {
	source := r.m.Source + "/pulls"
	st, err := r.s.Issues.ImportStateOf(ctx, r.cp, source, p.Number)
	if err != nil {
		return pullResult{}, err
	}
	if st.Known && (st.Moved || !p.UpdatedAt.After(st.SourceUpdated)) {
		if !st.Moved {
			r.pullAssets(ctx, p.Number, 0, st.Number)
		}
		return pullResult{unchanged: true}, nil
	}
	if openWhy == "" {
		if old, err := r.s.Q.GetPullImport(ctx, store.GetPullImportParams{ProjectID: r.proj.ID, Source: r.m.Source, SourceNumber: int32(p.Number)}); err == nil && old.Proposal != nil {
			r.noteOpenProposal(ctx, p, *old.Proposal)
			return pullResult{unchanged: true}, nil
		} else if err != nil && !isNoRows(err) {
			return pullResult{}, err
		}
	}
	comments := read
	if comments == nil {
		if comments, err = r.conversationOf(ctx, p); err != nil {
			return pullResult{}, err
		}
	}
	why := ""
	extra := capital(PullWord(r.m.Provider)) + " cerrado sin unir." // idioma: no (contenido importado que se guarda en el proyecto)
	reason := issues.NotPlanned
	if p.Merged {
		reason = issues.Resolved
		why = "Se unió en " + r.label() + ", pero su commit de fusión " + short(p.MergeSHA) + " no aparece en el tronco de jig: queda como issue cerrado." // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		extra = capital(PullWord(r.m.Provider)) + " unido en " + r.label() + ", sin @N al que colgarlo."                                                   // idioma: no (contenido importado que se guarda en el proyecto)
	}
	if openWhy != "" {
		why = "No entró como propuesta, queda como issue abierto: " + openWhy // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		extra, reason = why, ""
	}
	body, err := r.pullBody(p, extra)
	if err != nil {
		return pullResult{}, err
	}
	texts, err := r.commentBodies(ctx, comments, nil)
	if err != nil {
		return pullResult{}, err
	}
	in := issues.ImportInput{Source: source, SourceNumber: p.Number, SourceUpdated: p.UpdatedAt, Title: p.Title, Body: body, Author: r.person(p.Author),
		Open: false, Reason: reason, ClosedBy: r.label(), CreatedAt: p.CreatedAt, By: r.by}
	if openWhy != "" {
		in.Open, in.ClosedBy = true, ""
	}
	if !p.ClosedAt.IsZero() {
		t := p.ClosedAt
		in.ClosedAt = &t
	}
	for _, l := range p.Labels {
		in.Labels = append(in.Labels, issues.ImportLabel{Name: l.Name, Color: l.Color, Description: l.Description})
	}
	in.Labels = append(in.Labels, issues.ImportLabel{Name: PullWord(r.m.Provider), Color: "6b7280", Description: "Venía de un " + PullWord(r.m.Provider) + " del origen"}) // idioma: no (contenido importado que se guarda en el proyecto)
	if strings.HasPrefix(openWhy, "choca") {
		in.Labels = append(in.Labels, issues.ImportLabel{Name: "choca", Color: "dc2626", Description: "No se pudo unir tal cual"}) // idioma: no (contenido importado que se guarda en el proyecto)
	}
	for i, c := range comments {
		in.Comments = append(in.Comments, issues.ImportComment{SourceID: c.ID + kindOffset(c.Kind), Author: r.person(c.Author), Body: texts[i], CreatedAt: c.CreatedAt})
	}
	out, err := r.s.Issues.Import(ctx, r.cp, in)
	if err != nil {
		return pullResult{}, err
	}
	r.pullAssets(ctx, p.Number, 0, out.Number)
	return pullResult{created: out.Created, unlinked: why}, nil
}
