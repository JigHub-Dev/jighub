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
