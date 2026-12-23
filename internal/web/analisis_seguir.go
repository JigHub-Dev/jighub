package web

// Seguir un resultado cuando el archivo cambió en otras líneas (udiff.KeptLines): si las suyas siguen, se marca donde quedaron y
// dice de dónde viene. La cobertura no se traslada: con otro contenido las pruebas pueden recorrer otra cosa.

import (
	"bytes"
	"context"

	"jighub/internal/analysis"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/udiff"
)

// textAt es el contenido de texto de rel en tx. Solo se pide cuando hay resultados de otro contenido que seguir.
func (s *Server) textAt(ctx context.Context, p store.Project, tx uint64, rel string) (string, bool) {
	b, _, err := s.jd.ReadFile(ctx, p.JigdProject, tx, rel, proposals.MaxFileBytes)
	if err != nil || bytes.IndexByte(b, 0) >= 0 {
		return "", false
	}
	return string(b), true
}

// versionText es el archivo rel tal como lo deja la versión rev de la propuesta: su base más su diff, comprobado contra la huella
// guardada. No rearma copias borradas.
func (s *Server) versionText(ctx context.Context, p store.Project, pr proposals.Proposal, rev int, rel string) (string, bool) {
	revs, err := s.props.Revisions(ctx, pr)
	if err != nil {
		return "", false
	}
	var base uint64
	for _, r := range revs {
		if r.Rev == rev {
			base = r.BaseTx
		}
	}
	pr.Rev = rev
	c, found, err := s.props.File(ctx, p, pr, rel, false)
	if err != nil || !found || base == 0 || c.Binary || c.Purged || c.Op == "delete" || c.NewHash == "" {
		return "", false
	}
	before := ""
	if c.Op != "add" {
		from := rel
		if c.OldPath != "" {
			from = c.OldPath
		}
		var ok bool
		if before, ok = s.textAt(ctx, p, base, from); !ok {
			return "", false
		}
	}
	after, err := udiff.Apply(before, c.Diff)
	if err != nil || proposals.ContentHash([]byte(after)) != c.NewHash {
		return "", false
	}
	return after, true
}

// followFinding pone f donde quedaron sus líneas según at, diciendo de dónde viene.
func followFinding(f analysis.Finding, at []int32, from string) (analysis.Finding, bool) {
	line, end, ok := udiff.Moved(at, f.Line, f.EndLine)
	if !ok {
		return f, false
	}
	f.Line, f.EndLine, f.Message = line, end, "De "+from+": "+f.Message
	return f, true
}

// followProposal deja en los resultados de reports solo los de rel que se pueden situar según at, ya movidos.
func followProposal(reports []analysis.ProposalReport, at []int32, rel string) {
	for i := range reports {
		var kept []analysis.Result
		for _, f := range reports[i].Findings {
			line, end, ok := udiff.Moved(at, int(f.Line), int(f.EndLine))
			if f.Path == rel && ok {
				f.Line, f.EndLine = int32(line), int32(end)
				kept = append(kept, f)
			}
		}
		reports[i].Findings = kept
	}
}
