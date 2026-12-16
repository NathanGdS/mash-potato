package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"mash-potato/db"
	"mash-potato/encryption"
)

// -----------------------------------------------------------------
// Helpers
// -----------------------------------------------------------------

const (
	agentTestToken = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	agentTestPort  = 4242
	agentTestHost  = "127.0.0.1:4242"
)

type emittedEvent struct {
	name string
	data interface{}
}

type eventRecorder struct {
	mu     sync.Mutex
	events []emittedEvent
}

func (r *eventRecorder) emit(name string, data ...interface{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var d interface{}
	if len(data) > 0 {
		d = data[0]
	}
	r.events = append(r.events, emittedEvent{name: name, data: d})
}

func (r *eventRecorder) list() []emittedEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]emittedEvent(nil), r.events...)
}

func (r *eventRecorder) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = nil
}

// newAgentTestApp initialises an in-memory DB and an App whose discovery dir
// is a temp dir (never the real %APPDATA%) and whose emitter is recorded.
func newAgentTestApp(t *testing.T) (*App, *eventRecorder) {
	t.Helper()
	if err := db.Init(":memory:"); err != nil {
		t.Fatalf("db.Init: %v", err)
	}
	// Every ":memory:" connection is a separate database: pin the pool to a
	// single connection so HTTP-handler goroutines see the same data.
	db.DB.SetMaxOpenConns(1)
	t.Cleanup(func() { db.DB.Close() })

	rec := &eventRecorder{}
	app := newApp()
	app.agentDir = t.TempDir()
	app.encKey = append([]byte(nil), syncTestKey...)
	app.emitEvent = rec.emit
	t.Cleanup(func() { app.shutdown(context.Background()) })
	return app, rec
}

type agentReq struct {
	method  string
	path    string
	body    string
	host    string // default agentTestHost
	auth    *string
	headers map[string]string
}

func strPtr(s string) *string { return &s }

// doAgent runs one request through the handler (no network).
func doAgent(t *testing.T, app *App, rq agentReq) *httptest.ResponseRecorder {
	t.Helper()
	var body io.Reader
	if rq.body != "" {
		body = strings.NewReader(rq.body)
	}
	req := httptest.NewRequest(rq.method, "http://"+agentTestHost+rq.path, body)
	req.Host = agentTestHost
	if rq.host != "" {
		req.Host = rq.host
	}
	if rq.auth == nil {
		req.Header.Set("Authorization", "Bearer "+agentTestToken)
	} else if *rq.auth != "" {
		req.Header.Set("Authorization", *rq.auth)
	}
	if rq.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range rq.headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	newAgentHandler(app, agentTestToken, agentTestPort).ServeHTTP(w, req)
	return w
}

func decodeBody(t *testing.T, w *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("response is not JSON (%d): %v: %s", w.Code, err, w.Body.String())
	}
	return m
}

func expectStatus(t *testing.T, w *httptest.ResponseRecorder, want int) map[string]interface{} {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status = %d, want %d; body: %s", w.Code, want, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	m := decodeBody(t, w)
	if want >= 400 {
		if msg, _ := m["error"].(string); msg == "" {
			t.Fatalf("error response without \"error\" message: %s", w.Body.String())
		}
	}
	return m
}

func mustJSON(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

func readDiscovery(t *testing.T, dir string) agentDiscovery {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, agentDiscoveryFileName))
	if err != nil {
		t.Fatalf("read agent.json: %v", err)
	}
	var d agentDiscovery
	if err := json.Unmarshal(data, &d); err != nil {
		t.Fatalf("parse agent.json: %v: %s", err, data)
	}
	return d
}

func discoveryExists(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, agentDiscoveryFileName))
	return err == nil
}

func httpGetHealth(baseURL, token string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, baseURL+"/v1/health", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}}
	return client.Do(req)
}

// -----------------------------------------------------------------
// AC1 — authentication, Origin and Host checks
// -----------------------------------------------------------------

func TestAgentAPI_Unauthorized(t *testing.T) {
	app, _ := newAgentTestApp(t)

	cases := map[string]string{
		"missing":       "",
		"wrong token":   "Bearer " + strings.Repeat("b", 64),
		"token prefix":  "Bearer " + agentTestToken[:63],
		"token suffix":  "Bearer " + agentTestToken + "a",
		"basic scheme":  "Basic " + agentTestToken,
		"no scheme":     agentTestToken,
		"empty bearer":  "Bearer ",
		"bearer no gap": "Bearer" + agentTestToken,
	}
	for name, auth := range cases {
		t.Run(name, func(t *testing.T) {
			for _, path := range []string{"/v1/health", "/v1/sync", "/v1/does-not-exist"} {
				w := doAgent(t, app, agentReq{method: http.MethodGet, path: path, auth: strPtr(auth)})
				expectStatus(t, w, http.StatusUnauthorized)
				if !strings.HasPrefix(w.Header().Get("WWW-Authenticate"), "Bearer") {
					t.Errorf("missing WWW-Authenticate header")
				}
			}
		})
	}

	// Scheme is case-insensitive per RFC 7235.
	w := doAgent(t, app, agentReq{method: http.MethodGet, path: "/v1/health", auth: strPtr("bearer " + agentTestToken)})
	expectStatus(t, w, http.StatusOK)

	// Unauthorized write attempt must not reach the engine.
	w = doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/sync", auth: strPtr(""),
		body: mustJSON(t, samplePayload())})
	expectStatus(t, w, http.StatusUnauthorized)
	if n := tableCounts(t)["collections"]; n != 0 {
		t.Fatalf("unauthorized sync wrote %d collections", n)
	}
}

