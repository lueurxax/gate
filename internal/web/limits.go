package web

import (
	"io"
	"net/http"
	"time"
)

// limited lets only so many requests be open at the same time. That keeps the
// memory within bounds: each of them takes some, and strangers can open as many
// as they like. The probes always get through. Otherwise Kubernetes would
// restart a server that is only busy.
func (s *server) limited(most int, next http.Handler) http.Handler {
	open := make(chan struct{}, most)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			next.ServeHTTP(w, r)
			return
		}
		select {
		case open <- struct{}{}:
			defer func() { <-open }()
			next.ServeHTTP(w, r)
		default:
			s.fail(w, r, errBusy)
		}
	})
}

// impatient closes the connection when the answer goes out before the whole
// body has come in. By itself net/http would wait for the rest, up to 256 KB of
// it and for as long as ReadTimeout allows, and nothing would limit the number
// of requests that hang there.
func impatient(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body == http.NoBody {
			next.ServeHTTP(w, r)
			return
		}
		e := &exchange{ResponseWriter: w, body: r.Body}
		r.Body = e
		defer e.drop() // for handlers that write nothing
		next.ServeHTTP(e, r)
	})
}

// exchange is a request with a body, together with its answer.
type exchange struct {
	http.ResponseWriter
	body io.ReadCloser
	over bool // the body has ended or is dropped
}

func (e *exchange) Read(p []byte) (int, error) {
	n, err := e.body.Read(p)
	if err != nil {
		e.over = true
	}
	return n, err
}

func (e *exchange) Close() error {
	e.drop()
	return e.body.Close()
}

func (e *exchange) WriteHeader(status int) {
	e.drop()
	e.ResponseWriter.WriteHeader(status)
}

func (e *exchange) Write(p []byte) (int, error) {
	e.drop()
	return e.ResponseWriter.Write(p)
}

// Unwrap lets http.ResponseController reach the real writer.
func (e *exchange) Unwrap() http.ResponseWriter { return e.ResponseWriter }

// drop makes net/http give up the rest of the body. It still takes the few
// kilobytes that it has read already, and closes the connection if there is
// more, instead of waiting for it. After the end of a body drop would do harm:
// then net/http listens in case the client goes away, takes the deadline for a
// client that has gone, and cancels this request and all that follow on the
// connection. This is why drop comes before the answer: while it is being
// written, net/http may read the rest and start to listen.
func (e *exchange) drop() {
	if !e.over {
		e.over = true
		_ = http.NewResponseController(e.ResponseWriter).SetReadDeadline(time.Now())
	}
}
