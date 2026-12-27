package onboarding

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/store"
	"jighub/internal/tapado"
)

// El motivo y la tarea de `jig land` van en el mensaje de cada confirmación que jig entrega: al espejo saliente salen con lo que
// parezca una clave marcado, como en todo lo que jighub manda (internal/tapado). Cambiar un mensaje cambia esa confirmación y las
// que la siguen, así que rehacerlas es determinista (la misma historia da las mismas en cada envío) y lo que el destino ya tiene
// no se toca.

// gitCommit es una confirmación tal como la guarda git, partida donde empieza el mensaje: header+msg es el objeto entero.
type gitCommit struct{ sha, header, msg string }

// maskPush deja en dir lo que hay que empujar en lugar de head, la cabeza que entregó jig. Con onlyNew en dir solo está lo
// posterior a lo ya enviado, que no se mira.
func (s *Service) maskPush(ctx context.Context, dir string, tr *transport, u *url.URL, token string, m store.ProjectPushMirror, limit int64, onlyNew bool, head string) (string, error) {
	failed := func(err error) error {
		if diskFull(err) {
			return diskFailure(err)
		}
		return &Failure{Code: CodeGit, Msg: oculto("No se pudo preparar la historia que se iba a enviar. Se vuelve a probar solo.", err)} // idioma: no, se guarda; lo traduce textos.EntregaBEnvioGuardado
	}
	revs := []string{sendRef}
	if onlyNew {
		revs = append(revs, "--not", destRef)
	}
	commits, err := readCommits(ctx, dir, revs...)
	if err != nil {
		return "", failed(err)
	}
	// Con la historia entera se compara con la del destino si lo enviado no está en ella (iba tapado) o si ahora habría algo
	// que tapar.
	var sent map[string]string
	if !onlyNew && m.LastHead != "" && (!slices.ContainsFunc(commits, func(c gitCommit) bool { return c.sha == m.LastHead }) ||
		slices.ContainsFunc(commits, func(c gitCommit) bool { return tapado.Texto(c.msg) != c.msg })) {
		there, err := s.destinationHead(ctx, dir, tr, u, token, m.Branch, 2*limit, true) // en dir ya está la de jig
		if err != nil {
			return "", err
		}
		if there != "" {
			old, err := readCommits(ctx, dir, destRef)
			if err != nil {
				return "", failed(err)
			}
			sent = make(map[string]string, len(old))
			for _, c := range old {
				sent[c.header] = c.sha
			}
		}
	}
	out, err := maskCommits(ctx, dir, head, commits, sent)
	if err != nil {
		return "", failed(err)
	}
	return out, nil
}

// readCommits da las confirmaciones de revs, de la más vieja a la más nueva.
func readCommits(ctx context.Context, dir string, revs ...string) ([]gitCommit, error) {
	list, err := gitRun(ctx, dir, nil, "", append([]string{"rev-list", "--reverse", "--topo-order"}, revs...)...)
	if err != nil {
		return nil, err
	}
	ids := strings.Fields(list)
	if len(ids) == 0 {
		return nil, nil
	}
	raw, err := gitRun(ctx, dir, nil, strings.Join(ids, "\n")+"\n", "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	out := make([]gitCommit, 0, len(ids))
	for _, id := range ids {
		line, rest, _ := strings.Cut(raw, "\n")
		size, ok := strings.CutPrefix(line, id+" commit ")
		n, err := strconv.Atoi(size)
		if !ok || err != nil || n < 0 || n >= len(rest) {
			return nil, fmt.Errorf("git cat-file: respuesta inesperada para %s", id) // idioma: no, error interno
		}
		c := gitCommit{sha: id, header: rest[:n]}
		if i := strings.Index(c.header, "\n\n"); i >= 0 {
			c.header, c.msg = c.header[:i+2], c.header[i+2:]
		}
		out = append(out, c)
		raw = rest[n+1:]
	}
	return out, nil
}

// maskCommits rehace en dir las confirmaciones con claves en el mensaje y las que cuelgan de ellas, y da la cabeza que hay que
// empujar (head si no cambió nada). commits van de la más vieja a la más nueva. sent son las que el destino ya tiene, por su
// cabecera: la que solo difiera en el mensaje se queda como está allí, aunque el detector haya cambiado desde que se envió.
func maskCommits(ctx context.Context, dir, head string, commits []gitCommit, sent map[string]string) (string, error) {
	moved := map[string]string{} // la de jig → la que va en su lugar
	var files, ids []string
	for _, c := range commits {
		header := withParents(c.header, moved)
		id, there := sent[header]
		if !there {
			msg := tapado.Texto(c.msg)
			if header == c.header && msg == c.msg {
				continue
			}
			body := header + msg
			id = commitID(body, len(c.sha))
			file := filepath.Join(dir, "tapado-"+strconv.Itoa(len(files)))
			if err := os.WriteFile(file, []byte(body), 0o640); err != nil {
				return "", err
			}
			files, ids = append(files, file), append(ids, id)
		}
		if id != c.sha {
			moved[c.sha] = id
		}
	}
	if len(files) > 0 {
		got, err := gitRun(ctx, dir, nil, strings.Join(files, "\n")+"\n", "hash-object", "-t", "commit", "-w", "--stdin-paths")
		if err != nil {
			return "", err
		}
		if !slices.Equal(strings.Fields(got), ids) {
			return "", fmt.Errorf("git hash-object no escribió las confirmaciones esperadas") // idioma: no, error interno
		}
	}
	if id, ok := moved[head]; ok {
		return id, nil
	}
	return head, nil
}

// withParents es header con los padres cambiados por los que van en su lugar.
func withParents(header string, moved map[string]string) string {
	lines := strings.SplitAfter(header, "\n")
	for i, line := range lines {
		if parent, ok := strings.CutPrefix(line, "parent "); ok {
			if id, ok := moved[strings.TrimSuffix(parent, "\n")]; ok {
				lines[i] = "parent " + id + "\n"
			}
		}
	}
	return strings.Join(lines, "")
}

// commitID es el nombre que git da a la confirmación body en un repositorio cuyos nombres miden n.
func commitID(body string, n int) string {
	var h hash.Hash = sha1.New()
	if n == 2*sha256.Size {
		h = sha256.New()
	}
	fmt.Fprintf(h, "commit %d\x00%s", len(body), body)
	return hex.EncodeToString(h.Sum(nil))
}