func TestAgentAPI_OriginForbidden(t *testing.T) {
	app, _ := newAgentTestApp(t)

	for _, origin := range []string{"https://evil.example", "http://127.0.0.1:4242", "null", ""} {
		w := doAgent(t, app, agentReq{method: http.MethodGet, path: "/v1/health",
			headers: map[string]string{"Origin": origin}})
		if origin == "" {
			// Header.Set with "" still sends the header; presence alone is enough.
			req := httptest.NewRequest(http.MethodGet, "/v1/health", nil)
			req.Host = agentTestHost
			req.Header.Set("Authorization", "Bearer "+agentTestToken)
			req.Header["Origin"] = []string{""}
			w = httptest.NewRecorder()
			newAgentHandler(app, agentTestToken, agentTestPort).ServeHTTP(w, req)
		}
		expectStatus(t, w, http.StatusForbidden)
	}

	// Origin is rejected even before authentication.
	w := doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/sync", auth: strPtr(""),
		body: mustJSON(t, samplePayload()), headers: map[string]string{"Origin": "https://evil.example"}})
	expectStatus(t, w, http.StatusForbidden)

	// Browser fetch metadata without Origin (e.g. no-cors GET) is rejected too.
	for _, h := range []string{"Sec-Fetch-Site", "Sec-Fetch-Mode"} {
		w := doAgent(t, app, agentReq{method: http.MethodGet, path: "/v1/health",
			headers: map[string]string{h: "cross-site"}})
		expectStatus(t, w, http.StatusForbidden)
	}

	// A browser-originated sync with a valid token still writes nothing.
	w = doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/sync",
		body: mustJSON(t, samplePayload()), headers: map[string]string{"Origin": "https://evil.example"}})
	expectStatus(t, w, http.StatusForbidden)
	if n := tableCounts(t)["collections"]; n != 0 {
		t.Fatalf("Origin request wrote %d collections", n)
	}
}

func TestAgentAPI_HostCheck(t *testing.T) {
	app, _ := newAgentTestApp(t)

	forbidden := []string{
		"evil.example:4242",
		"evil.example",
		"127.0.0.1",      // no port
		"localhost",      // no port
		"127.0.0.1:9999", // wrong port
		"localhost:9999", // wrong port
		"0.0.0.0:4242",   // not loopback name
		"[::1]:4242",     // not in contract
		"127.0.0.1.nip.io:4242",
		"",
	}
	for _, host := range forbidden {
		req := httptest.NewRequest(http.MethodGet, "/v1/health", nil)
		req.Host = host
		req.Header.Set("Authorization", "Bearer "+agentTestToken)
		w := httptest.NewRecorder()
		newAgentHandler(app, agentTestToken, agentTestPort).ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Errorf("Host %q: status = %d, want 403", host, w.Code)
		}
	}

	for _, host := range []string{"127.0.0.1:4242", "localhost:4242", "LocalHost:4242"} {
		w := doAgent(t, app, agentReq{method: http.MethodGet, path: "/v1/health", host: host})
		expectStatus(t, w, http.StatusOK)
	}
}

// -----------------------------------------------------------------
// AC2 — health, environments, collections
// -----------------------------------------------------------------

func TestAgentAPI_HealthAndRouting(t *testing.T) {
	app, _ := newAgentTestApp(t)

	w := doAgent(t, app, agentReq{method: http.MethodGet, path: "/v1/health"})
	m := expectStatus(t, w, http.StatusOK)
	if m["app"] != "mash-potato" || m["apiVersion"] != float64(1) || len(m) != 2 {
		t.Fatalf("health body = %v", m)
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing hardening headers: %v", w.Header())
	}

	w = doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/health", body: "{}"})
	expectStatus(t, w, http.StatusMethodNotAllowed)
	if w.Header().Get("Allow") != "GET" {
		t.Fatalf("Allow = %q", w.Header().Get("Allow"))
	}
	w = doAgent(t, app, agentReq{method: http.MethodGet, path: "/v1/sync"})
	expectStatus(t, w, http.StatusMethodNotAllowed)
	w = doAgent(t, app, agentReq{method: http.MethodDelete, path: "/v1/environments"})
	expectStatus(t, w, http.StatusMethodNotAllowed)
	w = doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/collections", body: "{}"})
	expectStatus(t, w, http.StatusMethodNotAllowed)

	for _, p := range []string{"/", "/v1", "/v1/health/", "/v2/health", "/v1/sync/x"} {
		w = doAgent(t, app, agentReq{method: http.MethodGet, path: p})
		expectStatus(t, w, http.StatusNotFound)
	}
}

