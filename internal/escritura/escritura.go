package escritura

// Varios archivos (crear, cambiar y borrar) escritos sobre un @N, que entran como un solo cambio o como una sola propuesta
// (docs/diseno/ESCRIBIR-POR-API.md). Aquí se decide qué se puede escribir; quién puede y por cuál de los dos caminos lo decide
// quien llama, antes.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/filtro"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/quota"
	"jighub/internal/reglaclaves"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/udiff"
)

const (
	MaxFiles  = proposals.MaxFiles // archivos (borrados incluidos) en un envío
	MaxTotal  = proposals.MaxTotal // bytes de contenido en un envío
	MaxMotive = 200                // caracteres del motivo (también el título de una propuesta)
	MaxNotes  = 20000              // caracteres de las notas
)

// Change es un archivo: su contenido entero, o su borrado.
type Change struct {
	Path    string
	Content []byte
	Delete  bool
	// Executable marca el archivo como ejecutable. Sin ella, el que ya existe conserva su modo y el nuevo entra sin él.
	Executable bool
	// ExactMode deja el modo justo como dice Executable, también para quitarlo (restaurar un archivo).
	ExactMode bool
}

// Request es lo que se quiere escribir.
type Request struct {
	Base   uint64 // el @N sobre el que se escribieron los archivos
	Motive string
	Notes  string
	// AllowSecrets son las rutas que parecen guardar secretos y quien escribe confirmó.
	AllowSecrets []string
	// AllowMassDelete salta el freno de jig al borrado masivo: solo cuando quien escribe lo confirmó.
	AllowMassDelete bool
	// Replace son las rutas donde quien escribe confirmó reemplazar casi todo lo que había (jigd.ClobberOf).
	Replace []string
	Changes []Change
	// Task y Origin son la tarea y la última línea de las notas en la ficha de jig; vacíos, el motivo y la nota de la API.
	Task, Origin string
	// Lang es en qué idioma va esa nota cuando es la de la API; vacío, el de la instalación.
	Lang idioma.Lengua
	// Patch es el parche del que salieron Changes (parche.go): una propuesta se crea de él, para conservar sus renombres.
	Patch string
	// Rule es la regla de claves del proyecto (reglaclaves.For); sin ponerla, frena entero.
	Rule reglaclaves.Rule
	// Moved son las rutas nuevas de algo que se mueve o duplica: su contenido ya estaba en el tronco y no se vuelve a mirar.
	Moved []string
}

// Limits es cuánto admite un envío.
type Limits struct {
	Files     int
	Bytes     int64
	FileBytes int64
}

// LimitsFor cruza lo que admite jigd con lo de un envío y, si el cambio va como propuesta, con lo que esta guarda.
func LimitsFor(l jigd.LandLimits, direct bool) Limits {
	out := Limits{Files: min(l.MaxFiles, MaxFiles), Bytes: min(l.MaxBytes, int64(MaxTotal)), FileBytes: l.MaxFileBytes}
	if !direct { // los de una propuesta, que la instalación puede haber subido
		lim := proposals.CurrentLimits()
		out = Limits{Files: min(l.MaxFiles, lim.Files), Bytes: min(l.MaxBytes, int64(lim.Total)), FileBytes: min(l.MaxFileBytes, int64(lim.FileBytes))}
	}
	out.FileBytes = min(out.FileBytes, out.Bytes)
	return out
}

// Refusal es por qué no se escribió nada, con el estado HTTP y el código que le corresponden.
type Refusal struct {
	Status    int
	Code      string
	Msg       string
	Problems  []Problem
	Conflicts []proposals.Clash
	Tip       uint64
	Paths     []string // en `possible_secret`, las que hay que confirmar
	say       saying   // Msg en otro idioma (MsgIn)
	whys      []saying // el porqué de cada uno de Problems, en el mismo orden (ProblemsIn)
}

// saying es una frase ya con sus datos, que se escribe en el idioma de quien la lee.
type saying = func(context.Context) string

func says(t idioma.Texto) saying { return t.T }

func says1[A any](t idioma.Con1[A], a A) saying {
	return func(ctx context.Context) string { return t.T(ctx, a) }
}

