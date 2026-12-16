package main

// agent_sync.go implements the "mash-sync v1" import engine used by the local
// agent API (POST /v1/sync). An AI coding agent scans an API codebase and sends
// a SyncPayload describing a full collection (nested folders, requests, tests)
// plus an optional target environment. runSync validates the payload, previews
// the outcome (dry-run) or applies it to the database.
//
// Guarantees:
//   - Validation runs before any write; all problems are reported at once via
//     *SyncValidationError.
//   - A dry-run performs zero writes and returns the same counts the real run
//     would produce.
//   - Existing environment variables are never overwritten.
//   - Scripts are never written: payload scripts are rejected, and merge keeps
//     the scripts of the requests it updates.
//   - On a mid-way failure, newly created rows (collection / environment) are
//     removed on a best-effort basis; with "replace" the old collection is only
//     deleted after the new one has been fully written.

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"mash-potato/db"
	"mash-potato/encryption"
)

// -----------------------------------------------------------------
// Payload types (request body of POST /v1/sync)
// -----------------------------------------------------------------

// SyncPayload is the "mash-sync v1" request document.
type SyncPayload struct {
	DryRun      bool             `json:"dryRun"`
	Collection  string           `json:"collection"`
	Resolution  string           `json:"resolution"` // "" | "merge" | "replace" | "copy"
	Environment *SyncEnvironment `json:"environment,omitempty"`
	Folders     []SyncFolder     `json:"folders"`
	Requests    []SyncRequest    `json:"requests"`
}

// SyncFolder is a (possibly nested) folder of requests.
type SyncFolder struct {
	Name     string        `json:"name"`
	Folders  []SyncFolder  `json:"folders"`
	Requests []SyncRequest `json:"requests"`
}

// SyncRequest describes a single request to create or update.
type SyncRequest struct {
	Name           string            `json:"name"`
	Method         string            `json:"method"`
	URL            string            `json:"url"`
	Headers        []SyncKV          `json:"headers"`
	Params         []SyncKV          `json:"params"`
	BodyType       string            `json:"bodyType"`
	Body           string            `json:"body"`
	AuthType       string            `json:"authType"`
	AuthConfig     map[string]string `json:"authConfig"`
	TimeoutSeconds int               `json:"timeoutSeconds"`
	Tests          []string          `json:"tests"`
	// PreScript / PostScript are decoded only so validation can reject them
	// with a clear message; sync never writes scripts.
	PreScript  string `json:"preScript"`
	PostScript string `json:"postScript"`
}

// SyncKV is a header / query param row. Enabled defaults to true when omitted.
type SyncKV struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	Enabled *bool  `json:"enabled,omitempty"`
}

// SyncEnvironment selects (and optionally creates) the environment that
// receives the payload's variables.
type SyncEnvironment struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Create    bool           `json:"create"`
	SetActive bool           `json:"setActive"`
	Variables []SyncVariable `json:"variables"`
}

// SyncVariable is an environment variable to add when its key is absent.
type SyncVariable struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Secret bool   `json:"secret"`
}

// -----------------------------------------------------------------
// Result types
// -----------------------------------------------------------------

// SyncResult describes what a sync did (or would do, for a dry-run).
type SyncResult struct {
	DryRun      bool                 `json:"dryRun"`
	Collection  SyncCollectionInfo   `json:"collection"`
	Conflict    bool                 `json:"conflict"`
	Resolution  string               `json:"resolution"`
	Counts      SyncCounts           `json:"counts"`
	Environment *SyncEnvironmentInfo `json:"environment"`
	Warnings    []string             `json:"warnings"`
}

// SyncCollectionInfo identifies the target collection.
//
// Name is the name the collection has (or will have) after the sync — for
// "copy" this is the "<name> (copy N)" variant. Exists reports whether a
// collection with the requested name existed before the sync. ID is the
// target collection's id; in a dry-run it is the existing collection's id when
// one exists, otherwise "".
type SyncCollectionInfo struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Exists bool   `json:"exists"`
}

