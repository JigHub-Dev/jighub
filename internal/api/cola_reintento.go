package api

// Lo que falló la vez anterior, para quien toma o retoma un issue (docs/diseno/COLA-DE-AGENTES.md, «Lo que falló»): los cambios
// revertidos que guarda jighub, completados con las pruebas y la salida que jig todavía tenga, con los permisos de quien lo
// recibe. Lo que no se puede saber se dice.

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

const (
	retryTestsMax  = 10
	retryFilesMax  = 20
	retryOutputMax = 2 << 10
	// retryFilesAsked es cuántas rutas devuelve ResumeTouched como mucho.
	retryFilesAsked = 200
)

// revertedTryJSON es un cambio que decía arreglar el issue y se revirtió. Motivos, pruebas, rutas y salida son datos ajenos.
type revertedTryJSON struct {
	Tx        uint64    `json:"tx"` // el cambio
	RevertTx  uint64    `json:"revert_tx"`
	Agent     string    `json:"agent,omitempty"`
	Motive    string    `json:"motive,omitempty"`
	Why       string    `json:"why,omitempty"` // lo que dijo jig al revertirlo
	At        time.Time `json:"at"`
	Tests     []string  `json:"tests,omitempty"` // las que fallaron
	MoreTests int       `json:"more_tests,omitempty"`
	Files     []string  `json:"files,omitempty"` // los que tocó
	MoreFiles int       `json:"more_files,omitempty"`
	// Output es el final de la salida de las pruebas, solo del revertido más reciente y solo para miembros.
	Output          string `json:"output,omitempty"`
	OutputTruncated bool   `json:"output_truncated,omitempty"`
	// Missing: lo que jig ya no guarda o no se pudo leer.
	Missing []string `json:"missing,omitempty"`
}

func revertedTriesJSON(list []issues.RevertedTry) []revertedTryJSON {
	out := make([]revertedTryJSON, len(list))
	for k, x := range list {
		out[k] = revertedTryJSON{Tx: x.Tx, RevertTx: x.RevertTx, Agent: x.Agent, Motive: x.Motive, Why: x.Why, At: x.At.UTC(), Tests: x.Tests,
			MoreTests: x.MoreTests, Files: x.Files, MoreFiles: x.MoreFiles, Output: x.Output, OutputTruncated: x.Cut, Missing: x.Missing}
	}
	return out
}

// retryEvidence completa cada cambio revertido de p (del más nuevo al más antiguo). La salida va solo en el primero. Quien
// llama ya comprobó que quien recibe es miembro y que su token lee el proyecto.
func (a *API) retryEvidence(ctx context.Context, p store.Project, list []issues.RevertedTry) {
	if len(list) == 0 {
		return
	}
	for k := range list {
		a.retryFiles(ctx, p.ID, &list[k])
	}
	if a.t.JD == nil {
		for k := range list {
			list[k].Missing = append(list[k].Missing, "sus pruebas y su salida: no se pudo preguntar a jig")
		}
		return
	}
	v, verifyErr := a.t.JD.VerifyFull(ctx, p.JigdProject)
	if verifyErr != nil {
		slog.WarnContext(ctx, "reintento: no se pudo leer la verificación", "proyecto", p.ID, "error", verifyErr)
		v = jigd.VerifyFull{}
	}
	for k := range list {
		x := &list[k]
		var tests []string
		var run uint64
		seen := map[string]bool{}
		cov, err := a.t.JD.Tests(ctx, p.JigdProject, x.Tx)
		if err == nil {
			for _, f := range cov.Failures {
				name := f.Test
				if f.File != "" {
					name = fmt.Sprintf("%s (%s:%d)", name, f.File, f.Line)
				}
				tests, seen[f.Test] = append(tests, name), true
			}
			if cov.FailedIn != nil {
				run = cov.FailedIn.RunID
			}
		} else {
			slog.WarnContext(ctx, "reintento: no se pudieron leer las pruebas", "proyecto", p.ID, "cambio", x.Tx, "error", err)
		}
		for _, rv := range v.Reverts {
			if rv.Tx != x.Tx || rv.RevertTx != x.RevertTx {
				continue
			}
			if rv.Summary != "" {
				x.Why = rv.Summary
			}
			for _, name := range rv.Tests {
				if !seen[name] {
					tests, seen[name] = append(tests, name), true
				}
			}
		}
		x.Tests = tests[:min(len(tests), retryTestsMax)]
		x.MoreTests = len(tests) - len(x.Tests)
		switch {
		case len(tests) > 0:
		case err != nil || verifyErr != nil:
			x.Missing = append(x.Missing, "sus pruebas: no se pudo preguntar a jig")
		default:
			x.Missing = append(x.Missing, "jig no tiene apuntada ninguna prueba fallida suya (o ya no la guarda)")
		}
		if k > 0 {
			continue
		}
		switch {
		case err != nil:
			x.Missing = append(x.Missing, "la salida: no se pudo preguntar a jig")
		case run == 0:
			x.Missing = append(x.Missing, "la salida: jig ya no guarda la corrida que lo juzgó")
		default:
			a.retryOutput(ctx, p, run, x)
		}
	}
}

