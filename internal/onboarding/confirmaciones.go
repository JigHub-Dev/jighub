package onboarding

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/google/uuid"

	"jighub/internal/autoria"
	"jighub/internal/gitsandbox"
	"jighub/internal/store"
)

// sourceCommit es una confirmación del origen y el @N de jig en el que llegó al tronco.
type sourceCommit struct {
	sha   string
	tx    int64
	exact bool   // el árbol de @N es el de la confirmación
	email string // autor de git; solo en la confirmación de primer padre, que es la que firma el @N
}

// mapCommits relaciona cada confirmación de `log` (`git log --format="%H %T %P%x1f%ae"` de la rama importada, la punta primero) con su @N, y
// dice cuántas hay de primer padre. `git_import` con historia escribe un @N por cada una de estas, en orden y también las vacías: la
// n-ésima es @n. Las de ramas fusionadas llegan con la primera fusión que las contiene.
func mapCommits(log string) (out []sourceCommit, chain int) {
	type commit struct {
		email   string
		tree    string
		parents []string
	}
	all := map[string]commit{}
	tip := ""
	for _, l := range strings.Split(log, "\n") {
		l, email, _ := strings.Cut(l, "\x1f")
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		if tip == "" {
			tip = f[0]
		}
		all[f[0]] = commit{email: strings.ToLower(strings.TrimSpace(email)), tree: f[1], parents: f[2:]}
	}
	var first []string // de la más nueva a la más vieja
	for sha := tip; sha != ""; {
		first = append(first, sha)
		p := all[sha].parents
		if len(p) == 0 {
			break
		}
		sha = p[0]
	}
	chain = len(first)
	seen := make(map[string]bool, len(all))
	for n := 1; n <= chain; n++ {
		sha := first[chain-n]
		c := all[sha]
		seen[sha] = true
		out = append(out, sourceCommit{sha: sha, tx: int64(n), exact: true, email: c.email})
		var side []string
		if len(c.parents) > 1 {
			side = append(side, c.parents[1:]...)
		}
		for len(side) > 0 {
			s := side[len(side)-1]
			side = side[:len(side)-1]
			sc, ok := all[s]
			if !ok || seen[s] {
				continue
			}
			seen[s] = true
			out = append(out, sourceCommit{sha: s, tx: int64(n), exact: sc.tree == c.tree})
			side = append(side, sc.parents...)
		}
	}
	return out, chain
}

// sourceCommits lee del clon qué @N es cada confirmación de la rama que jig acaba de importar. Sin historia no hay nada que relacionar.
func (s *Service) sourceCommits(ctx context.Context, imp store.ProjectImport, dir, branch string) ([]sourceCommit, error) {
	if !imp.History {
		return nil, nil
	}
	release, err := takeListing(ctx)
	if err != nil {
		return nil, err
	}
	release = sync.OnceFunc(release)
	defer release()
	log, err := gitRun(ctx, dir, nil, "", "log", "--format=%H %T %P%x1f%ae", branch, "--")
	// jig ya tiene el proyecto: fallar aquí lo dejaría sin registrar, y reanudar volvería a leer lo mismo.
	if errors.Is(err, gitsandbox.ErrTooMuch) {
		s.note(ctx, imp.ID, "No se guarda qué @N es cada confirmación del origen: la historia es demasiado grande para relacionarla")
		return nil, nil
	}
	if err != nil {
		return nil, &Failure{Code: CodeGit, Msg: oculto("No se pudo leer la historia del origen.", err)}
	}
	out, chain := mapCommits(log)
	release() // lo que sigue espera a jig, no lee listas
	info, err := s.JD.ProjectInfo(ctx, imp.JigdProject)
	if err != nil {
		return nil, jigdFailure(err)
	}
	if info.Tip != uint64(chain) { // las posiciones no valdrían: mejor sin enlaces que con enlaces a otro cambio
		s.note(ctx, imp.ID, "No se guarda qué @N es cada confirmación del origen: jig llega a @%d y la rama tiene %d de primer padre", info.Tip, chain)
		return nil, nil
	}
	return out, nil
}

// sourceBatch es cuántas confirmaciones van en cada inserción.
const sourceBatch = 5000

func saveSourceCommits(ctx context.Context, q *store.Queries, project uuid.UUID, commits []sourceCommit) error {
	var txs []int64
	var emails []string
	for _, c := range commits {
		if c.email != "" {
			txs, emails = append(txs, c.tx), append(emails, c.email)
		}
	}
	if err := autoria.RegistrarImportados(ctx, q, project, txs, emails); err != nil {
		return err
	}
	for len(commits) > 0 {
		n := min(len(commits), sourceBatch)
		p := store.AddSourceCommitsParams{ProjectID: project, Shas: make([]string, n), Txs: make([]int64, n), Exacts: make([]bool, n)}
		for i, c := range commits[:n] {
			p.Shas[i], p.Txs[i], p.Exacts[i] = c.sha, c.tx, c.exact
		}
		if err := q.AddSourceCommits(ctx, p); err != nil {
			return err
		}
		commits = commits[n:]
	}
	return nil
}
