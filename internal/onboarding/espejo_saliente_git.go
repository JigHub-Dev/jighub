package onboarding

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/gitsandbox"
	"jighub/internal/jigd"
	"jighub/internal/motivo"
	"jighub/internal/store"
)

// La parte git del espejo saliente: jig entrega la historia del tronco como un `git bundle` (`git_bundle`, también por la red), jighub
// la abre en un repositorio temporal y la empuja. Del destino solo se trae, sin historia, la confirmación en la que está su rama, para
// pedir a jig nada más que lo nuevo (la historia del destino solo se trae si lleva mensajes tapados). El temporal se borra siempre.

const (
	// pushDirPrefix empieza el nombre del repositorio temporal de un envío, en WorkDir/importaciones (la carpeta donde también trabaja
	// el git aislado). La limpieza de importaciones borra el que un corte dejó.
	pushDirPrefix  = "envio-"
	pushMaxHistory = 2 << 30       // tope de la historia que se envía si la instalación no pone otro
	pushLeftover   = 2 * time.Hour // un envío dura 45 min como mucho
	destRef        = "refs/jighub/destino"
	sendRef        = "refs/jighub/envio"
)

// pushLimit es lo más que pesa la historia de un envío.
func (s *Service) pushLimit() int64 {
	if s.MaxRepoBytes > 0 {
		return s.MaxRepoBytes
	}
	return pushMaxHistory
}

// pushCopy es lo que un envío tiene preparado para empujar.
type pushCopy struct {
	head string
	tx   int64
	// upToDate: el destino ya tiene todo y no hay nada que empujar.
	upToDate bool
	// rewritten: lo que jig entrega no continúa lo último que se envió.
	rewritten bool
}

// sendPush prepara la historia y la empuja. Un *Failure permanente pausa; cualquier otro error se reintenta. Si jig no deja salir
// algo de la historia, no sale nada.
func (s *Service) sendPush(ctx context.Context, m store.ProjectPushMirror, p store.Project, manual bool) (pushResult, error) {
	var out pushResult
	peek, err := s.JD.GitMirror(ctx, p.JigdProject, false)
	if err != nil {
		return out, pushJigd(err)
	}
	if peek.Tip == 0 {
		return out, nil
	}
	tagsOnly := false // el código está al día y solo faltan etiquetas de versiones
	if !manual && m.Error == "" && int64(peek.Tip) == m.LastTx {
		if tagsOnly, err = s.tagsDue(ctx, m); err != nil || !tagsOnly {
			return out, err
		}
	}
	pol := s.pushPolicy()
	u, err := pol.CheckGit(ctx, m.Url)
	if err != nil {
		return out, &Failure{Code: CodeNotFound, Permanent: true, Msg: "La dirección del destino ya no es válida: " + motivo.De(err, "revísala.")} // idioma: no (se guarda; al pintarlo, textos.EntregaBEnvioGuardado y EntregaEGuardado)
	}
	token := ""
	if len(m.TokenSealed) > 0 {
		if token, err = s.open(m.ID, m.TokenSealed); err != nil {
			return out, &Failure{Code: PauseToken, Permanent: true, Msg: "No se pudo abrir el token guardado: pega uno nuevo y reintenta."} // idioma: no (se guarda; al pintarlo, textos.EntregaBEnvioGuardado y EntregaEGuardado)
		}
	}
	var sshEnv []string
	if u.Scheme == "ssh" {
		k, err := s.Q.GetDeployKey(ctx, p.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return out, &Failure{Code: PauseToken, Permanent: true, Msg: "Este proyecto no tiene llave: apaga el envío y configúralo de nuevo."} // idioma: no (se guarda; al pintarlo, textos.EntregaBEnvioGuardado y EntregaEGuardado)
		}
		if err != nil {
			return out, err
		}
		key, err := s.openSSHWith(ctx, pol, u, p.ID, k.KeySealed)
		if err != nil {
			return out, err
		}
		defer key.Close()
		sshEnv = key.env
	}
	tr, err := newTransport(u, token, sshEnv, pol.AllowHTTP, pol.AllowPrivate)
	if err != nil {
		return out, &Failure{Code: CodeGit, Msg: oculto("No se pudo preparar la conexión con el destino.", err)} // idioma: no (se guarda; al pintarlo, textos.EntregaBEnvioGuardado y EntregaEGuardado)
	}
	defer tr.close()
	if tagsOnly {
		out = pushResult{Sent: true, TagsOnly: true, Tx: m.LastTx, Head: m.LastHead}
		out.Tags, out.TagsErr = s.sendTags(ctx, tr, u, token, m, p, out.Head, out.Tx, manual)
		return out, nil
	}
	dir := filepath.Join(s.WorkDir, "importaciones", pushDirPrefix+uuid.NewString()+".git")
	defer os.RemoveAll(dir)
	c, err := s.preparePush(ctx, dir, tr, u, token, m, p)
	if err != nil || c.head == "" {
		return out, err
	}
	if !c.upToDate {
		// Apagado, parado (una regla, el enlace con jig) o cambiado mientras se preparaba: no sale nada.
		now, err := s.Q.GetPushMirror(ctx, m.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return out, nil
		} else if err != nil {
			return out, err
		}
		if now.Status != MirrorActive || now.Url != m.Url || now.Branch != m.Branch {
			return out, nil
		}
		if err := s.pushGit(ctx, tr, u, dir, token, c.head, m.Branch); err != nil {
			var f *Failure
			if c.rewritten && errors.As(err, &f) && f.Code == PushDiverged {
				f.Msg = pushRewrittenMsg
			}
			return out, err
		}
	}
	out = pushResult{Sent: true, Tx: c.tx, Head: c.head}
	os.RemoveAll(dir) // lo de las etiquetas no necesita la historia preparada
	out.Tags, out.TagsErr = s.sendTags(ctx, tr, u, token, m, p, c.head, c.tx, manual)
	return out, nil
}