func TestAgentAPI_ListEnvironmentsHidesValues(t *testing.T) {
	app, _ := newAgentTestApp(t)

	env, err := db.InsertEnvironment("env-dev", "Dev")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetVariable(env.ID, "baseUrl", "http://plain-value-xyz", false); err != nil {
		t.Fatal(err)
	}
	enc, err := encryption.EncryptValue("super-secret-value", syncTestKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetVariable(env.ID, "token", enc, true); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetVariable("__global__", "globalVar", "global-value-abc", false); err != nil {
		t.Fatal(err)
	}
	if err := db.SetSetting("active_environment_id", env.ID); err != nil {
		t.Fatal(err)
	}

	w := doAgent(t, app, agentReq{method: http.MethodGet, path: "/v1/environments"})
	expectStatus(t, w, http.StatusOK)
	raw := w.Body.String()
	for _, secret := range []string{"plain-value-xyz", "super-secret-value", "global-value-abc", "enc:", `"value"`} {
		if strings.Contains(raw, secret) {
			t.Fatalf("environments response leaks %q: %s", secret, raw)
		}
	}

	var out struct {
		ActiveEnvironmentID string `json:"activeEnvironmentId"`
		Environments        []struct {
			ID        string                   `json:"id"`
			Name      string                   `json:"name"`
			IsGlobal  bool                     `json:"isGlobal"`
			Variables []map[string]interface{} `json:"variables"`
		} `json:"environments"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.ActiveEnvironmentID != env.ID {
		t.Fatalf("activeEnvironmentId = %q", out.ActiveEnvironmentID)
	}
	byName := map[string]int{}
	for i, e := range out.Environments {
		byName[e.Name] = i
		if e.Variables == nil {
			t.Fatalf("env %q: variables must be [] not null", e.Name)
		}
		for _, v := range e.Variables {
			if len(v) != 2 || v["key"] == nil || v["isSecret"] == nil {
				t.Fatalf("variable must have exactly key + isSecret: %v", v)
			}
		}
	}
	gi, ok := byName["Global"]
	if !ok || !out.Environments[gi].IsGlobal || out.Environments[gi].ID != "__global__" {
		t.Fatalf("Global environment missing/wrong: %+v", out.Environments)
	}
	di := byName["Dev"]
	dev := out.Environments[di]
	if dev.IsGlobal || dev.ID != env.ID || len(dev.Variables) != 2 {
		t.Fatalf("Dev env = %+v", dev)
	}
	if dev.Variables[0]["key"] != "baseUrl" || dev.Variables[0]["isSecret"] != false ||
		dev.Variables[1]["key"] != "token" || dev.Variables[1]["isSecret"] != true {
		t.Fatalf("Dev variables = %v", dev.Variables)
	}

	// No active environment → empty string, not null/missing.
	if err := db.SetSetting("active_environment_id", ""); err != nil {
		t.Fatal(err)
	}
	m := expectStatus(t, doAgent(t, app, agentReq{method: http.MethodGet, path: "/v1/environments"}), http.StatusOK)
	if v, ok := m["activeEnvironmentId"]; !ok || v != "" {
		t.Fatalf("activeEnvironmentId = %v (present=%v)", v, ok)
	}
}

func TestAgentAPI_CreateEnvironment(t *testing.T) {
	app, rec := newAgentTestApp(t)

	w := doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/environments", body: `{"name":"  Local  "}`})
	m := expectStatus(t, w, http.StatusCreated)
	id, _ := m["id"].(string)
	if id == "" || m["name"] != "Local" || m["isGlobal"] != false || len(m) != 3 {
		t.Fatalf("create body = %v", m)
	}
	envs, _ := db.ListEnvironments()
	found := false
	for _, e := range envs {
		if e.ID == id && e.Name == "Local" && !e.IsGlobal {
			found = true
		}
	}
	if !found {
		t.Fatalf("environment not persisted: %+v", envs)
	}
	ev := rec.list()
	if len(ev) != 1 || ev[0].name != eventAgentEnvironmentsChanged {
		t.Fatalf("events = %+v", ev)
	}
	rec.reset()

	// Duplicate (case-insensitive) → 409, nothing written, no event.
	for _, name := range []string{"Local", "local", "LOCAL", "global"} {
		w = doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/environments", body: mustJSON(t, map[string]string{"name": name})})
		m = expectStatus(t, w, http.StatusConflict)
		ex, _ := m["existing"].(map[string]interface{})
		if ex == nil || ex["id"] == "" {
			t.Fatalf("409 body = %v", m)
		}
	}
	envs2, _ := db.ListEnvironments()
	if len(envs2) != len(envs) {
		t.Fatalf("duplicate created a row: %d -> %d", len(envs), len(envs2))
	}
	if len(rec.list()) != 0 {
		t.Fatalf("409 emitted events: %+v", rec.list())
	}

	// Bad input → 400 with details.
	bad := map[string]string{
		"empty name":    `{"name":""}`,
		"blank name":    `{"name":"   "}`,
		"missing name":  `{}`,
		"invalid json":  `{"name":`,
		"wrong type":    `{"name":5}`,
		"trailing data": `{"name":"A"} {"name":"B"}`,
		"too long":      mustJSON(t, map[string]string{"name": strings.Repeat("x", 201)}),
	}
	for label, body := range bad {
		w = doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/environments", body: body})
		m = expectStatus(t, w, http.StatusBadRequest)
		if d, ok := m["details"].([]interface{}); !ok || len(d) == 0 {
			t.Errorf("%s: 400 without details: %v", label, m)
		}
	}
	// Empty body.
	w = doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/environments"})
	expectStatus(t, w, http.StatusBadRequest)

	envs3, _ := db.ListEnvironments()
	if len(envs3) != len(envs) {
		t.Fatalf("invalid requests created rows")
	}
}

func TestAgentAPI_ListCollections(t *testing.T) {
	app, _ := newAgentTestApp(t)

	w := doAgent(t, app, agentReq{method: http.MethodGet, path: "/v1/collections"})
	expectStatus(t, w, http.StatusOK)
	if strings.TrimSpace(w.Body.String()) != `{"collections":[]}` {
		t.Fatalf("empty list body = %s", w.Body.String())
	}

	if _, err := db.InsertCollection("c1", "alpha"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertCollection("c2", "beta"); err != nil {
		t.Fatal(err)
	}
	w = doAgent(t, app, agentReq{method: http.MethodGet, path: "/v1/collections"})
	expectStatus(t, w, http.StatusOK)
	var out struct {
		Collections []map[string]interface{} `json:"collections"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, c := range out.Collections {
		if len(c) != 2 {
			t.Fatalf("collection must have exactly id + name: %v", c)
		}
		got[c["id"].(string)] = c["name"].(string)
	}
	if len(got) != 2 || got["c1"] != "alpha" || got["c2"] != "beta" {
		t.Fatalf("collections = %v", got)
	}
}

// -----------------------------------------------------------------
// AC3 — sync
// -----------------------------------------------------------------

func TestAgentAPI_SyncDryRun(t *testing.T) {
	app, rec := newAgentTestApp(t)
	before := tableCounts(t)

	p := samplePayload()
	p.DryRun = true
	p.Environment = &SyncEnvironment{Name: "Local", Create: true, SetActive: true,
		Variables: []SyncVariable{{Key: "baseUrl", Value: "http://localhost:3000"}}}
	p.Folders[0].Requests[0].Tests = append(p.Folders[0].Requests[0].Tests, "response.time < 200")

	w := doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/sync", body: mustJSON(t, p)})
	expectStatus(t, w, http.StatusOK)
	var res SyncResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	want := SyncCounts{Folders: 2, Requests: 4, Tests: 7, Created: 4}
	if !res.DryRun || res.Counts != want || res.Conflict || res.Collection.Name != "my-api" || res.Collection.Exists {
		t.Fatalf("dry-run result = %+v", res)
	}
	if res.Environment == nil || !res.Environment.Created || len(res.Environment.VariablesSet) != 1 {
		t.Fatalf("dry-run env = %+v", res.Environment)
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "users/List users: dropped invalid test: response.time < 200") {
		t.Fatalf("warnings = %v", res.Warnings)
	}
	if after := tableCounts(t); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("dry-run wrote: before %v after %v", before, after)
	}
	if ev := rec.list(); len(ev) != 0 {
		t.Fatalf("dry-run emitted events: %+v", ev)
	}

	// Dry-run against an existing collection reports the conflict (200).
	if _, err := db.InsertCollection("existing-id", "my-api"); err != nil {
		t.Fatal(err)
	}
	w = doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/sync", body: mustJSON(t, p)})
	m := expectStatus(t, w, http.StatusOK)
	col := m["collection"].(map[string]interface{})
	if m["conflict"] != true || col["exists"] != true || col["id"] != "existing-id" {
		t.Fatalf("dry-run conflict body = %v", m)
	}
}

func TestAgentAPI_SyncConflict(t *testing.T) {
	app, rec := newAgentTestApp(t)
	if _, err := db.InsertCollection("existing-id", "my-api"); err != nil {
		t.Fatal(err)
	}
	before := tableCounts(t)

	p := samplePayload() // dryRun false, resolution ""
	w := doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/sync", body: mustJSON(t, p)})
	m := expectStatus(t, w, http.StatusConflict)
	ex, _ := m["existing"].(map[string]interface{})
	if m["conflict"] != true || ex == nil || ex["id"] != "existing-id" || ex["name"] != "my-api" {
		t.Fatalf("409 body = %v", m)
	}
	if after := tableCounts(t); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("conflict wrote: before %v after %v", before, after)
	}
	if ev := rec.list(); len(ev) != 0 {
		t.Fatalf("conflict emitted events: %+v", ev)
	}

	// Resolving with merge succeeds and targets the existing collection.
	p.Resolution = "merge"
	w = doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/sync", body: mustJSON(t, p)})
	m = expectStatus(t, w, http.StatusOK)
	if m["collection"].(map[string]interface{})["id"] != "existing-id" {
		t.Fatalf("merge result = %v", m)
	}
}

func TestAgentAPI_SyncValidation(t *testing.T) {
	app, rec := newAgentTestApp(t)
	before := tableCounts(t)

	p := samplePayload()
	p.Collection = "  "
	p.Requests[0].Method = "FETCH"
	p.Folders[0].Requests[0].BodyType = "xml"
	p.Folders[0].Requests[1].Name = ""
	w := doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/sync", body: mustJSON(t, p)})
	m := expectStatus(t, w, http.StatusBadRequest)
	details, ok := m["details"].([]interface{})
	if !ok || len(details) < 4 {
		t.Fatalf("400 details = %v", m["details"])
	}
	joined := fmt.Sprint(details)
	for _, want := range []string{"collection", "FETCH", "xml", "name"} {
		if !strings.Contains(joined, want) {
			t.Errorf("details missing %q: %s", want, joined)
		}
	}

	// Malformed JSON also yields 400 + details.
	for _, body := range []string{`{"collection":`, `[]`, `{"collection":"x","folders":"nope"}`, `{"collection":"x"} trailing`} {
		w = doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/sync", body: body})
		m = expectStatus(t, w, http.StatusBadRequest)
		if d, ok := m["details"].([]interface{}); !ok || len(d) == 0 {
			t.Errorf("body %q: 400 without details: %v", body, m)
		}
	}

	if after := tableCounts(t); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("invalid sync wrote: before %v after %v", before, after)
	}
	if ev := rec.list(); len(ev) != 0 {
		t.Fatalf("invalid sync emitted events: %+v", ev)
	}
}

