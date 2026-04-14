package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/phidt/test-webhook-server/scripts"
)

type Webhook struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Path      string            `json:"path"`
	Script    string            `json:"script"`
	CreatedAt time.Time         `json:"created_at"`
	Requests  []*WebhookRequest `json:"requests"`
}

type WebhookRequest struct {
	ID        string            `json:"id"`
	Timestamp time.Time         `json:"timestamp"`
	Method    string            `json:"method"`
	Headers   map[string]string `json:"headers"`
	Body      string            `json:"body"`
	Query     map[string]string `json:"query"`
}

func (h *Webhook) Copy() *Webhook {
	if h == nil {
		return nil
	}
	cp := *h
	cp.Requests = make([]*WebhookRequest, len(h.Requests))
	for i, r := range h.Requests {
		cp.Requests[i] = r.Copy()
	}
	return &cp
}

func (r *WebhookRequest) Copy() *WebhookRequest {
	if r == nil {
		return nil
	}
	cp := *r
	if r.Headers != nil {
		cp.Headers = make(map[string]string, len(r.Headers))
		for k, v := range r.Headers {
			cp.Headers[k] = v
		}
	}
	if r.Query != nil {
		cp.Query = make(map[string]string, len(r.Query))
		for k, v := range r.Query {
			cp.Query[k] = v
		}
	}
	return &cp
}

type Store struct {
	mu       sync.RWMutex
	webhooks map[string]*Webhook
}

var store = &Store{
	webhooks: make(map[string]*Webhook),
}

const maxRequestsPerWebhook = 100

func (s *Store) Create(name string) *Webhook {
	s.mu.Lock()
	defer s.mu.Unlock()

	id := uuid.New().String()
	hook := &Webhook{
		ID:        id,
		Name:      name,
		Path:      "/hook/" + id,
		Script:    defaultScript,
		CreatedAt: time.Now(),
		Requests:  []*WebhookRequest{},
	}
	s.webhooks[id] = hook
	return hook.Copy()
}

func (s *Store) List() []*Webhook {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]*Webhook, 0, len(s.webhooks))
	for _, hook := range s.webhooks {
		result = append(result, hook.Copy())
	}
	return result
}

func (s *Store) Get(id string) *Webhook {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.webhooks[id].Copy()
}

func (s *Store) Delete(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.webhooks[id]; !ok {
		return false
	}
	delete(s.webhooks, id)
	return true
}

func (s *Store) UpdateScript(id, script string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	hook, ok := s.webhooks[id]
	if !ok {
		return false
	}
	hook.Script = script
	return true
}

func (s *Store) AddRequest(id string, req *WebhookRequest) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	hook, ok := s.webhooks[id]
	if !ok {
		return false
	}

	hook.Requests = append(hook.Requests, req)
	if len(hook.Requests) > maxRequestsPerWebhook {
		hook.Requests = hook.Requests[len(hook.Requests)-maxRequestsPerWebhook:]
	}
	return true
}

func (s *Store) ClearRequests(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	hook, ok := s.webhooks[id]
	if !ok {
		return false
	}
	hook.Requests = []*WebhookRequest{}
	return true
}

var defaultScript = `var method = request.method;
var body = request.body;
return {
  status: 200,
  body: "Received " + method + " request. Body: " + body
};`

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func handleCreateWebhook(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, 400, "invalid request body")
		return
	}
	if body.Name == "" {
		body.Name = "Webhook"
	}

	hook := store.Create(body.Name)
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	resp := map[string]interface{}{
		"id":         hook.ID,
		"name":       hook.Name,
		"path":       hook.Path,
		"url":        fmt.Sprintf("%s://%s%s", scheme, r.Host, hook.Path),
		"script":     hook.Script,
		"created_at": hook.CreatedAt,
	}
	writeJSON(w, 201, resp)
}

func handleListWebhooks(w http.ResponseWriter, r *http.Request) {
	hooks := store.List()
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	host := r.Host

	type webhookResp struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Path      string `json:"path"`
		URL       string `json:"url"`
		ReqsCount int    `json:"requests_count"`
		CreatedAt string `json:"created_at"`
	}

	result := make([]webhookResp, 0, len(hooks))
	for _, h := range hooks {
		result = append(result, webhookResp{
			ID:        h.ID,
			Name:      h.Name,
			Path:      h.Path,
			URL:       fmt.Sprintf("%s://%s%s", scheme, host, h.Path),
			ReqsCount: len(h.Requests),
			CreatedAt: h.CreatedAt.Format(time.RFC3339),
		})
	}
	writeJSON(w, 200, result)
}

func handleDeleteWebhook(w http.ResponseWriter, r *http.Request, id string) {
	if !store.Delete(id) {
		writeError(w, 404, "webhook not found")
		return
	}
	writeJSON(w, 200, map[string]string{"status": "deleted"})
}

