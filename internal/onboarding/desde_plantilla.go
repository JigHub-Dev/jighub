package onboarding

// Crear un proyecto a partir de una plantilla (docs/diseno/plantillas-de-proyecto.md). Una plantilla es un proyecto marcado; la
// marca no da permisos. Del proyecto marcado se copian los archivos de su punta, sin historia, con sus etiquetas, ajustes e
// imagen y, dentro de su organización, referencias automáticas y propiedades; nunca secretos, miembros, tokens, webhooks ni
// conversación. Los archivos se leen de jig y viajan en un `project_create`, así que no
// hace falta nada nuevo en el motor; lo que se pide escribir se apunta igual que en una importación (restos.go).

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/claves"
	"jighub/internal/copiarajustes"
	"jighub/internal/jigd"
	"jighub/internal/llaves"
	"jighub/internal/reservas"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Acciones de auditoría de las plantillas de proyecto.
const (
	ActTemplateMarked   = "project.template.marked"
	ActTemplateUnmarked = "project.template.unmarked"
	ActTemplateUndone   = "project.template.undone" // se borró de jig lo que un alta desde plantilla que no terminó había escrito
)

// Topes de una plantilla. No son de plan: salen de que todo viaja en una petición a jig, que se lee en una línea de 4 MiB.
const (
	TemplateMaxFiles   = 2000
	templateMaxDirs    = 1000
	templateMaxRequest = 3_800_000 // lo que ocupa la petición: el contenido en base64, las rutas y el envoltorio de cada archivo
)

// templateJigd es lo que crear desde una plantilla pide a jigd además de Jigd.
type templateJigd interface {
	Tree(ctx context.Context, project string, tx uint64, path string) (jigd.Tree, error)
	ReadFile(ctx context.Context, project string, tx uint64, path string, maxBytes int64) ([]byte, jigd.CatInfo, error)
	ProjectCreateFiles(ctx context.Context, project string, files []jigd.SourceFile, human, agent string) (jigd.Created, error)
}

var _ templateJigd = (*jigd.Client)(nil)

func (s *Service) templates() (templateJigd, error) {
	if tj, ok := s.JD.(templateJigd); ok {
		return tj, nil
	}
	return nil, &Failure{Code: CodeJigd, Msg: "Ahora mismo no se puede crear desde una plantilla."}
}

// errNoTemplate es la única respuesta para lo que no existe, no es plantilla o la persona no puede leer: así una plantilla ajena
// no se distingue de una que no hay.
// El campo de `error.details` cuando lo que no vale es la plantilla o la visibilidad pedida para su copia.
var (
	badTemplate      = campoerr.Dato{Field: "template", Expected: "una plantilla que se pueda copiar entera"}
	badAboveTemplate = campoerr.Dato{Field: "visibility", Expected: "como mucho la de la plantilla"}
)

var errNoTemplate = &accounts.Error{Kind: accounts.KindNotFound, Msg: "Esa plantilla no existe o no puedes leerla."}

// errTemplateWrite solo se le dice a quien ya la lee, así que no descubre nada.
var errTemplateWrite = &accounts.Error{Kind: accounts.KindForbidden, Msg: "Esa plantilla no es pública: usarla pide permiso de escritura en ella, igual que derivarla."}

// mayUseTemplate dice si quien ya lee la plantilla puede además usarla: una que no es pública pide escribir en ella.
func (s *Service) mayUseTemplate(ctx context.Context, actor authz.Actor, p store.Project) bool {
	return p.Visibility == authz.VisPublic || s.Authz.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p))
}

// SetProjectTemplate marca o desmarca un proyecto como plantilla. Pide poder cambiar sus ajustes.
func (s *Service) SetProjectTemplate(ctx context.Context, c accounts.Caller, p store.Project, on bool) error {
	ctx = rls.WithOrg(ctx, p.OrgID)
	if !s.Authz.Can(ctx, c.Actor, authz.ProjectSettings, authz.ProjectRes(p)) {
		return forbidden("Marcar un proyecto como plantilla es de quien lo mantiene.")
	}
	return s.tx(ctx, &p.OrgID, func(q *store.Queries) error {
		is, err := q.IsProjectTemplate(ctx, p.ID)
		if err != nil || is == on {
			return err
		}
		action := ActTemplateUnmarked
		if on {
			action = ActTemplateMarked
			by := c.Actor.ID
			err = q.MarkProjectTemplate(ctx, store.MarkProjectTemplateParams{ProjectID: p.ID, MarkedBy: &by})
		} else {
			_, err = q.UnmarkProjectTemplate(ctx, p.ID)
		}
		if err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: action, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP}.By(c.Actor))
	})
}