func TestAgentAPI_SyncSuccessEmitsEvents(t *testing.T) {
	app, rec := newAgentTestApp(t)

	p := samplePayload()
	p.Environment = &SyncEnvironment{Name: "Local", Create: true, SetActive: true,
		Variables: []SyncVariable{
			{Key: "baseUrl", Value: "http://localhost:3000"},
			{Key: "token", Value: "CHANGE_ME", Secret: true},
		}}
	w := doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/sync", body: mustJSON(t, p)})
	expectStatus(t, w, http.StatusOK)
	var res SyncResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.DryRun || res.Collection.ID == "" || res.Counts.Created != 4 {
		t.Fatalf("result = %+v", res)
	}
	cols := collectionsByName(t)
	if cols["my-api"].ID != res.Collection.ID {
		t.Fatalf("collection id mismatch: db %q result %q", cols["my-api"].ID, res.Collection.ID)
	}

	ev := rec.list()
	if len(ev) != 2 {
		t.Fatalf("events = %+v", ev)
	}
	if ev[0].name != eventAgentCollectionsChanged {
		t.Fatalf("first event = %q", ev[0].name)
	}
	payload, _ := json.Marshal(ev[0].data)
	if string(payload) != fmt.Sprintf(`{"collectionId":%q}`, res.Collection.ID) {
		t.Fatalf("collections-changed payload = %s", payload)
	}
	if ev[1].name != eventAgentEnvironmentsChanged {
		t.Fatalf("second event = %q", ev[1].name)
	}
	if payload, _ := json.Marshal(ev[1].data); string(payload) != `{}` {
		t.Fatalf("environments-changed payload = %s", payload)
	}

	// The secret was encrypted with the App's key (not stored in plaintext).
	tok, err := db.GetVariableByKey(res.Environment.ID, "token")
	if err != nil {
		t.Fatal(err)
	}
	if !tok.IsSecret || !strings.HasPrefix(tok.Value, "enc:") {
		t.Fatalf("secret stored as %+v", tok)
	}
	if plain, err := encryption.DecryptValue(tok.Value, syncTestKey); err != nil || plain != "CHANGE_ME" {
		t.Fatalf("decrypt = %q, %v", plain, err)
	}
	if active, _ := db.GetSetting("active_environment_id"); active != res.Environment.ID {
		t.Fatalf("active env = %q", active)
	}

	// Second sync: env exists, all vars skipped, not activating → only the
	// collections event.
	rec.reset()
	p.Resolution = "merge"
	p.Environment.SetActive = false
	w = doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/sync", body: mustJSON(t, p)})
	expectStatus(t, w, http.StatusOK)
	ev = rec.list()
	if len(ev) != 1 || ev[0].name != eventAgentCollectionsChanged {
		t.Fatalf("events (no env change) = %+v", ev)
	}

	// setActive alone (no new vars) does emit environments-changed.
	rec.reset()
	p.Environment.SetActive = true
	w = doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/sync", body: mustJSON(t, p)})
	expectStatus(t, w, http.StatusOK)
	ev = rec.list()
	if len(ev) != 2 || ev[1].name != eventAgentEnvironmentsChanged {
		t.Fatalf("events (setActive) = %+v", ev)
	}

	// No environment in payload → only collections event.
	rec.reset()
	p.Environment = nil
	w = doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/sync", body: mustJSON(t, p)})
	expectStatus(t, w, http.StatusOK)
	ev = rec.list()
	if len(ev) != 1 || ev[0].name != eventAgentCollectionsChanged {
		t.Fatalf("events (no env) = %+v", ev)
	}

	// Replace emits the NEW collection id.
	rec.reset()
	p.Resolution = "replace"
	w = doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/sync", body: mustJSON(t, p)})
	expectStatus(t, w, http.StatusOK)
	newID := collectionsByName(t)["my-api"].ID
	ev = rec.list()
	if newID == res.Collection.ID || len(ev) != 1 {
		t.Fatalf("replace: id %q (old %q), events %+v", newID, res.Collection.ID, ev)
	}
	if b, _ := json.Marshal(ev[0].data); string(b) != fmt.Sprintf(`{"collectionId":%q}`, newID) {
		t.Fatalf("replace event payload = %s", b)
	}
}

