package server

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	apiDefaultRateLimit  = 300
	apiDefaultRateWindow = time.Minute
	idempotencyTTL       = 24 * time.Hour
)

// --- Request ID & Structured Error Helpers ---

func newRequestID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "req_" + hex.EncodeToString(b[:])
}

func sanitizeRequestID(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) == 0 || len(raw) > 64 {
		return ""
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_'
		if !ok {
			return ""
		}
	}
	return raw
}

func inferErrorCode(status int, msg string) string {
	low := strings.ToLower(msg)
	switch status {
	case http.StatusBadRequest:
		return "invalid_request"
	case http.StatusUnauthorized:
		if strings.Contains(low, "token") {
			return "invalid_token"
		}
		return "unauthorized"
	case http.StatusForbidden:
		if strings.Contains(low, "scope") {
			return "insufficient_scope"
		}
		return "forbidden"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusConflict:
		if strings.Contains(low, "slot") || strings.Contains(low, "book") || strings.Contains(low, "busy") {
			return "slot_unavailable"
		}
		if strings.Contains(low, "idempotency") {
			return "idempotency_conflict"
		}
		return "conflict"
	case http.StatusTooManyRequests:
		return "rate_limited"
	case http.StatusServiceUnavailable:
		return "service_unavailable"
	default:
		if status >= 500 {
			return "internal_error"
		}
		return "error"
	}
}

func writeErrCode(w http.ResponseWriter, status int, code, msg string) {
	payload := map[string]string{
		"error":      msg,
		"error_code": code,
	}
	if reqID := w.Header().Get("X-Request-Id"); reqID != "" {
		payload["request_id"] = reqID
	}
	writeJSON(w, status, payload)
}

// --- Per-principal / per-IP API Rate Limiter ---

type apiRateLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	entries map[string][]int64
}

func newAPIRateLimiter(limit int, window time.Duration) *apiRateLimiter {
	return &apiRateLimiter{
		limit:   limit,
		window:  window,
		entries: make(map[string][]int64),
	}
}

