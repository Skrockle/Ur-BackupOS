package auditnet

import "net/http"

// WrapHandlerForTest observes the request after TLS verification, without
// changing the client, TLS listener or production handler.
func (s *Server) WrapHandlerForTest(wrap func(http.Handler) http.Handler) {
	s.http.Handler = wrap(s.http.Handler)
}