func TestAgentAPI_SyncInternalErrorIs500(t *testing.T) {
	app, rec := newAgentTestApp(t)
	app.encKey = nil // secrets cannot be encrypted → engine returns a plain error

	p := samplePayload()
	p.Environment = &SyncEnvironment{Name: "Local", Create: true,
		Variables: []SyncVariable{{Key: "token", Value: "x", Secret: true}}}
	w := doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/sync", body: mustJSON(t, p)})
	expectStatus(t, w, http.StatusInternalServerError)
	if n := tableCounts(t)["collections"]; n != 0 {
		t.Fatalf("500 left %d collections", n)
	}
	if len(rec.list()) != 0 {
		t.Fatalf("500 emitted events")
	}
}

func TestAgentAPI_BodyTooLarge(t *testing.T) {
	app, _ := newAgentTestApp(t)

	big := `{"collection":"` + strings.Repeat("a", agentMaxBodyBytes+1) + `"}`
	for _, path := range []string{"/v1/sync", "/v1/environments"} {
		w := doAgent(t, app, agentReq{method: http.MethodPost, path: path, body: big})
		expectStatus(t, w, http.StatusRequestEntityTooLarge)
	}
	if n := tableCounts(t)["collections"]; n != 0 {
		t.Fatalf("oversized body wrote %d collections", n)
	}

	// Just under the limit is accepted by the reader (fails validation instead).
	p := samplePayload()
	p.DryRun = true
	p.Requests[0].Body = strings.Repeat("b", 9<<20)
	w := doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/sync", body: mustJSON(t, p)})
	expectStatus(t, w, http.StatusOK)
}

