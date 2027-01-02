package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// decodeOptionalInstanceRequest decodes an optional JSON body onto a copy of
// base. The results are (instance, decoded, ok): an empty body returns base
// with decoded=false, a malformed body writes a 400 response and returns
// ok=false. Shared by the TrueNAS and VMware connection handlers.
func decodeOptionalInstanceRequest[T any](w http.ResponseWriter, r *http.Request, base T) (T, bool, bool) {
	var zero T
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)
	defer r.Body.Close()

	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_request", "Invalid request body", map[string]string{"error": err.Error()})
		return zero, false, false
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return base, false, true
	}

	instance := base
	if err := json.Unmarshal(body, &instance); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_request", "Invalid request body", map[string]string{"error": err.Error()})
		return zero, false, false
	}

	return instance, true, true
}

// Saved passwords and API keys may be kept while editing the same address, but
// must never follow an address edit. Otherwise a caller who cannot read a
// credential could have it sent to a server of their choice.
var (
	errTrueNASAddressNeedsSecret = errors.New("Changing the connection address requires entering the password or API key again")
	errVMwareAddressNeedsSecret  = errors.New("Changing the connection address requires entering the password again")
)

// dialablePlatformAddress checks the parts of a resolved address that its
// platform client leaves to the connection attempt.
func dialablePlatformAddress(identity string, err error) (string, error) {
	if err != nil {
		return "", err
	}
	parsed, err := url.Parse(identity)
	if err != nil || parsed.Hostname() == "" {
		return "", errors.New("host is not a valid address")
	}
	if port, err := strconv.Atoi(parsed.Port()); parsed.Port() != "" && (err != nil || port < 1 || port > 65535) {
		return "", errors.New("port must be between 1 and 65535")
	}
	return identity, nil
}

// validateNewPlatformConnection checks what only a new connection can get
// wrong: a secret copied from a response, which shows a mask in its place, an
// address that could never be dialled, and an ID that the item routes could not
// name, so that the connection could not be changed or deleted again.
func validateNewPlatformConnection(id string, maskedSecret bool, addressErr error) error {
	if maskedSecret {
		return errors.New("The password or API key is the masked placeholder that Pulse returns. Enter the real one")
	}
	if addressErr != nil {
		return addressErr
	}
	if strings.ContainsAny(id, "/%") || id == "." || id == ".." {
		return errors.New("id must not contain / or %. Leave it out and Pulse chooses one")
	}
	return nil
}

// platformConnectionEdits gives each change of the saved connections its turn.
// A change reads all connections and writes them all back, so two at the same
// time would keep only one of them.
type platformConnectionEdits struct {
	mu sync.Mutex
}

// begin reads the request body and then waits for the turn, so that a slow
// client cannot hold up other changes. Callers defer release when ok.
func (e *platformConnectionEdits) begin(w http.ResponseWriter, r *http.Request) (release func(), ok bool) {
	if r.Body != nil {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32*1024))
		if err != nil {
			writeErrorResponse(w, http.StatusBadRequest, "invalid_request", "Invalid request body", map[string]string{"error": err.Error()})
			return nil, false
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	e.mu.Lock()
	return e.mu.Unlock, true
}

// platformConnectionUpdateSpec wires the per-platform pieces of the shared
// connection-update flow. The flow itself — locate by trimmed ID, decode with
// the stored record as fallback, normalize, preserve masked secrets,
// validate, persist, respond redacted — is platform-invariant policy;
// single-sourcing it means a new platform cannot forget masked-secret
// preservation or let a saved secret follow a changed address.
type platformConnectionUpdateSpec[T any] struct {
	notFoundCode string
	saveFailCode string
	saveFailMsg  string
	id           func(T) string
	decode       func(http.ResponseWriter, *http.Request, T) (T, bool)
	setID        func(*T, string)
	normalize    func(*T)
	// masked returns the stored record with its secrets masked. Requests are
	// decoded onto it, so an omitted secret reads as one to keep.
	masked   func(T) T
	preserve func(updated *T, stored T) error
	validate func(T) error
	// destination is the address the connection makes this server dial,
	// held to the request's tenant outbound policy before saving.
	destination func(T) string
	// address reads the address the connection is saved with, or says why it
	// cannot be used.
	address  func(T) (string, error)
	redacted func(T) any
	save     func([]T) error
}

// updatePlatformConnection runs the shared platform connection update flow
// over the loaded instances for the resolved connection ID.
func updatePlatformConnection[T any](w http.ResponseWriter, r *http.Request, connectionID string, instances []T, spec platformConnectionUpdateSpec[T]) {
	index := -1
	for i := range instances {
		if strings.TrimSpace(spec.id(instances[i])) == connectionID {
			index = i
			break
		}
	}
	if index < 0 {
		writeErrorResponse(w, http.StatusNotFound, spec.notFoundCode, "Connection not found", nil)
		return
	}

	instance, ok := spec.decode(w, r, spec.masked(instances[index]))
	if !ok {
		return
	}
	spec.setID(&instance, connectionID)
	spec.normalize(&instance)
	if err := spec.preserve(&instance, instances[index]); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "validation_error", err.Error(), nil)
		return
	}
	if err := spec.validate(instance); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "validation_error", err.Error(), nil)
		return
	}
	// An unusable address is refused only when it is new, so that an old broken
	// connection can still be renamed or disabled.
	if _, err := spec.address(instance); err != nil {
		if _, storedErr := spec.address(instances[index]); storedErr == nil || spec.destination(instance) != strings.TrimSpace(spec.destination(instances[index])) {
			writeErrorResponse(w, http.StatusBadRequest, "validation_error", err.Error(), nil)
			return
		}
	}
	if refuseTenantOutboundDestination(w, r, spec.destination(instance)) {
		return
	}
	instances[index] = instance
	if err := spec.save(instances); err != nil {
		writeErrorResponse(w, http.StatusInternalServerError, spec.saveFailCode, spec.saveFailMsg, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, spec.redacted(instance))
}

// platformConnectionItemHandlers carries the per-platform handlers for the
// "/api/<platform>/connections/" item routes.
type platformConnectionItemHandlers struct {
	test    http.HandlerFunc
	preview http.HandlerFunc
	delete  http.HandlerFunc
	update  http.HandlerFunc
}

// platformConnectionItemRoute builds the shared mux handler for platform
// connection item routes: POST .../test, POST .../preview, DELETE, PUT — all
// org admin + settings:write gated; the handlers act on the request
// organization's own connections. handlers is resolved per request so late
// handler wiring and nil-service checks keep working.
func (r *Router) platformConnectionItemRoute(unavailableCode, unavailableMsg string, handlers func() *platformConnectionItemHandlers) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		h := handlers()
		if h == nil {
			writeErrorResponse(w, http.StatusServiceUnavailable, unavailableCode, unavailableMsg, nil)
			return
		}

		if req.Method == http.MethodPost && strings.HasSuffix(strings.Trim(req.URL.Path, "/"), "/test") {
			RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsWrite, h.test))(w, req)
		} else if req.Method == http.MethodPost && strings.HasSuffix(strings.Trim(req.URL.Path, "/"), "/preview") {
			RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsWrite, h.preview))(w, req)
		} else if req.Method == http.MethodDelete {
			RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsWrite, h.delete))(w, req)
		} else if req.Method == http.MethodPut {
			RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsWrite, h.update))(w, req)
		} else {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	}
}