// SyncCounts summarises the sync. Folders, Requests and Tests describe the
// payload (unique folder paths, request items, valid test lines); Created,
// Updated and Deleted count request rows affected in the database.
type SyncCounts struct {
	Folders  int `json:"folders"`
	Requests int `json:"requests"`
	Tests    int `json:"tests"`
	Created  int `json:"created"`
	Updated  int `json:"updated"`
	Deleted  int `json:"deleted"`
}

// SyncEnvironmentInfo describes the environment outcome.
type SyncEnvironmentInfo struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Exists           bool     `json:"exists"`
	Created          bool     `json:"created"`
	VariablesSet     []string `json:"variablesSet"`
	VariablesSkipped []string `json:"variablesSkipped"`
}

// -----------------------------------------------------------------
// Errors
// -----------------------------------------------------------------

// SyncValidationError is returned (as *SyncValidationError) when the payload is
// invalid. No writes have occurred. Details lists every problem found.
type SyncValidationError struct {
	Details []string
}

// Error implements the error interface.
func (e *SyncValidationError) Error() string {
	if len(e.Details) == 0 {
		return "sync validation failed"
	}
	return fmt.Sprintf("sync validation failed (%d error(s)): %s", len(e.Details), strings.Join(e.Details, "; "))
}

// SyncConflictError is returned (as *SyncConflictError) by a non-dry-run sync
// when a collection with the requested name already exists and no resolution
// was given. No writes have occurred.
type SyncConflictError struct {
	ExistingID string
	Name       string
}

// Error implements the error interface.
func (e *SyncConflictError) Error() string {
	return fmt.Sprintf("sync conflict: a collection named %q already exists (id=%s); choose resolution merge, replace or copy", e.Name, e.ExistingID)
}

// -----------------------------------------------------------------
// Constants / grammar
// -----------------------------------------------------------------

const (
	syncDefaultTimeout = 30
	syncMaxTimeout     = 3600
	syncMaxFolderDepth = 32
	syncPathSep        = "\x1f" // internal folder-path key separator (never in names)
)

var (
	syncValidMethods = map[string]bool{
		"GET": true, "POST": true, "PUT": true, "PATCH": true,
		"DELETE": true, "HEAD": true, "OPTIONS": true,
	}
	syncValidBodyTypes = map[string]bool{
		"none": true, "json": true, "raw": true, "form-data": true, "urlencoded": true,
	}
	syncValidAuthTypes = map[string]bool{
		"none": true, "bearer": true, "basic": true, "apikey": true,
	}
	syncValidResolutions = map[string]bool{
		"": true, "merge": true, "replace": true, "copy": true,
	}

	// Assertion DSL grammar — must stay a subset of what
	// httpclient.EvaluateAssertions accepts (see agent_sync_test.go).
	assertStatusRe   = regexp.MustCompile(`^status == [1-5][0-9]{2}$`)
	assertHeaderRe   = regexp.MustCompile(`^header\["[^"\]]+"\] +(==|contains) +\S.*$`)
	assertBodyPathRe = regexp.MustCompile(`^body\.[^\s.\[\]*]+(\.[^\s.\[\]*]+)*$`)
)

// validateAssertionLine reports whether line is a valid test assertion in the
// Mash DSL. Accepted forms (one per line, surrounding whitespace ignored):
//
//	status == <3-digit status code>
//	header["Name"] == <value>
//	header["Name"] contains <substring>
//	body.<dot.path> exists
//	body.<dot.path> == <value>
//
// Every accepted line is guaranteed not to be reported as "Invalid assertion
// format" by httpclient.EvaluateAssertions.
func validateAssertionLine(line string) bool {
	line = strings.TrimSpace(line)
	if line == "" || strings.ContainsAny(line, "\r\n") {
		return false
	}
	switch {
	case strings.HasPrefix(line, "status"):
		return assertStatusRe.MatchString(line)
	case strings.HasPrefix(line, "header["):
		return assertHeaderRe.MatchString(line)
	case strings.HasPrefix(line, "body."):
		parts := strings.Fields(line)
		if len(parts) < 2 || !assertBodyPathRe.MatchString(parts[0]) {
			return false
		}
		switch parts[1] {
		case "exists":
			return len(parts) == 2
		case "==":
			return len(parts) >= 3
		}
		return false
	}
	return false
}

// -----------------------------------------------------------------
// Plan (validated, normalised payload)
// -----------------------------------------------------------------

