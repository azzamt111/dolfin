package enbase

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Mode identifies which enbase deployment topology an application targets.
type Mode string

const (
	ModeLocal     Mode = "local"
	ModeOnline    Mode = "online"
	ModeNamespace Mode = "namespace"
)

// Config represents enbase/enbase.yaml.
type Config struct {
	Mode         Mode
	MasterKeyEnv string
	Local        LocalConfig
	Online       OnlineConfig
	Namespace    NamespaceConfig
}

type LocalConfig struct {
	Driver      string // "postgres" (Stage B) or "file" (Stage A embedded prototype)
	Host        string
	Port        int
	Database    string
	User        string
	PasswordEnv string
	SSLMode     string
	DataFile    string
}

type OnlineConfig struct {
	Endpoint  string
	ProjectID string
	APIKeyEnv string
	SSLMode   string
}

type NamespaceConfig struct {
	Name         string
	Service      string
	Port         int
	Database     string
	UserEnv      string
	PasswordEnv  string
	PasswordFile string
	SSLMode      string
}

// ResolvedSecrets holds runtime credentials loaded from environment variables,
// .env, or mounted secret files (never stored in enbase.yaml or .dol files).
type ResolvedSecrets struct {
	MasterKey string
	User      string
	Password  string
	APIKey    string
}

