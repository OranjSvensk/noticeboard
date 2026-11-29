//go:build windows

// termdemo is the browser half of the terminal spike: one page with one
// xterm.js terminal, wired to a program in a pseudo console.
//
//	GET  /            the page (CSRF value in a <meta> tag)
//	GET  /out         server-sent events: the program's output, base64
//	POST /in          keystrokes (raw bytes)
//	POST /resize      {"cols":N,"rows":N}
//
// One terminal per server, started when the page connects and closed when
// the page goes away. Loopback only, with the board's Host guard, CSP and
// CSRF check copied in.
package main

import (
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	conpty "github.com/OranjSvensk/noticeboard/spikes/terminal"
)

//go:embed web
var webFiles embed.FS

const strictCSP = "default-src 'self'; script-src 'self'; style-src 'self'; " +
	"img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

type server struct {
	csp  string
	csrf string
	port string
	args []string
	page *template.Template
	mu   sync.Mutex
	pty  *conpty.PTY // the one running terminal, if any
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8799", "loopback address to listen on")
	styles := flag.String("styles", "strict", "CSP for styles: strict (the board's), elem (inline <style> tags only) or all")
	command := flag.String("cmd", filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"), "program to run")
	flag.Parse()

	host, port, err := net.SplitHostPort(*addr)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		log.Fatalf("refusing %q: loopback addresses only", *addr)
	}

	csp := strictCSP
	switch *styles {
	case "strict":
	case "elem":
		// Inline <style> tags allowed; inline style="" attributes still not.
		csp = strings.Replace(csp, "style-src 'self'", "style-src 'self'; style-src-elem 'self' 'unsafe-inline'; style-src-attr 'none'", 1)
	case "all":
		csp = strings.Replace(csp, "style-src 'self'", "style-src 'self' 'unsafe-inline'", 1)
	default:
		log.Fatalf("-styles must be strict, elem or all")
	}
	b := make([]byte, 32)
	rand.Read(b)

	s := &server{
		csp:  csp,
		csrf: hex.EncodeToString(b),
		port: port,
		args: append([]string{*command}, flag.Args()...),
		page: template.Must(template.ParseFS(webFiles, "web/index.html")),
	}

	static, _ := fs.Sub(webFiles, "web")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.index)
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /out", s.out)
	mux.HandleFunc("POST /in", s.guard(s.in))
	mux.HandleFunc("POST /resize", s.guard(s.resize))

	log.Printf("termdemo on http://%s/ running %q, CSP: %s", *addr, s.args, csp)
	log.Fatal(http.ListenAndServe(*addr, s.headers(mux)))
}

// headers adds the board's security headers and its loopback Host guard.
func (s *server) headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Host {
		case "127.0.0.1:" + s.port, "localhost:" + s.port, "[::1]:" + s.port:
		default:
			http.Error(w, "bad host", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", s.csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// guard is the board's CSRF check: same-origin by the browser's word, and
// the page's secret in X-CSRF-Token.
func (s *server) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
			http.Error(w, "cross-site request refused", http.StatusForbidden)
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(s.csrf)) != 1 {
			http.Error(w, "missing or wrong CSRF token", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

func (s *server) index(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	s.page.Execute(w, map[string]string{"CSRF": s.csrf, "CSP": s.csp})
}

// out starts the program and streams its output until the page leaves.
// Closing the page closes the console, which ends the program.
func (s *server) out(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	// This GET starts a program, so it needs the CSRF check too. A page on
	// another site can send a GET to 127.0.0.1 (its Host is loopback, so the
	// Host guard lets it in). EventSource can't send headers, so the secret
	// travels in the query instead.
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		http.Error(w, "cross-site request refused", http.StatusForbidden)
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("csrf")), []byte(s.csrf)) != 1 {
		http.Error(w, "missing or wrong CSRF token", http.StatusForbidden)
		return
	}
	cols, rows := sizeParam(r, "cols", 80), sizeParam(r, "rows", 25)

	s.mu.Lock()
	if s.pty != nil {
		s.mu.Unlock()
		http.Error(w, "a terminal is already open", http.StatusConflict)
		return
	}
	p, err := conpty.Start(s.args, cols, rows)
	if err != nil {
		s.mu.Unlock()
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.pty = p
	s.mu.Unlock()
	log.Printf("started pid %d at %dx%d", p.Pid(), cols, rows)

	defer func() {
		p.Close()
		code, _ := p.Wait()
		log.Printf("pid %d ended, exit %d", p.Pid(), code)
		s.mu.Lock()
		s.pty = nil
		s.mu.Unlock()
	}()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	// Reader: drains the console until EOF (which comes after Close).
	chunks := make(chan []byte, 64)
	go func() {
		defer close(chunks)
		buf := make([]byte, 8192)
		for {
			n, err := p.Read(buf)
			if n > 0 {
				chunks <- append([]byte(nil), buf[:n]...)
			}
			if err != nil {
				return
			}
		}
	}()

	for {
		select {
		case b, ok := <-chunks:
			if !ok {
				return
			}
			// Base64 because a read can split a multi-byte character, and
			// SSE carries only text. xterm.js joins the halves back up.
			fmt.Fprintf(w, "data: %s\n\n", base64.StdEncoding.EncodeToString(b))
			flusher.Flush()
		case <-p.Exited():
			code, _ := p.Wait()
			// Let the last output through, then tell the page.
			p.Close()
			for b := range chunks {
				fmt.Fprintf(w, "data: %s\n\n", base64.StdEncoding.EncodeToString(b))
			}
			fmt.Fprintf(w, "event: exit\ndata: %d\n\n", code)
			flusher.Flush()
			return
		case <-r.Context().Done():
			log.Printf("page went away; closing pid %d", p.Pid())
			return
		}
	}
}

func (s *server) current() *conpty.PTY {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pty
}

func (s *server) in(w http.ResponseWriter, r *http.Request) {
	p := s.current()
	if p == nil {
		http.Error(w, "no terminal", http.StatusConflict)
		return
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if _, err := p.Write(b); err != nil {
		http.Error(w, err.Error(), http.StatusGone)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) resize(w http.ResponseWriter, r *http.Request) {
	p := s.current()
	if p == nil {
		http.Error(w, "no terminal", http.StatusConflict)
		return
	}
	var sz struct{ Cols, Rows int }
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&sz); err != nil ||
		sz.Cols < 2 || sz.Cols > 1000 || sz.Rows < 2 || sz.Rows > 1000 {
		http.Error(w, "bad size", http.StatusBadRequest)
		return
	}
	if err := p.Resize(int16(sz.Cols), int16(sz.Rows)); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	log.Printf("resized to %dx%d", sz.Cols, sz.Rows)
	w.WriteHeader(http.StatusNoContent)
}

func sizeParam(r *http.Request, name string, def int16) int16 {
	n, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil || n < 2 || n > 1000 {
		return def
	}
	return int16(n)
}
