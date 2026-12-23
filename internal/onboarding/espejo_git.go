package onboarding

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/gitsandbox"
	"jighub/internal/jigd"
)

// Lo que el espejo entrante hace con git (docs/ESPEJO-ENTRANTE.md): un clon desnudo persistente por espejo, `git fetch` incremental,
// la lista de confirmaciones de primer padre y, cuando jig aplanó fusiones del origen, una rama sintética con los mismos árboles.

// Razones de pausa de un espejo (también son el `Code` de un Failure permanente del espejo).
const (
	PauseToken        = CodeAuth       // el servidor de git rechazó el token
	PauseNotFound     = CodeNotFound   // el repositorio no existe
	PauseTooBig       = CodeTooBig     // el clon pasa el tope de tamaño
	PauseBranchGone   = "rama_borrada" // la rama ya no existe en el origen
	PauseMoved        = CodeMoved      // el origen redirige y con token no se le sigue
	PauseDiverged     = "divergencia"  // jig tiene @N propios que git no conoce
	PauseNoCommonBase = "sin_punto_comun"
	PauseRefused      = "rechazado"   // jig no aceptó una confirmación (check, choque, aprobación pendiente)
	PausePermission   = "permiso"     // jigd no deja a jighub entrar cambios (falta all:admin del proyecto)
	PauseNoObjects    = "sin_objetos" // jighub no puede leer el espejo git de jig
	PauseUnsupported  = "no_admitido" // jigd no admite `git_push` aquí (por red con `host_only`)
	PauseReview       = "revision"    // el proyecto exige revisión: nada entra solo al tronco
)

const upstreamRef = "refs/jighub/upstream"

func (s *Service) mirrorDir(id uuid.UUID) string { return jigd.MirrorRepoDir(s.WorkDir, id) }

// gitRun corre git en el clon, con el entorno limpio de siempre. `extraEnv` y `stdin` son opcionales.
func gitRun(ctx context.Context, repo string, extraEnv []string, stdin string, args ...string) (string, error) {
	cmd := gitsandbox.Command(ctx, repo, args...)
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.TempDir(), "LANG=C", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0"}, extraEnv...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	stderr := gitsandbox.NewTail(stderrTail)
	cmd.Stderr = stderr
	stdout, err := cmd.Output()
	if err != nil {
		name := "?"
		if len(args) > 0 {
			name = args[0]
			if name == "-c" && len(args) > 2 {
				name = args[2]
			}
		}
		return "", fmt.Errorf("git %s: %w: %s", name, err, strings.TrimSpace(stderr.String()))
	}
	return string(stdout), nil
}

// fetchUpstream trae lo nuevo de la rama del origen al clon persistente, que se crea la primera vez. Fuerza la referencia local: si el
// origen reescribió su historia, el siguiente paso lo nota por el punto común, no por el fetch.
func (s *Service) fetchUpstream(ctx context.Context, dir string, u *url.URL, branch, token string, sshEnv []string, limit int64) error {
	ctx, cancel := context.WithTimeout(ctx, time.Hour)
	defer cancel()
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil {
		if !gitsandbox.Isolated() { // con git aislado la crea él, para que pueda escribir dentro
			if err := os.MkdirAll(dir, 0o750); err != nil { // jigd la lee para git_push
				return err
			}
		}
		if _, err := gitRun(ctx, dir, nil, "", "init", "--bare", "-q"); err != nil {
			return &Failure{Code: CodeGit, Msg: oculto("No se pudo preparar el clon del espejo.", err)}
		}
	}
	tr, err := newTransport(u, token, sshEnv, s.Policy.AllowHTTP, s.Policy.AllowPrivate)
	if err != nil {
		return &Failure{Code: CodeGit, Msg: oculto("No se pudo preparar la conexión del espejo.", err)}
	}
	defer tr.close()
	args := append(tr.args, "fetch", "--no-tags", "--quiet", "--", Remote(u), "+refs/heads/"+branch+":"+upstreamRef)
	cmd := gitsandbox.Command(ctx, dir, args...)
	cmd.Env = tr.env
	out := gitsandbox.NewTail(16 << 10)
	cmd.Stdout, cmd.Stderr = out, out
	done := make(chan struct{})
	g := watch(dir, limit, idleGit, done, cancel) // se corta mientras baja, no al terminar
	err = cmd.Run()
	close(done)
	if err := s.cutIfOver(dir, limit, g.tooBig.Load()); err != nil {
		return err
	}
	if err == nil {
		return nil
	}
	if tr.blocked() {
		return blockedFailure()
	}
	text := redact(out.String(), token)
	if g.stalled.Load() {
		return stalledFailure(idleGit)
	}
	if f := limitFailure(text); f != nil {
		f.Permanent = true // un espejo se pausa: reintentarlo en cada turno repetiría el mismo gasto
		return f
	}
	if f := tr.moved(ctx, text, "git-upload-pack"); f != nil {
		return f
	}
	if ctx.Err() != nil {
		return &Failure{Code: CodeNetwork, Msg: "El fetch tardó más de una hora y se detuvo."}
	}
	if strings.Contains(strings.ToLower(text), "couldn't find remote ref") {
		return &Failure{Code: PauseBranchGone, Permanent: true, Msg: "La rama «" + branch + "» ya no existe en el repositorio de origen."}
	}
	if u.Scheme == "ssh" {
		return classifySSH(text, branch, u)
	}
	return classify(text, branch, token != "")
}

