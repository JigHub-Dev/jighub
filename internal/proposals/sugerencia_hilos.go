package proposals

// De dónde salen las sugerencias que se aplican (sugerencia.go): los hilos por línea de una propuesta o de un cambio @N. Lo usan
// la web y la API (y con ella MCP y `jh`), para que las reglas de qué se puede aplicar sean unas solas.

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// suggestionPages son las tandas de hilos por línea que se miran (de la más nueva hacia atrás).
const suggestionPages = 4

// Por qué no se aplica sobre un cambio del tronco.
const (
	SuggestionReviewHeld = "Este proyecto exige revisión: la sugerencia no entra sola al tronco. Ponla con una propuesta."                                 // idioma: no (la API; la web usa SugerenciaExigeRevision)
	SuggestionOfAnother  = "Aquí no se puede aplicar la sugerencia de otra persona: a esta instalación le falta un permiso para anotar quién la escribió." // idioma: no (la API; la web usa SugerenciaDeOtro)
)

// OpenSuggestion es un bloque ```suggestion de un hilo sin resolver.
type OpenSuggestion struct {
	Root     conv.Comment // el comentario que abre el hilo
	Block    int          // cuál de sus bloques
	Blocks   int          // cuántos tiene el comentario
	Original string       // las líneas comentadas, unidas con "\n"
	Lines    []string     // lo que se propone en su lugar
}

// OpenSuggestions son las sugerencias sin resolver de la conversación sub, de la más antigua a la más nueva. more: hay hilos más
// antiguos que no se miraron. viewer es quien mira (nil: sin sesión).
func (s *Service) OpenSuggestions(ctx context.Context, sub conv.Subject, viewer *uuid.UUID) (items []OpenSuggestion, more bool, err error) {
	var before *uuid.UUID
	for range suggestionPages {
		threads, next, _, err := s.conv.LinePage(ctx, sub, conv.Viewer{UserID: viewer}, before)
		if err != nil {
			return nil, false, err
		}
		var page []OpenSuggestion
		for _, t := range threads {
			root := t.Root
			if t.Resolved || root.Pending || root.Deleted || root.Hidden != nil || root.Anchor == nil {
				continue
			}
			original, ok := conv.SuggestedText(root.Anchor)
			if !ok {
				continue
			}
			blocks, err := md.SuggestionBlocks(ctx, []byte(root.Raw))
			if err != nil {
				return nil, false, err
			}
			for i, lines := range blocks {
				page = append(page, OpenSuggestion{Root: root, Block: i, Blocks: len(blocks), Original: original, Lines: lines})
			}
		}
		items = append(page, items...)
		if next == nil {
			return items, false, nil
		}
		before = next
	}
	return items, true, nil
}

// SuggestionFrom busca el bloque que se quiere aplicar: el comentario tiene que abrir un hilo por línea de este sujeto, visible,
// enviado y sin resolver, y su revisión (rev) ser la que se vio.
func (s *Service) SuggestionFrom(ctx context.Context, sub conv.Subject, viewer, id uuid.UUID, block, rev int) (Suggestion, error) {
	gone := diTexto(textos.RevisionTroncoSugerenciaNoDisponible)
	t, err := s.conv.LoadThread(ctx, sub, conv.Viewer{UserID: &viewer}, id)
	if err != nil {
		return Suggestion{}, err
	}
	if t == nil || t.Root.Anchor == nil {
		return Suggestion{}, gone
	}
	root := t.Root
	// Lo que se aplica es el texto que se vio: si el comentario se editó después, no.
	if rev != root.Rev {
		return Suggestion{}, diTexto(textos.RevisionTroncoSugerenciaCambio)
	}
	original, ok := conv.SuggestedText(root.Anchor)
	blocks, err := md.SuggestionBlocks(ctx, []byte(root.Raw))
	if err != nil {
		return Suggestion{}, err
	}
	if !ok || t.Resolved || root.Pending || block < 0 || block >= len(blocks) {
		return Suggestion{}, gone
	}
	editors, err := s.conv.Editors(ctx, id)
	if err != nil {
		return Suggestion{}, err
	}
	return Suggestion{ID: id, Path: root.Anchor.Path, At: root.Anchor.Tx, Start: root.Anchor.Start, Line: root.Anchor.Line, Original: original,
		Lines: blocks[block], By: root.Author.Name, Editors: editors}, nil
}