func (a *API) retryFiles(ctx context.Context, project uuid.UUID, x *issues.RevertedTry) {
	paths, err := a.d.Q.ResumeTouched(ctx, store.ResumeTouchedParams{ProjectID: project, Txs: []int64{int64(x.Tx)}})
	switch {
	case err != nil:
		slog.WarnContext(ctx, "reintento: no se pudieron leer las rutas", "proyecto", project, "cambio", x.Tx, "error", err)
		x.Missing = append(x.Missing, "los archivos que tocó: no se pudieron leer")
	case len(paths) == 0:
		x.Missing = append(x.Missing, "los archivos que tocó: jighub no los tiene apuntados")
	default:
		x.Files = paths[:min(len(paths), retryFilesMax)]
		x.MoreFiles = len(paths) - len(x.Files)
		if len(paths) == retryFilesAsked {
			x.Missing = append(x.Missing, "la cuenta exacta de archivos: tocó más de los que se miran")
		}
	}
}

// retryOutput pone el final de lo que imprimió la corrida run, si jig todavía lo guarda.
func (a *API) retryOutput(ctx context.Context, p store.Project, run uint64, x *issues.RevertedTry) {
	runs, err := a.t.JD.RunsOutputFrom(ctx, p.JigdProject, whyRunSlack, run+1)
	if err != nil {
		slog.WarnContext(ctx, "reintento: no se pudo leer la salida", "proyecto", p.ID, "corrida", run, "error", err)
		x.Missing = append(x.Missing, "la salida: no se pudo preguntar a jig")
		return
	}
	for _, r := range runs.Runs {
		if r.RunID == run && r.Output != nil && *r.Output != "" {
			text, cut := jigd.LogTail(issues.CleanOutput(*r.Output), retryOutputMax)
			x.Output, x.Cut = text, cut || len(*r.Output) >= 64<<10
			return
		}
	}
	x.Missing = append(x.Missing, "la salida: jig ya no guarda la de esa corrida")
}

// deliverRetry añade al encargo los cambios de este issue que se revirtieron.
func (a *API) deliverRetry(ctx context.Context, c caller, p store.Project, got *issues.Taken, out *queueTakenJSON) {
	if len(got.Reverted) == 0 || !a.member(ctx, c, p) {
		return
	}
	if !a.can(ctx, c, authz.ProjectRead, p) {
		out.Brief += fmt.Sprintf("\nHubo %d cambios para este issue que se revirtieron. Tu token no lee el proyecto (project.read): no van aquí.\n", got.RevertedTotal)
		return
	}
	a.retryEvidence(ctx, p, got.Reverted)
	out.Brief += issues.RevertedText(got.Reverted, got.RevertedTotal)
	out.Reverted = revertedTriesJSON(got.Reverted)
}
