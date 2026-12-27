package httpapi

import (
	"context"
	"net/http"
	"time"
)

// CloseEventStreams stops current and incoming SSE requests without canceling ordinary HTTP work.
func (s *Server) CloseEventStreams() {
	s.stopStreams()
}

// streamRequest also cancels replay queries and upstream log reads. A short write
// deadline lets healthy streams finish, but unblocks writes to stalled clients.
func (s *Server) streamRequest(w http.ResponseWriter, r *http.Request) (*http.Request, func()) {
	ctx, cancel := context.WithCancel(r.Context())
	done := make(chan struct{})
	stop := context.AfterFunc(s.streams, func() {
		defer close(done)
		cancel()
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
	})
	return r.WithContext(ctx), func() {
		cancel()
		// The middleware may recycle the writer as soon as the handler returns.
		if !stop() {
			<-done
		}
	}
}
