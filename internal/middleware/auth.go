package middleware

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"dolfin/internal/enbase"
)

const (
	AuthTableName        = "auth_users"
	passwordHashScheme   = "pbkdf2-sha256"
	passwordHashIters    = 100000
	passwordSaltBytes    = 16
)

var (
	// ErrInvalidCredentials is returned when email lookup or password verification fails.
	ErrInvalidCredentials = errors.New("middleware: invalid email or password")

	// authSystemSession isolates credential storage inside enbase so regular user
	// sessions cannot query or decrypt password hashes.
	authSystemSession = enbase.Session{
		UserID:   "__auth__",
		TenantID: "__system__",
		Token:    "internal-auth-scope",
	}
)

// FailureAction captures DOL's `.onFail(msg).logAudit(audit).forwardToElement(el)`
// short-circuit outcome so compiled handlers render user feedback without reload.
type FailureAction struct {
	ElementID string
	Message   string
}

// HashPassword computes a salted PBKDF2-HMAC-SHA256 hash using Go stdlib only.
func HashPassword(rawPassword string) (string, error) {
	if rawPassword == "" {
		return "", errors.New("middleware: password cannot be empty")
	}
	salt := make([]byte, passwordSaltBytes)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return "", fmt.Errorf("middleware: generate salt failed: %w", err)
	}
	dk := pbkdf2SHA256([]byte(rawPassword), salt, passwordHashIters, sha256.Size)
	return fmt.Sprintf(
		"%s:%d:%s:%s",
		passwordHashScheme,
		passwordHashIters,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(dk),
	), nil
}

// VerifyPassword compares rawPassword against an encoded HashPassword string
// in constant time.
func VerifyPassword(rawPassword, encoded string) bool {
	parts := strings.Split(encoded, ":")
	if len(parts) != 4 || parts[0] != passwordHashScheme {
		return false
	}
	iters, err := strconv.Atoi(parts[1])
	if err != nil || iters < 1000 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(salt) < 8 {
		return false
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(expected) == 0 {
		return false
	}
	actual := pbkdf2SHA256([]byte(rawPassword), salt, iters, len(expected))
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

// RegisterUser hashes rawPassword and stores the credential record inside
// enbase's auth_users table under the isolated system auth scope.
func RegisterUser(eng *enbase.Engine, tenantID, userID, email, rawPassword string) error {
	if eng == nil {
		return errors.New("middleware: enbase engine is required")
	}
	normEmail := strings.ToLower(strings.TrimSpace(email))
	if normEmail == "" || strings.TrimSpace(userID) == "" || strings.TrimSpace(tenantID) == "" {
		return errors.New("middleware: tenantID, userID, and email are required")
	}

	hash, err := HashPassword(rawPassword)
	if err != nil {
		return err
	}

	view, err := eng.Decrypt(authSystemSession)
	if err != nil {
		return err
	}
	return view.Insert(AuthTableName, map[string]string{
		"id":           userID,
		"tenantId":     tenantID,
		"email":        normEmail,
		"passwordHash": hash,
	})
}

// Authenticate realizes `md.authenticate(en, userEmail, rawPassword)` by verifying
// credentials against enbase and issuing a signed enbase.Session on success.
func (m *Manager) Authenticate(eng *enbase.Engine, email, rawPassword string) (enbase.Session, error) {
	if eng == nil {
		return enbase.Session{}, errors.New("middleware: enbase engine is required")
	}
	normEmail := strings.ToLower(strings.TrimSpace(email))
	if normEmail == "" || rawPassword == "" {
		return enbase.Session{}, ErrInvalidCredentials
	}

	view, err := eng.Decrypt(authSystemSession)
	if err != nil {
		return enbase.Session{}, err
	}

	storedHash, err := view.Table(AuthTableName).Column("passwordHash").Where("email", normEmail).Scalar()
	if err != nil {
		if errors.Is(err, enbase.ErrEmpty) {
			return enbase.Session{}, ErrInvalidCredentials
		}
		return enbase.Session{}, err
	}

	if !VerifyPassword(rawPassword, storedHash) {
		return enbase.Session{}, ErrInvalidCredentials
	}

	userID, err := view.Table(AuthTableName).Column("id").Where("email", normEmail).Scalar()
	if err != nil {
		return enbase.Session{}, err
	}
	tenantID, err := view.Table(AuthTableName).Column("tenantId").Where("email", normEmail).Scalar()
	if err != nil {
		return enbase.Session{}, err
	}

	session, err := m.IssueSession(userID, tenantID)
	if err != nil {
		return enbase.Session{}, err
	}
	eng.RecordAudit(enbase.AuditEvent{
		Action:  "AUTH_OK",
		Scope:   tenantID + ":" + userID,
		Table:   AuthTableName,
		Message: "authenticated user session issued",
	})
	return session, nil
}

// AuthenticateOrFail implements DOL's chained auth failure pipeline:
//
//	md.authenticate(en, userEmail, rawPassword)
//	     .onFail(userMessage)
//	     .logAudit(auditMessage)
//	     .forwardToElement(targetElement)
//
// On credential failure it records an AUTH_FAILED audit event (never logging
// rawPassword) and returns a non-nil FailureAction so downstream steps halt.
func (m *Manager) AuthenticateOrFail(
	eng *enbase.Engine,
	email, rawPassword, userMessage, auditMessage, targetElement string,
) (enbase.Session, *FailureAction, error) {
	session, err := m.Authenticate(eng, email, rawPassword)
	if err == nil {
		return session, nil, nil
	}
	if errors.Is(err, ErrInvalidCredentials) {
		if eng != nil {
			eng.RecordAudit(enbase.AuditEvent{
				Action:  "AUTH_FAILED",
				Scope:   "anonymous",
				Table:   AuthTableName,
				Column:  targetElement,
				Message: auditMessage,
			})
		}
		return enbase.Session{}, &FailureAction{
			ElementID: targetElement,
			Message:   userMessage,
		}, nil
	}
	return enbase.Session{}, nil, err
}

// pbkdf2SHA256 implements RFC 2898 PBKDF2 with HMAC-SHA256 using Go stdlib only.
func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	hashLen := sha256.Size
	numBlocks := (keyLen + hashLen - 1) / hashLen
	dk := make([]byte, 0, numBlocks*hashLen)

	var blockIdx [4]byte
	for block := 1; block <= numBlocks; block++ {
		blockIdx[0] = byte(block >> 24)
		blockIdx[1] = byte(block >> 16)
		blockIdx[2] = byte(block >> 8)
		blockIdx[3] = byte(block)

		prf := hmac.New(sha256.New, password)
		prf.Write(salt)
		prf.Write(blockIdx[:])
		u := prf.Sum(nil)

		t := make([]byte, len(u))
		copy(t, u)

		for i := 1; i < iter; i++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(nil)
			for j := range t {
				t[j] ^= u[j]
			}
		}
		dk = append(dk, t...)
	}
	return dk[:keyLen]
}
