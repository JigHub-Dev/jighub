package issueload

// Recorrer un archivo: en seco (para comprobarlo entero y contar) o escribiéndolo, dentro de una sola transacción. Es el mismo
// recorrido, así que lo que se enseña antes de confirmar es lo que entra.
//
// Nada de aquí pasa por los servicios que avisan: se escribe en las tablas. No hay avisos, webhooks, suscripciones,
// asignaciones ni referencias registradas; los autores son «importado:nombre» sin cuenta (author_kind 'system'); y los cambios
// del tronco atados a un issue quedan como menciones que nada lee para cerrar ni reabrir.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/gallery"
	"jighub/internal/imaging"
	"jighub/internal/issuefile"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

const (
	maxNumber       = 1_000_000 // el #N más alto que se admite
	maxPerIssue     = 100       // bloqueadores, etiquetas y cambios de un issue
	maxNoteNames    = 20        // asignados que se nombran al pie
	maxEmojis       = 20
	maxUnknownTypes = 10 // nombres de tipos que no están aquí que se nombran en el resumen
	marksPage       = 5000
	defaultColor    = "6b7280"
	descriptionMark = "*Sin descripción.*"
)

// summary es lo que hay en un archivo.
type summary struct {
	source      string
	exportedBy  string
	exportedAt  time.Time
	issues      int
	comments    int
	neutralised int // referencias y menciones que quedan como texto
	// untyped son los issues que traían un tipo que aquí no hay y entran sin él; unknownTypes, sus nombres (nunca nil).
	untyped      int
	unknownTypes []string
	// images son las que entran; imagesLost, las referencias a imágenes que se quedan sin ella.
	images     int
	imagesLost int
}

// issueInfo es lo que de un issue hace falta recordar entre pasadas.
type issueInfo struct {
	id        uuid.UUID
	author    string
	createdAt time.Time
	note      string // asignados y traslado, para el pie de la descripción
	described bool
}

type root struct {
	id    uuid.UUID
	issue int
	root  bool
}

type loading struct {
	a      *issuefile.Archive
	max    issuefile.Limits
	p      store.Project
	q      store.Querier // la transacción que escribe; en seco, el servicio, y solo se lee
	dry    bool
	now    time.Time
	refs   refs
	lands  map[int64]bool // los @N que aquí son el mismo cambio
	nums   []int
	infos  map[int]*issueInfo
	labels map[string]uuid.UUID // por nombre en minúsculas
	stones map[string]uuid.UUID // hitos, por título en minúsculas
	types  map[string]uuid.UUID // tipos de la organización por nombre en minúsculas; nil hasta que un issue traiga uno
	stored int
	sum    summary

	// images es el interruptor de la instalación; pics, la imagen de aquí que será cada una del archivo; owned, las que publicó
	// cada comentario del archivo. imageBytes es lo que ocupan ya recodificadas, a cuenta de importer.
	images     bool
	importer   uuid.UUID
	pics       map[uuid.UUID]uuid.UUID
	owned      map[string][]issuefile.ImageRef
	imageBytes int64
	// docs, attached y fileBytes son lo mismo para los archivos adjuntos, que entran con o sin imágenes.
	docs      map[uuid.UUID]uuid.UUID
	attached  map[string][]issuefile.FileRef
	fileBytes int64
}

func (l *loading) has(n int64) bool { return n > 0 && n <= maxNumber && l.infos[int(n)] != nil }

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func tsp(t *time.Time, now time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return ts(clamp(*t, now))
}