// preparePush deja en dir lo que hay que empujar: lo posterior al último @N enviado, si la rama del destino sigue en él, o la
// historia entera. Con la entera decide el destino: si tiene otra cosa, rechaza el envío.
func (s *Service) preparePush(ctx context.Context, dir string, tr *transport, u *url.URL, token string, m store.ProjectPushMirror, p store.Project) (pushCopy, error) {
	var out pushCopy
	limit := s.pushLimit()
	var base uint64
	// look mira si la rama del destino sigue en lo último enviado: entonces basta con lo posterior.
	look := func() error {
		base = 0
		if m.LastTx == 0 || !commitRe.MatchString(m.LastHead) {
			return nil
		}
		if err := newPushRepo(ctx, dir); err != nil {
			return err
		}
		has, err := s.destinationHead(ctx, dir, tr, u, token, m.Branch, limit, false)
		if err == nil && has == m.LastHead {
			base = uint64(m.LastTx)
		}
		return err
	}
	if err := look(); err != nil {
		return out, err
	}
	for { // como mucho tres vueltas: «lo nuevo», «lo nuevo con los archivos del destino» y «todo», nunca al revés
		if base == 0 { // sin la confirmación ajena que se haya traído para mirar
			if err := newPushRepo(ctx, dir); err != nil {
				return out, err
			}
		}
		file := filepath.Join(dir, "envio.bundle")
		b, err := s.JD.GitBundle(ctx, p.JigdProject, base, file, limit)
		var je *jigd.Error
		switch {
		case base > 0 && errors.As(err, &je) && je.Code == "InvalidArgument": // ese @N ya no existe
			out.rewritten, base = true, 0
			continue
		case err != nil:
			return out, bundleFailure(err, limit)
		case base > 0 && b.Size == 0:
			out.head, out.tx, out.upToDate = m.LastHead, m.LastTx, true
			return out, nil
		case base > 0 && b.BaseCommit != m.LastHead:
			out.rewritten, base = true, 0
			continue
		case b.Size == 0: // tronco sin cambios
			return out, nil
		}
		var lazy int64 // tope de la carpeta mientras git puede pedir archivos al destino; la historia entera no pide nada
		if base > 0 {
			lazy = 2 * limit
		}
		if err := unbundle(ctx, dir, tr, file, b.Head, lazy); err != nil {
			why := redact(err.Error(), token)
			if diskFull(err) { // pedirlo entero solo ocuparía más
				return out, diskFailure(errors.New(why))
			}
			if base > 0 && !tr.withFiles { // el destino no dio los archivos que faltaban: se le mira otra vez, con ellos
				slog.Warn("envío: no se pudo abrir lo nuevo; se mira el destino con sus archivos", "envío", m.ID, "error", why) // idioma: no (registro)
				tr.withFiles = true
				if err := look(); err != nil {
					return out, err
				}
				continue
			}
			if base > 0 { // lo nuevo no basta por sí solo: se pide todo
				slog.Warn("envío: no se pudo abrir lo nuevo; se pide la historia entera", "envío", m.ID, "error", why) // idioma: no (registro)
				base = 0
				continue
			}
			return out, &Failure{Code: CodeGit, Msg: oculto("No se pudo preparar la historia que se iba a enviar. Se vuelve a probar solo.", err)} // idioma: no (se guarda; al pintarlo, textos.EntregaBEnvioGuardado y EntregaEGuardado)
		}
		// Las claves de los mensajes salen tapadas (espejo_saliente_tapado.go).
		head, err := s.maskPush(ctx, dir, tr, u, token, m, limit, base > 0, b.Head)
		if err != nil {
			return out, err
		}
		out.head, out.tx = head, int64(b.Tip)
		return out, nil
	}
}

