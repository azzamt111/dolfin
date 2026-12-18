package middleware

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"dolfin/internal/enbase"
)

var (
	ErrMissingSession = errors.New("middleware: missing userSession cookie or bearer token")
	ErrInvalidSession = errors.New("middleware: invalid or tampered userSession token")
	ErrExpiredSession = errors.New("middleware: expired userSession token")
)

type sessionClaims struct {
	UserID   string `json:"uid"`
	TenantID string `json:"tid"`
	IssuedAt int64  `json:"iat"`
	Expires  int64  `json:"exp"`
}

// Manager implements DOL-Fin's built-in middleware module (`import middleware as md`):
// session issuance, HMAC-SHA256 verification, authentication, and redirects.
type Manager struct {
	secret       []byte
	cookieName   string
	ttl          time.Duration
	secureCookie bool
	now          func() time.Time
}

// NewManager constructs a middleware Manager using an HMAC-SHA256 signing secret.
func NewManager(secret string, cfg Config) (*Manager, error) {
	if strings.TrimSpace(secret) == "" {
		return nil, errors.New("middleware: session secret cannot be empty")
	}
	if cfg.CookieName == "" {
		cfg.CookieName = DefaultCookieName
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = DefaultSessionTTL
	}
	return &Manager{
		secret:       []byte(secret),
		cookieName:   cfg.CookieName,
		ttl:          cfg.SessionTTL,
		secureCookie: cfg.SecureCookie,
		now:          func() time.Time { return time.Now().UTC() },
	}, nil
}

// IssueSession creates a newly signed enbase.Session for (userID, tenantID).
func (m *Manager) IssueSession(userID, tenantID string) (enbase.Session, error) {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(tenantID) == "" {
		return enbase.Session{}, errors.New("middleware: userID and tenantID are required to issue a session")
	}

	now := m.now().UTC()
	claims := sessionClaims{
		UserID:   userID,
		TenantID: tenantID,
		IssuedAt: now.Unix(),
		Expires:  now.Add(m.ttl).Unix(),
	}
	payloadBytes, err := json.Marshal(claims)
	if err != nil {
		return enbase.Session{}, fmt.Errorf("middleware: marshal claims failed: %w", err)
	}

	payloadB64 := base64.RawURLEncoding.EncodeToString(payloadBytes)
	sigB64 := m.sign(payloadB64)
	token := payloadB64 + "." + sigB64

	return enbase.Session{
		UserID:   userID,
		TenantID: tenantID,
		Token:    token,
	}, nil
}

// VerifyToken checks the HMAC-SHA256 signature and expiration of a session token
// and returns a verified enbase.Session ready for en.Decrypt(userSession).
func (m *Manager) VerifyToken(token string) (enbase.Session, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return enbase.Session{}, ErrInvalidSession
	}

	expectedSig := m.sign(parts[0])
	if !hmac.Equal([]byte(parts[1]), []byte(expectedSig)) {
		return enbase.Session{}, ErrInvalidSession
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return enbase.Session{}, ErrInvalidSession
	}

	var claims sessionClaims
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return enbase.Session{}, ErrInvalidSession
	}
	if strings.TrimSpace(claims.UserID) == "" || strings.TrimSpace(claims.TenantID) == "" {
		return enbase.Session{}, ErrInvalidSession
	}
	if m.now().UTC().Unix() > claims.Expires {
		return enbase.Session{}, ErrExpiredSession
	}

	return enbase.Session{
		UserID:   claims.UserID,
		TenantID: claims.TenantID,
		Token:    token,
	}, nil
}

// GetUserSession realizes `md.getUserSession()` by extracting and verifying the
// signed token from the HttpOnly session cookie or Authorization: Bearer header.
func (m *Manager) GetUserSession(r *http.Request) (enbase.Session, error) {
	if r == nil {
		return enbase.Session{}, ErrMissingSession
	}

	if c, err := r.Cookie(m.cookieName); err == nil && strings.TrimSpace(c.Value) != "" {
		return m.VerifyToken(strings.TrimSpace(c.Value))
	}

	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(authHeader) > 7 && strings.EqualFold(authHeader[:7], "Bearer ") {
		token := strings.TrimSpace(authHeader[7:])
		if token != "" {
			return m.VerifyToken(token)
		}
	}

	return enbase.Session{}, ErrMissingSession
}

// SetSession realizes `md.setSession(userSession)` by writing the signed token
// into an HttpOnly, SameSite=Lax cookie on the HTTP response.
func (m *Manager) SetSession(w http.ResponseWriter, session enbase.Session) error {
	if w == nil {
		return errors.New("middleware: nil http.ResponseWriter")
	}

	token := strings.TrimSpace(session.Token)
	if token == "" {
		issued, err := m.IssueSession(session.UserID, session.TenantID)
		if err != nil {
			return err
		}
		token = issued.Token
	} else if _, err := m.VerifyToken(token); err != nil {
		return err
	}

	http.SetCookie(w, &http.Cookie{
		Name:     m.cookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   m.secureCookie,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(m.ttl.Seconds()),
	})
	return nil
}

// Redirect realizes `md.redirect("<route>")`. For standard browser requests it
// sends HTTP 303 See Other; for DOL-Fin AJAX onClick requests (`X-Dolfin-Action: 1`)
// it responds with JSON + `X-Dolfin-Redirect` so the frontend runtime navigates.
func (m *Manager) Redirect(w http.ResponseWriter, r *http.Request, route string) {
	if r != nil && r.Header.Get("X-Dolfin-Action") == "1" {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Dolfin-Redirect", route)
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"redirect": route})
		return
	}
	http.Redirect(w, r, route, http.StatusSeeOther)
}

func (m *Manager) sign(payloadB64 string) string {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte("dolfin-session-v1:"))
	mac.Write([]byte(payloadB64))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