// ProjectTemplate es una plantilla que la persona puede leer.
type ProjectTemplate struct {
	OrgSlug string
	Project store.Project
}

// ListProjectTemplates son las plantillas de esas organizaciones y las públicas, solo las que actor puede usar. Para usar una que
// no es pública, además el proyecto nuevo tiene que ser de su misma organización.
func (s *Service) ListProjectTemplates(ctx context.Context, actor authz.Actor, orgs []uuid.UUID) ([]ProjectTemplate, error) {
	rows, err := s.Q.ListProjectTemplates(rls.Maintenance(ctx, "plantillas: las de la organización y las públicas de cualquiera, filtradas por quién puede leer"), orgs)
	if err != nil {
		return nil, err
	}
	var out []ProjectTemplate
	for _, r := range rows {
		octx := rls.WithOrg(ctx, r.Project.OrgID)
		if s.Authz.Can(octx, actor, authz.ProjectRead, authz.ProjectRes(r.Project)) && s.mayUseTemplate(octx, actor, r.Project) {
			out = append(out, ProjectTemplate{OrgSlug: r.OrgSlug, Project: r.Project})
		}
	}
	return out, nil
}

// templateSource es la plantilla org/slug si actor puede usarla. Lo que no lee responde errNoTemplate.
func (s *Service) templateSource(ctx context.Context, actor authz.Actor, orgSlug, slug string) (store.Project, error) {
	org, err := s.Q.GetOrgBySlug(ctx, strings.ToLower(strings.TrimSpace(orgSlug)))
	if errors.Is(err, pgx.ErrNoRows) {
		return store.Project{}, errNoTemplate
	}
	if err != nil {
		return store.Project{}, err
	}
	ctx = rls.WithOrg(ctx, org.ID)
	p, err := s.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: strings.TrimSpace(slug)})
	if errors.Is(err, pgx.ErrNoRows) {
		// Lo público de otra organización no se ve desde la suya con la seguridad por filas solo si no existe.
		return store.Project{}, errNoTemplate
	}
	if err != nil {
		return store.Project{}, err
	}
	if !s.Authz.Can(ctx, actor, authz.ProjectRead, authz.ProjectRes(p)) {
		return store.Project{}, errNoTemplate
	}
	is, err := s.Q.IsProjectTemplate(ctx, p.ID)
	if err != nil {
		return store.Project{}, err
	}
	if !is {
		return store.Project{}, errNoTemplate
	}
	if !s.mayUseTemplate(ctx, actor, p) {
		return store.Project{}, errTemplateWrite
	}
	return p, nil
}

var visibilityRank = map[string]int{authz.VisPrivate: 0, authz.VisInternal: 1, authz.VisPublic: 2}

var visibilityName = map[string]string{authz.VisPrivate: "privada", authz.VisInternal: "interna", authz.VisPublic: "pública"}

// NewFromTemplate es lo que se pide para crear un proyecto desde una plantilla.
type NewFromTemplate struct {
	Org          store.Organization // dónde nace
	TemplateOrg  string
	TemplateSlug string
	Name         string
	Title        string
	Description  string
	Visibility   string
}

// FromTemplate es lo creado.
type FromTemplate struct {
	Project   store.Project
	Skipped   []string // archivos de la plantilla que no se copian porque suelen llevar secretos
	NotCopied []string // ajustes que no se pudieron poner en el proyecto ya creado, en frases para quien lo creó
}

// templateContent es lo que se copia de una plantilla, ya leído.
type templateContent struct {
	tx          uint64
	files       []jigd.SourceFile
	digest      string
	bytes       int64
	skipped     []string
	labels      []store.Label
	interaction *store.ProjectInteraction
	proposals   *store.ProposalSetting
	trunks      *store.TrunkSetting
	secrets     *store.SecretSetting
	wiki        *store.WikiSetting
	cover       *store.GetProjectCoverRow // la imagen del proyecto, si subieron una
}

