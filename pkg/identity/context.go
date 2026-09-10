package identity

import (
	"context"
	"errors"
	"net"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SubjectType identifies the kind of verified actor. Applications own its policy.
type SubjectType string

const (
	TypeUser    SubjectType = "user"
	TypeAdmin   SubjectType = "admin"
	TypeAPIKey  SubjectType = "api_key"
	TypeService SubjectType = "service"
)

// Subject contains only verified, request-scoped identity, never external tokens.
// All fields are values; storing and retrieving a Subject cannot mutate another context.
type Subject struct {
	SubjectType SubjectType `json:"subject_type"`
	ID          string      `json:"id"`
	SessionID   string      `json:"session_id,omitempty"`
	KeyID       string      `json:"key_id,omitempty"`
	RequestID   string      `json:"request_id"`
}

type subjectKey struct{}
type requestIDKey struct{}

// WithSubject is called only after authentication or internal credential verification.
// It does not authenticate the supplied value or grant resource permissions.
func WithSubject(ctx context.Context, subject Subject) context.Context {
	if subject.RequestID == "" {
		subject.RequestID = RequestID(ctx)
	}
	ctx = context.WithValue(ctx, requestIDKey{}, subject.RequestID)
	return context.WithValue(ctx, subjectKey{}, subject)
}

func FromContext(ctx context.Context) (Subject, bool) {
	subject, ok := ctx.Value(subjectKey{}).(Subject)
	return subject, ok && subject.SubjectType != "" && subject.ID != ""
}

func WithRequestID(ctx context.Context, requestID string) context.Context {
	if subject, ok := FromContext(ctx); ok {
		subject.RequestID = requestID
		ctx = context.WithValue(ctx, subjectKey{}, subject)
	}
	return context.WithValue(ctx, requestIDKey{}, requestID)
}

func RequestID(ctx context.Context) string {
	requestID, _ := ctx.Value(requestIDKey{}).(string)
	return requestID
}

// ValidateServiceDNS requires a concrete, canonical DNS identity, without wildcards
// or IP literals. Each service certificate must contain exactly this one DNS SAN.
func ValidateServiceDNS(name string) error {
	if name == "" || len(name) > 253 || net.ParseIP(name) != nil {
		return errors.New("identity: invalid service DNS name")
	}
	for _, label := range strings.Split(name, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return errors.New("identity: invalid service DNS label")
		}
		for _, c := range label {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return errors.New("identity: service DNS must use lowercase letters, digits and hyphens")
			}
		}
	}
	return nil
}

func validateSubject(subject Subject) error {
	switch subject.SubjectType {
	case TypeUser, TypeAdmin, TypeAPIKey, TypeService:
	default:
		return errors.New("identity: unknown subject type")
	}
	if subject.ID == "" || subject.RequestID == "" {
		return errors.New("identity: subject type, ID and request ID are required")
	}
	for _, value := range []string{string(subject.SubjectType), subject.ID, subject.SessionID, subject.KeyID, subject.RequestID} {
		if len(value) > 256 || !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) {
			return errors.New("identity: invalid subject field")
		}
	}
	return nil
}
