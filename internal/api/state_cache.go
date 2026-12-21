package api

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"strings"
	"sync"

	"github.com/rs/zerolog/log"
)

const (
	stateGzipMinBytes     = 512
	maxCachedStateTenants = 64
)

type cachedStatePayload struct {
	key     string
	rawJSON []byte
	gzOnce  sync.Once
	gzJSON  []byte
	gzErr   error
}

func (p *cachedStatePayload) gzipped() ([]byte, error) {
	p.gzOnce.Do(func() {
		var buf bytes.Buffer
		buf.Grow(len(p.rawJSON) / 5)
		zw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
		if err != nil {
			p.gzErr = err
			return
		}
		if _, err := zw.Write(p.rawJSON); err != nil {
			_ = zw.Close()
			p.gzErr = err
			return
		}
		if err := zw.Close(); err != nil {
			p.gzErr = err
			return
		}
		p.gzJSON = buf.Bytes()
	})
	return p.gzJSON, p.gzErr
}

func (r *Router) getCachedStatePayload(orgID, key string) *cachedStatePayload {
	if r == nil || key == "" {
		return nil
	}
	r.stateCacheMu.RLock()
	cached := r.stateCache[orgID]
	r.stateCacheMu.RUnlock()
	if cached == nil || cached.key != key {
		return nil
	}
	return cached
}

func (r *Router) setCachedStatePayload(orgID string, payload *cachedStatePayload) {
	if r == nil || payload == nil || payload.key == "" {
		return
	}
	r.stateCacheMu.Lock()
	defer r.stateCacheMu.Unlock()
	if r.stateCache == nil {
		r.stateCache = make(map[string]*cachedStatePayload)
	}
	if _, exists := r.stateCache[orgID]; !exists && len(r.stateCache) >= maxCachedStateTenants {
		for k := range r.stateCache {
			delete(r.stateCache, k)
			break
		}
	}
	r.stateCache[orgID] = payload
}

func (r *Router) writeStatePayload(w http.ResponseWriter, req *http.Request, payload *cachedStatePayload) {
	if payload == nil {
		return
	}
	w.Header().Add("Vary", "Accept-Encoding")
	w.Header().Set("Content-Type", "application/json")

	if len(payload.rawJSON) >= stateGzipMinBytes && requestAcceptsGzip(req.Header.Get("Accept-Encoding")) {
		if gz, err := payload.gzipped(); err == nil && len(gz) > 0 {
			w.Header().Set("Content-Encoding", "gzip")
			if _, err := w.Write(gz); err != nil {
				log.Error().Err(err).Msg("Failed to write compressed state response")
			}
			return
		}
	}

	if _, err := w.Write(payload.rawJSON); err != nil {
		log.Error().Err(err).Msg("Failed to write state response")
	}
}

func requestAcceptsGzip(header string) bool {
	for _, part := range strings.Split(strings.ToLower(header), ",") {
		token := strings.TrimSpace(part)
		name, params, hasParams := strings.Cut(token, ";")
		if strings.TrimSpace(name) != "gzip" {
			continue
		}
		if hasParams && strings.Contains(strings.ReplaceAll(params, " ", ""), "q=0") &&
			!strings.Contains(strings.ReplaceAll(params, " ", ""), "q=0.") {
			return false
		}
		return true
	}
	return false
}