type syncPlanFolder struct {
	key       string // unique path key (names joined by syncPathSep)
	parentKey string // "" for root-level folders
	name      string
}

type syncPlanRequest struct {
	folderKey      string // "" for root-level requests
	name           string
	method         string
	url            string
	headers        string
	params         string
	bodyType       string
	body           string
	authType       string
	authConfig     string
	timeoutSeconds int
	tests          string
}

type syncPlan struct {
	collection string
	folders    []syncPlanFolder // parents always precede children
	requests   []syncPlanRequest
	testCount  int
	warnings   []string
}

// buildSyncPlan validates and normalises the collection part of the payload.
// It performs no DB access. Returned errors are human-readable details.
func buildSyncPlan(p SyncPayload) (*syncPlan, []string) {
	plan := &syncPlan{collection: strings.TrimSpace(p.Collection), warnings: []string{}}
	var errs []string

	if plan.collection == "" {
		errs = append(errs, "collection: name must not be empty")
	}
	if !syncValidResolutions[p.Resolution] {
		errs = append(errs, fmt.Sprintf("resolution: %q is invalid (allowed: \"\", merge, replace, copy)", p.Resolution))
	}

	seenFolders := map[string]bool{}

	var walkRequests func(reqs []SyncRequest, folderKey, displayPath, loc string)
	walkRequests = func(reqs []SyncRequest, folderKey, displayPath, loc string) {
		for i, r := range reqs {
			rloc := fmt.Sprintf("%srequests[%d]", loc, i)
			pr, perrs, warns, nTests := normaliseSyncRequest(r, rloc, displayPath)
			errs = append(errs, perrs...)
			plan.warnings = append(plan.warnings, warns...)
			pr.folderKey = folderKey
			plan.requests = append(plan.requests, pr)
			plan.testCount += nTests
		}
	}

	var walkFolders func(folders []SyncFolder, parentKey, parentDisplay, loc string, depth int)
	walkFolders = func(folders []SyncFolder, parentKey, parentDisplay, loc string, depth int) {
		for i, f := range folders {
			floc := fmt.Sprintf("%sfolders[%d]", loc, i)
			name := strings.TrimSpace(f.Name)
			if depth > syncMaxFolderDepth {
				errs = append(errs, fmt.Sprintf("%s: folder nesting exceeds %d levels", floc, syncMaxFolderDepth))
				continue
			}
			if name == "" {
				errs = append(errs, fmt.Sprintf("%s: folder name must not be empty", floc))
				continue
			}
			if strings.Contains(name, syncPathSep) {
				errs = append(errs, fmt.Sprintf("%s: folder name contains an invalid control character", floc))
				continue
			}
			key := name
			display := name
			if parentKey != "" {
				key = parentKey + syncPathSep + name
				display = parentDisplay + "/" + name
			}
			// Sibling folders with the same name are merged into one folder.
			if !seenFolders[key] {
				seenFolders[key] = true
				plan.folders = append(plan.folders, syncPlanFolder{key: key, parentKey: parentKey, name: name})
			}
			walkRequests(f.Requests, key, display, floc+".")
			walkFolders(f.Folders, key, display, floc+".", depth+1)
		}
	}

	walkRequests(p.Requests, "", "", "")
	walkFolders(p.Folders, "", "", "", 1)

	return plan, errs
}