func ptr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// cut recorta s a n bytes sin partir una letra.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// fit reescribe las referencias de src, lo deja en room bytes y cuenta las que quedan como texto. Se recorta antes de reescribir:
// cortar lo ya reescrito podría abrir un trozo de código y dejar viva una mención, y un texto sin recortar puede pasar de los
// topes con los que se buscan las referencias. No se quitan espacios del principio: cambiarían lo que es código.
func (l *loading) fit(ctx context.Context, src string, room int) (string, error) {
	// Las imágenes, antes de recortar: ningún identificador ajeno llega al texto.
	src, lost := conv.RewriteImageRefs(strings.Trim(multiline(src), "\n"), func(id uuid.UUID) (uuid.UUID, bool) {
		here, ok := l.pics[id]
		return here, ok
	})
	src, gone := conv.RewriteFileRefs(src, func(id uuid.UUID) (uuid.UUID, bool) {
		here, ok := l.docs[id]
		return here, ok
	})
	l.sum.imagesLost += lost + gone
	for budget := room; budget > 0; {
		out, n, err := l.refs.rewrite(ctx, cut(src, budget))
		if err != nil {
			return "", err
		}
		if len(out) <= room {
			l.sum.neutralised += n
			return out, nil
		}
		budget -= len(out) - room + 16
	}
	return "", nil
}

// run recorre el archivo entero.
func (l *loading) run(ctx context.Context) error {
	m, err := l.a.Manifest()
	if err != nil {
		return err
	}
	if m.LastNumber < 0 || m.LastNumber > maxNumber {
		return issuefile.Invalid("el último número no es válido")
	}
	l.lands, l.infos = map[int64]bool{}, map[int]*issueInfo{}
	l.labels, l.stones = map[string]uuid.UUID{}, map[string]uuid.UUID{}
	l.refs = refs{org: m.Source.Org, project: m.Source.Project, item: func(n uint64) bool { return l.has(int64(min(n, maxNumber+1))) },
		land: func(n uint64) bool { return n < 1<<62 && l.lands[int64(n)] }}
	l.sum = summary{source: origin(m.Source), exportedBy: name(m.ExportedBy), exportedAt: clamp(m.CreatedAt, l.now), unknownTypes: []string{}}
	l.pics, l.owned = map[uuid.UUID]uuid.UUID{}, map[string][]issuefile.ImageRef{}
	if l.images {
		for _, img := range l.a.Images() {
			l.pics[img.ID] = uuid.New()
			l.owned[img.Comment] = append(l.owned[img.Comment], img)
		}
	}

	l.docs, l.attached = map[uuid.UUID]uuid.UUID{}, map[string][]issuefile.FileRef{}
	for _, f := range l.a.Files() {
		l.docs[f.ID] = uuid.New()
		l.attached[f.Comment] = append(l.attached[f.Comment], f)
	}

	if err := l.marks(ctx); err != nil {
		return err
	}
	last, err := l.survey(m.LastNumber)
	if err != nil {
		return err
	}
	if has, err := l.q.ProjectHasNumbered(ctx, l.p.ID); err != nil {
		return err
	} else if has {
		return ErrNotEmpty
	}
	if !l.dry {
		// Lo primero que se escribe: si alguien abrió algo mientras tanto, no entra nada.
		if _, err := l.q.ClaimEmptyNumbering(ctx, store.ClaimEmptyNumberingParams{ProjectID: l.p.ID, LastNumber: int32(last)}); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotEmpty
		} else if err != nil {
			return err
		}
	}
	for _, step := range []func(context.Context) error{l.loadLabels, l.milestones, l.issues, l.relations, l.comments, l.descriptions, l.events, l.finish} {
		if err := step(ctx); err != nil {
			return err
		}
	}
	return nil
}

// marks compara las huellas del archivo con el tronco de aquí, los dos por orden: en memoria solo quedan los @N que coinciden.
func (l *loading) marks(ctx context.Context) error {
	var page []store.ExportTrunkMarksRow
	after, done := int64(-1), false
	prev := int64(0)
	return issuefile.Each(l.a, issuefile.ChangesName, l.max.Changes, func(c issuefile.Change) error {
		if c.Tx <= prev || !reMark.MatchString(c.Mark) {
			return issuefile.Invalid("las huellas de los cambios no van en orden")
		}
		prev = c.Tx
		for !done {
			if len(page) > 0 && page[len(page)-1].Tx >= c.Tx {
				break
			}
			rows, err := l.q.ExportTrunkMarks(ctx, store.ExportTrunkMarksParams{ProjectID: l.p.ID, AfterTx: after, MaxRows: marksPage})
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				done = true
				break
			}
			page, after = rows, rows[len(rows)-1].Tx
		}
		i, found := slices.BinarySearchFunc(page, c.Tx, func(r store.ExportTrunkMarksRow, tx int64) int {
			return int(min(max(r.Tx-tx, -1), 1))
		})
		if found && issuefile.ChangeMark(page[i].Tx, page[i].Kind, page[i].Agent, page[i].LandedAt.Time) == c.Mark {
			l.lands[c.Tx] = true
		}
		return nil
	})
}