// CreateFromTemplate crea el proyecto en jig con los archivos de la plantilla (un `@1`) y lo registra con quien lo crea como dueño,
// en una transacción con sus etiquetas, ajustes e imagen. Si algo falla después de que jig escribiera, lo escrito se borra. Las
// referencias automáticas y las propiedades se ponen ya registrado, con sus servicios: lo que falle va en NotCopied.
func (s *Service) CreateFromTemplate(ctx context.Context, c accounts.Caller, in NewFromTemplate) (FromTemplate, error) {
	var out FromTemplate
	if err := s.mayCreate(ctx, c, in.Org); err != nil {
		return out, err
	}
	tj, err := s.templates()
	if err != nil {
		return out, err
	}
	// No se dijo: la de la organización (privada si no tiene), rebajada después hasta la de la plantilla.
	unsaid := in.Visibility == ""
	if unsaid {
		def, err := accounts.DefaultVisibility(rls.WithOrg(ctx, in.Org.ID), s.Q, in.Org)
		if err != nil {
			return out, err
		}
		if in.Visibility = def; def == "" || def == authz.VisPublic && c.Actor.Token != nil { // con un token no se publica sin decirlo
			in.Visibility = authz.VisPrivate
		}
		if in.Visibility, err = accounts.ClampMemberVisibility(rls.WithOrg(ctx, in.Org.ID), s.Q, c.Actor, in.Org.ID, in.Visibility); err != nil {
			return out, err
		}
	}
	if err := checkVisibility(in.Visibility); err != nil {
		return out, err
	}
	if c.Actor.Token != nil && in.Visibility == authz.VisPublic {
		if err := s.publishWithToken(ctx, c, in.Org); err != nil {
			return out, err
		}
	}
	ctx = rls.WithOrg(ctx, in.Org.ID)
	src, err := s.templateSource(ctx, c.Actor, in.TemplateOrg, in.TemplateSlug)
	if err != nil {
		return out, err
	}
	// Lo que no es público no sale de su organización.
	if src.OrgID != in.Org.ID && src.Visibility != authz.VisPublic {
		return out, forbidden("Esa plantilla no es pública: solo sirve para crear proyectos en su propia organización.")
	}
	if unsaid && visibilityRank[in.Visibility] > visibilityRank[src.Visibility] {
		in.Visibility = src.Visibility
	}
	if visibilityRank[in.Visibility] > visibilityRank[src.Visibility] {
		return out, campoerr.Con(invalid("El proyecto no puede ser más visible que la plantilla, que es %s.", visibilityName[src.Visibility]), badAboveTemplate)
	}
	slug, preferred, err := s.checkFree(ctx, in.Org, in.Name)
	if err != nil {
		return out, err
	}
	title, desc := cleanText(in.Title, 80), cleanText(in.Description, 500)
	if title == "" {
		title = slug
	}
	if err := accounts.CheckVisibleName(ctx, s.Q, title, in.Org.Slug); err != nil {
		return out, err
	}
	if err := s.Daily.Check(ctx, c.Actor.ID); err != nil {
		return out, err
	}
	tpl, err := s.readTemplate(ctx, tj, src)
	if err != nil {
		return out, err
	}
	var notCopied []string
	// Como al subirla: un agente la pone solo con authz.ProjectImage. Sin la marca ni se cuenta su peso; con ella se decide sobre el
	// proyecto ya registrado.
	const noImage = "La imagen de la plantilla no se copió: un agente necesita project.image en su token, trabajar en el proyecto nuevo y que quien responde por él también pueda."
	if tpl.cover != nil && !c.Actor.IsHuman() && (c.Actor.Token == nil || !c.Actor.Token.Permissions[authz.ProjectImage]) {
		tpl.cover = nil
		notCopied = append(notCopied, noImage)
	}
	size := tpl.bytes
	if tpl.cover != nil { // la copia es otra fila y cuenta en el espacio de quien crea
		size += int64(len(tpl.cover.Data))
	}
	if err := s.room(ctx, c, in.Org.ID, max(size, 1)); err != nil {
		return out, err
	}
	unused, err := s.allowsVisibility(ctx, c, &in.Org, in.Visibility)
	if err != nil {
		return out, err
	}
	published := false
	defer func() {
		if !published {
			unused()
		}
	}()
	res, err := s.take(ctx, reservas.Request{Org: in.Org.ID, Slug: slug, JigdProject: preferred, By: c.Actor.ID})
	if errors.Is(err, reservas.ErrCooling) {
		return out, conflict("%s", err)
	}
	if errors.Is(err, reservas.ErrTaken) {
		return out, nameUnavailable(slug, in.Org)
	}
	if err != nil {
		return out, s.quotaRefused(ctx, c, err)
	}
	jigdName := res.JigdProject
	// Desde aquí, que la petición se cancele no corta el trabajo: o el proyecto queda registrado o no queda nada.
	ctx = context.WithoutCancel(ctx)
	write, err := s.noteTemplateWrite(ctx, in.Org.ID, jigdName, tpl.digest)
	if err != nil {
		reservas.Release(ctx, s.Pool, res)
		return out, err
	}
	clean, err := s.writeInJig(ctx, res, jigdName, c.Actor, func(ctx context.Context, human, agent string) error {
		_, err := tj.ProjectCreateFiles(ctx, jigdName, tpl.files, human, agent)
		return err
	})
	if err != nil {
		if clean { // jig seguro que no escribió nada de este pedido
			if derr := s.Q.DropImportWrite(ctx, write); derr != nil {
				slog.Warn("plantilla: no se pudo quitar lo apuntado", "apunte", write, "error", derr)
			}
		} else {
			s.discardWrite(ctx, write)
		}
		return out, err
	}
	s.noteTemplateMade(ctx, write, jigdName)
	// Desde aquí el fallo se deshace: primero la reserva (con ella viva el nombre cuenta como en uso) y después jig.
	fail := func(err error) (FromTemplate, error) {
		reservas.Abandon(ctx, s.Pool, res)
		s.discardWrite(ctx, write)
		return out, err
	}
	// Mientras jig escribía pudieron quitarle el permiso sobre la plantilla, desmarcarla, cerrarla o borrarla.
	now, err := s.templateSource(ctx, c.Actor, in.TemplateOrg, in.TemplateSlug)
	if err == nil && (now.ID != src.ID || now.OrgID != in.Org.ID && now.Visibility != authz.VisPublic) {
		err = errNoTemplate
	}
	if err != nil {
		return fail(err)
	}
	var p store.Project
	err = s.tx(ctx, &in.Org.ID, func(q *store.Queries) (err error) {
		if err = accounts.LockAccess(ctx, q, []uuid.UUID{in.Org.ID}, nil, c.Actor.ID); err != nil {
			return err
		}
		limit := now.Visibility
		if now.OrgID == in.Org.ID { // la de otra organización es pública y no se ve desde esta transacción
			if limit, err = q.LockProjectTemplate(ctx, now.ID); errors.Is(err, pgx.ErrNoRows) {
				return errNoTemplate
			} else if err != nil {
				return err
			}
		}
		if unsaid && visibilityRank[in.Visibility] > visibilityRank[limit] {
			in.Visibility = limit
		}
		if visibilityRank[in.Visibility] > visibilityRank[limit] {
			return campoerr.Con(invalid("La plantilla pasó a ser %s mientras se creaba el proyecto, que no puede ser más visible que ella.", visibilityName[limit]), badAboveTemplate)
		}
		if err = reservas.Claim(ctx, q, s.Quota, res); err != nil {
			return accounts.AsQuotaError(err)
		}
		by := c.Actor.ID
		p, err = s.register(ctx, q, c, in.Org, slug, title, desc, jigdName, in.Visibility, &by, map[string]any{
			"visibilidad": in.Visibility, "origen": "plantilla", "plantilla": strings.ToLower(in.TemplateOrg) + "/" + src.Slug,
			"tx": tpl.tx, "archivos": len(tpl.files), "omitidos": len(tpl.skipped), "imagen": tpl.cover != nil})
		if err != nil {
			return err
		}
		if tpl.cover != nil && !c.Actor.IsHuman() {
			if !authz.New(q).Can(ctx, c.Actor, authz.ProjectImage, authz.ProjectRes(p)) {
				tpl.cover = nil
				notCopied = append(notCopied, noImage)
			} else if err = audit.Write(ctx, q, audit.Event{OrgID: &in.Org.ID, Action: "project.cover.set", ResourceKind: "project",
				ResourceID: p.ID.String(), IP: c.IP, Detail: map[string]any{"origen": "plantilla"}}.By(c.Actor)); err != nil {
				return err
			}
		}
		if err = copyTemplateSettings(ctx, q, c.Actor.ID, p, now, tpl); err != nil {
			return err
		}
		if err = q.DropImportWrite(ctx, write); err != nil {
			return err
		}
		p, err = q.GetProject(ctx, store.GetProjectParams{OrgID: in.Org.ID, Slug: p.Slug})
		return err
	})
	if err != nil {
		return fail(err)
	}
	s.registered(ctx, p)
	published = p.Visibility == authz.VisPublic
	notCopied = append(notCopied, s.copyOrgSettings(ctx, c, in.Org, src, p)...)
	return FromTemplate{Project: p, Skipped: tpl.skipped, NotCopied: notCopied}, nil
}