func says2[A, B any](t idioma.Con2[A, B], a A, b B) saying {
	return func(ctx context.Context) string { return t.T(ctx, a, b) }
}

func says3[A, B, C any](t idioma.Con3[A, B, C], a A, b B, c C) saying {
	return func(ctx context.Context) string { return t.T(ctx, a, b, c) }
}

// lit es una frase que no cambia con el idioma.
func lit(s string) saying { return func(context.Context) string { return s } }

// refuseSaid es refuse con la frase en los dos idiomas: Msg va en español, que es lo que leen la API, MCP y jh.
func refuseSaid(status int, code string, say saying) *Refusal {
	return &Refusal{Status: status, Code: code, Msg: say(spanish()), say: say}
}

// MsgIn es Msg en el idioma de ctx. Si alguien cambió Msg, sale tal cual.
func (e *Refusal) MsgIn(ctx context.Context) string {
	if e.say == nil || e.say(spanish()) != e.Msg {
		return e.Msg
	}
	return e.say(ctx)
}

// ProblemsIn es Problems con cada porqué en el idioma de ctx.
func (e *Refusal) ProblemsIn(ctx context.Context) []Problem {
	if len(e.whys) != len(e.Problems) {
		return e.Problems
	}
	out := slices.Clone(e.Problems)
	for i, say := range e.whys {
		if out[i].Why == say(spanish()) {
			out[i].Why = say(ctx)
		}
	}
	return out
}

func (e *Refusal) Error() string { return e.Msg }

func refuse(status int, code, format string, a ...any) *Refusal {
	return &Refusal{Status: status, Code: code, Msg: fmt.Sprintf(format, a...)}
}

