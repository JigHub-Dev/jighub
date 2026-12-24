package web

import "github.com/google/uuid"

var CleanPath = cleanPath

// Ganchos para las pruebas externas de descargas (code_descargas_test.go): bajar los topes y ocupar un puesto.

func (s *Server) SetDescargaTopes(bytes int64, files, simult int) {
	s.descargas.mu.Lock()
	defer s.descargas.mu.Unlock()
	s.descargas.maxBytes, s.descargas.maxFiles, s.descargas.simult = bytes, files, simult
}

func (s *Server) OcuparDescarga(id uuid.UUID) bool { return s.descargas.entrar(id) }

func (s *Server) LiberarDescarga(id uuid.UUID) { s.descargas.salir(id) }

// SetTopeArbol baja el tope en bytes de cada lista de árbol y PesoArbol es lo que la memoria cuenta por la mayor guardada.
func (s *Server) SetTopeArbol(bytes int) { s.arboles.tope = bytes }

func (s *Server) PesoArbol() (peso int) {
	s.cache.mu.Lock()
	defer s.cache.mu.Unlock()
	for key, e := range s.cache.m {
		if _, ok := e.val.(listaArbol); ok {
			peso = max(peso, e.size-len(key))
		}
	}
	return peso
}