// normaliseSyncRequest applies defaults, validates the request and serialises
// its fields to the DB storage format. It returns the plan entry, validation
// errors, warnings (dropped test lines) and the number of valid test lines.
func normaliseSyncRequest(r SyncRequest, loc, folderDisplay string) (syncPlanRequest, []string, []string, int) {
	var errs, warns []string
	pr := syncPlanRequest{}

	pr.name = strings.TrimSpace(r.Name)
	if pr.name == "" {
		errs = append(errs, fmt.Sprintf("%s: request name must not be empty", loc))
	}
	label := pr.name
	if label == "" {
		label = loc
	}
	if folderDisplay != "" {
		label = folderDisplay + "/" + label
	}
	at := func(msg string, args ...interface{}) string {
		return fmt.Sprintf("%s (%s): %s", loc, label, fmt.Sprintf(msg, args...))
	}

	pr.method = strings.ToUpper(strings.TrimSpace(r.Method))
	if pr.method == "" {
		pr.method = "GET"
	}
	if !syncValidMethods[pr.method] {
		errs = append(errs, at("invalid method %q (allowed: GET, POST, PUT, PATCH, DELETE, HEAD, OPTIONS)", r.Method))
	}

	pr.url = strings.TrimSpace(r.URL)
	if pr.url == "" {
		errs = append(errs, at("url must not be empty"))
	}

	pr.headers = marshalSyncKV(r.Headers)
	pr.params = marshalSyncKV(r.Params)

	pr.bodyType = strings.ToLower(strings.TrimSpace(r.BodyType))
	if pr.bodyType == "" {
		pr.bodyType = "none"
	}
	pr.body = r.Body
	switch {
	case !syncValidBodyTypes[pr.bodyType]:
		errs = append(errs, at("invalid bodyType %q (allowed: none, json, raw, form-data, urlencoded)", r.BodyType))
	case pr.bodyType == "none":
		pr.body = ""
	case pr.bodyType == "form-data" || pr.bodyType == "urlencoded":
		if strings.TrimSpace(pr.body) == "" {
			pr.body = "[]"
		} else {
			var rows []SyncKV
			if err := json.Unmarshal([]byte(pr.body), &rows); err != nil {
				errs = append(errs, at("body for bodyType %q must be a JSON array of {key,value,enabled} objects: %v", pr.bodyType, err))
			} else {
				pr.body = marshalSyncKV(rows)
			}
		}
	}

	pr.authType = strings.ToLower(strings.TrimSpace(r.AuthType))
	if pr.authType == "" {
		pr.authType = "none"
	}
	cfg := map[string]string{}
	for k, v := range r.AuthConfig {
		cfg[k] = v
	}
	switch {
	case !syncValidAuthTypes[pr.authType]:
		errs = append(errs, at("invalid authType %q (allowed: none, bearer, basic, apikey)", r.AuthType))
	case pr.authType == "apikey":
		switch cfg["addTo"] {
		case "":
			cfg["addTo"] = "header"
		case "header", "query":
		default:
			errs = append(errs, at("authConfig.addTo %q is invalid (allowed: header, query)", cfg["addTo"]))
		}
	}
	cfgJSON, _ := json.Marshal(cfg) // map[string]string never fails
	pr.authConfig = string(cfgJSON)

	switch {
	case r.TimeoutSeconds == 0:
		pr.timeoutSeconds = syncDefaultTimeout
	case r.TimeoutSeconds < 0 || r.TimeoutSeconds > syncMaxTimeout:
		errs = append(errs, at("timeoutSeconds %d is out of range (1-%d)", r.TimeoutSeconds, syncMaxTimeout))
	default:
		pr.timeoutSeconds = r.TimeoutSeconds
	}

	// Scripts run with network access (doRequest) and can read every
	// environment variable (mp.env.get), yet the user never sees them in the
	// dry-run summary they confirm. Sync therefore never writes scripts; merge
	// keeps whatever scripts the user set on matched requests.
	if strings.TrimSpace(r.PreScript) != "" {
		errs = append(errs, at("preScript is not supported by sync; leave it empty"))
	}
	if strings.TrimSpace(r.PostScript) != "" {
		errs = append(errs, at("postScript is not supported by sync; leave it empty"))
	}

	warnPrefix := pr.name
	if folderDisplay != "" {
		warnPrefix = folderDisplay + "/" + pr.name
	}
	var valid []string
	for _, entry := range r.Tests {
		for _, line := range strings.Split(entry, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if validateAssertionLine(line) {
				valid = append(valid, line)
			} else {
				warns = append(warns, fmt.Sprintf("%s: dropped invalid test: %s", warnPrefix, line))
			}
		}
	}
	pr.tests = strings.Join(valid, "\n")

	return pr, errs, warns, len(valid)
}