// chainEntry es una confirmación de la historia de primer padre del origen.
type chainEntry struct{ Sha, Tree string }

// maxChain es la historia de primer padre más larga que sigue un espejo: la lista se tiene en memoria (unos 130 bytes por
// confirmación). Es variable para las pruebas.
var maxChain = 1_000_000

// bigChain: una lista más larga pesa decenas de MB más, y de esas hay una a la vez (longListing). Es variable para las pruebas.
var bigChain = 400_000

// firstParentChain lista la historia de primer padre hasta `tip`, de la más nueva a la más vieja. `drop` se llama cuando la
// lista ya no se usa. Si es muy larga y otra corrida tiene el turno de esas, devuelve ErrPersonBusy sin seguir leyendo.
func firstParentChain(ctx context.Context, dir, tip string) (chain []chainEntry, drop func(), err error) {
	none := func() {}
	release, err := takeListing(ctx)
	if err != nil {
		return nil, none, err
	}
	defer release()
	drop = none
	// En flujo: con gitRun, unas 400.000 confirmaciones ya pasaban de lo que se guarda de una salida.
	err = gitStream(ctx, dir, '\n', func(l string) error {
		sha, tree, ok := strings.Cut(l, " ")
		if !ok {
			return nil
		}
		if len(chain) >= maxChain {
			return &Failure{Code: PauseTooBig, Permanent: true, Msg: fmt.Sprintf("La rama tiene más de %d confirmaciones de primer padre: es más de lo que sigue un espejo.", maxChain)}
		}
		if len(chain) == bigChain {
			select {
			case longListing <- struct{}{}:
				drop = func() { <-longListing }
			default:
				return ErrPersonBusy
			}
		}
		chain = append(chain, chainEntry{sha, tree})
		return nil
	}, "log", "--first-parent", "--format=%H %T", tip)
	if err == nil {
		return chain, drop, nil
	}
	drop()
	var f *Failure
	switch {
	case errors.Is(err, ErrPersonBusy):
		return nil, none, ErrPersonBusy
	case errors.As(err, &f):
		return nil, none, f
	}
	return nil, none, &Failure{Code: CodeGit, Msg: oculto("No se pudo leer la historia del origen.", err)}
}

func hasCommit(ctx context.Context, dir, sha string) bool {
	if sha == "" {
		return false
	}
	_, err := gitRun(ctx, dir, nil, "", "cat-file", "-e", sha+"^{commit}")
	return err == nil
}

// cutIfOver borra el clon que pasa de limit (over: el vigilante ya lo vio) y devuelve el fallo que pausa el espejo.
func (s *Service) cutIfOver(dir string, limit int64, over bool) error {
	if !over && (limit <= 0 || dirSize(dir) <= limit) {
		return nil
	}
	_ = os.RemoveAll(dir)        // lo que se pasó no se queda en el disco
	if limit != s.MaxRepoBytes { // lo que faltó fue sitio del dueño
		return &Failure{Code: PauseSpace, Permanent: true, Msg: noRoomForClone}
	}
	return &Failure{Code: PauseTooBig, Permanent: true, Msg: fmt.Sprintf("El clon del espejo pasa el tope de %d MB que admite esta instalación (JIGHUB_IMPORT_MAX_MB).", s.MaxRepoBytes>>20)}
}

// fetchJigMirror trae al clon los objetos del espejo git de jigd (su `path`, legible solo si jighub y jigd comparten disco), para que la
// cabeza que exige `git_push` exista en el clon.
func (s *Service) fetchJigMirror(ctx context.Context, dir, path, head string, limit int64) error {
	if path == "" {
		return &Failure{Code: PauseNoObjects, Permanent: true, Msg: oculto(sinCopiaGit, "jig no dijo dónde está su espejo git (petición E1 de docs/PETICIONES-A-JIG.md); cabeza "+short(head))}
	}
	if _, err := os.Stat(path); err != nil {
		return &Failure{Code: PauseNoObjects, Permanent: true, Msg: oculto(sinCopiaGit, err)} // hace falta un disco común con jigd (petición E1)
	}
	fctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	g := watch(dir, limit, idleGit, done, cancel)
	_, err := gitRun(fctx, dir, nil, "", "-c", "protocol.file.allow=always", "fetch", "--no-tags", "--quiet", "--", path, "+refs/heads/*:refs/jighub/jigmirror/*")
	close(done)
	if over := s.cutIfOver(dir, limit, g.tooBig.Load()); over != nil {
		return over
	}
	if err != nil {
		return &Failure{Code: PauseNoObjects, Msg: oculto(sinCopiaGit, err)}
	}
	if !hasCommit(ctx, dir, head) {
		return &Failure{Code: PauseNoObjects, Permanent: true, Msg: "El espejo git de jig no trae la cabeza " + short(head) + "."}
	}
	return nil
}

