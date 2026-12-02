package config

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/zalando/go-keyring"
)

// ServiceName is the default OS keyring service identifier.
// Working placeholder — rename alongside D1 if the binary/app name changes.
const ServiceName = "seehy-seegit"

// SupportedProviders lists canonical provider keys accepted by SecretStore.
var SupportedProviders = []string{"github", "gitlab"}

// ErrSecretNotFound is returned when no token is stored for a provider.
var ErrSecretNotFound = errors.New("secret not found")

// NormalizeProvider validates and canonicalizes a provider name.
// Accepts "github", "github.com", "gitlab", and "gitlab.com" (case-insensitive).
func NormalizeProvider(name string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "github", "github.com":
		return "github", nil
	case "gitlab", "gitlab.com":
		return "gitlab", nil
	default:
		return "", fmt.Errorf("unsupported provider %q (supported: %s)", name, strings.Join(SupportedProviders, ", "))
	}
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
