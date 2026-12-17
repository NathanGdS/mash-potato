package main

// agent_api.go implements the local agent HTTP API: a small JSON API bound to
// 127.0.0.1 on a random free port that lets AI coding agents (the mash-sync
// skill) read environments/collections and sync collections into the app.
//
// Security model (all checks run before routing, in this order):
//  1. Any request carrying an Origin header (or browser Sec-Fetch-* metadata)
//     is rejected with 403. Browsers always attach these to cross-site
//     requests, so web pages cannot drive the API (CSRF).
//  2. The Host header must be exactly 127.0.0.1:<port> or localhost:<port>,
//     otherwise 403. This defeats DNS-rebinding attacks.
//  3. Authorization must be "Bearer <token>" where token is a fresh 32-byte
//     random value (64 hex chars) compared in constant time, otherwise 401.
//     The token is only published in the discovery file (agent.json, 0600)
//     in the user's config directory.
//  4. Request bodies are capped at 10 MiB.
//
// The discovery file is written atomically when the server starts and removed
// when it stops (only if it still holds this server's token, so a second app
// instance's file is never deleted).

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"mash-potato/db"
)

const (
	agentAPIVersion        = 1
	agentAppName           = "mash-potato"
	agentMaxBodyBytes      = 10 << 20 // 10 MiB
	agentDiscoveryFileName = "agent.json"
	agentStopTimeout       = 3 * time.Second
	agentMaxEnvNameLen     = 200

	settingAgentAPIEnabled = "agent_api_enabled"

	eventAgentCollectionsChanged  = "agent:collections-changed"
	eventAgentEnvironmentsChanged = "agent:environments-changed"
)

// AgentAPIStatus describes the local agent API state for the Settings UI.
type AgentAPIStatus struct {
	Enabled bool   `json:"enabled"`
	Running bool   `json:"running"`
	Port    int    `json:"port"`
	Error   string `json:"error"`
}

// agentDiscovery is the content of agent.json.
type agentDiscovery struct {
	APIVersion int    `json:"apiVersion"`
	BaseURL    string `json:"baseUrl"`
	Port       int    `json:"port"`
	Token      string `json:"token"`
	PID        int    `json:"pid"`
}

// -----------------------------------------------------------------
// Server lifecycle
// -----------------------------------------------------------------

// agentServer is one running instance of the local agent API.
type agentServer struct {
	port          int
	addr          net.Addr
	token         string
	discoveryPath string
	srv           *http.Server
	done          chan struct{} // closed when Serve returns
}

// newAgentToken returns 32 cryptographically random bytes, hex-encoded.
func newAgentToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// startAgentServer listens on 127.0.0.1:<random>, writes the discovery file
// into dir and serves the API in the background.
func startAgentServer(app *App, dir string) (*agentServer, error) {
	token, err := newAgentToken()
	if err != nil {
		return nil, err
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen on 127.0.0.1: %w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port

	s := &agentServer{
		port:          port,
		addr:          ln.Addr(),
		token:         token,
		discoveryPath: filepath.Join(dir, agentDiscoveryFileName),
		done:          make(chan struct{}),
	}
	s.srv = &http.Server{
		Handler:           newAgentHandler(app, token, port),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}

	disc := agentDiscovery{
		APIVersion: agentAPIVersion,
		BaseURL:    fmt.Sprintf("http://127.0.0.1:%d", port),
		Port:       port,
		Token:      token,
		PID:        os.Getpid(),
	}
	if err := writeAgentDiscovery(dir, disc); err != nil {
		_ = ln.Close()
		return nil, err
	}

	go func() {
		defer close(s.done)
		if err := s.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("agent API: serve: %v", err)
		}
	}()
	return s, nil
}

// stop removes the discovery file (if still ours) and shuts the server down,
// waiting for in-flight requests until ctx expires, then forcing close.
func (s *agentServer) stop(ctx context.Context) error {
	fileErr := removeAgentDiscoveryIfOwned(s.discoveryPath, s.token)

	if err := s.srv.Shutdown(ctx); err != nil {
		_ = s.srv.Close()
	}
	<-s.done
	return fileErr
}