func TestAgentAPI_ConcurrentSyncsAreSerialised(t *testing.T) {
	app, _ := newAgentTestApp(t)

	p := samplePayload()
	p.Resolution = "merge" // creates on first run, merges afterwards
	body := mustJSON(t, p)

	const n = 8
	var wg sync.WaitGroup
	codes := make([]int, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i] = doAgent(t, app, agentReq{method: http.MethodPost, path: "/v1/sync", body: body}).Code
		}(i)
	}
	wg.Wait()
	for i, c := range codes {
		if c != http.StatusOK {
			t.Fatalf("sync %d: status %d", i, c)
		}
	}
	cols, _ := db.ListCollections()
	if len(cols) != 1 {
		t.Fatalf("concurrent merges created %d collections, want 1", len(cols))
	}
	reqs, _ := db.ListRequests(cols[0].ID)
	if len(reqs) != 4 {
		t.Fatalf("concurrent merges produced %d requests, want 4", len(reqs))
	}
	folders, _ := db.ListFolders(cols[0].ID)
	if len(folders) != 2 {
		t.Fatalf("concurrent merges produced %d folders, want 2", len(folders))
	}
}

// -----------------------------------------------------------------
// AC4 — real server: discovery file + TCP
// -----------------------------------------------------------------

var hex64 = regexp.MustCompile(`^[0-9a-f]{64}$`)

