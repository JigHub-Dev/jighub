package web

import (
	"context"
	"strconv"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Lecturas de jigd que no cambian se guardan en la memoria del proceso (cache.go) y se ahorra el viaje a jigd, que aun con
// ETag cuesta una llamada firmada (token + DPoP) y un viaje de ida y vuelta por cada vista del mismo archivo.

// memoFileMax es el tamaño máximo de contenido de archivo que se guarda en memoria: con 512 entradas como tope, 128 KB
// acota esta parte a ~64 MB en el peor caso; los archivos más grandes se piden a jigd cada vez (ya llevan ETag).
const memoFileMax = 128 << 10

// catMemo es jd.Cat de un @N fijo. Lo que dice un @N de un archivo es inmutable; con tx 0 (la punta) no se guarda.
func (s *Server) catMemo(ctx context.Context, p store.Project, tx uint64, rel string) (jigd.CatInfo, error) {
	project := p.JigdProject
	if tx == 0 {
		return s.jd.Cat(ctx, project, tx, rel)
	}
	return memo(s.cache, "cat:"+s.ambito(ctx, p)+":"+strconv.FormatUint(tx, 10)+":"+rel, forever, func() (jigd.CatInfo, error) {
		return s.jd.Cat(ctx, project, tx, rel)
	})
}

type readEntry struct {
	Data []byte `json:"-"`
	info jigd.CatInfo
}

// readMemo es jd.ReadFile de un archivo cuyo contenido ya se conoce por su hash (CatInfo.Hash): el mismo hash son los mismos
// bytes en cualquier @N. Solo guarda los archivos de hasta memoFileMax; sin hash o más grandes, lee directo.
// Quien llama no debe modificar el slice devuelto.
func (s *Server) readMemo(ctx context.Context, p store.Project, tx uint64, rel string, max int64, hash string, size int64) ([]byte, jigd.CatInfo, error) {
	project := p.JigdProject
	if hash == "" || size > memoFileMax || tx == 0 {
		return s.jd.ReadFile(ctx, project, tx, rel, max)
	}
	e, err := memo(s.cache, "read:"+s.llave(ctx, p)+":"+hash+":"+strconv.FormatInt(max, 10), forever, func() (readEntry, error) {
		b, info, err := s.jd.ReadFile(ctx, project, tx, rel, max)
		return readEntry{Data: b, info: info}, err
	})
	return e.Data, e.info, err
}

// searchMemo es jd.Search atado a la punta: la misma consulta sobre el mismo @N da lo mismo. Vence a los pocos minutos
// por si jig termina de indexar o instala el modelo semántico.
func (s *Server) searchMemo(ctx context.Context, p store.Project, tip uint64, query string, n int) (jigd.SearchResult, error) {
	project := p.JigdProject
	key := "search:" + s.llave(ctx, p) + ":" + strconv.FormatUint(tip, 10) + ":" + strconv.Itoa(n) + ":" + query
	return memo(s.cache, key, 3*time.Minute, func() (jigd.SearchResult, error) {
		return s.jd.Search(ctx, project, query, "", n)
	})
}

// semanticReady dice si jig puede buscar por significado en este proyecto: con la consulta vacía no busca, solo dice con qué
// motor respondería. Sin modelo (o sin respuesta) «Por significado» no se ofrece ni es destino de nada.
func (s *Server) semanticReady(ctx context.Context, p store.Project) bool {
	project := p.JigdProject
	ok, err := memo(s.cache, "semantic:"+s.llave(ctx, p), 3*time.Minute, func() (bool, error) {
		r, err := s.jd.Search(ctx, project, "", "changes", 1)
		return r.Engine.Semantic, err
	})
	return err == nil && ok
}