// writeAgentDiscovery writes agent.json atomically (temp file + rename) with
// 0600 permissions.
func writeAgentDiscovery(dir string, d agentDiscovery) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create discovery dir: %w", err)
	}
	data, err := json.Marshal(d)
	if err != nil {
		return fmt.Errorf("encode discovery file: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".agent-*.json.tmp") // created with 0600
	if err != nil {
		return fmt.Errorf("create discovery temp file: %w", err)
	}
	tmpName := tmp.Name()
	fail := func(e error) error {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return e
	}
	if err := tmp.Chmod(0o600); err != nil && !isChmodUnsupported(err) {
		return fail(fmt.Errorf("chmod discovery temp file: %w", err))
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(fmt.Errorf("write discovery temp file: %w", err))
	}
	if err := tmp.Sync(); err != nil {
		return fail(fmt.Errorf("sync discovery temp file: %w", err))
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("close discovery temp file: %w", err)
	}
	if err := os.Rename(tmpName, filepath.Join(dir, agentDiscoveryFileName)); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("install discovery file: %w", err)
	}
	return nil
}

// isChmodUnsupported reports whether a Chmod error only means the platform
// cannot express Unix permissions (Windows); the file is still per-user there.
func isChmodUnsupported(err error) bool {
	return errors.Is(err, errors.ErrUnsupported)
}

// removeAgentDiscoveryIfOwned deletes agent.json only when it still carries
// token, so stopping this server never deletes another instance's file.
func removeAgentDiscoveryIfOwned(path, token string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read discovery file: %w", err)
	}
	var d agentDiscovery
	if json.Unmarshal(data, &d) != nil || d.Token != token {
		return nil // not ours
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove discovery file: %w", err)
	}
	return nil
}

// -----------------------------------------------------------------
// App integration (settings, status, bound methods)
// -----------------------------------------------------------------

// agentDiscoveryDir returns the directory that holds agent.json:
// a.agentDir when set (main / tests), else <UserConfigDir>/mash-potato.
func (a *App) agentDiscoveryDir() (string, error) {
	if a.agentDir != "" {
		return a.agentDir, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config dir: %w", err)
	}
	return filepath.Join(base, "mash-potato"), nil
}

// agentAPIEnabledSetting reads agent_api_enabled: only "false" disables.
func agentAPIEnabledSetting() (bool, error) {
	v, err := db.GetSetting(settingAgentAPIEnabled)
	if err != nil {
		return true, err
	}
	return v != "false", nil
}

// startAgentAPILocked starts the server if it is not running. Caller holds agentMu.
func (a *App) startAgentAPILocked() error {
	if a.agent != nil {
		return nil
	}
	dir, err := a.agentDiscoveryDir()
	if err == nil {
		var s *agentServer
		s, err = startAgentServer(a, dir)
		if err == nil {
			a.agent = s
			a.agentErr = ""
			log.Printf("agent API: listening on 127.0.0.1:%d", s.port)
			return nil
		}
	}
	a.agentErr = err.Error()
	return fmt.Errorf("start agent API: %w", err)
}

// stopAgentAPILocked stops the server if running. Caller holds agentMu.
func (a *App) stopAgentAPILocked(ctx context.Context) error {
	if a.agent == nil {
		return nil
	}
	s := a.agent
	a.agent = nil
	if err := s.stop(ctx); err != nil {
		a.agentErr = err.Error()
		return fmt.Errorf("stop agent API: %w", err)
	}
	a.agentErr = ""
	return nil
}

// startAgentAPIIfEnabled is called from startup: it starts the server unless
// the user disabled it. Failures are logged, never fatal.
func (a *App) startAgentAPIIfEnabled() {
	enabled, err := agentAPIEnabledSetting()
	if err != nil {
		log.Printf("agent API: read setting: %v (assuming enabled)", err)
	}
	if !enabled {
		return
	}
	a.agentMu.Lock()
	defer a.agentMu.Unlock()
	if err := a.startAgentAPILocked(); err != nil {
		log.Printf("agent API: %v", err)
	}
}