// copyOrgSettings pone en el proyecto recién creado lo que solo se hereda dentro de la organización de la plantilla: los valores
// de sus propiedades y, si quien crea la administra, sus referencias automáticas (llevan direcciones internas). Lo hace
// internal/copiarajustes, con los permisos de quien crea comprobados otra vez. El proyecto ya existe: lo que no salga se devuelve
// en frases. Lo que quien crea no puede ver no se menciona.
func (s *Service) copyOrgSettings(ctx context.Context, c accounts.Caller, org store.Organization, src, p store.Project) []string {
	if src.OrgID != p.OrgID {
		return nil
	}
	const later = "Cópialos después en «Copiar ajustes», desde la lista de proyectos de la organización."
	// Como en «Copiar ajustes»: un agente necesita poder ajustar la plantilla y el proyecto nuevo, él y quien responde por él.
	if !c.Actor.IsHuman() && !(s.Authz.CanBacked(ctx, c.Actor, authz.ProjectSettings, authz.ProjectRes(src)) &&
		s.Authz.CanBacked(ctx, c.Actor, authz.ProjectSettings, authz.ProjectRes(p))) {
		return []string{"No se copiaron las referencias automáticas ni las propiedades: un agente necesita project.settings en la plantilla y en el proyecto nuevo, y que quien responde por él también pueda."}
	}
	failed := []string{"No se pudieron copiar las referencias automáticas ni las propiedades. " + later}
	role, err := s.Authz.OrgRole(ctx, c.Actor, org.ID)
	if err != nil {
		slog.ErrorContext(ctx, "plantilla: no se pudo leer el rol para copiar ajustes", "proyecto", p.Slug, "error", err)
		return failed
	}
	if role == authz.RoleNone { // las propiedades solo las ve quien es de la organización
		return nil
	}
	if s.Copier == nil {
		return failed
	}
	kinds := []copiarajustes.Kind{copiarajustes.Properties}
	if s.Authz.Can(ctx, c.Actor, authz.ProjectSettings, authz.ProjectRes(src)) {
		kinds = append(kinds, copiarajustes.Autolinks)
	}
	rep, err := s.Copier.Run(ctx, c, org, copiarajustes.Request{Source: src.Slug, Targets: []string{p.Slug}, Kinds: kinds}, true)
	if err != nil {
		slog.ErrorContext(ctx, "plantilla: no se pudieron copiar los ajustes", "proyecto", p.Slug, "error", err)
		return failed
	}
	var out []string
	for _, r := range rep.Results {
		if r.Error != "" {
			out = append(out, "No se copiaron las referencias automáticas ni las propiedades: "+r.Error)
		}
		out = append(out, r.Failed...)
		out = append(out, r.Skipped...)
	}
	return out
}