// newPushRepo deja en dir un repositorio desnudo vacío.
func newPushRepo(ctx context.Context, dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if !gitsandbox.Isolated() { // con git aislado la crea él, para que pueda escribir dentro
		// 0750 como el resto de importaciones/: si aún no existe, jigd tiene que poder entrar después a leer los clones.
		if err := os.MkdirAll(dir, 0o750); err != nil {
			if diskFull(err) {
				return diskFailure(err)
			}
			return err
		}
	}
	// La historia que da jig lleva identificadores SHA-1: el formato se dice siempre, que Git 3 trae SHA-256 y reftable.
	if _, err := gitRun(ctx, dir, []string{"GIT_DEFAULT_REF_FORMAT=files"}, "", "init", "--bare", "-q", "--object-format=sha1"); err != nil {
		if diskFull(err) {
			return diskFailure(err)
		}
		return &Failure{Code: CodeGit, Msg: oculto("No se pudo preparar el envío en el servidor.", err)} // idioma: no (se guarda; al pintarlo, textos.EntregaBEnvioGuardado y EntregaEGuardado)
	}
	return nil
}

// destinationHead dice en qué confirmación está la rama del destino y la deja en dir, con su historia solo si whole. Vacío: no
// existe la rama. Sin whole no baja los archivos: git pide al abrir lo nuevo solo los que necesite (ver unbundle). Un destino
// que no sabe filtrar los manda todos.
func (s *Service) destinationHead(ctx context.Context, dir string, tr *transport, u *url.URL, token, branch string, limit int64, whole bool) (string, error) {
	var shape []string
	if !whole {
		shape = []string{"--depth=1"}
		if !tr.withFiles {
			shape = append(shape, "--filter=blob:none")
		}
	}
	return s.fetchBranch(ctx, dir, tr, u, token, branch, limit, shape...)
}

// fetchBranch es destinationHead diciendo cuánto se trae (las opciones de `git fetch`).
func (s *Service) fetchBranch(ctx context.Context, dir string, tr *transport, u *url.URL, token, branch string, limit int64, shape ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, pushTimeout)
	defer cancel()
	args := append(slices.Clone(tr.args), "fetch", "--no-tags", "--quiet")
	args = append(args, shape...)
	args = append(args, "--", Remote(u), "+refs/heads/"+branch+":"+destRef)
	cmd := gitsandbox.Command(ctx, dir, args...)
	cmd.Env = tr.env
	out := gitsandbox.NewTail(16 << 10)
	cmd.Stdout, cmd.Stderr = out, out
	done := make(chan struct{})
	g := watch(dir, limit, idleGit, done, cancel) // lo que manda el destino no tiene por qué ser lo que dice
	err := cmd.Run()
	close(done)
	if g.tooBig.Load() || dirSize(dir) > limit {
		return "", &Failure{Code: CodeTooBig, Permanent: true, Msg: "La rama del destino pesa más de lo que admite esta instalación: no se envió nada."} // idioma: no (se guarda; al pintarlo, textos.EntregaBEnvioGuardado y EntregaEGuardado)
	}
	if err != nil {
		text := redact(out.String(), token)
		switch {
		case tr.blocked():
			return "", blockedFailure()
		case strings.Contains(strings.ToLower(text), "couldn't find remote ref"): // idioma: no (lo que dice git)
			return "", nil
		case g.stalled.Load() || ctx.Err() != nil:
			return "", &Failure{Code: CodeNetwork, Msg: "El destino tardó demasiado en contestar. Se vuelve a probar solo."} // idioma: no (se guarda; al pintarlo, textos.EntregaBEnvioGuardado y EntregaEGuardado)
		}
		if f := tr.moved(ctx, text, "git-upload-pack"); f != nil {
			return "", f
		}
		return "", classifyPush(text, u)
	}
	head, err := gitRun(ctx, dir, nil, "", "rev-parse", "--verify", destRef)
	if err != nil {
		return "", &Failure{Code: CodeGit, Msg: oculto("No se pudo leer la rama del destino.", err)} // idioma: no (se guarda; al pintarlo, textos.EntregaBEnvioGuardado y EntregaEGuardado)
	}
	return strings.TrimSpace(head), nil
}