// SuggestionPick es una sugerencia elegida: cuál y qué revisión del comentario se vio.
type SuggestionPick struct {
	ID    uuid.UUID
	Block int
	Rev   int
}

// PickSuggestions lee las elegidas, cada una como se vio. De un comentario se aplica un bloque cada vez.
func (s *Service) PickSuggestions(ctx context.Context, sub conv.Subject, viewer uuid.UUID, picks []SuggestionPick) ([]Suggestion, error) {
	switch {
	case len(picks) == 0:
		return nil, diTexto(textos.RevisionTroncoSugerenciaNinguna)
	case len(picks) > MaxSuggestions:
		return nil, diTexto1(textos.RevisionTroncoSugerenciasDemasiadas, MaxSuggestions)
	}
	var out []Suggestion
	block := map[uuid.UUID]int{}
	for _, pk := range picks {
		sg, err := s.SuggestionFrom(ctx, sub, viewer, pk.ID, pk.Block, pk.Rev)
		if err != nil {
			return nil, err
		}
		if was, seen := block[sg.ID]; seen {
			if was != pk.Block {
				return nil, diTexto(textos.RevisionTroncoSugerenciaUnBloque)
			}
			continue
		}
		block[sg.ID] = pk.Block
		out = append(out, sg)
	}
	return out, nil
}

// SuggestionDone deja en el hilo en qué quedó y lo da por resuelto; si quien la aplicó es un agente y el hilo es ajeno, queda
// abierto con la respuesta. La sugerencia ya se aplicó: quien llama solo anota el fallo.
func (s *Service) SuggestionDone(ctx context.Context, sub conv.Subject, actor conv.Actor, id uuid.UUID, body string) []error {
	ctx, cancel := jigd.Uncut(ctx)
	defer cancel()
	var failed []error
	if _, err := s.conv.AddComment(ctx, sub, actor, conv.CommentInput{Body: body, ThreadID: &id}); err != nil {
		failed = append(failed, err)
	}
	if err := s.conv.SetResolved(ctx, id, true, actor); err != nil && !errors.Is(err, conv.ErrNotYourThread) {
		failed = append(failed, err)
	}
	return failed
}

// AppliedNote es lo que queda escrito en cada hilo cuando se aplican n de una vez.
func AppliedNote(where string, n int) string {
	if n > 1 {
		return fmt.Sprintf("Aplicada %s, junto con otras %d.", where, n-1) // idioma: no (comentario que se guarda en el hilo)
	}
	return "Aplicada " + where + "." // idioma: no (comentario que se guarda en el hilo)
}

// ChangeSuggestionVeto dice por qué u no puede entrar esas sugerencias sobre un cambio del tronco; "" si nada de esto se lo
// impide. Lo mismo que apaga el botón de la web. Los permisos los mira quien llama.
func (s *Service) ChangeSuggestionVeto(ctx context.Context, p store.Project, u store.User, sgs []Suggestion) (string, error) {
	need, err := s.reviewRequired(ctx, p)
	if err != nil {
		return "", err
	}
	if need {
		return SuggestionReviewHeld, nil
	}
	others := slices.ContainsFunc(sgs, func(sg Suggestion) bool { return sg.By != u.Handle })
	if others && !s.DelegatesAuthor(ctx, p) {
		return SuggestionOfAnother, nil
	}
	return "", nil
}

// SuggestionPaths son las rutas que tocan, sin repetir y en orden.
func SuggestionPaths(sgs []Suggestion) []string {
	paths := make([]string, 0, len(sgs))
	for _, sg := range sgs {
		paths = append(paths, sg.Path)
	}
	slices.Sort(paths)
	return slices.Compact(paths)
}

// Suggesters son quienes escribieron esas sugerencias, sin repetir.
func Suggesters(sgs []Suggestion) []string { return suggesters(sgs) }