// marshalSyncKV serialises rows to the DB JSON format ([{key,value,enabled}]),
// defaulting enabled to true and dropping rows with neither key nor value.
func marshalSyncKV(rows []SyncKV) string {
	out := make([]kvEntry, 0, len(rows))
	for _, r := range rows {
		if strings.TrimSpace(r.Key) == "" && r.Value == "" {
			continue
		}
		enabled := true
		if r.Enabled != nil {
			enabled = *r.Enabled
		}
		out = append(out, kvEntry{Key: strings.TrimSpace(r.Key), Value: r.Value, Enabled: enabled})
	}
	b, _ := json.Marshal(out) // []kvEntry never fails
	return string(b)
}

// -----------------------------------------------------------------
// Environment preview
// -----------------------------------------------------------------

type syncEnvPlan struct {
	id         string // "" when it must be created
	name       string
	exists     bool
	create     bool
	setActive  bool
	toSet      []SyncVariable
	skipped    []string
	needsCrypt bool
}

// planSyncEnvironment resolves the target environment (read-only) and decides
// which variables would be set or skipped.
func planSyncEnvironment(e *SyncEnvironment) (*syncEnvPlan, []string, error) {
	if e == nil {
		return nil, nil, nil
	}
	var errs []string
	ep := &syncEnvPlan{setActive: e.SetActive, skipped: []string{}}

	id := strings.TrimSpace(e.ID)
	name := strings.TrimSpace(e.Name)

	seen := map[string]bool{}
	for i, v := range e.Variables {
		k := strings.TrimSpace(v.Key)
		switch {
		case k == "":
			errs = append(errs, fmt.Sprintf("environment.variables[%d]: key must not be empty", i))
			continue
		case strings.ContainsAny(k, "{} \t\r\n"):
			errs = append(errs, fmt.Sprintf("environment.variables[%d]: key %q must not contain braces or whitespace", i, k))
			continue
		case seen[k]:
			errs = append(errs, fmt.Sprintf("environment.variables[%d]: duplicate key %q", i, k))
			continue
		}
		seen[k] = true
	}

	if id == "" && name == "" {
		errs = append(errs, "environment: id or name is required")
		return nil, errs, nil
	}

	envs, err := db.ListEnvironments()
	if err != nil {
		return nil, nil, fmt.Errorf("sync: list environments: %w", err)
	}
	var found *db.Environment
	if id != "" {
		for i := range envs {
			if envs[i].ID == id {
				found = &envs[i]
				break
			}
		}
		if found == nil {
			errs = append(errs, fmt.Sprintf("environment: no environment with id %q", id))
			return nil, errs, nil
		}
	} else {
		for i := range envs {
			if strings.EqualFold(envs[i].Name, name) {
				found = &envs[i]
				break
			}
		}
		if found == nil && !e.Create {
			errs = append(errs, fmt.Sprintf("environment: no environment named %q (set create:true to create it)", name))
			return nil, errs, nil
		}
	}
	if len(errs) > 0 {
		return nil, errs, nil
	}

	existingKeys := map[string]bool{}
	if found != nil {
		ep.id, ep.name, ep.exists = found.ID, found.Name, true
		vars, err := db.GetVariables(found.ID, nil)
		if err != nil {
			return nil, nil, fmt.Errorf("sync: list variables: %w", err)
		}
		for _, v := range vars {
			existingKeys[v.Key] = true
		}
	} else {
		ep.name, ep.create = name, true
	}

	for _, v := range e.Variables {
		k := strings.TrimSpace(v.Key)
		if existingKeys[k] {
			ep.skipped = append(ep.skipped, k)
			continue
		}
		ep.toSet = append(ep.toSet, SyncVariable{Key: k, Value: v.Value, Secret: v.Secret})
		if v.Secret {
			ep.needsCrypt = true
		}
	}
	return ep, nil, nil
}

func (ep *syncEnvPlan) info(created bool) *SyncEnvironmentInfo {
	set := make([]string, 0, len(ep.toSet))
	for _, v := range ep.toSet {
		set = append(set, v.Key)
	}
	return &SyncEnvironmentInfo{
		ID:               ep.id,
		Name:             ep.name,
		Exists:           ep.exists,
		Created:          created,
		VariablesSet:     set,
		VariablesSkipped: append([]string{}, ep.skipped...),
	}
}

// -----------------------------------------------------------------
// Collection preview (merge matching)
// -----------------------------------------------------------------