// Check valida lo que no depende de lo que hay en el tronco. Deja las rutas en NFC, como las guarda jig.
func (req *Request) Check(lim Limits) error {
	req.Motive, req.Notes = strings.TrimSpace(req.Motive), strings.TrimSpace(req.Notes)
	switch {
	case req.Base == 0:
		return refuseSaid(http.StatusUnprocessableEntity, "base_required", says(textos.RevisionUnionEscBase))
	case strings.ContainsRune(req.Motive+req.Notes, 0):
		return refuseSaid(http.StatusBadRequest, "invalid", says(textos.RevisionUnionEscNul))
	case req.Motive == "":
		return refuseSaid(http.StatusUnprocessableEntity, "invalid", says(textos.RevisionUnionEscSinMotivo))
	case strings.ContainsAny(req.Motive, "\n\r"):
		return refuseSaid(http.StatusUnprocessableEntity, "invalid", says(textos.RevisionUnionEscMotivoLinea))
	case len([]rune(req.Motive)) > MaxMotive:
		return refuseSaid(http.StatusUnprocessableEntity, "invalid", says1(textos.RevisionUnionEscMotivoLargo, MaxMotive))
	case len([]rune(req.Notes)) > MaxNotes:
		return refuseSaid(http.StatusUnprocessableEntity, "invalid", says1(textos.RevisionUnionEscNotasLargas, MaxNotes))
	case len(req.Changes) == 0:
		return refuseSaid(http.StatusUnprocessableEntity, "invalid", says(textos.RevisionUnionEscVacio))
	case len(req.Changes) > lim.Files:
		return refuseSaid(http.StatusUnprocessableEntity, "too_many_files", says2(textos.RevisionUnionEscDemasiados, lim.Files, len(req.Changes)))
	}
	var bad []Problem
	var whys []saying
	add := func(path string, why saying) {
		bad, whys = append(bad, Problem{path, why(spanish())}), append(whys, why)
	}
	var writes, all []string
	var keyFiles, scanned bool
	seen := map[string]bool{}
	for i := range req.Changes {
		c := &req.Changes[i]
		c.Path = norm.NFC.String(c.Path)
		all = append(all, c.Path)
		switch {
		case seen[c.Path]:
			add(c.Path, says(textos.RevisionUnionEscDosVeces))
		case protected(c.Path):
			add(c.Path, says(textos.RevisionUnionEscProtegido))
		case c.Delete:
			// Borrar admite lo que subir deja fuera (un node_modules que se coló), pero no recorta la ruta.
			clean, err := CheckPath(c.Path)
			switch {
			case err != nil:
				add(c.Path, func(ctx context.Context) string { return idioma.Mensaje(ctx, err) })
			case clean != c.Path:
				add(c.Path, says(textos.RevisionUnionEscEspacio))
			case PathLimit(c.Path) != "":
				path := c.Path
				add(path, func(ctx context.Context) string { return PathLimitIn(ctx, path) })
			}
		case req.Rule.Blocks(c.Path):
			// Antes que la confirmación de secretos: lo que frena la regla no hay forma de confirmarlo.
			add(c.Path, ruleSays(req.Rule, c.Path))
			keyFiles = keyFiles || !req.Rule.Listed(c.Path)
			scanned = scanned || req.Rule.Written()
		default:
			writes = append(writes, c.Path)
		}
		seen[c.Path] = true
	}
	if PathsLimit(all) != "" {
		return refuseSaid(http.StatusUnprocessableEntity, "invalid", func(ctx context.Context) string { return PathsLimitIn(ctx, all) })
	}
	for i, x := range Clashes(writes) {
		bad, whys = append(bad, x), append(whys, func(ctx context.Context) string { return ClashesIn(ctx, writes)[i].Why })
	}
	if len(bad) > 0 {
		code, msg := "invalid_paths", says(textos.RevisionUnionEscRutasMal)
		if keyFiles {
			msg = says(textos.RevisionUnionEscClaves)
		}
		if scanned { // el mismo código que cuando lo frena jig; la regla y cómo permitirlo van con cada archivo
			code, msg = "refused", func(ctx context.Context) string {
				out := textos.RevisionUnionEscScan.T(ctx)
				for i, x := range bad[:min(len(bad), 3)] {
					out += " " + x.Path + ": " + whys[i](ctx)
				}
				return out
			}
		}
		no := refuseSaid(http.StatusUnprocessableEntity, code, msg)
		no.Problems, no.whys = bad, whys
		return no
	}
	var total int64
	var secrets, seenAt []string // las rutas que parecen guardar secretos y dónde está cada cosa, nunca el valor
	rule := req.Rule.Confirm(req.AllowSecrets...)
	for _, c := range req.Changes {
		if c.Delete {
			continue
		}
		size := int64(len(c.Content))
		if size > lim.FileBytes {
			no := refuseSaid(http.StatusRequestEntityTooLarge, "too_large", says3(textos.RevisionUnionEscArchivoGrande, lim.FileBytes, c.Path, size))
			no.Problems = []Problem{{c.Path, textos.RevisionUnionEscPesaMas.T(spanish())}}
			no.whys = []saying{says(textos.RevisionUnionEscPesaMas)}
			return no
		}
		total += size
		// De un parche ya se miró lo que añade (FromPatch).
		if slices.Contains(req.Moved, c.Path) || req.Patch != "" && slices.Contains(req.AllowSecrets, c.Path) {
			continue
		}
		if where := looksSecret(rule, c.Path, c.Content); where != "" {
			secrets, seenAt = append(secrets, c.Path), append(seenAt, where)
		}
	}
	if total > lim.Bytes {
		return refuseSaid(http.StatusRequestEntityTooLarge, "too_large", says2(textos.RevisionUnionEscContenido, lim.Bytes, total))
	}
	if len(secrets) > 0 {
		return secretsRefusal(rule, secrets, seenAt)
	}
	return nil
}

// secretsNamed es cuántos hallazgos se nombran en el mensaje; las rutas van todas aparte.
const secretsNamed = 5

// secretsMessage dice dónde está lo que parece un secreto y qué hacer, también con uno que ya se filtró.
func secretsMessage(ctx context.Context, seenAt []string) string {
	found := make([]string, min(len(seenAt), secretsNamed))
	for i := range found {
		found[i] = seenIn(ctx, seenAt[i])
	}
	list := strings.Join(found, "; ")
	if more := len(seenAt) - secretsNamed; more > 0 {
		list += textos.RevisionUnionEscYMas.T(ctx, more)
	}
	return textos.RevisionUnionEscSecretos.T(ctx, list)
}