func handleGetScript(w http.ResponseWriter, r *http.Request, id string) {
	hook := store.Get(id)
	if hook == nil {
		writeError(w, 404, "webhook not found")
		return
	}
	writeJSON(w, 200, map[string]string{"script": hook.Script})
}

func handleUpdateScript(w http.ResponseWriter, r *http.Request, id string) {
	var body struct {
		Script string `json:"script"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, 400, "invalid request body")
		return
	}
	if !store.UpdateScript(id, body.Script) {
		writeError(w, 404, "webhook not found")
		return
	}
	writeJSON(w, 200, map[string]string{"status": "updated"})
}

func handleGetRequests(w http.ResponseWriter, r *http.Request, id string) {
	hook := store.Get(id)
	if hook == nil {
		writeError(w, 404, "webhook not found")
		return
	}
	writeJSON(w, 200, hook.Requests)
}

func handleClearRequests(w http.ResponseWriter, r *http.Request, id string) {
	if !store.ClearRequests(id) {
		writeError(w, 404, "webhook not found")
		return
	}
	writeJSON(w, 200, map[string]string{"status": "cleared"})
}

func handleWebhookHook(w http.ResponseWriter, r *http.Request, id string) {
	hook := store.Get(id)
	if hook == nil {
		writeError(w, 404, "webhook not found")
		return
	}

	// Limit request body to 1MB
	r.Body = http.MaxBytesReader(w, r.Body, 1024*1024)
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, 400, fmt.Sprintf("failed to read body: %v", err))
		return
	}
	bodyStr := string(bodyBytes)

	headers := make(map[string]string)
	for k, v := range r.Header {
		headers[k] = strings.Join(v, ", ")
	}

	query := make(map[string]string)
	for k, v := range r.URL.Query() {
		query[k] = strings.Join(v, ", ")
	}

	req := &scripts.Request{
		Method:  r.Method,
		Headers: headers,
		Body:    bodyStr,
		Query:   query,
	}

	resp := scripts.Execute(hook.Script, req)

	webhookReq := &WebhookRequest{
		ID:        uuid.New().String(),
		Timestamp: time.Now(),
		Method:    r.Method,
		Headers:   headers,
		Body:      bodyStr,
		Query:     query,
	}
	store.AddRequest(id, webhookReq)

	for k, v := range resp.Headers {
		w.Header().Set(k, v)
	}
	w.WriteHeader(resp.Status)
	w.Write([]byte(resp.Body))
}


func main() {
	mux := http.NewServeMux()

	fs := http.FileServer(http.Dir("static"))
	mux.Handle("/", fs)

	mux.HandleFunc("/api/webhooks", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			handleListWebhooks(w, r)
		case http.MethodPost:
			handleCreateWebhook(w, r)
		default:
			writeError(w, 405, "method not allowed")
		}
	})

	mux.HandleFunc("/api/webhooks/", func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api/webhooks/")
		parts := strings.SplitN(path, "/", 2)
		id := parts[0]

		if id == "" {
			writeError(w, 400, "webhook id required")
			return
		}

		if len(parts) == 1 {
			switch r.Method {
			case http.MethodDelete:
				handleDeleteWebhook(w, r, id)
			default:
				writeError(w, 405, "method not allowed")
			}
			return
		}

		sub := parts[1]
		switch sub {
		case "script":
			switch r.Method {
			case http.MethodGet:
				handleGetScript(w, r, id)
			case http.MethodPut:
				handleUpdateScript(w, r, id)
			default:
				writeError(w, 405, "method not allowed")
			}
		case "requests":
			switch r.Method {
			case http.MethodGet:
				handleGetRequests(w, r, id)
			case http.MethodDelete:
				handleClearRequests(w, r, id)
			default:
				writeError(w, 405, "method not allowed")
			}
		default:
			writeError(w, 404, "not found")
		}
	})

	mux.HandleFunc("/hook/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/hook/")
		if id == "" {
			writeError(w, 400, "webhook id required")
			return
		}
		handleWebhookHook(w, r, id)
	})

	port := 4555
	addr := ":" + strconv.Itoa(port)
	server := &http.Server{
		Addr:    addr,
		Handler: mux,
	}

	go func() {
		fmt.Printf("Webhook test server starting on %s\n", addr)
		fmt.Printf("Open http://localhost:%d in your browser\n", port)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fmt.Printf("Server error: %v\n", err)
			os.Exit(1)
		}
	}()

	// Graceful shutdown
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	fmt.Println("\nShutting down server...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		fmt.Printf("Server forced to shutdown: %v\n", err)
	}
	fmt.Println("Server stopped")
}