// syncCollectionPlan maps the payload onto the target collection.
type syncCollectionPlan struct {
	mode          string            // "create" | "merge" | "replace" | "copy"
	targetName    string            // name of the collection written to
	existing      *db.Collection    // collection with the requested name, if any
	folderIDs     map[string]string // folder path key -> existing folder id (merge only)
	matches       []string          // per plan request: existing request id to update, or ""
	existingOrder map[string][]string
	deleted       int
	// keptScripts holds the pre/post scripts of matched requests (merge only).
	// Sync never writes scripts, so an update keeps the user's own.
	keptScripts map[string]syncScripts
}

type syncScripts struct {
	pre, post string
}

func syncFolderKey(id string, byID map[string]db.Folder, memo map[string]string, depth int) string {
	if k, ok := memo[id]; ok {
		return k
	}
	f, ok := byID[id]
	if !ok || depth > 256 {
		return ""
	}
	key := f.Name
	if f.ParentFolderID != nil && *f.ParentFolderID != "" {
		parent := syncFolderKey(*f.ParentFolderID, byID, memo, depth+1)
		if parent == "" {
			return ""
		}
		key = parent + syncPathSep + f.Name
	}
	memo[id] = key
	return key
}

func requestMatchKey(method, url string) string {
	return strings.ToUpper(strings.TrimSpace(method)) + " " + strings.TrimSpace(url)
}

// planSyncMerge indexes the existing collection and matches payload folders
// and requests against it.
func planSyncMerge(cp *syncCollectionPlan, plan *syncPlan) error {
	colID := cp.existing.ID
	folders, err := db.ListFolders(colID)
	if err != nil {
		return fmt.Errorf("sync: list folders: %w", err)
	}
	reqs, err := db.ListRequests(colID)
	if err != nil {
		return fmt.Errorf("sync: list requests: %w", err)
	}

	byID := map[string]db.Folder{}
	for _, f := range folders {
		byID[f.ID] = f
	}
	memo := map[string]string{}
	for _, f := range folders { // ordered by created_at: first one wins on duplicates
		key := syncFolderKey(f.ID, byID, memo, 0)
		if key == "" {
			continue
		}
		if _, dup := cp.folderIDs[key]; !dup {
			cp.folderIDs[key] = f.ID
		}
	}

	byKey := map[string][]string{}
	scripts := map[string]syncScripts{}
	for _, r := range reqs {
		k := requestMatchKey(r.Method, r.URL)
		byKey[k] = append(byKey[k], r.ID)
		scripts[r.ID] = syncScripts{pre: r.PreScript, post: r.PostScript}
		fid := ""
		if r.FolderID != nil {
			fid = *r.FolderID
		}
		cp.existingOrder[fid] = append(cp.existingOrder[fid], r.ID)
	}
	used := map[string]bool{}
	for i, pr := range plan.requests {
		for _, id := range byKey[requestMatchKey(pr.method, pr.url)] {
			if !used[id] {
				used[id] = true
				cp.matches[i] = id
				cp.keptScripts[id] = scripts[id]
				break
			}
		}
	}
	return nil
}

// copyCollectionName returns "<name> (copy)", "<name> (copy 2)", ... — the
// first variant not already used by a collection.
func copyCollectionName(name string, cols []db.Collection) string {
	taken := map[string]bool{}
	for _, c := range cols {
		taken[c.Name] = true
	}
	candidate := name + " (copy)"
	for n := 2; taken[candidate]; n++ {
		candidate = fmt.Sprintf("%s (copy %d)", name, n)
	}
	return candidate
}

// -----------------------------------------------------------------
// Entry point
// -----------------------------------------------------------------