func (l *apiRateLimiter) check(key string, now time.Time) (allowed bool, limit int, remaining int, resetUnix int64, retryAfter int) {
	if l == nil || l.limit <= 0 {
		return true, 0, 0, 0, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	nowNS := now.UTC().UnixNano()
	windowNS := l.window.Nanoseconds()
	cutoff := nowNS - windowNS
	ts := l.entries[key]
	kept := ts[:0]
	for _, t := range ts {
		if t > cutoff {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.limit {
		l.entries[key] = kept
		resetNS := kept[0] + windowNS
		retry := int((resetNS-nowNS)/int64(time.Second)) + 1
		if retry < 1 {
			retry = 1
		}
		return false, l.limit, 0, resetNS / int64(time.Second), retry
	}
	kept = append(kept, nowNS)
	l.entries[key] = kept
	rem := l.limit - len(kept)
	resetNS := kept[0] + windowNS
	return true, l.limit, rem, resetNS / int64(time.Second), 0
}

func apiRateBucketKey(r *http.Request) string {
	if authz := strings.TrimSpace(r.Header.Get("Authorization")); authz != "" {
		sum := sha256.Sum256([]byte(authz))
		return "auth:" + hex.EncodeToString(sum[:12])
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		if parts := strings.Split(xff, ","); len(parts) > 0 {
			return "ip:" + strings.TrimSpace(parts[0])
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return "ip:" + host
	}
	return "ip:" + r.RemoteAddr
}

// SetAPIRateLimit configures the per-principal/per-IP rate limit on /api/v1/* routes.
func (s *Server) SetAPIRateLimit(limit int, window time.Duration) {
	s.apiLimiter = newAPIRateLimiter(limit, window)
}

// --- Idempotency-Key Support ---

type idempotencyEntry struct {
	bodyHash    string
	statusCode  int
	contentType string
	response    []byte
	expiresAt   time.Time
}

type idempotencyStore struct {
	mu      sync.Mutex
	entries map[string]idempotencyEntry
}

func newIdempotencyStore() *idempotencyStore {
	return &idempotencyStore{entries: make(map[string]idempotencyEntry)}
}

func (is *idempotencyStore) get(key string, now time.Time) (idempotencyEntry, bool) {
	is.mu.Lock()
	defer is.mu.Unlock()
	ent, ok := is.entries[key]
	if !ok {
		return idempotencyEntry{}, false
	}
	if !now.Before(ent.expiresAt) {
		delete(is.entries, key)
		return idempotencyEntry{}, false
	}
	return ent, true
}

func (is *idempotencyStore) put(key string, ent idempotencyEntry, now time.Time) {
	is.mu.Lock()
	defer is.mu.Unlock()
	if len(is.entries) > 4096 {
		for k, v := range is.entries {
			if !now.Before(v.expiresAt) {
				delete(is.entries, k)
			}
		}
	}
	is.entries[key] = ent
}

type captureResponseWriter struct {
	http.ResponseWriter
	status int
	buf    bytes.Buffer
}

func (c *captureResponseWriter) WriteHeader(code int) {
	c.status = code
	c.ResponseWriter.WriteHeader(code)
}

func (c *captureResponseWriter) Write(p []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	c.buf.Write(p)
	return c.ResponseWriter.Write(p)
}

func isIdempotentRoute(method, path string) bool {
	if method != http.MethodPost {
		return false
	}
	if path == "/api/v1/bookings" || path == "/api/v1/events" {
		return true
	}
	if strings.HasPrefix(path, "/api/v1/public/events/") && strings.HasSuffix(path, "/bookings") {
		return true
	}
	if strings.HasPrefix(path, "/api/v1/public/routing/") && strings.HasSuffix(path, "/submit") {
		return true
	}
	return false
}

func (s *Server) serveWithIdempotency(w http.ResponseWriter, r *http.Request, next http.Handler) {
	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if idemKey == "" || !isIdempotentRoute(r.Method, r.URL.Path) || s.idempotency == nil {
		next.ServeHTTP(w, r)
		return
	}
	if len(idemKey) > 128 {
		writeErrCode(w, http.StatusBadRequest, "invalid_request", "Idempotency-Key must be at most 128 characters")
		return
	}

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_request", "failed to read request body")
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(rawBody))
	sum := sha256.Sum256(rawBody)
	bodyHash := hex.EncodeToString(sum[:])

	cacheKey := apiRateBucketKey(r) + "|" + r.Method + "|" + r.URL.Path + "|" + idemKey
	now := s.nowFunc()
	if ent, ok := s.idempotency.get(cacheKey, now); ok {
		if ent.bodyHash != bodyHash {
			writeErrCode(w, http.StatusConflict, "idempotency_conflict", "Idempotency-Key was already used with a different request payload")
			return
		}
		if ent.contentType != "" {
			w.Header().Set("Content-Type", ent.contentType)
		}
		w.Header().Set("Idempotent-Replayed", "true")
		w.WriteHeader(ent.statusCode)
		_, _ = w.Write(ent.response)
		return
	}

	cw := &captureResponseWriter{ResponseWriter: w}
	next.ServeHTTP(cw, r)
	if cw.status >= 200 && cw.status < 500 {
		s.idempotency.put(cacheKey, idempotencyEntry{
			bodyHash:    bodyHash,
			statusCode:  cw.status,
			contentType: w.Header().Get("Content-Type"),
			response:    append([]byte(nil), cw.buf.Bytes()...),
			expiresAt:   now.Add(idempotencyTTL),
		}, now)
	}
}

// --- Cursor Pagination Helpers ---

type pageCursorPayload struct {
	Offset int `json:"o"`
}

func encodePageCursor(offset int) string {
	raw, _ := json.Marshal(pageCursorPayload{Offset: offset})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodePageCursor(raw string) (int, bool) {
	if strings.TrimSpace(raw) == "" {
		return 0, true
	}
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(raw))
	if err != nil {
		return 0, false
	}
	var p pageCursorPayload
	if err := json.Unmarshal(decoded, &p); err != nil || p.Offset < 0 {
		return 0, false
	}
	return p.Offset, true
}

func parsePagination(r *http.Request, defaultLimit, maxLimit int) (limit int, offset int, requested bool, errMsg string) {
	rawLimit := strings.TrimSpace(r.URL.Query().Get("limit"))
	rawCursor := strings.TrimSpace(r.URL.Query().Get("cursor"))
	requested = rawLimit != "" || rawCursor != ""

	limit = defaultLimit
	if rawLimit != "" {
		n, err := strconv.Atoi(rawLimit)
		if err != nil || n < 1 {
			return 0, 0, requested, "limit must be a positive integer"
		}
		if n > maxLimit {
			n = maxLimit
		}
		limit = n
	}

	off, ok := decodePageCursor(rawCursor)
	if !ok {
		return 0, 0, requested, "invalid cursor"
	}
	return limit, off, requested, ""
}

func paginateSlice[T any](items []T, limit, offset int, requested bool) (page []T, nextCursor string, hasMore bool) {
	if items == nil {
		return []T{}, "", false
	}
	if !requested {
		return items, "", false
	}
	if offset >= len(items) {
		return []T{}, "", false
	}
	end := offset + limit
	if end < len(items) {
		return items[offset:end], encodePageCursor(end), true
	}
	return items[offset:], "", false
}
