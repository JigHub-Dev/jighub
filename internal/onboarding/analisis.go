package onboarding

// Mirar y medir un clon (Inspect y EstimateStored) es leer lo que git dice de un repositorio ajeno. Con git aislado, eso corre en
// la misma unidad de systemd que git, con su tope de memoria, procesos, procesador y tiempo; y se mide uno cada vez.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"jighub/internal/gitsandbox"
)

// Analysis es lo que se sabe de un clon antes de dárselo a jig.
type Analysis struct {
	Info  RepoInfo // vacío si no se pidió mirar
	Bytes int64    // lo que jig guardará (EstimateStored)
}

// analyzing deja medir de uno en uno.
var analyzing = make(chan struct{}, 1)

const analysisTimeout = 30 * time.Minute

// Analyze mide la revisión rev del clon (una rama, o «desde..hasta» en un espejo) y, con inspect, mira además sus autores,
// lenguaje y ramas. Un *Failure permanente no se reintenta: otra vez daría lo mismo.
func Analyze(ctx context.Context, dir, rev string, inspect, history bool) (Analysis, error) {
	select {
	case analyzing <- struct{}{}:
		defer func() { <-analyzing }()
	case <-ctx.Done():
		return Analysis{}, ctx.Err()
	}
	actx, cancel := context.WithTimeout(ctx, analysisTimeout)
	defer cancel()
	measure := analyzeHere
	if gitsandbox.Isolated() {
		measure = analyzeApart
	}
	a, err := measure(actx, dir, rev, inspect, history)
	switch {
	case err == nil:
		return a, nil
	case ctx.Err() != nil:
		return a, ctx.Err()
	case actx.Err() != nil:
		return a, &Failure{Code: CodeGit, Permanent: true, Msg: "Medir el repositorio pasó de " + analysisTimeout.String() + " y se detuvo."}
	}
	var f *Failure
	if errors.As(err, &f) {
		if limit := limitFailure(f.Msg); limit != nil && !f.Permanent {
			return a, limit
		}
		return a, f
	}
	if limit := limitFailure(err.Error()); limit != nil {
		return a, limit
	}
	return a, err
}

func analyzeHere(ctx context.Context, dir, rev string, inspect, history bool) (a Analysis, err error) {
	if inspect {
		if a.Info, err = Inspect(ctx, dir, rev); err != nil {
			return a, err
		}
		rev = a.Info.Branch
	}
	if a.Bytes, err = EstimateStored(ctx, dir, rev, history); err != nil { // primero los topes: cortan un árbol hecho para agotar
		return a, err
	}
	return a, checkNames(ctx, dir, rev, history)
}

// analysisReply es lo que contesta `jighub git-analizar`.
type analysisReply struct {
	Analysis
	Failure *Failure
	Error   string
}

func analyzeApart(ctx context.Context, dir, rev string, inspect, history bool) (Analysis, error) {
	flag := map[bool]string{true: "1", false: "0"}
	cmd := gitsandbox.Analyze(ctx, dir, rev, flag[inspect], flag[history])
	stderr := gitsandbox.NewTail(stderrTail)
	cmd.Stderr = stderr
	out, err := cmd.Output()
	if err != nil {
		return Analysis{}, fmt.Errorf("medir el repositorio: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	var r analysisReply
	if err := json.Unmarshal(out, &r); err != nil {
		return Analysis{}, fmt.Errorf("medir el repositorio: respuesta ilegible: %w", err)
	}
	switch {
	case r.Failure != nil:
		return r.Analysis, r.Failure
	case r.Error != "":
		return r.Analysis, errors.New(r.Error)
	}
	return r.Analysis, nil
}

// RunAnalysis es `jighub git-analizar <repo> <rev> <mirar 0|1> <historia 0|1>`: lo lanza el servicio aislado.
func RunAnalysis(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 4 {
		return errors.New("git-analizar: faltan argumentos")
	}
	gitsandbox.TrustRepo(args[0])
	a, err := analyzeHere(ctx, args[0], args[1], args[2] == "1", args[3] == "1")
	r := analysisReply{Analysis: a}
	if err != nil {
		var f *Failure
		if errors.As(err, &f) {
			r.Failure = f
		} else {
			r.Error = err.Error()
		}
	}
	return json.NewEncoder(out).Encode(r)
}
