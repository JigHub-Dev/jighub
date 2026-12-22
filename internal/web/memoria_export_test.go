package web

import "jighub/internal/proposals"

func (s *Server) Proposals() *proposals.Service { return s.props }