// ruleSays es el porqué de una ruta que frena la regla. Solo lo que dice udiff está en dos idiomas.
func ruleSays(rule reglaclaves.Rule, p string) saying {
	why := rule.Why(p)
	if why != udiff.BlockedWhy(p) {
		return lit(why)
	}
	return func(ctx context.Context) string { return udiff.BlockedWhyIn(ctx, p) }
}

// protected dice si la ruta es o está dentro de algo llamado jig.toml.
func protected(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if udiff.CanonicalName(seg) == "jig.toml" {
			return true
		}
	}
	return false
}

// ---------- contra el tronco ----------

// Jig es lo que se le pide a jigd (jigd.Client).
type Jig interface {
	Lister
	Log(ctx context.Context, project string, from, to uint64, limit int) (jigd.LogResult, error)
	Land(ctx context.Context, in jigd.LandInput) (jigd.Landed, error)
}

// Space aparta el espacio de lo que va a entrar (espacio.Service).
type Space interface {
	HoldLand(ctx context.Context, org, project uuid.UUID, bytes int64) (done func(entered bool), err error)
}

// Service escribe en un proyecto.
type Service struct {
	JD    Jig
	Q     store.Querier
	Space Space // nil: sin cuota de espacio
	Props *proposals.Service
}

// Result es lo que pasó: entró como @Tx, una zona protegida lo retuvo o se creó la propuesta #Proposal.
type Result struct {
	Tx           uint64
	Pending      bool
	Approval     string
	Proposal     int
	AlreadyOpen  bool // la propuesta ya estaba abierta con esto
	CheckSkipped string
	Warnings     []string
}

// examine mira en la punta cada ruta. stale son las que cambiaron después de req.Base; lo que no se puede escribir en ningún caso
// es un error.
func (s Service) examine(ctx context.Context, project string, req Request) (stale []proposals.Clash, tip uint64, err error) {
	lr, err := s.JD.Log(ctx, project, 0, 0, 1)
	if err != nil {
		return nil, 0, err
	}
	tip = lr.Tip
	if req.Base > tip {
		return nil, tip, refuseSaid(http.StatusUnprocessableEntity, "invalid_base", says2(textos.RevisionUnionEscBaseNoExiste, req.Base, tip))
	}
	now := NewTree(s.JD, project, tip)
	var before *Tree // el árbol de base, si la punta ya es otra
	if req.Base != tip {
		before = NewTree(s.JD, project, req.Base)
	}
	atBase := func(p string) (Target, error) {
		if before == nil {
			return Target{}, nil
		}
		return before.Target(ctx, p)
	}
	deleted := map[string]bool{}
	for _, c := range req.Changes {
		if c.Delete {
			deleted[c.Path] = true
		}
	}
	var bad []Problem
	var whys []saying
	add := func(path string, why saying) {
		bad, whys = append(bad, Problem{path, why(spanish())}), append(whys, why)
	}
	for _, c := range req.Changes {
		t, err := now.Target(ctx, c.Path)
		if err != nil {
			return nil, tip, err
		}
		if t.SameButCase != "" && (c.Delete || deleted[t.SameButCase]) {
			t = Target{} // borrar pide el nombre exacto; y borrar uno y escribir el otro es un cambio de mayúsculas
		}
		switch {
		case t.Why != "":
			old, err := atBase(c.Path)
			if err != nil {
				return nil, tip, err
			}
			if before != nil && old.Why == "" {
				stale = append(stale, proposals.Clash{Path: c.Path}.Said(t.WhyIn))
			} else {
				add(c.Path, t.WhyIn)
			}
		case t.Replaces && t.LastTx > req.Base:
			stale = append(stale, proposals.Clash{Path: c.Path, Txs: []uint64{t.LastTx}}.Said(says2(textos.RevisionUnionEscCambioEnDespues, t.LastTx, req.Base)))
		case t.Replaces:
		default: // no está en la punta
			old, err := atBase(c.Path)
			if err != nil {
				return nil, tip, err
			}
			switch {
			case old.Replaces:
				stale = append(stale, proposals.Clash{Path: c.Path}.Said(says1(textos.RevisionUnionEscSeBorro, req.Base)))
			case c.Delete:
				add(c.Path, says(textos.RevisionUnionEscNoHayQueBorrar))
			}
		}
	}
	if len(bad) > 0 {
		no := refuseSaid(http.StatusUnprocessableEntity, "invalid_paths", says(textos.RevisionUnionEscRutasMal))
		no.Problems, no.whys, no.Tip = bad, whys, tip
		return nil, tip, no
	}
	return stale, tip, nil
}

