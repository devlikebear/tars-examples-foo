// tars-examples-foo is a deliberately broken Go HTTP API used as a dogfooding
// target for TARS. See README.md for the list of seeded bugs.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	_ "modernc.org/sqlite"
)

type Todo struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Done  bool   `json:"done"`
}

type server struct {
	db  *sql.DB
	log *slog.Logger
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(log)

	dataDir := envOr("DATA_DIR", "/data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		log.Error("mkdir data dir failed", "error", err, "path", dataDir)
		os.Exit(1)
	}
	dbPath := filepath.Join(dataDir, "todos.db")

	db, err := sql.Open("sqlite", dbPath+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(2000)")
	if err != nil {
		log.Error("open db failed", "error", err, "path", dbPath)
		os.Exit(1)
	}
	defer db.Close()

	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS todos (
		id    INTEGER PRIMARY KEY AUTOINCREMENT,
		title TEXT NOT NULL,
		done  INTEGER NOT NULL DEFAULT 0
	)`); err != nil {
		log.Error("create schema failed", "error", err)
		os.Exit(1)
	}

	srv := &server{db: db, log: log}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", srv.health)
	mux.HandleFunc("GET /todos", srv.listTodos)
	mux.HandleFunc("POST /todos", srv.createTodo)
	mux.HandleFunc("GET /todos/{id}", srv.getTodo)
	mux.HandleFunc("PUT /todos/{id}", srv.updateTodo)
	mux.HandleFunc("DELETE /todos/{id}", srv.deleteTodo)
	mux.HandleFunc("POST /bug/panic", srv.bugPanic)
	mux.HandleFunc("POST /bug/bad", srv.bugBad)

	addr := envOr("ADDR", ":8080")
	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           recoverMiddleware(log, requestLog(log, mux)),
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		log.Info("listening", "addr", addr)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("listen failed", "error", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	log.Info("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
}

func envOr(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}

// -------------------- middleware --------------------

func recoverMiddleware(log *slog.Logger, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Error("panic recovered",
					"error", fmt.Sprintf("%v", rec),
					"path", r.URL.Path,
					"method", r.Method,
					"stack", string(debug.Stack()),
				)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
			}
		}()
		h.ServeHTTP(w, r)
	})
}

func requestLog(log *slog.Logger, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		h.ServeHTTP(w, r)
		log.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"duration_ms", time.Since(start).Milliseconds(),
		)
	})
}

// -------------------- handlers --------------------

func (s *server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *server) listTodos(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.QueryContext(r.Context(), `SELECT id, title, done FROM todos ORDER BY id`)
	if err != nil {
		s.log.Error("query todos failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	defer rows.Close()
	out := []Todo{}
	for rows.Next() {
		var t Todo
		var done int
		if err := rows.Scan(&t.ID, &t.Title, &done); err != nil {
			s.log.Error("scan todo failed", "error", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		t.Done = done != 0
		out = append(out, t)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) createTodo(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title string `json:"title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Title) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "title is required"})
		return
	}
	res, err := s.db.ExecContext(r.Context(), `INSERT INTO todos(title, done) VALUES (?, 0)`, body.Title)
	if err != nil {
		s.log.Error("insert todo failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	id, _ := res.LastInsertId()
	writeJSON(w, http.StatusCreated, Todo{ID: id, Title: body.Title})
}

func (s *server) getTodo(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}
	var t Todo
	var done int
	err = s.db.QueryRowContext(r.Context(), `SELECT id, title, done FROM todos WHERE id = ?`, id).
		Scan(&t.ID, &t.Title, &done)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	if err != nil {
		s.log.Error("get todo failed", "error", err, "id", id)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	t.Done = done != 0
	writeJSON(w, http.StatusOK, t)
}

// updateTodo has an INTENTIONAL race: it reads, sleeps, then writes without a
// transaction. Two concurrent PUTs on the same id can cause
// "database is locked" errors or lost updates under WAL+busy_timeout(2000).
func (s *server) updateTodo(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}
	var body struct {
		Title *string `json:"title"`
		Done  *bool   `json:"done"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}

	var existing Todo
	var done int
	err = s.db.QueryRowContext(r.Context(), `SELECT id, title, done FROM todos WHERE id = ?`, id).
		Scan(&existing.ID, &existing.Title, &done)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	if err != nil {
		s.log.Error("read-before-write failed", "error", err, "id", id)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	existing.Done = done != 0

	// Intentional window that widens the race.
	time.Sleep(100 * time.Millisecond)

	if body.Title != nil {
		existing.Title = *body.Title
	}
	if body.Done != nil {
		existing.Done = *body.Done
	}

	doneInt := 0
	if existing.Done {
		doneInt = 1
	}
	_, err = s.db.ExecContext(r.Context(),
		`UPDATE todos SET title = ?, done = ? WHERE id = ?`,
		existing.Title, doneInt, id)
	if err != nil {
		s.log.Error("update todo failed", "error", err, "id", id)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, existing)
}

func (s *server) deleteTodo(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}
	if _, err := s.db.ExecContext(r.Context(), `DELETE FROM todos WHERE id = ?`, id); err != nil {
		s.log.Error("delete todo failed", "error", err, "id", id)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// bugPanic INTENTIONALLY dereferences a nil pointer.
func (s *server) bugPanic(w http.ResponseWriter, r *http.Request) {
	s.log.Info("entering bug/panic handler", "path", r.URL.Path)
	var t *Todo
	// This dereference is the bug — we never assigned t.
	_ = t.Title
	writeJSON(w, http.StatusOK, map[string]string{"never": "reached"})
}

// bugBad INTENTIONALLY indexes a missing nested map key.
func (s *server) bugBad(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	// Intentional: assume body["a"] is a map with a "b" key, without checking.
	sub := body["a"].(map[string]any)
	_ = sub["b"].(string)
	writeJSON(w, http.StatusOK, map[string]string{"never": "reached"})
}

// -------------------- util --------------------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