// runSync validates p and either previews (p.DryRun) or applies it.
// encKey is the app's AES-256 key, used to encrypt secret variables.
//
// Errors:
//   - *SyncValidationError: payload invalid, nothing written.
//   - *SyncConflictError: collection exists, resolution "" and not a dry-run;
//     nothing written.
//   - any other error: internal failure (DB / encryption).
func runSync(p SyncPayload, encKey []byte) (SyncResult, error) {
	// ---- 1. Validate (read-only) ----
	plan, errs := buildSyncPlan(p)
	envPlan, envErrs, err := planSyncEnvironment(p.Environment)
	if err != nil {
		return SyncResult{}, err
	}
	errs = append(errs, envErrs...)
	if len(errs) > 0 {
		return SyncResult{}, &SyncValidationError{Details: errs}
	}

	cols, err := db.ListCollections()
	if err != nil {
		return SyncResult{}, fmt.Errorf("sync: list collections: %w", err)
	}

	cp := &syncCollectionPlan{
		mode:          "create",
		targetName:    plan.collection,
		folderIDs:     map[string]string{},
		matches:       make([]string, len(plan.requests)),
		existingOrder: map[string][]string{},
		keptScripts:   map[string]syncScripts{},
	}
	for i := range cols {
		if cols[i].Name == plan.collection { // case-sensitive, same as OpenAPI import
			cp.existing = &cols[i]
			break
		}
	}

	res := SyncResult{
		DryRun:     p.DryRun,
		Collection: SyncCollectionInfo{Name: plan.collection},
		Warnings:   plan.warnings,
		Counts: SyncCounts{
			Folders:  len(plan.folders),
			Requests: len(plan.requests),
			Tests:    plan.testCount,
		},
	}

	if cp.existing != nil {
		res.Conflict = true
		res.Collection.Exists = true
		res.Collection.ID = cp.existing.ID
		res.Resolution = p.Resolution
		switch p.Resolution {
		case "":
			if !p.DryRun {
				return SyncResult{}, &SyncConflictError{ExistingID: cp.existing.ID, Name: cp.existing.Name}
			}
			cp.mode = "create" // preview as a fresh collection; caller must pick a resolution
		case "merge":
			cp.mode = "merge"
			if err := planSyncMerge(cp, plan); err != nil {
				return SyncResult{}, err
			}
		case "replace":
			cp.mode = "replace"
			old, err := db.ListRequests(cp.existing.ID)
			if err != nil {
				return SyncResult{}, fmt.Errorf("sync: list requests: %w", err)
			}
			cp.deleted = len(old)
		case "copy":
			cp.mode = "copy"
			cp.targetName = copyCollectionName(plan.collection, cols)
			res.Collection.Name = cp.targetName
		}
	}

	for _, m := range cp.matches {
		if m != "" {
			res.Counts.Updated++
		} else {
			res.Counts.Created++
		}
	}
	res.Counts.Deleted = cp.deleted

	if envPlan != nil && envPlan.needsCrypt && len(encKey) != 32 {
		return SyncResult{}, errors.New("sync: encryption key unavailable; cannot store secret variables")
	}

	// ---- 2. Dry-run: report only ----
	if p.DryRun {
		if envPlan != nil {
			res.Environment = envPlan.info(envPlan.create)
		}
		return res, nil
	}

	// ---- 3. Apply ----
	colID, createdColID, err := applySyncCollection(cp, plan)
	if err != nil {
		if createdColID != "" {
			_ = deleteCollectionDeep(createdColID) // best-effort cleanup
		}
		return SyncResult{}, err
	}

	if envPlan != nil {
		info, err := applySyncEnvironment(envPlan, encKey)
		if err != nil {
			if createdColID != "" {
				_ = deleteCollectionDeep(createdColID) // best-effort cleanup
			}
			return SyncResult{}, err
		}
		res.Environment = info
	}

	// Replace: drop the old collection only once everything else succeeded.
	if cp.mode == "replace" {
		if err := deleteCollectionDeep(cp.existing.ID); err != nil {
			return SyncResult{}, fmt.Errorf("sync: delete replaced collection: %w", err)
		}
	}

	res.Collection.ID = colID
	return res, nil
}

