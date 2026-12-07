package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/zalando/go-keyring"
)

// ServiceName is the default OS keyring service identifier.
// Working placeholder — rename alongside D1 if the binary/app name changes.
const ServiceName = "seehy-seegit"

// HostKeyPrefix prefixes canonical SecretStore keys for custom HTTPS Git hosts
// (for example, "host:git.example.com").
const HostKeyPrefix = "host:"

// SupportedProviders lists canonical built-in provider keys accepted by SecretStore.
var SupportedProviders = []string{"github", "gitlab"}

// ErrSecretNotFound is returned when no token is stored for a provider.
var ErrSecretNotFound = errors.New("secret not found")

// NormalizeProvider validates and canonicalizes a provider name or custom HTTPS host
// into a canonical SecretStore key ("github", "gitlab", or "host:<lowercase-host>").
// Accepts "github", "github.com", "gitlab", "gitlab.com", custom hostnames
// (such as "git.example.com"), "host:<host>", or base "https://<host>" origins.
func NormalizeProvider(name string) (string, error) {
	key, _, err := NormalizeAuthTarget(name)
	return key, err
}

// NormalizeAuthTarget validates and canonicalizes a built-in provider alias
// ("github", "gitlab") or custom HTTPS Git host / origin ("git.example.com",
// "git.example.com:8443", "https://git.example.com", or "host:git.example.com")
// into its canonical SecretStore key ("github", "gitlab", or "host:<lowercase-host>")
// and human-facing target label ("github", "gitlab", or "<lowercase-host>").
func NormalizeAuthTarget(target string) (key, label string, err error) {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return "", "", fmt.Errorf("unsupported provider %q (supported: %s, or an HTTPS hostname)", target, strings.Join(SupportedProviders, ", "))
	}

	switch strings.ToLower(trimmed) {
	case "github", "github.com":
		return "github", "github", nil
	case "gitlab", "gitlab.com":
		return "gitlab", "gitlab", nil
	}

	if len(trimmed) >= len(HostKeyPrefix) && strings.EqualFold(trimmed[:len(HostKeyPrefix)], HostKeyPrefix) {
		trimmed = strings.TrimSpace(trimmed[len(HostKeyPrefix):])
	} else if strings.Contains(trimmed, "://") {
		if hasControlOrWhitespace(trimmed) {
			return "", "", fmt.Errorf("invalid auth target %q", target)
		}
		u, parseErr := url.Parse(trimmed)
		if parseErr != nil {
			return "", "", fmt.Errorf("invalid auth target %q: %w", target, parseErr)
		}
		if !strings.EqualFold(u.Scheme, "https") {
			return "", "", fmt.Errorf("unsupported auth URL scheme %q (only https:// is supported)", u.Scheme)
		}
		if u.User != nil {
			return "", "", fmt.Errorf("auth target %q must not include userinfo", target)
		}
		if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
			return "", "", fmt.Errorf("auth target %q must be a hostname or base https:// origin", target)
		}
		trimmed = u.Host
	}

	normHost, hostErr := NormalizeHost(trimmed)
	if hostErr != nil {
		return "", "", fmt.Errorf("unsupported provider or invalid host %q (supported: %s, or an HTTPS hostname)", target, strings.Join(SupportedProviders, ", "))
	}

	switch normHost {
	case "github.com":
		return "github", "github", nil
	case "gitlab.com":
		return "gitlab", "gitlab", nil
	default:
		return HostKeyPrefix + normHost, normHost, nil
	}
}

// NormalizeHost validates and canonicalizes a Git HTTPS hostname (with optional
// non-default port, e.g. "git.example.com" or "git.example.com:8443").
// Default port :443 is stripped, hostnames are lowercased, and bare single-label
// names (except "localhost"), schemes, paths, userinfo, and leading dashes are rejected.
func NormalizeHost(host string) (string, error) {
	s := strings.TrimSpace(host)
	if s == "" {
		return "", errors.New("host must not be empty")
	}
	if strings.HasPrefix(s, "-") {
		return "", fmt.Errorf("host %q must not start with '-'", host)
	}
	if hasControlOrWhitespace(s) || strings.ContainsAny(s, "/\\?#@") || strings.Contains(s, "://") {
		return "", fmt.Errorf("invalid host %q", host)
	}

	u, err := url.Parse("https://" + s)
	if err != nil || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Host == "" {
		return "", fmt.Errorf("invalid host %q", host)
	}

	hn := strings.ToLower(u.Hostname())
	if hn == "" || strings.HasPrefix(hn, "-") {
		return "", fmt.Errorf("invalid host %q", host)
	}
	if !isValidHostOrIP(hn) {
		return "", fmt.Errorf("invalid host %q", host)
	}

	port := u.Port()
	if hasPortSeparator(u.Host) {
		p, convErr := strconv.Atoi(port)
		if convErr != nil || p < 1 || p > 65535 {
			return "", fmt.Errorf("invalid port in host %q", host)
		}
	}

	if port != "" && port != "443" {
		return net.JoinHostPort(hn, port), nil
	}
	if strings.Contains(hn, ":") {
		return "[" + hn + "]", nil
	}
	return hn, nil
}