// survey mira todos los issues antes de escribir nada: qué números hay y que sus relaciones no den vueltas. Devuelve el último
// número que quedará repartido.
func (l *loading) survey(lastNumber int) (int, error) {
	parents, blocks := map[int][]int{}, map[int][]int{}
	var tally issuefile.Tally
	prev := 0
	err := issuefile.Each(l.a, issuefile.IssuesName, l.max.Issues, func(i issuefile.Issue) error {
		if i.Number <= prev || i.Number > maxNumber {
			return issuefile.Invalid("los issues no van por número, o uno se repite")
		}
		prev = i.Number
		if over := tally.Add(i, l.max); over != "" {
			return issuefile.Invalid("hay más de %d %s", l.max.Relations, over)
		}
		if len(i.BlockedBy) > maxPerIssue {
			return issuefile.Invalid("el issue #%d tiene demasiadas dependencias", i.Number)
		}
		l.nums = append(l.nums, i.Number)
		l.infos[i.Number] = &issueInfo{}
		if i.Parent != 0 {
			parents[i.Number] = []int{i.Parent}
		}
		if len(i.BlockedBy) > 0 {
			blocks[i.Number] = i.BlockedBy
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	for _, g := range []map[int][]int{parents, blocks} {
		for n, to := range g {
			for _, m := range to {
				if m == n || l.infos[m] == nil {
					return 0, issuefile.Invalid("el issue #%d se relaciona con uno que no está", n)
				}
			}
		}
	}
	if cycle(parents, issues.MaxDepth-1) {
		return 0, issuefile.Invalid("los sub-issues dan una vuelta o pasan de %d niveles", issues.MaxDepth)
	}
	if cycle(blocks, 0) {
		return 0, issuefile.Invalid("las dependencias dan una vuelta")
	}
	return max(lastNumber, prev), nil
}

func (l *loading) loadLabels(ctx context.Context) error {
	org, err := l.q.ListOrgLabels(ctx, l.p.OrgID)
	if err != nil {
		return err
	}
	mine, err := l.q.ListProjectLabels(ctx, &l.p.ID)
	if err != nil {
		return err
	}
	own, err := l.q.ProjectHasOwnLabels(ctx, l.p.ID)
	if err != nil {
		return err
	}
	for _, x := range append(org, mine...) { // la del proyecto manda sobre la de la organización
		if own && x.ProjectID == nil && labels.IsFactory(x.Name) {
			continue // ese proyecto no hereda las de fábrica
		}
		l.labels[strings.ToLower(x.Name)] = x.ID
	}
	return issuefile.Each(l.a, issuefile.LabelsName, l.max.Labels, func(x issuefile.Label) error {
		n := issues.CleanLabelName(line(x.Name, 200))
		key := strings.ToLower(n)
		if _, had := l.labels[key]; had || n == "" {
			return nil
		}
		l.labels[key] = uuid.Nil
		if l.dry {
			return nil
		}
		color := strings.ToLower(strings.TrimPrefix(x.Color, "#"))
		if !reHex.MatchString(color) {
			color = defaultColor
		}
		row, err := l.q.CreateLabel(ctx, store.CreateLabelParams{OrgID: l.p.OrgID, ProjectID: &l.p.ID, Name: n, Color: color, Description: line(x.Description, 200)})
		l.labels[key] = row.ID
		return err
	})
}

// typeID busca el tipo de la organización de destino que se llama como dice el archivo. nil si no hay ninguno: el issue entra
// sin tipo, se cuenta y el nombre queda para el resumen. No se crean tipos.
func (l *loading) typeID(ctx context.Context, said string) (*uuid.UUID, error) {
	if l.types == nil {
		// Los de fábrica se siembran la primera vez que hacen falta: aquí existen aunque nadie los haya mirado aún.
		if err := l.q.SeedIssueTypes(ctx, l.p.OrgID); err != nil {
			return nil, err
		}
		rows, err := l.q.ListIssueTypes(ctx, l.p.OrgID)
		if err != nil {
			return nil, err
		}
		l.types = map[string]uuid.UUID{}
		for _, r := range rows {
			l.types[strings.ToLower(line(r.Name, 200))] = r.ID
		}
	}
	// El nombre viene de fuera: en una línea, sin caracteres invisibles y, para enseñarlo, con el tope de un tipo.
	clean := line(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, said), 200)
	if id, ok := l.types[strings.ToLower(clean)]; ok {
		return &id, nil
	}
	l.sum.untyped++
	shown := line(clean, issues.MaxTypeName)
	if shown != "" && len(l.sum.unknownTypes) < maxUnknownTypes && !slices.ContainsFunc(l.sum.unknownTypes, func(x string) bool { return strings.EqualFold(x, shown) }) {
		l.sum.unknownTypes = append(l.sum.unknownTypes, shown)
	}
	return nil, nil
}

// milestoneTitle aplica las reglas del título de un hito.
func milestoneTitle(s string) string {
	return strings.TrimSpace(line(issues.CleanLabelName(line(s, 200)), 80))
}

func (l *loading) milestones(ctx context.Context) error {
	return issuefile.Each(l.a, issuefile.MilestonesName, l.max.Milestones, func(m issuefile.Milestone) error {
		title := milestoneTitle(m.Title)
		key := strings.ToLower(title)
		if _, had := l.stones[key]; had || title == "" {
			return nil
		}
		desc, err := l.fit(ctx, m.Description, conv.MaxBody)
		if err != nil {
			return err
		}
		l.stored += len(title) + len(desc)
		l.stones[key] = uuid.Nil
		if l.dry {
			return nil
		}
		params := store.InsertLoadedMilestoneParams{ProjectID: l.p.ID, Title: title, Description: desc, State: oneOf(m.State, "open", "closed"),
			CreatedBy: person(m.CreatedBy), CreatedAt: ts(clamp(m.CreatedAt, l.now)), ClosedAt: tsp(m.ClosedAt, l.now)}
		if due, err := time.Parse(time.DateOnly, m.DueOn); err == nil {
			params.DueOn = pgtype.Date{Time: due, Valid: true}
		}
		id, err := l.q.InsertLoadedMilestone(ctx, params)
		l.stones[key] = id
		return err
	})
}

func (l *loading) issues(ctx context.Context) error {
	pinned := 0
	return issuefile.Each(l.a, issuefile.IssuesName, l.max.Issues, func(i issuefile.Issue) error {
		info := l.infos[i.Number]
		if info == nil {
			return issuefile.Invalid("el archivo cambió mientras se leía")
		}
		title := line(i.Title, 200)
		if title == "" {
			return issuefile.Invalid("el issue #%d no tiene título", i.Number)
		}
		info.author, info.createdAt = person(i.Author.Name), clamp(i.CreatedAt, l.now)
		var note []string
		if len(i.Assignees) > 0 {
			var who []string
			for _, a := range i.Assignees[:min(len(i.Assignees), maxNoteNames)] {
				who = append(who, "`"+name(a.Name)+"`")
			}
			note = append(note, "Asignado allí a "+strings.Join(who, ", ")+".")
		}
		if i.Moved {
			note = append(note, "Allí se transfirió a otro proyecto.")
		}
		info.note = strings.Join(note, " ")
		l.sum.issues++
		l.stored += len(title)

		updated := clamp(i.UpdatedAt, l.now)
		if updated.Before(info.createdAt) {
			updated = info.createdAt
		}
		p := store.InsertLoadedIssueParams{
			ProjectID: l.p.ID, Number: int32(i.Number), Title: title, Kind: oneOf(i.Kind, "issue", "pregunta", "idea"),
			State: oneOf(i.State, "open", "closed"), Status: oneOf(i.Status, "todo", "doing", "review"), Accepted: i.Accepted,
			AuthorName: info.author, Locked: i.Locked, CreatedAt: ts(info.createdAt), UpdatedAt: ts(updated),
		}
		if i.Locked {
			p.LockReason = oneOf(i.LockReason, issues.LockReasons...)
		}
		// Fuera de rango entra sin estimar. La escala del destino no se toca: la enciende quien administra el proyecto.
		if i.Estimate != nil && *i.Estimate >= 0 && *i.Estimate <= issues.MaxEstimate {
			p.Estimate = i.Estimate
		}
		// Una fecha que no se entiende entra como sin fecha.
		if due, err := issues.ParseDue(i.DueOn); err == nil {
			p.DueOn, p.DueQuiet = due, issues.QuietDue(due, l.now)
		}
		if p.State == "closed" {
			reason := oneOf(i.CloseReason, issues.Resolved, "not_planned", "duplicate")
			p.CloseReason = &reason
			p.ClosedAt = tsp(i.ClosedAt, l.now)
			if !p.ClosedAt.Valid {
				p.ClosedAt = ts(updated)
			}
			if i.ClosedBy != "" {
				p.ClosedBy = ptr(person(i.ClosedBy))
			}
			if i.ClosedByTx > 0 && l.lands[i.ClosedByTx] {
				p.ClosedByTx = &i.ClosedByTx
			}
			if reason == "duplicate" && i.DuplicateOf != i.Number && l.has(int64(i.DuplicateOf)) {
				of := int32(i.DuplicateOf)
				p.DuplicateOf = &of
			}
		}
		if i.PinnedAt != nil && pinned < issues.MaxPinned {
			pinned++
			p.PinnedAt = tsp(i.PinnedAt, l.now)
		}
		var stone string
		if stone = milestoneTitle(i.Milestone); stone != "" {
			if id, ok := l.stones[strings.ToLower(stone)]; ok && id != uuid.Nil {
				p.MilestoneID = &id
			}
		}
		if i.Type != "" {
			id, err := l.typeID(ctx, i.Type)
			if err != nil {
				return err
			}
			p.TypeID = id
		}
		if l.dry {
			return nil
		}
		id, err := l.q.InsertLoadedIssue(ctx, p)
		if err != nil {
			return err
		}
		info.id = id
		key := strconv.Itoa(i.Number)
		for _, n := range i.Labels[:min(len(i.Labels), maxPerIssue)] {
			lid, ok := l.labels[strings.ToLower(issues.CleanLabelName(line(n, 200)))]
			if !ok {
				continue
			}
			if _, err := l.q.ApplyLabel(ctx, store.ApplyLabelParams{LabelID: lid, ProjectID: l.p.ID, SubjectKind: "issue", SubjectKey: key, AppliedBy: info.author}); err != nil {
				return err
			}
		}
		for _, c := range i.Changes[:min(len(i.Changes), maxPerIssue)] {
			if c.Tx <= 0 || !l.lands[c.Tx] {
				continue
			}
			if err := l.q.InsertLoadedLink(ctx, store.InsertLoadedLinkParams{ProjectID: l.p.ID, IssueNumber: int32(i.Number), Tx: c.Tx}); err != nil {
				return err
			}
		}
		return nil
	})
}

// relations ata padres y bloqueos, ya con todos los issues escritos.
func (l *loading) relations(ctx context.Context) error {
	if l.dry {
		return nil
	}
	return issuefile.Each(l.a, issuefile.IssuesName, l.max.Issues, func(i issuefile.Issue) error {
		info := l.infos[i.Number]
		if i.Parent != 0 {
			if err := l.q.SetIssueParent(ctx, store.SetIssueParentParams{ChildID: info.id, ParentID: l.infos[i.Parent].id, CreatedBy: Prefix + "desconocido"}); err != nil {
				return err
			}
			// El puesto entre sus hermanos es el de allí, no el orden en que entran.
			if err := l.q.SetIssueChildPosition(ctx, store.SetIssueChildPositionParams{ParentID: l.infos[i.Parent].id, ChildID: info.id,
				Position: int32(min(max(i.Position, 0), maxNumber))}); err != nil {
				return err
			}
		}
		for _, b := range i.BlockedBy {
			if _, err := l.q.AddIssueBlock(ctx, store.AddIssueBlockParams{BlockerID: l.infos[b].id, BlockedID: info.id, CreatedBy: Prefix + "desconocido"}); err != nil {
				return err
			}
		}
		return nil
	})
}

// reactions es el pie con las reacciones del origen: aquí no hay cuentas que las hayan puesto.
func reactions(list []issuefile.Reaction) string {
	var out []string
	for _, x := range list[:min(len(list), maxEmojis)] {
		e := line(x.Emoji, 16)
		if e == "" || x.Count < 1 || strings.ContainsAny(e, "` ") {
			continue
		}
		out = append(out, fmt.Sprintf("`%s` ×%d", e, min(x.Count, 1_000_000)))
	}
	if len(out) == 0 {
		return ""
	}
	return "\n\n*Reacciones allí: " + strings.Join(out, ", ") + "*"
}

// header dice de dónde viene un texto y quién lo escribió allí. El origen, el nombre y la fecha son los que dice el archivo, que
// puede decir cualquier cosa (también que sale de esta instalación): se enseñan como lo que él dice.
func (l *loading) header(author string, at time.Time) string {
	return "*Importado de un archivo. Según él, lo escribió `" + strings.TrimPrefix(author, Prefix) + "` en `" + l.sum.source + "` el " +
		at.Format(time.DateOnly) + ".*"
}

func (l *loading) comments(ctx context.Context) error {
	seen := map[string]root{} // por el id del archivo
	return issuefile.Each(l.a, issuefile.CommentsName, l.max.Comments, func(c issuefile.Comment) error {
		info := l.infos[c.Issue]
		if info == nil || c.ID == "" || len(c.ID) > 64 {
			return issuefile.Invalid("un comentario es de un issue que no está, o no tiene identificador")
		}
		if _, dup := seen[c.ID]; dup {
			return issuefile.Invalid("un comentario se repite")
		}
		role := oneOf(c.Role, "comment", "description")
		if role != c.Role {
			return issuefile.Invalid("un comentario no es ni comentario ni descripción")
		}
		id := uuid.New()
		var thread *uuid.UUID
		if c.Thread != "" {
			r, ok := seen[c.Thread]
			if !ok || !r.root || r.issue != c.Issue || role != "comment" {
				return issuefile.Invalid("una respuesta del issue #%d no cuelga de un hilo suyo", c.Issue)
			}
			thread = &r.id
		}
		seen[c.ID] = root{id: id, issue: c.Issue, root: thread == nil && role == "comment"}
		if role == "description" {
			// Exportar no saca una descripción borrada, y aquí dejaría el issue sin decir que viene de fuera.
			if c.Deleted {
				return issuefile.Invalid("la descripción del issue #%d viene borrada", c.Issue)
			}
			if info.described {
				return issuefile.Invalid("el issue #%d tiene dos descripciones", c.Issue)
			}
			info.described = true
		}

		created := clamp(c.CreatedAt, l.now)
		author := Prefix + "desconocido"
		if c.Author != nil {
			author = person(c.Author.Name)
		}
		var body string
		if c.Deleted {
			body = "*Aquí había un comentario que no se exportó.*"
		} else {
			foot := reactions(c.Reactions)
			if role == "description" && info.note != "" {
				foot += "\n\n*" + info.note + "*"
				info.note = ""
			}
			head := l.header(author, created) + "\n\n"
			own, err := l.fit(ctx, c.Body, conv.MaxBody-len(head)-len(foot))
			if err != nil {
				return err
			}
			body = head + own + foot
		}
		l.sum.comments++
		l.stored += len(body)
		var named []issuefile.ImageRef
		var files []issuefile.FileRef
		if !c.Deleted {
			for _, f := range l.attached[c.ID] {
				if strings.Contains(body, conv.IssueFilePath(l.docs[f.ID])) {
					files = append(files, f)
				}
			}
			for _, img := range l.owned[c.ID] {
				if strings.Contains(body, conv.IssueImagePath(l.pics[img.ID])) {
					named = append(named, img)
				}
			}
		}
		if l.dry {
			if err := l.files(ctx, id, files); err != nil {
				return err
			}
			return l.pictures(ctx, id, named)
		}
		p := store.InsertLoadedCommentParams{ID: id, ProjectID: l.p.ID, SubjectKey: strconv.Itoa(c.Issue), Role: role, ThreadID: thread,
			AuthorName: author, Body: body, CreatedAt: ts(created), EditedAt: tsp(c.EditedAt, l.now)}
		if c.Resolved && thread == nil && role == "comment" {
			p.ResolvedAt, p.ResolvedBy = ts(created), ptr(person(c.ResolvedBy))
		}
		if err := l.q.InsertLoadedComment(ctx, p); err != nil {
			return err
		}
		if err := l.pictures(ctx, id, named); err != nil {
			return err
		}
		if err := l.files(ctx, id, files); err != nil {
			return err
		}
		if c.Hidden != nil && !c.Deleted {
			_, err := l.q.InsertConvHidden(ctx, store.InsertConvHiddenParams{ProjectID: l.p.ID, SubjectKind: "issue", SubjectKey: p.SubjectKey, CommentID: &id,
				Reason: oneOf(c.Hidden.Reason, "", "spam", "abuso", "fuera-de-tema", "resuelto", "ruido", "acalorado"), ByName: Prefix + "desconocido"})
			return err
		}
		return nil
	})
}

// pictures pasa las imágenes del comentario por el mismo camino que una subida (tipo por el contenido, píxeles antes de
// decodificar y recodificación sin metadatos) y, fuera de la comprobación, las guarda publicadas por comment.
func (l *loading) pictures(ctx context.Context, comment uuid.UUID, list []issuefile.ImageRef) error {
	for _, img := range list {
		data, err := l.a.ReadImage(img)
		if err != nil {
			return err
		}
		pic, err := prepare(ctx, data)
		if err != nil {
			return err
		}
		l.sum.images++
		l.imageBytes += int64(len(pic.Data))
		if l.imageBytes > l.max.ImagesBytes {
			return issuefile.Invalid("las imágenes pasan de %d MiB", l.max.ImagesBytes>>20)
		}
		if l.dry {
			continue
		}
		if err := l.q.InsertLoadedImage(ctx, store.InsertLoadedImageParams{ID: l.pics[img.ID], ProjectID: l.p.ID, CommentID: comment,
			UploaderID: l.importer, Mime: pic.MIME, Data: pic.Data}); err != nil {
			return err
		}
	}
	return nil
}

// files guarda publicados por comment sus archivos adjuntos, tal cual: solo se sirven como descarga.
func (l *loading) files(ctx context.Context, comment uuid.UUID, list []issuefile.FileRef) error {
	for _, f := range list {
		data, err := l.a.ReadFile(f)
		if err != nil {
			return err
		}
		if l.fileBytes += int64(len(data)); l.fileBytes > l.max.FilesBytes {
			return issuefile.Invalid("los archivos adjuntos pasan de %d MiB", l.max.FilesBytes>>20)
		}
		if l.dry {
			continue
		}
		name := conv.FileName(f.Name)
		if name == "" {
			name = "adjunto"
		}
		if err := l.q.InsertImportedFile(ctx, store.InsertImportedFileParams{ID: l.docs[f.ID], ProjectID: l.p.ID, CommentID: comment,
			UploaderID: l.importer, Data: data, FileName: name}); err != nil {
			return err
		}
	}
	return nil
}

// prepare es gallery.PreparePicture esperando a que haya turno, como locate. Lo que la imagen tiene de malo rechaza el archivo.
func prepare(ctx context.Context, data []byte) (gallery.Picture, error) {
	wait := 100 * time.Millisecond
	for try := 1; ; try++ {
		pic, err := gallery.PreparePicture(ctx, data)
		var bad imaging.Error
		switch {
		case err == nil:
			return pic, nil
		case errors.Is(err, imaging.ErrBusy) && try < locateTries:
		case errors.Is(err, imaging.ErrBusy):
			return pic, err
		case errors.As(err, &bad):
			return pic, issuefile.Invalid("una imagen no se admite (%s)", strings.TrimSuffix(bad.Error(), "."))
		default:
			return pic, err
		}
		select {
		case <-ctx.Done():
			return pic, ctx.Err()
		case <-time.After(wait):
		}
		wait = min(2*wait, 5*time.Second)
	}
}

// descriptions escribe la de los issues que no traían: es donde se lee de dónde vienen.
func (l *loading) descriptions(ctx context.Context) error {
	missing := 0
	for _, n := range l.nums {
		if !l.infos[n].described {
			missing++
		}
	}
	// Las que se ponen cuentan: con ellas el proyecto tiene que poder volver a salir.
	if l.sum.comments+missing > l.max.Comments {
		return issuefile.Invalid("hay más de %d comentarios, contando la descripción que se pone a cada issue que no la trae", l.max.Comments)
	}
	for _, n := range l.nums {
		info := l.infos[n]
		if info.described {
			continue
		}
		body := l.header(info.author, info.createdAt) + "\n\n" + descriptionMark
		if info.note != "" {
			body += "\n\n*" + info.note + "*"
		}
		l.stored += len(body)
		if l.dry {
			continue
		}
		if err := l.q.InsertLoadedComment(ctx, store.InsertLoadedCommentParams{ID: uuid.New(), ProjectID: l.p.ID, SubjectKey: strconv.Itoa(n),
			Role: "description", AuthorName: info.author, Body: body, CreatedAt: ts(info.createdAt)}); err != nil {
			return err
		}
	}
	return nil
}

func (l *loading) events(ctx context.Context) error {
	return issuefile.Each(l.a, issuefile.EventsName, l.max.Events, func(e issuefile.Event) error {
		if l.infos[e.Issue] == nil {
			return issuefile.Invalid("la línea de tiempo nombra un issue que no está")
		}
		data, ok := l.eventData(e.Kind, e.Data)
		if !ok {
			return nil
		}
		raw, err := json.Marshal(data)
		if err != nil {
			return err
		}
		// Sus datos ocupan como cualquier texto (labels_lost admite 50 nombres): cuentan, y en seco para rechazar antes.
		l.stored += len(raw)
		if l.dry {
			return nil
		}
		return l.q.InsertEventAt(ctx, store.InsertEventAtParams{ProjectID: l.p.ID, SubjectKind: "issue", SubjectKey: strconv.Itoa(e.Issue),
			Kind: e.Kind, ActorName: person(e.Actor.Name), Data: raw, CreatedAt: ts(clamp(e.At, l.now))})
	})
}

// finish deja el escaneo de `fixes #N` en la punta de ahora, como al abrir el primer issue: ningún cambio anterior se vuelve a
// leer. Los que el índice aún no tiene quedan fuera por imported_at.
func (l *loading) finish(ctx context.Context) error {
	if l.dry {
		return nil
	}
	tip, err := l.q.TrunkTip(ctx, l.p.ID)
	if err != nil {
		return err
	}
	if _, err := l.q.GetIssueScanState(ctx, l.p.ID); errors.Is(err, pgx.ErrNoRows) {
		return l.q.SetIssueScanState(ctx, store.SetIssueScanStateParams{ProjectID: l.p.ID, ScannedTx: tip})
	} else if err != nil {
		return err
	}
	return nil
}