// applySyncCollection writes folders and requests. It returns the target
// collection id and, when a new collection was created, its id for cleanup.
func applySyncCollection(cp *syncCollectionPlan, plan *syncPlan) (colID, createdColID string, err error) {
	if cp.mode == "merge" {
		colID = cp.existing.ID
	} else {
		colID = uuid.New().String()
		if _, err := db.InsertCollection(colID, cp.targetName); err != nil {
			return "", "", fmt.Errorf("sync: insert collection: %w", err)
		}
		createdColID = colID
	}

	// Folders: parents precede children in plan.folders.
	folderIDs := map[string]string{}
	for k, v := range cp.folderIDs {
		folderIDs[k] = v
	}
	for _, f := range plan.folders {
		if _, ok := folderIDs[f.key]; ok {
			continue
		}
		parentID := ""
		if f.parentKey != "" {
			parentID = folderIDs[f.parentKey]
		}
		fid := uuid.New().String()
		if _, err := db.InsertFolder(fid, colID, parentID, f.name); err != nil {
			return colID, createdColID, fmt.Errorf("sync: insert folder %q: %w", f.name, err)
		}
		folderIDs[f.key] = fid
	}

	// Requests.
	newOrder := map[string][]string{} // folder id -> newly created request ids, in payload order
	for i, pr := range plan.requests {
		rid := cp.matches[i]
		if rid == "" {
			fid := ""
			if pr.folderKey != "" {
				fid = folderIDs[pr.folderKey]
			}
			rid = uuid.New().String()
			if _, err := db.InsertRequestInFolder(rid, colID, fid, pr.name); err != nil {
				return colID, createdColID, fmt.Errorf("sync: insert request %q: %w", pr.name, err)
			}
			newOrder[fid] = append(newOrder[fid], rid)
		} else if err := db.RenameRequest(rid, pr.name); err != nil {
			return colID, createdColID, fmt.Errorf("sync: rename request %q: %w", pr.name, err)
		}
		kept := cp.keptScripts[rid] // zero value (no scripts) for new requests
		if err := db.UpdateRequest(
			rid, pr.method, pr.url, pr.headers, pr.params, pr.bodyType, pr.body,
			pr.authType, pr.authConfig, pr.timeoutSeconds, pr.tests, kept.pre, kept.post,
		); err != nil {
			return colID, createdColID, fmt.Errorf("sync: update request %q: %w", pr.name, err)
		}
	}

	// Ordering: keep existing requests first, append new ones in payload order.
	for fid, ids := range newOrder {
		ordered := append(append([]string{}, cp.existingOrder[fid]...), ids...)
		if err := db.ReorderRequests(fid, ordered); err != nil {
			return colID, createdColID, fmt.Errorf("sync: order requests: %w", err)
		}
	}
	return colID, createdColID, nil
}

// applySyncEnvironment creates the environment if needed, adds missing
// variables (encrypting secrets) and activates it when requested.
func applySyncEnvironment(ep *syncEnvPlan, encKey []byte) (*SyncEnvironmentInfo, error) {
	created := false
	if ep.create {
		id := uuid.New().String()
		if _, err := db.InsertEnvironment(id, ep.name); err != nil {
			return nil, fmt.Errorf("sync: create environment %q: %w", ep.name, err)
		}
		ep.id = id
		created = true
	}
	cleanup := func() {
		if created {
			_ = db.DeleteEnvironment(ep.id)
		}
	}

	for _, v := range ep.toSet {
		value := v.Value
		if v.Secret {
			enc, err := encryption.EncryptValue(v.Value, encKey)
			if err != nil {
				cleanup()
				return nil, fmt.Errorf("sync: encrypt variable %q: %w", v.Key, err)
			}
			value = enc
		}
		if _, err := db.SetVariable(ep.id, v.Key, value, v.Secret); err != nil {
			cleanup()
			return nil, fmt.Errorf("sync: set variable %q: %w", v.Key, err)
		}
	}

	if ep.setActive {
		if err := db.SetSetting("active_environment_id", ep.id); err != nil {
			cleanup()
			return nil, fmt.Errorf("sync: set active environment: %w", err)
		}
	}
	return ep.info(created), nil
}

// deleteCollectionDeep removes a collection along with its requests and
// folders in a single transaction, so it does not depend on the connection
// having foreign-key cascades enabled and never leaves a half-deleted tree.
func deleteCollectionDeep(id string) error {
	tx, err := db.DB.Begin()
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit

	if _, err := tx.Exec(`DELETE FROM requests WHERE collection_id = ?`, id); err != nil {
		return fmt.Errorf("delete requests: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM folders WHERE collection_id = ?`, id); err != nil {
		return fmt.Errorf("delete folders: %w", err)
	}
	res, err := tx.Exec(`DELETE FROM collections WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete collection: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("no collection with id %q", id)
	}
	return tx.Commit()
}
