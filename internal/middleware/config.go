package middleware

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"dolfin/internal/enbase"
)

const (
	DefaultSecretEnv  = "DOLFIN_SESSION_SECRET"
	DefaultCookieName = "dolfin_session"
	DefaultSessionTTL = 24 * time.Hour
)

// Config controls session signing and cookie settings for DOL-Fin middleware.
type Config struct {
	SecretEnv    string
	CookieName   string
	SessionTTL   time.Duration
	SecureCookie bool
}

// DefaultConfig returns standard prototype defaults for DOL-Fin middleware.
func DefaultConfig() Config {
	return Config{
		SecretEnv:    DefaultSecretEnv,
		CookieName:   DefaultCookieName,
		SessionTTL:   DefaultSessionTTL,
		SecureCookie: false,
	}
}

// OpenFromProject loads DOLFIN_SESSION_SECRET from the process environment (or
// <projectDir>/.env as fallback) and returns a ready middleware Manager.
func OpenFromProject(projectDir string, cfg Config) (*Manager, error) {
	if cfg.SecretEnv == "" {
		cfg.SecretEnv = DefaultSecretEnv
	}
	if cfg.CookieName == "" {
		cfg.CookieName = DefaultCookieName
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = DefaultSessionTTL
	}

	secret, ok := os.LookupEnv(cfg.SecretEnv)
	if !ok || secret == "" {
		dotEnv, err := enbase.LoadDotEnv(filepath.Join(projectDir, ".env"))
		if err != nil {
			return nil, err
		}
		secret = dotEnv[cfg.SecretEnv]
	}
	if secret == "" {
		return nil, fmt.Errorf("middleware: missing required session secret env %q (set in environment or .env)", cfg.SecretEnv)
	}

	return NewManager(secret, cfg)
}
