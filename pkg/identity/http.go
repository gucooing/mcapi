package identity

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"
)

const RequestIDHeader = "x-request-id"

func NewRequestID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}

// IsInternalHeader defines the reserved identity namespace at external boundaries.
func IsInternalHeader(name string) bool {
	name = strings.ToLower(name)
	if strings.HasPrefix(name, "x-gateapi-") || strings.HasPrefix(name, "x-internal-") ||
		strings.HasPrefix(name, "x-service-") || strings.HasPrefix(name, "x-subject-") {
		return true
	}
	switch name {
	case "x-service", "x-user-id", "x-admin-id", "x-session-id", "x-key-id", RequestIDHeader:
		return true
	default:
		return false
	}
}

// HTTPBoundary starts a fresh request identity and removes untrusted internal
// headers. External Authorization/API keys remain available to the owning
// application's authenticator. No subject is authenticated by this middleware.
func HTTPBoundary(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := NewRequestID()
		if err != nil {
			http.Error(w, "request identity unavailable", http.StatusInternalServerError)
			return
		}
		ctx := context.WithValue(r.Context(), subjectKey{}, Subject{})
		r = r.Clone(WithRequestID(ctx, id))
		for name := range r.Header {
			if IsInternalHeader(name) {
				delete(r.Header, name)
			}
		}
		for name := range r.Trailer {
			if IsInternalHeader(name) {
				delete(r.Trailer, name)
			}
		}
		r.Header.Set(RequestIDHeader, id)
		w.Header().Set(RequestIDHeader, id)
		next.ServeHTTP(w, r)
	})
}