func conflict(tip uint64, clashes []proposals.Clash) *Refusal {
	paths := make([]string, 0, len(clashes))
	for _, c := range clashes[:min(len(clashes), 10)] {
		paths = append(paths, c.Path)
	}
	no := refuseSaid(http.StatusConflict, "conflict", says2(textos.RevisionUnionEscConflicto, strings.Join(paths, ", "), tip))
	no.Conflicts, no.Tip = clashes, tip
	return no
}

// Identity es quién consta en jig: el agente es el nombre de la cuenta y la persona detrás, la propia cuenta o, si es un agente,
// su responsable.
func Identity(ctx context.Context, q store.Querier, u store.User) (agent, human string) {
	if u.Kind != "agent" {
		return u.Handle, u.Handle
	}
	if u.ResponsibleUserID != nil {
		if r, err := q.GetUser(ctx, *u.ResponsibleUserID); err == nil {
			human = r.Handle
		}
	}
	return u.Handle, human
}

// Land entra los cambios al tronco como un solo @N a nombre de u. Quien llama comprobó que puede escribir sin propuesta. key
// identifica el envío ("" ninguno): repetido con lo mismo, jig contesta lo de la primera vez.
func (s Service) Land(ctx context.Context, p store.Project, u store.User, req Request, key string) (Result, error) {
	stale, tip, err := s.examine(ctx, p.JigdProject, req)
	if err != nil {
		return Result{}, err
	}
	// Con clave, lo «cambiado» puede ser la primera copia de este mismo envío: decide jig, que la recuerda o rechaza por
	// `if_unchanged_since`.
	if len(stale) > 0 && key == "" {
		return Result{}, conflict(tip, stale)
	}
	files := make([]jigd.LandFile, len(req.Changes))
	var size int64
	for i, c := range req.Changes {
		if c.Delete {
			files[i] = jigd.LandFile{Path: c.Path, Delete: true}
			continue
		}
		size += int64(len(c.Content))
		files[i] = jigd.LandFile{Path: c.Path, Content: c.Content, Exec: c.Executable, KeepMode: !c.Executable && !c.ExactMode}
	}
	done := func(bool) {}
	// Lo que solo borra no pide sitio: liberar nunca se frena.
	if s.Space != nil && slices.ContainsFunc(req.Changes, func(c Change) bool { return !c.Delete }) {
		held, err := s.Space.HoldLand(ctx, p.OrgID, p.ID, size)
		var full *quota.Exceeded
		switch {
		case err == nil:
			done = held
		case errors.As(err, &full) && size <= quota.SmallChange: // decide jig, con la holgura que dejó en el tope
		default:
			return Result{}, err
		}
	}
	entered := false
	defer func() { done(entered) }()
	agent, human := Identity(ctx, s.Q, u)
	ctx = jigd.WithIdentity(ctx, jigd.Identity{Handle: u.Handle}) // por red, el `land` lo firma quien escribe
	ctx, cancel := jigd.Uncut(ctx)                                // desde aquí jig puede entrar el cambio aunque se corte la petición
	defer cancel()
	if key != "" {
		ctx = jigd.WithRequestID(ctx, "jighub-commits-"+key)
	}
	say := idioma.Con(context.Background(), string(req.Lang)) // se guardan en jig tal como salen
	task, notes := req.Task, req.Origin
	if task == "" { // el motivo: cada cambio con su tarea, y en las palabras de quien escribe
		task = req.Motive
	}
	if notes == "" {
		notes = textos.CodigoEditarNotaPorAPI.T(say)
	}
	if req.Notes != "" {
		notes = req.Notes + "\n\n" + notes
	}
	landed, err := s.JD.Land(ctx, jigd.LandInput{Project: p.JigdProject, Base: req.Base, IfUnchangedSince: req.Base, Files: files,
		Task: task, Agent: agent, Human: human, Motive: req.Motive, Notes: notes, AllowMassDelete: req.AllowMassDelete, Replace: req.Replace, ClobberGuard: true,
		Gate: func() error {
			if authz.DiskFull() {
				return authz.ErrDiskFull
			}
			return nil
		}})
	if files, ok := jigd.ClobberOf(err); ok {
		return Result{}, clobbered(files, req.Replace)
	}
	if err != nil {
		return Result{}, explain(err, tip)
	}
	switch {
	case landed.NothingToLand:
		return Result{}, refuseSaid(http.StatusUnprocessableEntity, "nothing_to_change", says(textos.RevisionUnionEscNadaDistinto))
	case landed.IsPending():
		return Result{Pending: true, Approval: landed.Approval, Warnings: filtro.Warnings(landed.Warnings)}, nil
	}
	entered = true
	// El cambio ya está en el tronco: si no se puede anotar de quién es, no se le pide a quien escribe que lo repita.
	if err := autoria.Registrar(context.WithoutCancel(ctx), s.Q, p.ID, landed.Tx, u.ID, u.ID); err != nil {
		slog.ErrorContext(ctx, "no se pudo registrar la autoría", "tx", landed.Tx, "error", err)
	}
	return Result{Tx: landed.Tx, CheckSkipped: landed.CheckSkipped, Warnings: filtro.Warnings(landed.Warnings)}, nil
}

