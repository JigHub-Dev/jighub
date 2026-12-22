package web

// WaitAccessMail espera a que salgan los correos de alta y recuperación que se envían después de contestar.
func (s *Server) WaitAccessMail() { s.accessMail.wg.Wait() }