func hasControlOrWhitespace(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func hasPortSeparator(hostPort string) bool {
	if strings.HasPrefix(hostPort, "[") {
		return strings.Contains(hostPort, "]:")
	}
	return strings.Contains(hostPort, ":")
}

func isValidHostOrIP(hn string) bool {
	if hn == "localhost" || net.ParseIP(hn) != nil {
		return true
	}
	if !strings.Contains(hn, ".") || strings.HasPrefix(hn, ".") || strings.HasSuffix(hn, ".") {
		return false
	}
	labels := strings.Split(hn, ".")
	for _, lbl := range labels {
		if len(lbl) == 0 || len(lbl) > 63 {
			return false
		}
		if lbl[0] == '-' || lbl[len(lbl)-1] == '-' {
			return false
		}
		for i := 0; i < len(lbl); i++ {
			c := lbl[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return false
			}
		}
	}
	return true
}

// SecretStore stores and retrieves provider API tokens.
type SecretStore interface {
	Set(provider, token string) error
	Get(provider string) (string, error)
	Delete(provider string) error
}

// OSKeyring implements SecretStore backed by the operating system keyring via
// github.com/zalando/go-keyring.
type OSKeyring struct {
	Service string
}

var (
	_ SecretStore = OSKeyring{}
	_ SecretStore = (*OSKeyring)(nil)
)

func (k OSKeyring) serviceName() string {
	if s := strings.TrimSpace(k.Service); s != "" {
		return s
	}
	return ServiceName
}

// Set stores token for provider in the OS keyring.
func (k OSKeyring) Set(provider, token string) error {
	norm, err := NormalizeProvider(provider)
	if err != nil {
		return err
	}
	if strings.TrimSpace(token) == "" {
		return errors.New("token must not be empty")
	}
	if err := keyring.Set(k.serviceName(), norm, token); err != nil {
		return fmt.Errorf("store token for %s: %w", norm, err)
	}
	return nil
}

// Get retrieves the stored token for provider from the OS keyring.
// Returns ErrSecretNotFound if no token is stored.
func (k OSKeyring) Get(provider string) (string, error) {
	norm, err := NormalizeProvider(provider)
	if err != nil {
		return "", err
	}
	secret, err := keyring.Get(k.serviceName(), norm)
	if err != nil {
		if errors.Is(err, keyring.ErrNotFound) {
			return "", ErrSecretNotFound
		}
		return "", fmt.Errorf("load token for %s: %w", norm, err)
	}
	return secret, nil
}

// Delete removes the stored token for provider from the OS keyring.
// Returns ErrSecretNotFound if no token is stored.
func (k OSKeyring) Delete(provider string) error {
	norm, err := NormalizeProvider(provider)
	if err != nil {
		return err
	}
	if err := keyring.Delete(k.serviceName(), norm); err != nil {
		if errors.Is(err, keyring.ErrNotFound) {
			return ErrSecretNotFound
		}
		return fmt.Errorf("delete token for %s: %w", norm, err)
	}
	return nil
}

// MemoryStore is a thread-safe in-memory SecretStore intended for headless tests.
type MemoryStore struct {
	mu      sync.RWMutex
	secrets map[string]string
}

var _ SecretStore = (*MemoryStore)(nil)

// NewMemoryStore returns an initialized MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		secrets: make(map[string]string),
	}
}

// Set stores token for provider in memory.
func (m *MemoryStore) Set(provider, token string) error {
	norm, err := NormalizeProvider(provider)
	if err != nil {
		return err
	}
	if strings.TrimSpace(token) == "" {
		return errors.New("token must not be empty")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.secrets == nil {
		m.secrets = make(map[string]string)
	}
	m.secrets[norm] = token
	return nil
}

// Get retrieves the stored token for provider from memory.
// Returns ErrSecretNotFound if no token is stored.
func (m *MemoryStore) Get(provider string) (string, error) {
	norm, err := NormalizeProvider(provider)
	if err != nil {
		return "", err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	secret, ok := m.secrets[norm]
	if !ok {
		return "", ErrSecretNotFound
	}
	return secret, nil
}

// Delete removes the stored token for provider from memory.
// Returns ErrSecretNotFound if no token is stored.
func (m *MemoryStore) Delete(provider string) error {
	norm, err := NormalizeProvider(provider)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.secrets[norm]; !ok {
		return ErrSecretNotFound
	}
	delete(m.secrets, norm)
	return nil
}