// GetAgentAPIStatus reports whether the local agent API is enabled/running.
func (a *App) GetAgentAPIStatus() AgentAPIStatus {
	enabled, settingErr := agentAPIEnabledSetting()

	a.agentMu.Lock()
	defer a.agentMu.Unlock()
	st := AgentAPIStatus{Enabled: enabled, Error: a.agentErr}
	if a.agent != nil {
		st.Running = true
		st.Port = a.agent.port
	}
	if settingErr != nil && st.Error == "" {
		st.Error = settingErr.Error()
	}
	return st
}

// SetAgentAPIEnabled persists the agent_api_enabled setting and starts or
// stops the local agent API immediately.
func (a *App) SetAgentAPIEnabled(enabled bool) error {
	a.agentMu.Lock()
	defer a.agentMu.Unlock()

	value := "true"
	if !enabled {
		value = "false"
	}
	if err := db.SetSetting(settingAgentAPIEnabled, value); err != nil {
		return fmt.Errorf("SetAgentAPIEnabled: %w", err)
	}
	if enabled {
		return a.startAgentAPILocked()
	}
	ctx, cancel := context.WithTimeout(context.Background(), agentStopTimeout)
	defer cancel()
	return a.stopAgentAPILocked(ctx)
}

// shutdown is called by Wails when the app is closing.
func (a *App) shutdown(ctx context.Context) {
	a.stopUpdater()
	stopCtx, cancel := context.WithTimeout(ctx, agentStopTimeout)
	defer cancel()
	a.agentMu.Lock()
	defer a.agentMu.Unlock()
	if err := a.stopAgentAPILocked(stopCtx); err != nil {
		log.Printf("agent API: %v", err)
	}
}

// -----------------------------------------------------------------
// HTTP handler
// -----------------------------------------------------------------

type agentHandler struct {
	app        *App
	token      []byte
	allowHosts map[string]bool
}

// newAgentHandler builds the API handler for a server listening on port.
func newAgentHandler(app *App, token string, port int) http.Handler {
	return &agentHandler{
		app:   app,
		token: []byte(token),
		allowHosts: map[string]bool{
			fmt.Sprintf("127.0.0.1:%d", port): true,
			fmt.Sprintf("localhost:%d", port): true,
		},
	}
}