// noteTemplateWrite apunta, como una importación, lo que se va a pedir a jig, con la huella del árbol, y lo aparta para que el
// repaso no lo toque mientras esta petición trabaja. Si el proceso muere, el repaso lo recoge cuando vence el apartado.
func (s *Service) noteTemplateWrite(ctx context.Context, org uuid.UUID, jigdName, digest string) (uuid.UUID, error) {
	id := uuid.New()
	err := s.tx(ctx, &org, func(q *store.Queries) error {
		if _, err := q.NoteImportWrite(ctx, store.NoteImportWriteParams{ImportID: id, OrgID: org, JigdProject: jigdName}); err != nil {
			return err
		}
		if err := q.SetImportWriteDigest(ctx, store.SetImportWriteDigestParams{ImportID: id, TreeDigest: digest}); err != nil {
			return err
		}
		_, err := q.ClaimImportWrite(ctx, id)
		return err
	})
	return id, err
}

// noteTemplateMade apunta cuál es el proyecto que jig creó. Si no se puede, al deshacer lo demuestra la huella del árbol.
func (s *Service) noteTemplateMade(ctx context.Context, write uuid.UUID, jigdName string) {
	info, err := s.JD.ProjectInfo(ctx, jigdName)
	if err == nil {
		err = s.Q.SetImportWriteMade(ctx, store.SetImportWriteMadeParams{ImportID: write, MadeID: info.ProjectID, MadeMs: info.CreatedUnixMs, MadeTip: 1})
	}
	if err != nil {
		slog.Warn("plantilla: no se pudo apuntar qué proyecto creó jig", "proyecto", jigdName, "error", err)
	}
}