func TestAgentServer_StartWritesDiscoveryAndServesTCP(t *testing.T) {
	app, _ := newAgentTestApp(t)
	dir := filepath.Join(t.TempDir(), "nested", "mash-potato") // created on demand

	s, err := startAgentServer(app, dir)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	stopped := false
	t.Cleanup(func() {
		if !stopped {
			_ = s.stop(context.Background())
		}
	})

	d := readDiscovery(t, dir)
	if d.APIVersion != 1 || d.Port != s.port || d.Port <= 0 ||
		d.BaseURL != fmt.Sprintf("http://127.0.0.1:%d", s.port) ||
		d.Token != s.token || !hex64.MatchString(d.Token) || d.PID != os.Getpid() {
		t.Fatalf("discovery = %+v (server port %d)", d, s.port)
	}
	// Exact key set, as the skill parses it.
	raw, _ := os.ReadFile(filepath.Join(dir, agentDiscoveryFileName))
	var keys map[string]interface{}
	_ = json.Unmarshal(raw, &keys)
	if len(keys) != 5 {
		t.Fatalf("discovery keys = %v", keys)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(filepath.Join(dir, agentDiscoveryFileName))
		if err != nil {
			t.Fatal(err)
		}
		if perm := fi.Mode().Perm(); perm != 0o600 {
			t.Fatalf("agent.json perm = %o, want 600", perm)
		}
	}
	// No leftover temp files.
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		names := []string{}
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("discovery dir contents = %v", names)
	}

	// Real TCP request using baseUrl from the discovery file.
	resp, err := httpGetHealth(d.BaseURL, d.Token)
	if err != nil {
		t.Fatalf("GET health: %v", err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Contains(b, []byte(`"app":"mash-potato"`)) {
		t.Fatalf("health over TCP: %d %s", resp.StatusCode, b)
	}
	// localhost alias also accepted (Host = localhost:<port>).
	if resp, err := httpGetHealth(fmt.Sprintf("http://localhost:%d", d.Port), d.Token); err == nil {
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("localhost health: %d", resp.StatusCode)
		}
	} // (localhost may resolve to ::1 first on some hosts; failure to connect is not a contract violation)

	// Wrong token over TCP → 401.
	resp, err = httpGetHealth(d.BaseURL, strings.Repeat("0", 64))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token over TCP: %d", resp.StatusCode)
	}

	// Real sync over TCP.
	req, _ := http.NewRequest(http.MethodPost, d.BaseURL+"/v1/sync", strings.NewReader(mustJSON(t, samplePayload())))
	req.Header.Set("Authorization", "Bearer "+d.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err = (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("sync over TCP: %d", resp.StatusCode)
	}

	// Stop → file removed, port closed.
	if err := s.stop(context.Background()); err != nil {
		t.Fatalf("stop: %v", err)
	}
	stopped = true
	if discoveryExists(dir) {
		t.Fatal("agent.json still present after stop")
	}
	if resp, err := httpGetHealth(d.BaseURL, d.Token); err == nil {
		resp.Body.Close()
		t.Fatal("server still answering after stop")
	}
}

func TestAgentServer_BindsLoopbackOnly(t *testing.T) {
	app, _ := newAgentTestApp(t)
	s, err := startAgentServer(app, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.stop(context.Background())
	d := readDiscovery(t, filepath.Dir(s.discoveryPath))
	if !strings.HasPrefix(d.BaseURL, "http://127.0.0.1:") {
		t.Fatalf("baseUrl = %q", d.BaseURL)
	}
	tcp, ok := s.addr.(*net.TCPAddr)
	if !ok || !tcp.IP.Equal(net.IPv4(127, 0, 0, 1)) || tcp.Port != s.port {
		t.Fatalf("listener address = %v, want 127.0.0.1:%d", s.addr, s.port)
	}
	// Each start gets a fresh token.
	s2, err := startAgentServer(app, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s2.stop(context.Background())
	if s2.token == s.token || s2.port == s.port {
		t.Fatalf("second server reused token/port")
	}
}

func TestAgentServer_StopKeepsForeignDiscoveryFile(t *testing.T) {
	app, _ := newAgentTestApp(t)
	dir := t.TempDir()
	s, err := startAgentServer(app, dir)
	if err != nil {
		t.Fatal(err)
	}
	// Another app instance overwrote the discovery file.
	other := agentDiscovery{APIVersion: 1, BaseURL: "http://127.0.0.1:1", Port: 1, Token: strings.Repeat("c", 64), PID: 1}
	if err := writeAgentDiscovery(dir, other); err != nil {
		t.Fatal(err)
	}
	if err := s.stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := readDiscovery(t, dir); got.Token != other.Token {
		t.Fatalf("foreign discovery file was modified/removed: %+v", got)
	}
}

func TestWriteAgentDiscovery_Overwrites(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, agentDiscoveryFileName), []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := agentDiscovery{APIVersion: 1, BaseURL: "http://127.0.0.1:5", Port: 5, Token: strings.Repeat("d", 64), PID: 7}
	if err := writeAgentDiscovery(dir, d); err != nil {
		t.Fatal(err)
	}
	if got := readDiscovery(t, dir); got != d {
		t.Fatalf("got %+v", got)
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(filepath.Join(dir, agentDiscoveryFileName))
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("perm = %o", fi.Mode().Perm())
		}
	}
}