const sinCopiaGit = "jighub no puede leer la copia git del proyecto. Avisa a quien administra esta instalación."

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// ident es quien firma una confirmación, tal como la escribe git.
type ident struct{ Name, Email, Date string }

type commitInfo struct {
	Author, Committer ident
	Message           string
}

// readCommit lee autor, committer y mensaje tal cual de una confirmación.
func readCommit(ctx context.Context, dir, sha string) (commitInfo, error) {
	raw, err := gitRun(ctx, dir, nil, "", "cat-file", "commit", sha)
	if err != nil {
		return commitInfo{}, &Failure{Code: CodeGit, Msg: oculto("No se pudo leer una confirmación del origen ("+short(sha)+").", err)}
	}
	head, msg, _ := strings.Cut(raw, "\n\n")
	var ci commitInfo
	for _, l := range strings.Split(head, "\n") {
		switch {
		case strings.HasPrefix(l, "author "):
			ci.Author = parseIdent(strings.TrimPrefix(l, "author "))
		case strings.HasPrefix(l, "committer "):
			ci.Committer = parseIdent(strings.TrimPrefix(l, "committer "))
		}
	}
	ci.Message = msg
	return ci, nil
}

// parseIdent separa «Nombre <correo> 1767348000 +0100».
func parseIdent(s string) ident {
	lt, gt := strings.LastIndex(s, " <"), strings.LastIndex(s, "> ")
	if lt < 0 || gt < lt {
		return ident{Name: "desconocido", Email: "desconocido@invalid", Date: ""}
	}
	id := ident{Name: s[:lt], Email: s[lt+2 : gt], Date: strings.TrimSpace(s[gt+2:])}
	if strings.TrimSpace(id.Name) == "" {
		id.Name = "desconocido"
	}
	return id
}

// syntheticChain arma, sobre la cabeza `base` del espejo de jig, una confirmación por cada una de `commits` (de la más vieja a la más
// nueva) con **el mismo árbol, autor, committer, fechas y mensaje**. `git_push` calcula el parche entre árboles consecutivos, así que
// entra lo mismo que si el origen hubiera sido lineal. Devuelve la última.
func syntheticChain(ctx context.Context, dir, base string, commits []chainEntry) (string, error) {
	prev := base
	for _, c := range commits {
		ci, err := readCommit(ctx, dir, c.Sha)
		if err != nil {
			return "", err
		}
		env := []string{
			"GIT_AUTHOR_NAME=" + ci.Author.Name, "GIT_AUTHOR_EMAIL=" + ci.Author.Email, "GIT_AUTHOR_DATE=" + ci.Author.Date,
			"GIT_COMMITTER_NAME=" + ci.Committer.Name, "GIT_COMMITTER_EMAIL=" + ci.Committer.Email, "GIT_COMMITTER_DATE=" + ci.Committer.Date,
		}
		msg := ci.Message
		if msg == "" {
			msg = "\n" // commit-tree sin entrada espera el mensaje por la entrada estándar: una línea vacía basta
		}
		out, err := gitRun(ctx, dir, env, msg, "commit-tree", c.Tree, "-p", prev)
		if err != nil {
			return "", &Failure{Code: CodeGit, Msg: oculto("No se pudo preparar una confirmación del origen ("+short(c.Sha)+").", err)}
		}
		prev = strings.TrimSpace(out)
	}
	if _, err := gitRun(ctx, dir, nil, "", "update-ref", "refs/jighub/push", prev); err != nil { // mantiene vivos los objetos
		return "", err
	}
	return prev, nil
}

// anchor busca en la historia de primer padre del origen (`chain`, de la más nueva a la más vieja) el punto donde jig ya está: la propia
// cabeza `head` si el origen la tiene (historia lineal) o, si jig aplanó fusiones, la confirmación del origen con el mismo árbol que la
// cabeza (se prefiere la última que se trajo). Devuelve su posición en `chain` y si hace falta la rama sintética.
func anchor(ctx context.Context, dir string, chain []chainEntry, head, lastUpstream string) (idx int, synthetic bool, err error) {
	for i, c := range chain {
		if c.Sha == head {
			return i, false, nil
		}
	}
	out, gerr := gitRun(ctx, dir, nil, "", "rev-parse", head+"^{tree}")
	if gerr != nil {
		return 0, false, &Failure{Code: CodeGit, Msg: oculto("No se pudo leer el estado actual del proyecto.", gerr)}
	}
	tree := strings.TrimSpace(out)
	idx = -1
	for i, c := range chain {
		if c.Tree != tree {
			continue
		}
		if idx < 0 {
			idx = i // la más cercana a la punta
		}
		if c.Sha == lastUpstream {
			return i, true, nil
		}
	}
	if idx < 0 {
		return 0, false, &Failure{Code: PauseNoCommonBase, Permanent: true,
			Msg: "El estado de jig no coincide con ninguna confirmación de la historia del origen (el origen reescribió su historia, o jig tiene cambios propios que git no conoce)."}
	}
	return idx, true, nil
}