// Propose crea una propuesta con los cambios sobre req.Base. counted es la petición ya contada en el ritmo de las propuestas
// (proposals.Service.Admit).
func (s Service) Propose(ctx context.Context, p store.Project, u store.User, req Request, counted proposals.Input) (Result, error) {
	if err := s.Props.TakesNew(ctx, p); err != nil { // antes de leer nada de jig
		return Result{}, err
	}
	stale, tip, err := s.examine(ctx, p.JigdProject, req)
	if err != nil {
		return Result{}, err
	}
	if len(stale) > 0 {
		return Result{}, conflict(tip, stale)
	}
	in := counted
	in.Title, in.Body, in.BaseTx, in.RequireBase = req.Motive, req.Notes, req.Base, true
	in.Files = make([]proposals.FileInput, len(req.Changes))
	for i, c := range req.Changes {
		in.Files[i] = proposals.FileInput{Path: c.Path, Content: c.Content, Delete: c.Delete, Executable: c.Executable, SetMode: c.ExactMode}
	}
	if req.Patch != "" {
		in.Files, in.Patch, in.AllowSecrets = nil, req.Patch, req.AllowSecrets
	}
	pr, err := s.Props.Create(ctx, p, u, in)
	if err != nil {
		return Result{}, err
	}
	return Result{Proposal: pr.Number, AlreadyOpen: pr.AlreadyOpen}, nil
}

// clobbered es el «no» ante una probable pisada. Paths es el `replace` con el que repetir: lo ya confirmado y lo que jig nombra
// ahora (nombra como mucho 20 cada vez).
func clobbered(files []jigd.Clobbered, confirmed []string) *Refusal {
	paths := slices.Clone(confirmed)
	for _, f := range files {
		if !slices.Contains(paths, f.Path) {
			paths = append(paths, f.Path)
		}
	}
	no := refuseSaid(http.StatusConflict, "likely_clobber", func(ctx context.Context) string {
		named := make([]string, len(files))
		for i, f := range files {
			named[i] = textos.RevisionUnionEscPisadaArchivo.T(ctx, f.Path, f.Removed, f.Total)
		}
		return textos.RevisionUnionEscPisada.T(ctx, strings.Join(named, ", "))
	})
	no.Paths = paths
	return no
}