// unbundle mete en dir la historia del archivo y comprueba que acaba en head. El archivo se borra. Lo nuevo puede venir como
// diferencias contra archivos que solo tiene el destino: git se los pide, así que corre con la conexión y la credencial del envío.
func unbundle(ctx context.Context, dir string, tr *transport, file, head string, limit int64) error {
	defer os.Remove(file)
	ctx, cancel := context.WithTimeout(ctx, pushTimeout)
	defer cancel()
	args := append(slices.Clone(tr.args), "-c", "protocol.file.allow=always", "fetch", "--no-tags", "--quiet", "--", file, "+refs/heads/main:"+sendRef)
	done := make(chan struct{})
	g := watch(dir, limit, 0, done, cancel) // lo que manda el destino no tiene por qué ser lo que dice
	_, err := gitRun(ctx, dir, tr.env, "", args...)
	close(done)
	if g.tooBig.Load() {
		return errors.New("la carpeta del envío pasa del tope") // idioma: no (error interno)
	}
	if err != nil {
		return err
	}
	got, err := gitRun(ctx, dir, nil, "", "rev-parse", "--verify", sendRef)
	if err != nil {
		return err
	}
	if strings.TrimSpace(got) != head {
		return fmt.Errorf("el bundle no acaba en la confirmación anunciada") // idioma: no (error interno)
	}
	return nil
}

// bundleFailure traduce por qué jig no entregó la historia.
func bundleFailure(err error, limit int64) error {
	var je *jigd.Error
	var d struct {
		Reason string `json:"reason"`
	}
	if errors.As(err, &je) {
		_ = json.Unmarshal(je.Details, &d)
	}
	switch {
	case errors.Is(err, jigd.ErrBundleTooLarge):
		return &Failure{Code: CodeTooBig, Permanent: true, Msg: fmt.Sprintf("La historia del proyecto pasa de %d MB, lo más que envía esta instalación: no se envió nada.", limit>>20)} // idioma: no (se guarda; al pintarlo, textos.EntregaBEnvioGuardado y EntregaEGuardado)
	case d.Reason == "private_paths":
		return &Failure{Code: PushPrivate, Permanent: true, Msg: oculto(pushPrivateMsg, err)} // idioma: no (se guarda; al pintarlo, textos.EntregaBEnvioGuardado y EntregaEGuardado)
	case d.Reason == "private_content":
		return &Failure{Code: PushContent, Permanent: true, Msg: oculto(pushContentMsg, err)} // idioma: no (se guarda; al pintarlo, textos.EntregaBEnvioGuardado y EntregaEGuardado)
	case diskFull(err):
		return diskFailure(err)
	}
	return pushJigd(err)
}

// pushGit empuja la confirmación head de repo a la rama del destino. Sin forzar: si el destino tiene otra cosa, lo rechaza él.
func (s *Service) pushGit(ctx context.Context, tr *transport, u *url.URL, repo, token, head, branch string) error {
	ctx, cancel := context.WithTimeout(ctx, pushTimeout)
	defer cancel()
	args := append(slices.Clone(tr.args), "-c", "core.hooksPath=/dev/null",
		"push", "--porcelain", "--no-verify", "--no-follow-tags", "--", Remote(u), head+":refs/heads/"+branch)
	cmd := gitsandbox.Command(ctx, repo, args...)
	cmd.Env = tr.env
	out := gitsandbox.NewTail(16 << 10)
	cmd.Stdout, cmd.Stderr = out, out
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if tr.blocked() {
		return blockedFailure()
	}
	if ctx.Err() != nil {
		return &Failure{Code: CodeNetwork, Msg: "El envío tardó demasiado y se detuvo. Se vuelve a probar solo."} // idioma: no (se guarda; al pintarlo, textos.EntregaBEnvioGuardado y EntregaEGuardado)
	}
	if f := tr.moved(ctx, out.String(), "git-receive-pack"); f != nil {
		return f
	}
	return classifyPush(redact(out.String(), token), u)
}
