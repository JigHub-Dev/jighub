package onboarding

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/autoria"
	"jighub/internal/store"
)

// sourceCommit es una confirmación del origen y el @N de jig en el que llegó al tronco.
type sourceCommit struct {
	sha   string
	tx    int64
	exact bool   // el árbol de @N es el de la confirmación
	email string // autor de git; solo en la confirmación de primer padre, que es la que firma el @N
}

// maxListed es cuántas confirmaciones se admiten en la lista, que se queda en memoria hasta registrar el proyecto.
const maxListed = 1_000_000

// gitCommit es una línea de la lista: su árbol, sus padres y el correo del autor.
type gitCommit struct {
	email   string
	tree    string
	parents []string
}

// commitList reúne la lista línea a línea (`git log --format="%H %T %P%x1f%ae"` de la rama importada, la punta primero).
type commitList struct {
	all    map[string]gitCommit
	tip    string
	emails map[string]string // cada correo, una sola vez
}

func (c *commitList) add(line string) error {
	line, email, _ := strings.Cut(line, "\x1f")
	f := strings.Fields(line)
	if len(f) < 2 {
		return nil
	}
	if len(c.all) >= maxListed {
		return tooComplex()
	}
	if c.all == nil {
		c.all, c.emails = map[string]gitCommit{}, map[string]string{}
	}
	if c.tip == "" {
		c.tip = f[0]
	}
	// El correo lo pone quien escribió la confirmación: el que no puede ser de nadie (ver authorSet) no se guarda.
	email = strings.ToLower(strings.TrimSpace(email))
	if len(email) > maxName {
		email = ""
	}
	kept, ok := c.emails[email]
	if !ok {
		kept = strings.Clone(email)
		c.emails[kept] = kept
	}
	c.all[f[0]] = gitCommit{email: kept, tree: f[1], parents: f[2:]}
	return nil
}

// sourceHistory es la lista ya relacionada con jig: qué @N es cada confirmación y cuántas hay de primer padre.
type sourceHistory struct {
	commits []sourceCommit
	chain   int
	skip    bool // demasiado grande: no se relaciona
}

// mapped relaciona cada confirmación con su @N. `git_import` con historia escribe un @N por cada una de primer padre, en orden y
// también las vacías: la n-ésima es @n. Las de ramas fusionadas llegan con la primera fusión que las contiene.
func (c *commitList) mapped() sourceHistory {
	var first []string // de la más nueva a la más vieja
	for sha := c.tip; sha != ""; {
		first = append(first, sha)
		p := c.all[sha].parents
		if len(p) == 0 {
			break
		}
		sha = p[0]
	}
	h := sourceHistory{chain: len(first), commits: make([]sourceCommit, 0, len(c.all))}
	seen := make(map[string]bool, len(c.all))
	for n := 1; n <= h.chain; n++ {
		sha := first[h.chain-n]
		cm := c.all[sha]
		seen[sha] = true
		h.commits = append(h.commits, sourceCommit{sha: strings.Clone(sha), tx: int64(n), exact: true, email: cm.email})
		var side []string
		if len(cm.parents) > 1 {
			side = append(side, cm.parents[1:]...)
		}
		for len(side) > 0 {
			s := side[len(side)-1]
			side = side[:len(side)-1]
			sc, ok := c.all[s]
			if !ok || seen[s] {
				continue
			}
			seen[s] = true
			h.commits = append(h.commits, sourceCommit{sha: strings.Clone(s), tx: int64(n), exact: sc.tree == cm.tree})
			side = append(side, sc.parents...)
		}
	}
	return h
}

// readHistory lee del clon la lista de confirmaciones de la rama, en flujo y ANTES de que jig escriba: lo que no se pueda leer
// para la importación cuando todavía no hay nada que deshacer. Sin historia no hay nada que relacionar.
func (s *Service) readHistory(ctx context.Context, imp store.ProjectImport, dir, branch string) (sourceHistory, error) {
	if !imp.History {
		return sourceHistory{}, nil
	}
	release, err := takeListing(ctx)
	if err != nil {
		return sourceHistory{}, err
	}
	defer release()
	var list commitList
	if err := gitStream(ctx, dir, '\n', list.add, "log", "--format=%H %T %P%x1f%ae", branch, "--"); err != nil {
		// Una historia demasiado grande para relacionarla no impide importar: el proyecto entra sin los enlaces.
		var f *Failure
		if errors.As(err, &f) && f.Code == CodeTooBig {
			s.note(ctx, imp.ID, "No se guarda qué @N es cada confirmación del origen: la historia es demasiado grande para relacionarla")
			return sourceHistory{skip: true}, nil
		}
		if ctx.Err() != nil {
			return sourceHistory{}, ctx.Err()
		}
		return sourceHistory{}, &Failure{Code: CodeGit, Msg: oculto("No se pudo leer la historia del origen.", err)}
	}
	return list.mapped(), nil
}

// sourceCommits es qué @N es cada confirmación de lo que jig acaba de importar, si jig llegó hasta donde llega la rama.
func (s *Service) sourceCommits(ctx context.Context, imp store.ProjectImport, h sourceHistory) ([]sourceCommit, error) {
	if !imp.History || h.skip {
		return nil, nil
	}
	info, err := s.JD.ProjectInfo(ctx, imp.JigdProject)
	if err != nil {
		return nil, jigdFailure(err)
	}
	if info.Tip != uint64(h.chain) { // las posiciones no valdrían: mejor sin enlaces que con enlaces a otro cambio
		s.note(ctx, imp.ID, "No se guarda qué @N es cada confirmación del origen: jig llega a @%d y la rama tiene %d de primer padre", info.Tip, h.chain)
		return nil, nil
	}
	return h.commits, nil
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