// explain traduce lo que contesta jig a un `land`. Lo que no es un caso conocido se devuelve como está.
func explain(err error, tip uint64) error {
	var mem *tope.MemoryError
	var review *jigd.ReviewError
	var shut *jigd.ClosedGate
	switch {
	case errors.As(err, &mem):
		return err
	case errors.As(err, &shut): // congelación, tope de agente u otro freno: no entró nada
		if shut.Motivo == authz.ReceiveOnlyPhrase { // proyecto enlazado: no es un freno que se levante solo
			return refuseSaid(http.StatusForbidden, authz.ReceiveOnlyCode, says(textos.RevisionUnionSoloRecibe))
		}
		return refuse(http.StatusForbidden, "cannot_land_now", "%s", shut.Motivo)
	case errors.As(err, &review):
		return refuse(http.StatusForbidden, "review_required", "%s", review.UserMessage())
	case errors.Is(err, authz.ErrDiskFull):
		return refuseSaid(http.StatusServiceUnavailable, "disk_full", says(textos.RevisionUnionEscDiscoLleno))
	case errors.Is(err, jigd.ErrUnavailable):
		if jigd.MaybeDone(err) {
			return refuse(http.StatusBadGateway, "unknown_outcome", "%s", jigd.Plain(err))
		}
		return refuse(http.StatusServiceUnavailable, "unavailable", "%s", jigd.Plain(err))
	}
	var je *jigd.Error
	if !errors.As(err, &je) {
		return err
	}
	if found := filtro.Findings(err); len(found) > 0 {
		msg, _ := filtro.Refusal(err)
		no := refuse(http.StatusUnprocessableEntity, "refused", "%s", msg)
		for _, x := range found {
			no.Problems = append(no.Problems, Problem{x.Path, x.Why})
		}
		return no
	}
	if msg, ok := filtro.Refusal(err); ok {
		if je.Code == "QuotaExceeded" {
			return refuse(http.StatusPaymentRequired, "quota_exceeded", "%s", msg)
		}
		return refuse(http.StatusUnprocessableEntity, "refused", "%s", msg)
	}
	var d struct {
		Reason  string `json:"reason"`
		Changed []struct {
			Path string `json:"path"`
			Tx   uint64 `json:"tx"`
		} `json:"changed"`
		Conflicts []jigd.Conflict `json:"conflicts"`
	}
	_ = json.Unmarshal(je.Details, &d)
	switch {
	case d.Reason == "mass_delete":
		return refuseSaid(http.StatusConflict, "mass_delete", says1(textos.RevisionUnionEscBorradoMasivo, jigd.Plain(err)))
	case d.Reason == "changed_since" || d.Reason == "merge" || je.Code == "Conflict":
		var clashes []proposals.Clash
		for _, c := range d.Changed {
			clashes = append(clashes, proposals.Clash{Path: c.Path, Txs: []uint64{c.Tx}}.Said(says1(textos.RevisionUnionEscCambioEn, c.Tx)))
		}
		for _, c := range d.Conflicts {
			x := proposals.Clash{Path: c.Path, Why: c.Reason(), Txs: c.Txs}
			if x.Why == "" {
				x = x.Said(says(textos.RevisionUnionEscCambioTronco))
			}
			clashes = append(clashes, x)
		}
		return conflict(tip, clashes)
	case je.Code == "CheckFailed":
		return refuseSaid(http.StatusUnprocessableEntity, "check_failed", says1(textos.RevisionUnionEscCheck, jigd.Plain(err)))
	case je.Code == "Forbidden":
		return refuse(http.StatusForbidden, "forbidden", "%s", jigd.Plain(err))
	case je.Code == "Busy":
		return refuse(http.StatusServiceUnavailable, "busy", "%s", jigd.Plain(err))
	case je.Code == jigd.CodeOutdated:
		return refuse(http.StatusConflict, "outdated", "%s", jigd.Plain(err))
	case je.Code == "BlockedPath" || je.Code == "CaseCollision" || je.Code == "InvalidArgument":
		return refuse(http.StatusUnprocessableEntity, "invalid", "%s", jigd.Plain(err))
	}
	return err
}