func (h *agentHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	// 1. Browsers: Origin (and Fetch Metadata) headers are never sent by CLI
	//    clients such as curl; their presence means a web page is calling.
	if _, ok := r.Header["Origin"]; ok {
		writeAgentError(w, http.StatusForbidden, "requests with an Origin header are not allowed")
		return
	}
	if r.Header.Get("Sec-Fetch-Site") != "" || r.Header.Get("Sec-Fetch-Mode") != "" {
		writeAgentError(w, http.StatusForbidden, "browser requests are not allowed")
		return
	}
	// 2. DNS rebinding protection.
	if !h.allowHosts[strings.ToLower(r.Host)] {
		writeAgentError(w, http.StatusForbidden, "invalid Host header")
		return
	}
	// 3. Bearer token.
	if !h.authorized(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="mash-potato"`)
		writeAgentError(w, http.StatusUnauthorized, "missing or invalid bearer token")
		return
	}
	// 4. Body cap.
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, agentMaxBodyBytes)
	}

	switch r.URL.Path {
	case "/v1/health":
		if allowAgentMethods(w, r, http.MethodGet) {
			h.handleHealth(w, r)
		}
	case "/v1/environments":
		if allowAgentMethods(w, r, http.MethodGet, http.MethodPost) {
			if r.Method == http.MethodGet {
				h.handleListEnvironments(w, r)
			} else {
				h.handleCreateEnvironment(w, r)
			}
		}
	case "/v1/collections":
		if allowAgentMethods(w, r, http.MethodGet) {
			h.handleListCollections(w, r)
		}
	case "/v1/sync":
		if allowAgentMethods(w, r, http.MethodPost) {
			h.handleSync(w, r)
		}
	default:
		writeAgentError(w, http.StatusNotFound, "not found")
	}
}

func (h *agentHandler) authorized(r *http.Request) bool {
	auth := r.Header.Get("Authorization")
	const prefix = "bearer "
	if len(auth) <= len(prefix) || !strings.EqualFold(auth[:len(prefix)], prefix) {
		return false
	}
	got := []byte(strings.TrimSpace(auth[len(prefix):]))
	return subtle.ConstantTimeCompare(got, h.token) == 1
}

// allowAgentMethods writes 405 and returns false when r.Method is not allowed.
func allowAgentMethods(w http.ResponseWriter, r *http.Request, methods ...string) bool {
	for _, m := range methods {
		if r.Method == m {
			return true
		}
	}
	w.Header().Set("Allow", strings.Join(methods, ", "))
	writeAgentError(w, http.StatusMethodNotAllowed, "method not allowed")
	return false
}

func writeAgentJSON(w http.ResponseWriter, status int, v interface{}) {
	data, err := json.Marshal(v)
	if err != nil {
		log.Printf("agent API: encode response: %v", err)
		status = http.StatusInternalServerError
		data = []byte(`{"error":"failed to encode response"}`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func writeAgentError(w http.ResponseWriter, status int, msg string) {
	writeAgentJSON(w, status, map[string]string{"error": msg})
}

// writeAgentBadRequest writes a 400 that always carries "details", matching
// the validation error shape agents are told to handle.
func writeAgentBadRequest(w http.ResponseWriter, msg string, details []string) {
	if details == nil {
		details = []string{msg}
	}
	writeAgentJSON(w, http.StatusBadRequest, map[string]interface{}{"error": msg, "details": details})
}

// decodeAgentJSON decodes exactly one JSON value from the body. On failure it
// writes the error response (400 / 413) and returns false.
func decodeAgentJSON(w http.ResponseWriter, r *http.Request, v interface{}) bool {
	if r.Body == nil {
		writeAgentBadRequest(w, "request body is empty", nil)
		return false
	}
	dec := json.NewDecoder(r.Body)
	err := dec.Decode(v)
	if err == nil {
		// Reject trailing garbage after the JSON value.
		var extra json.RawMessage
		if err2 := dec.Decode(&extra); err2 != io.EOF {
			if err2 == nil {
				err = errors.New("unexpected data after JSON value")
			} else {
				err = err2
			}
		}
	}
	if err == nil {
		return true
	}
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		writeAgentError(w, http.StatusRequestEntityTooLarge,
			fmt.Sprintf("request body too large (max %d MiB); split the sync into several requests", agentMaxBodyBytes>>20))
	case errors.Is(err, io.EOF):
		writeAgentBadRequest(w, "request body is empty", nil)
	default:
		writeAgentBadRequest(w, "invalid JSON body", []string{err.Error()})
	}
	return false
}

// ---- GET /v1/health ----

func (h *agentHandler) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeAgentJSON(w, http.StatusOK, map[string]interface{}{"app": agentAppName, "apiVersion": agentAPIVersion})
}

// ---- /v1/environments ----

type agentEnvVariable struct {
	Key      string `json:"key"`
	IsSecret bool   `json:"isSecret"`
}

type agentEnvironment struct {
	ID        string             `json:"id"`
	Name      string             `json:"name"`
	IsGlobal  bool               `json:"isGlobal"`
	Variables []agentEnvVariable `json:"variables"`
}

func (h *agentHandler) handleListEnvironments(w http.ResponseWriter, _ *http.Request) {
	envs, err := db.ListEnvironments()
	if err != nil {
		h.internalError(w, "list environments", err)
		return
	}
	active, err := db.GetSetting("active_environment_id")
	if err != nil {
		h.internalError(w, "read active environment", err)
		return
	}
	out := make([]agentEnvironment, 0, len(envs))
	for _, e := range envs {
		// nil key: values are never decrypted — and never returned anyway.
		vars, err := db.GetVariables(e.ID, nil)
		if err != nil {
			h.internalError(w, "list variables", err)
			return
		}
		ev := agentEnvironment{ID: e.ID, Name: e.Name, IsGlobal: e.IsGlobal, Variables: make([]agentEnvVariable, 0, len(vars))}
		for _, v := range vars {
			ev.Variables = append(ev.Variables, agentEnvVariable{Key: v.Key, IsSecret: v.IsSecret})
		}
		out = append(out, ev)
	}
	writeAgentJSON(w, http.StatusOK, map[string]interface{}{
		"activeEnvironmentId": active,
		"environments":        out,
	})
}

type agentCreateEnvironmentRequest struct {
	Name string `json:"name"`
}

func (h *agentHandler) handleCreateEnvironment(w http.ResponseWriter, r *http.Request) {
	var req agentCreateEnvironmentRequest
	if !decodeAgentJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	switch {
	case name == "":
		writeAgentBadRequest(w, "environment name must not be empty", nil)
		return
	case len(name) > agentMaxEnvNameLen:
		writeAgentBadRequest(w, fmt.Sprintf("environment name must be at most %d characters", agentMaxEnvNameLen), nil)
		return
	}

	h.app.agentWriteMu.Lock()
	defer h.app.agentWriteMu.Unlock()

	envs, err := db.ListEnvironments()
	if err != nil {
		h.internalError(w, "list environments", err)
		return
	}
	for _, e := range envs {
		if strings.EqualFold(e.Name, name) {
			writeAgentJSON(w, http.StatusConflict, map[string]interface{}{
				"error":    fmt.Sprintf("an environment named %q already exists", e.Name),
				"existing": map[string]string{"id": e.ID, "name": e.Name},
			})
			return
		}
	}
	env, err := db.InsertEnvironment(uuid.New().String(), name)
	if err != nil {
		h.internalError(w, "create environment", err)
		return
	}
	h.app.emit(eventAgentEnvironmentsChanged, map[string]interface{}{})
	writeAgentJSON(w, http.StatusCreated, map[string]interface{}{"id": env.ID, "name": env.Name, "isGlobal": false})
}

// ---- GET /v1/collections ----

type agentCollection struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (h *agentHandler) handleListCollections(w http.ResponseWriter, _ *http.Request) {
	cols, err := db.ListCollections()
	if err != nil {
		h.internalError(w, "list collections", err)
		return
	}
	out := make([]agentCollection, 0, len(cols))
	for _, c := range cols {
		out = append(out, agentCollection{ID: c.ID, Name: c.Name})
	}
	writeAgentJSON(w, http.StatusOK, map[string]interface{}{"collections": out})
}

// ---- POST /v1/sync ----

func (h *agentHandler) handleSync(w http.ResponseWriter, r *http.Request) {
	var p SyncPayload
	if !decodeAgentJSON(w, r, &p) {
		return
	}

	// Serialise syncs (and env creation / key rotation): runSync plans with
	// reads and then writes, so concurrent runs could race on the same rows.
	h.app.agentWriteMu.Lock()
	defer h.app.agentWriteMu.Unlock()

	h.app.encKeyMu.RLock()
	key := make([]byte, len(h.app.encKey))
	copy(key, h.app.encKey)
	h.app.encKeyMu.RUnlock()

	res, err := runSync(p, key)
	if err != nil {
		var verr *SyncValidationError
		var cerr *SyncConflictError
		switch {
		case errors.As(err, &verr):
			details := verr.Details
			if details == nil {
				details = []string{}
			}
			writeAgentJSON(w, http.StatusBadRequest, map[string]interface{}{"error": "sync validation failed", "details": details})
		case errors.As(err, &cerr):
			writeAgentJSON(w, http.StatusConflict, map[string]interface{}{
				"error":    cerr.Error(),
				"conflict": true,
				"existing": map[string]string{"id": cerr.ExistingID, "name": cerr.Name},
			})
		default:
			h.internalError(w, "sync", err)
		}
		return
	}

	if !p.DryRun {
		h.app.emit(eventAgentCollectionsChanged, map[string]string{"collectionId": res.Collection.ID})
		if res.Environment != nil && p.Environment != nil &&
			(res.Environment.Created || len(res.Environment.VariablesSet) > 0 || p.Environment.SetActive) {
			h.app.emit(eventAgentEnvironmentsChanged, map[string]interface{}{})
		}
	}
	writeAgentJSON(w, http.StatusOK, res)
}

func (h *agentHandler) internalError(w http.ResponseWriter, op string, err error) {
	log.Printf("agent API: %s: %v", op, err)
	writeAgentError(w, http.StatusInternalServerError, fmt.Sprintf("%s failed: %v", op, err))
}
