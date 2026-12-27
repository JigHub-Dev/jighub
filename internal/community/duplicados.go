package community

// Posibles duplicados: antes de abrir un issue o una discusión, los que ya hay con un título parecido. Se comparan las palabras
// que pesan de los dos títulos (sin tildes, sin palabras vacías y por su raíz); las raras en el proyecto pesan más. No se
// guarda nada, y lo que la moderación ocultó no se ofrece.

import (
	"context"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"

	"jighub/internal/issues"
	"jighub/internal/store"
)

const (
	// MaxDuplicateCandidates es cuántos se ofrecen.
	MaxDuplicateCandidates = 5
	// dupScan son los títulos más nuevos que se miran.
	dupScan = 2000
	// dupThreshold es la parte del peso del título escrito que tiene que compartir un candidato.
	dupThreshold = 0.45
)

// DuplicateCandidate es un issue o una discusión con un título parecido.
type DuplicateCandidate struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Open   bool   `json:"open"`
}

var dupAccents = strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n", "à", "a", "è", "e", "ì", "i", "ò", "o", "ù", "u", "ç", "c")

var dupStop = func() map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields("el la los las un una unos unas de del al en y o que con por para sin sobre se no si es son al como cuando donde pero mas muy hay ya su sus lo le " + // idioma: no
		"the an and or of to in on for with without is are be it not no when how why does do can could should from this that at as by") { // idioma: no
		out[w] = true
	}
	return out
}()

// dupWords son las palabras que pesan de un título, sin repetir: en minúsculas, sin tildes y recortadas a su raíz.
func dupWords(title string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(dupAccents.Replace(strings.ToLower(title)), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		r := []rune(w)
		if dupStop[w] || len(r) < 3 && !unicode.IsDigit(r[0]) {
			continue
		}
		if len(r) > 6 { // plurales y conjugaciones
			w = string(r[:6])
		} else if len(r) > 3 && r[len(r)-1] == 's' {
			w = string(r[:len(r)-1])
		}
		if !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

// RankDuplicates ordena los candidatos por lo parecido de su título a title; los que no llegan al umbral no salen. A igualdad,
// primero los abiertos y luego los más nuevos.
func RankDuplicates(title string, all []DuplicateCandidate) []DuplicateCandidate {
	want := dupWords(title)
	if len(want) == 0 {
		return []DuplicateCandidate{}
	}
	words := make([][]string, len(all))
	seen := map[string]int{}
	for i, c := range all {
		words[i] = dupWords(c.Title)
		for _, w := range words[i] {
			seen[w]++
		}
	}
	weight := func(w string) float64 { return math.Log(2 + float64(len(all))/float64(1+seen[w])) }
	total := 0.0
	for _, w := range want {
		total += weight(w)
	}
	type scored struct {
		c     DuplicateCandidate
		score float64
	}
	var hits []scored
	for i, c := range all {
		shared, sum := 0, 0.0
		for _, w := range want {
			if slices.Contains(words[i], w) {
				shared++
				sum += weight(w)
			}
		}
		// Con tres palabras o más, una sola en común no basta.
		if shared == 0 || len(want) >= 3 && shared < 2 || sum/total < dupThreshold {
			continue
		}
		hits = append(hits, scored{c, sum / total})
	}
	slices.SortFunc(hits, func(a, b scored) int {
		switch {
		case a.score != b.score:
			if a.score > b.score {
				return -1
			}
			return 1
		case a.c.Open != b.c.Open:
			if a.c.Open {
				return -1
			}
			return 1
		}
		return b.c.Number - a.c.Number
	})
	out := make([]DuplicateCandidate, 0, MaxDuplicateCandidates)
	for _, h := range hits[:min(len(hits), MaxDuplicateCandidates)] {
		out = append(out, h.c)
	}
	return out
}

// PossibleDuplicates busca entre los issues de p (o sus discusiones) los de título parecido a title. Quien llama ya comprobó que
// quien pide puede leer p y que la sección está encendida.
func (s *Service) PossibleDuplicates(ctx context.Context, p store.Project, discussions bool, title string) ([]DuplicateCandidate, error) {
	if len(dupWords(title)) == 0 {
		return []DuplicateCandidate{}, nil
	}
	query := `SELECT i.number, i.title, i.state <> 'closed' FROM issues i WHERE i.project_id = $1 AND ` + issueNotHidden + `
		ORDER BY i.number DESC LIMIT $2`
	if discussions {
		query = `SELECT number, title, state = 'abierta' FROM discussions WHERE project_id = $1 AND NOT hidden
			ORDER BY number DESC LIMIT $2`
	}
	rows, err := s.pool.Query(ctx, query, p.ID, dupScan)
	if err != nil {
		return nil, err
	}
	var all []DuplicateCandidate
	var c DuplicateCandidate
	if _, err := pgx.ForEachRow(rows, []any{&c.Number, &c.Title, &c.Open}, func() error {
		one := c
		one.Title, _ = issues.VisibleLine(one.Title)
		all = append(all, one)
		return nil
	}); err != nil {
		return nil, err
	}
	return RankDuplicates(title, all), nil
}