// LoadConfig parses <projectDir>/enbase/enbase.yaml and validates its structure.
func LoadConfig(projectDir string) (*Config, error) {
	path := filepath.Join(projectDir, "enbase", "enbase.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read %q: %w", path, err)
	}

	cfg := &Config{
		MasterKeyEnv: "ENBASE_MASTER_KEY",
		Local: LocalConfig{
			Driver:      "file",
			Host:        "127.0.0.1",
			Port:        5432,
			PasswordEnv: "ENBASE_PASSWORD",
			SSLMode:     "disable",
			DataFile:    filepath.Join(projectDir, "enbase", "data.enbase"),
		},
		Online: OnlineConfig{
			APIKeyEnv: "ENBASE_API_KEY",
			SSLMode:   "require",
		},
		Namespace: NamespaceConfig{
			Port:        5432,
			UserEnv:     "ENBASE_USER",
			PasswordEnv: "ENBASE_PASSWORD",
			SSLMode:     "require",
		},
	}

	var section string
	inEnbase := false

	scanner := bufio.NewScanner(strings.NewReader(string(raw)))
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := stripYAMLComment(scanner.Text())
		if strings.TrimSpace(line) == "" {
			continue
		}

		indent := countLeadingSpaces(line)
		trimmed := strings.TrimSpace(line)

		key, val, ok := splitYAMLKeyValue(trimmed)
		if !ok {
			return nil, fmt.Errorf("enbase.yaml:%d: invalid entry %q", lineNo, trimmed)
		}

		if indent == 0 {
			if key == "enbase" && val == "" {
				inEnbase = true
				section = ""
				continue
			}
			inEnbase = false
			continue
		}

		if !inEnbase {
			continue
		}

		if indent == 2 {
			switch key {
			case "mode":
				cfg.Mode = Mode(unquoteYAML(val))
			case "master_key_env":
				cfg.MasterKeyEnv = unquoteYAML(val)
			case "local", "online", "namespace":
				section = key
			default:
				return nil, fmt.Errorf("enbase.yaml:%d: unknown key %q", lineNo, key)
			}
			continue
		}

		if indent >= 4 {
			v := unquoteYAML(val)
			switch section {
			case "local":
				switch key {
				case "driver":
					cfg.Local.Driver = v
				case "host":
					cfg.Local.Host = v
				case "port":
					p, err := strconv.Atoi(v)
					if err != nil {
						return nil, fmt.Errorf("enbase.yaml:%d: invalid local.port %q", lineNo, v)
					}
					cfg.Local.Port = p
				case "database":
					cfg.Local.Database = v
				case "user":
					cfg.Local.User = v
				case "password_env":
					cfg.Local.PasswordEnv = v
				case "sslmode":
					cfg.Local.SSLMode = v
				case "data_file":
					if v != "" {
						if filepath.IsAbs(v) {
							cfg.Local.DataFile = v
						} else {
							cfg.Local.DataFile = filepath.Join(projectDir, v)
						}
					}
				}
			case "online":
				switch key {
				case "endpoint":
					cfg.Online.Endpoint = v
				case "project_id":
					cfg.Online.ProjectID = v
				case "api_key_env":
					cfg.Online.APIKeyEnv = v
				case "sslmode":
					cfg.Online.SSLMode = v
				}
			case "namespace":
				switch key {
				case "name":
					cfg.Namespace.Name = v
				case "service":
					cfg.Namespace.Service = v
				case "port":
					p, err := strconv.Atoi(v)
					if err != nil {
						return nil, fmt.Errorf("enbase.yaml:%d: invalid namespace.port %q", lineNo, v)
					}
					cfg.Namespace.Port = p
				case "database":
					cfg.Namespace.Database = v
				case "user_env":
					cfg.Namespace.UserEnv = v
				case "password_env":
					cfg.Namespace.PasswordEnv = v
				case "password_file":
					cfg.Namespace.PasswordFile = v
				case "sslmode":
					cfg.Namespace.SSLMode = v
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("failed scanning enbase.yaml: %w", err)
	}

	switch cfg.Mode {
	case ModeLocal, ModeOnline, ModeNamespace:
	default:
		return nil, fmt.Errorf("enbase.yaml: invalid mode %q (must be local, online, or namespace)", cfg.Mode)
	}

	if strings.TrimSpace(cfg.MasterKeyEnv) == "" {
		return nil, errors.New("enbase.yaml: master_key_env must be specified")
	}

	if cfg.Mode == ModeLocal {
		if envHost := strings.TrimSpace(os.Getenv("ENBASE_HOST")); envHost != "" {
			cfg.Local.Host = envHost
		}
		switch cfg.Local.Driver {
		case "", "file", "postgres":
			if cfg.Local.Driver == "" {
				cfg.Local.Driver = "file"
			}
		default:
			return nil, fmt.Errorf("enbase.yaml: invalid local.driver %q (allowed: postgres, file)", cfg.Local.Driver)
		}
	}

	return cfg, nil
}

// ResolveSecrets resolves runtime credentials using process env first, then
// <projectDir>/.env as fallback (and password_file when configured).
func ResolveSecrets(projectDir string, cfg *Config) (*ResolvedSecrets, error) {
	dotEnv, err := LoadDotEnv(filepath.Join(projectDir, ".env"))
	if err != nil {
		return nil, err
	}

	lookup := func(name string) string {
		if name == "" {
			return ""
		}
		if v, ok := os.LookupEnv(name); ok && v != "" {
			return v
		}
		return dotEnv[name]
	}

	secrets := &ResolvedSecrets{
		MasterKey: lookup(cfg.MasterKeyEnv),
	}
	if secrets.MasterKey == "" {
		return nil, fmt.Errorf("missing required encryption key env %q (set in environment or .env)", cfg.MasterKeyEnv)
	}

	switch cfg.Mode {
	case ModeLocal:
		secrets.User = cfg.Local.User
		secrets.Password = lookup(cfg.Local.PasswordEnv)
		if secrets.Password == "" {
			return nil, fmt.Errorf("missing required local password env %q (set in environment or .env)", cfg.Local.PasswordEnv)
		}
	case ModeOnline:
		secrets.APIKey = lookup(cfg.Online.APIKeyEnv)
		if secrets.APIKey == "" {
			return nil, fmt.Errorf("missing required online API key env %q", cfg.Online.APIKeyEnv)
		}
	case ModeNamespace:
		secrets.User = lookup(cfg.Namespace.UserEnv)
		if cfg.Namespace.PasswordFile != "" {
			raw, err := os.ReadFile(cfg.Namespace.PasswordFile)
			if err != nil {
				return nil, fmt.Errorf("failed to read namespace password_file %q: %w", cfg.Namespace.PasswordFile, err)
			}
			secrets.Password = strings.TrimSpace(string(raw))
		} else {
			secrets.Password = lookup(cfg.Namespace.PasswordEnv)
		}
		if secrets.Password == "" {
			return nil, fmt.Errorf("missing required namespace password (env %q or password_file)", cfg.Namespace.PasswordEnv)
		}
	}

	return secrets, nil
}

// LoadDotEnv parses a KEY=VALUE file. Missing files return an empty map.
func LoadDotEnv(path string) (map[string]string, error) {
	values := make(map[string]string)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return values, nil
		}
		return nil, fmt.Errorf("failed to read %q: %w", path, err)
	}

	scanner := bufio.NewScanner(strings.NewReader(string(raw)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:eq])
		v := unquoteYAML(strings.TrimSpace(line[eq+1:]))
		values[k] = v
	}
	return values, scanner.Err()
}

func stripYAMLComment(line string) string {
	inSingle := false
	inDouble := false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '#':
			if !inSingle && !inDouble {
				return line[:i]
			}
		}
	}
	return line
}

func countLeadingSpaces(s string) int {
	n := 0
	for n < len(s) && s[n] == ' ' {
		n++
	}
	return n
}

func splitYAMLKeyValue(trimmed string) (string, string, bool) {
	idx := strings.IndexByte(trimmed, ':')
	if idx <= 0 {
		return "", "", false
	}
	return strings.TrimSpace(trimmed[:idx]), strings.TrimSpace(trimmed[idx+1:]), true
}

func unquoteYAML(val string) string {
	val = strings.TrimSpace(val)
	if len(val) >= 2 {
		if (val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'') {
			return val[1 : len(val)-1]
		}
	}
	return val
}