// -----------------------------------------------------------------
// AC5 — App settings / bound methods
// -----------------------------------------------------------------

func TestAgentAPI_AppLifecycle(t *testing.T) {
	app, _ := newAgentTestApp(t)
	dir := app.agentDir

	// Missing setting = enabled → startup starts it.
	app.startAgentAPIIfEnabled()
	st := app.GetAgentAPIStatus()
	if !st.Enabled || !st.Running || st.Port <= 0 || st.Error != "" {
		t.Fatalf("status after startup = %+v", st)
	}
	d1 := readDiscovery(t, dir)
	if d1.Port != st.Port {
		t.Fatalf("discovery port %d != status port %d", d1.Port, st.Port)
	}

	// Enabling again is idempotent.
	if err := app.SetAgentAPIEnabled(true); err != nil {
		t.Fatal(err)
	}
	if st2 := app.GetAgentAPIStatus(); st2.Port != st.Port {
		t.Fatalf("re-enable restarted the server: %d -> %d", st.Port, st2.Port)
	}

	// Disable → stopped, file removed, setting persisted.
	if err := app.SetAgentAPIEnabled(false); err != nil {
		t.Fatal(err)
	}
	if v, _ := db.GetSetting(settingAgentAPIEnabled); v != "false" {
		t.Fatalf("setting = %q, want false", v)
	}
	st = app.GetAgentAPIStatus()
	if st.Enabled || st.Running || st.Port != 0 || st.Error != "" {
		t.Fatalf("status after disable = %+v", st)
	}
	if discoveryExists(dir) {
		t.Fatal("agent.json present after disable")
	}
	if resp, err := httpGetHealth(d1.BaseURL, d1.Token); err == nil {
		resp.Body.Close()
		t.Fatal("server still answering after disable")
	}
	// Disabling twice is fine.
	if err := app.SetAgentAPIEnabled(false); err != nil {
		t.Fatal(err)
	}

	// Startup with setting "false" does not start the server.
	app.startAgentAPIIfEnabled()
	if app.GetAgentAPIStatus().Running || discoveryExists(dir) {
		t.Fatal("server started although disabled")
	}

	// Enable → restarted with a fresh token, setting persisted.
	if err := app.SetAgentAPIEnabled(true); err != nil {
		t.Fatal(err)
	}
	if v, _ := db.GetSetting(settingAgentAPIEnabled); v != "true" {
		t.Fatalf("setting = %q, want true", v)
	}
	st = app.GetAgentAPIStatus()
	if !st.Enabled || !st.Running || st.Port <= 0 {
		t.Fatalf("status after enable = %+v", st)
	}
	d2 := readDiscovery(t, dir)
	if d2.Token == d1.Token || d2.Port != st.Port {
		t.Fatalf("restart did not rotate token / port mismatch: %+v vs %+v", d2, d1)
	}
	resp, err := httpGetHealth(d2.BaseURL, d2.Token)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("health after re-enable = %d", resp.StatusCode)
	}

	// App shutdown stops the server and removes the file.
	app.shutdown(context.Background())
	if app.GetAgentAPIStatus().Running || discoveryExists(dir) {
		t.Fatal("shutdown left the server running or agent.json behind")
	}
	if resp, err := httpGetHealth(d2.BaseURL, d2.Token); err == nil {
		resp.Body.Close()
		t.Fatal("server still answering after shutdown")
	}
}

func TestAgentAPI_StartFailureReportedInStatus(t *testing.T) {
	app, _ := newAgentTestApp(t)
	// Point the discovery dir at a regular file so MkdirAll fails.
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.agentDir = blocker

	app.startAgentAPIIfEnabled() // must not panic / be fatal
	st := app.GetAgentAPIStatus()
	if st.Running || st.Error == "" || !st.Enabled {
		t.Fatalf("status after failed start = %+v", st)
	}
	if err := app.SetAgentAPIEnabled(true); err == nil {
		t.Fatal("SetAgentAPIEnabled(true) should report the start error")
	}

	// Fixing the dir and re-enabling clears the error.
	app.agentDir = t.TempDir()
	if err := app.SetAgentAPIEnabled(true); err != nil {
		t.Fatal(err)
	}
	st = app.GetAgentAPIStatus()
	if !st.Running || st.Error != "" {
		t.Fatalf("status after recovery = %+v", st)
	}
}

func TestAgentAPIStatus_JSONShape(t *testing.T) {
	b, _ := json.Marshal(AgentAPIStatus{Enabled: true, Running: true, Port: 1, Error: "e"})
	if string(b) != `{"enabled":true,"running":true,"port":1,"error":"e"}` {
		t.Fatalf("AgentAPIStatus JSON = %s", b)
	}
}