// discardWrite deshace ya lo apuntado. Lo que no se pueda ahora queda para el repaso.
func (s *Service) discardWrite(ctx context.Context, write uuid.UUID) {
	if err := s.Q.ReleaseImportWrite(ctx, store.ReleaseImportWriteParams{ImportID: write}); err != nil {
		slog.Warn("plantilla: no se pudo soltar lo apuntado", "apunte", write, "error", err)
		return
	}
	s.undoWrite(ctx, write)
}

// proveTemplateWrite dice si el `@1` del proyecto de jig es el árbol que se pidió, cuando no llegó a apuntarse cuál se creó.
func (s *Service) proveTemplateWrite(ctx context.Context, w store.ProjectImportWrite) (tip uint64, proven bool, err error) {
	tj, err := s.templates()
	if err != nil {
		return 0, false, err
	}
	entries, err := walkTree(ctx, tj, w.JigdProject, 1)
	if errors.Is(err, errTooManyEntries) {
		return 0, false, nil // más grande que cualquier plantilla: no lo escribió este alta
	}
	if err != nil {
		return 0, false, err
	}
	return 1, treeDigest(entries) == w.TreeDigest, nil
}

var errTooManyEntries = errors.New("demasiadas entradas")

// walkTree lista los archivos y enlaces de @tx, ordenados por ruta.
func walkTree(ctx context.Context, tj templateJigd, project string, tx uint64) ([]jigd.TreeEntry, error) {
	var out []jigd.TreeEntry
	dirs := []string{""}
	for i := 0; i < len(dirs); i++ {
		var tree jigd.Tree
		// Copiar una plantilla lee hasta miles de archivos: a su turno, como todo trabajo masivo.
		err := jigd.Paced(ctx, func() (err error) {
			tree, err = tj.Tree(ctx, project, tx, dirs[i])
			return err
		})
		if err != nil {
			return nil, err
		}
		for _, e := range tree.Entries {
			if e.Kind == "dir" {
				dirs = append(dirs, e.Path)
			} else {
				out = append(out, e)
			}
		}
		if len(out) > TemplateMaxFiles || len(dirs) > templateMaxDirs {
			return nil, errTooManyEntries
		}
	}
	slices.SortFunc(out, func(a, b jigd.TreeEntry) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

func executable(mode string) bool {
	m, err := strconv.ParseUint(mode, 8, 32)
	return err == nil && m&0o111 != 0
}

// treeDigest es la huella de un árbol: rutas, contenidos (por su hash en jig) y marca de ejecutable.
func treeDigest(entries []jigd.TreeEntry) string {
	h := sha256.New()
	for _, e := range entries {
		hash := ""
		if e.Hash != nil {
			hash = *e.Hash
		}
		fmt.Fprintf(h, "%q %s %s %t\n", e.Path, e.Kind, hash, executable(e.Mode))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// secretFile dice si el archivo es de los que se usan para guardar secretos: esos no se copian aunque el detector no vea nada.
func secretFile(p string) bool {
	name := strings.ToLower(path.Base(p))
	switch name {
	case ".env", ".envrc", ".netrc":
		return true
	}
	if !strings.HasPrefix(name, ".env.") {
		return false
	}
	for _, sample := range []string{".example", ".sample", ".template", ".dist"} {
		if strings.HasSuffix(name, sample) {
			return false
		}
	}
	return true
}

func some(list []string) string {
	if len(list) <= 5 {
		return strings.Join(list, ", ")
	}
	return fmt.Sprintf("%s y %d más", strings.Join(list[:5], ", "), len(list)-5)
}

const templateTooBig = "La plantilla es demasiado grande: se copian como mucho %d archivos y unos 2,8 MB de contenido."

// readTemplate lee lo que se copia: los archivos de la punta, fijada de antemano, y los ajustes. Quien llama ya comprobó que la
// persona puede leer la plantilla.
func (s *Service) readTemplate(ctx context.Context, tj templateJigd, src store.Project) (templateContent, error) {
	var out templateContent
	ctx = rls.WithOrg(ctx, src.OrgID)
	info, err := s.JD.ProjectInfo(ctx, src.JigdProject)
	if err != nil {
		return out, jigdFailure(err)
	}
	// Lo que hay en jig con ese nombre tiene que ser lo que jighub registró: si no, se leería el proyecto de otro.
	if !accounts.SameJigPrint(src, accounts.JigPrint{ID: info.ProjectID, CreatedMs: info.CreatedUnixMs}) {
		return out, errNoTemplate
	}
	out.tx = info.Tip
	entries, err := walkTree(ctx, tj, src.JigdProject, out.tx)
	if errors.Is(err, errTooManyEntries) {
		return out, campoerr.Con(invalid(templateTooBig, TemplateMaxFiles), badTemplate)
	}
	if err != nil {
		return out, jigdFailure(err)
	}
	var keep []jigd.TreeEntry
	var links []string
	var request int64
	for _, e := range entries {
		switch {
		case secretFile(e.Path):
			out.skipped = append(out.skipped, e.Path)
		case e.Kind != "file":
			links = append(links, e.Path)
		default:
			keep = append(keep, e)
			quoted, _ := json.Marshal(e.Path)
			request += int64(base64.StdEncoding.EncodedLen(int(min(e.Size, templateMaxRequest)))) + int64(len(quoted)) + 64
			out.bytes += e.Size
		}
	}
	switch {
	case len(links) > 0:
		return out, campoerr.Con(invalid("La plantilla tiene enlaces simbólicos (%s) y no se pueden copiar. Quítalos de la plantilla.", some(links)), badTemplate)
	case len(keep) == 0:
		return out, campoerr.Con(invalid("La plantilla no tiene archivos que copiar."), badTemplate)
	case request > templateMaxRequest:
		return out, campoerr.Con(invalid(templateTooBig, TemplateMaxFiles), badTemplate)
	}
	var leaked []string
	key, err := llaves.Cargar(ctx, s.Pool, s.MasterKey, llaves.Huellas, func(m []byte) ([]byte, error) { return claves.Key(m), nil })
	if err != nil {
		return out, err
	}
	for _, e := range keep {
		var data []byte
		err := jigd.Paced(ctx, func() (err error) {
			data, _, err = tj.ReadFile(ctx, src.JigdProject, out.tx, e.Path, max(e.Size, 1))
			return err
		})
		if err != nil {
			return out, jigdFailure(err)
		}
		found, err := s.hasSecret(ctx, key, src.ID, e.Path, data)
		if err != nil {
			return out, err
		}
		if found {
			leaked = append(leaked, e.Path)
		}
		out.files = append(out.files, jigd.SourceFile{Path: e.Path, Content: data, Executable: executable(e.Mode)})
	}
	if len(leaked) > 0 {
		return out, campoerr.Con(invalid("No se creó: la plantilla tiene lo que parece una clave en %s. Quítala de la plantilla o, si no lo es, márcala como falso positivo en sus claves.", some(leaked)), badTemplate)
	}
	out.digest = treeDigest(keep)
	// Borrado y vuelto a crear mientras se leía: lo leído no vale.
	if again, err := s.JD.ProjectInfo(ctx, src.JigdProject); err != nil {
		return out, jigdFailure(err)
	} else if again.ProjectID != info.ProjectID || again.CreatedUnixMs != info.CreatedUnixMs {
		return out, errNoTemplate
	}
	return out, s.readTemplateSettings(ctx, src.ID, &out)
}

// hasSecret pasa el archivo por el detector de claves. Lo que en la plantilla se marcó como falso positivo no cuenta.
func (s *Service) hasSecret(ctx context.Context, key []byte, project uuid.UUID, p string, data []byte) (bool, error) {
	if claves.SkipPath(p) {
		return false, nil
	}
	// El detector mira hasta MaxFile de una vez: lo más largo se mira por tramos que se solapan.
	const overlap = 4096
	for from := 0; from < len(data); from += claves.MaxFile - overlap {
		for _, m := range claves.Scan(p, data[from:min(len(data), from+claves.MaxFile)]) {
			row, err := s.Q.GetLeakedSecretByFingerprint(ctx, store.GetLeakedSecretByFingerprintParams{ProjectID: project, Fingerprint: m.Fingerprint(key, project)})
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				return true, nil
			case err != nil:
				return false, err
			case row.State != claves.StateFalse:
				return true, nil
			}
		}
	}
	return false, nil
}

// optional es la fila de ajustes, o nil si la plantilla usa los de fábrica.
func optional[T any](row T, err error) (*T, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *Service) readTemplateSettings(ctx context.Context, project uuid.UUID, out *templateContent) (err error) {
	if out.labels, err = s.Q.ListProjectLabels(ctx, &project); err != nil {
		return err
	}
	if out.interaction, err = optional(s.Q.GetProjectInteraction(ctx, project)); err != nil {
		return err
	}
	if out.proposals, err = optional(s.Q.GetProposalSettings(ctx, project)); err != nil {
		return err
	}
	if out.trunks, err = optional(s.Q.GetTrunkSettings(ctx, project)); err != nil {
		return err
	}
	if out.secrets, err = optional(s.Q.GetSecretSettings(ctx, project)); err != nil {
		return err
	}
	if out.wiki, err = optional(s.Q.GetWikiSettings(ctx, project)); err != nil {
		return err
	}
	out.cover, err = optional(s.Q.GetProjectCover(ctx, project))
	return err
}

// copyTemplateSettings pone en el proyecto nuevo las etiquetas, los ajustes (con las secciones apagadas) y la imagen de la
// plantilla. Nada de personas, credenciales ni direcciones de fuera.
func copyTemplateSettings(ctx context.Context, q *store.Queries, by uuid.UUID, p, src store.Project, tpl templateContent) error {
	for _, l := range tpl.labels {
		// Upsert: la base ya pudo poner el juego por omisión de la organización, y la de la plantilla gana a la homónima.
		if _, err := q.UpsertProjectLabel(ctx, store.UpsertProjectLabelParams{OrgID: p.OrgID, ProjectID: &p.ID, Name: l.Name, Color: l.Color, Description: l.Description}); err != nil {
			return err
		}
	}
	if x := tpl.interaction; x != nil {
		if _, err := q.SetProjectInteraction(ctx, store.SetProjectInteractionParams{ProjectID: p.ID, ProposalsWho: x.ProposalsWho, RequiresAcceptedIssue: x.RequiresAcceptedIssue,
			DiscussionsNonMembers: x.DiscussionsNonMembers, CommentsNonMembers: x.CommentsNonMembers, UpdatedBy: &by}); err != nil {
			return err
		}
		if err := q.SetProjectOpenCaps(ctx, store.SetProjectOpenCapsParams{ProjectID: p.ID, OpenIssuesMax: x.OpenIssuesMax,
			OpenProposalsMax: x.OpenProposalsMax, OpenDiscussionsMax: x.OpenDiscussionsMax, UpdatedBy: &by}); err != nil {
			return err
		}
	}
	if x := tpl.proposals; x != nil {
		if err := q.UpsertProposalSettings(ctx, store.UpsertProposalSettingsParams{ProjectID: p.ID, StaleEnabled: x.StaleEnabled, StaleDays: x.StaleDays, StaleCloseDays: x.StaleCloseDays}); err != nil {
			return err
		}
	}
	if x := tpl.trunks; x != nil {
		if _, err := q.UpsertTrunkSettings(ctx, store.UpsertTrunkSettingsParams{ProjectID: p.ID, PerOwner: x.PerOwner, PrincipalPurpose: x.PrincipalPurpose}); err != nil {
			return err
		}
		if len(x.ProtectedMarkers) > 0 {
			if err := q.SetProtectedMarkers(ctx, store.SetProtectedMarkersParams{ProjectID: p.ID, ProtectedMarkers: x.ProtectedMarkers}); err != nil {
				return err
			}
		}
	}
	if x := tpl.secrets; x != nil {
		if err := q.UpsertSecretSettings(ctx, store.UpsertSecretSettingsParams{ProjectID: p.ID, Detect: x.Detect, Hold: x.Hold}); err != nil {
			return err
		}
	}
	if x := tpl.wiki; x != nil && x.MaintainersOnly {
		if err := q.SetWikiMaintainersOnly(ctx, store.SetWikiMaintainersOnlyParams{ProjectID: p.ID, MaintainersOnly: true}); err != nil {
			return err
		}
	}
	if x := tpl.cover; x != nil {
		if err := q.UpsertProjectCover(ctx, store.UpsertProjectCoverParams{ProjectID: p.ID, Mime: x.Mime, Data: x.Data, Version: x.Version, UploadedBy: &by}); err != nil {
			return err
		}
	}
	// Queda apagado lo que apaga la plantilla y lo que la organización apaga en sus proyectos nuevos (la base ya lo puso en p).
	// La plantilla no trae issues, wiki ni discusiones: no esconde nada.
	discussions := src.DiscussionsOn && p.DiscussionsOn
	topics := src.Topics
	if topics == nil {
		topics = []string{}
	}
	if err := q.SetProjectPresentation(ctx, store.SetProjectPresentationParams{ID: p.ID, Description: p.Description, Topics: topics,
		Homepage: p.Homepage, DiscussionsOn: discussions}); err != nil {
		return err
	}
	_, err := q.SetProjectSections(ctx, store.SetProjectSectionsParams{ID: p.ID, IssuesOff: src.IssuesOff || p.IssuesOff, WikiOff: src.WikiOff || p.WikiOff, DiscussionsOn: discussions})
	return err
}
