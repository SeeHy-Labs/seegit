package config

import (
	"errors"
	"sync"
	"testing"

	"github.com/zalando/go-keyring"
)

func TestNormalizeProvider(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "github", want: "github"},
		{in: "github.com", want: "github"},
		{in: "GITHUB", want: "github"},
		{in: "  GitHub.COM  ", want: "github"},
		{in: "gitlab", want: "gitlab"},
		{in: "gitlab.com", want: "gitlab"},
		{in: "GitLab.Com", want: "gitlab"},
		{in: "", wantErr: true},
		{in: "   ", wantErr: true},
		{in: "bitbucket", wantErr: true},
		{in: "gitea.example.com", wantErr: true},
	}

	for _, tc := range tests {
		got, err := NormalizeProvider(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("NormalizeProvider(%q) = %q, nil; want error", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("NormalizeProvider(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("NormalizeProvider(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestMemoryStoreCRUD(t *testing.T) {
	// Zero-value MemoryStore should also work without explicit constructor.
	var store MemoryStore

	if _, err := store.Get("github"); !errors.Is(err, ErrSecretNotFound) {
		t.Fatalf("Get missing = %v, want ErrSecretNotFound", err)
	}
	if err := store.Delete("github"); !errors.Is(err, ErrSecretNotFound) {
		t.Fatalf("Delete missing = %v, want ErrSecretNotFound", err)
	}

	// Reject empty tokens and unknown providers.
	if err := store.Set("github", "   "); err == nil {
		t.Fatal("Set empty token: expected error, got nil")
	}
	if err := store.Set("unknown", "fake-token-value"); err == nil {
		t.Fatal("Set unknown provider: expected error, got nil")
	}
	if _, err := store.Get("unknown"); err == nil {
		t.Fatal("Get unknown provider: expected error, got nil")
	}
	if err := store.Delete("unknown"); err == nil {
		t.Fatal("Delete unknown provider: expected error, got nil")
	}

	// Set via alias, Get via canonical name.
	if err := store.Set("GitHub.com", "synthetic-github-token"); err != nil {
		t.Fatalf("Set github: %v", err)
	}
	got, err := store.Get("github")
	if err != nil {
		t.Fatalf("Get github: %v", err)
	}
	if got != "synthetic-github-token" {
		t.Fatalf("Get github = %q, want %q", got, "synthetic-github-token")
	}

	// Overwrite existing secret.
	if err := store.Set("github", "synthetic-github-token-2"); err != nil {
		t.Fatalf("Set overwrite: %v", err)
	}
	got, err = store.Get("github.com")
	if err != nil || got != "synthetic-github-token-2" {
		t.Fatalf("Get after overwrite = %q, %v; want synthetic-github-token-2, nil", got, err)
	}

	// Delete removes the entry.
	if err := store.Delete("github.com"); err != nil {
		t.Fatalf("Delete github: %v", err)
	}
	if _, err := store.Get("github"); !errors.Is(err, ErrSecretNotFound) {
		t.Fatalf("Get after Delete = %v, want ErrSecretNotFound", err)
	}
}

func TestMemoryStoreConcurrent(t *testing.T) {
	store := NewMemoryStore()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			provider := "github"
			if id%2 == 1 {
				provider = "gitlab"
			}
			_ = store.Set(provider, "synthetic-token")
			_, _ = store.Get(provider)
			_ = store.Delete(provider)
		}(i)
	}
	wg.Wait()
}

func TestOSKeyringValidationWithoutTouchingOS(t *testing.T) {
	kr := OSKeyring{}
	if got := kr.serviceName(); got != ServiceName {
		t.Errorf("default serviceName() = %q, want %q", got, ServiceName)
	}
	custom := OSKeyring{Service: "custom-service"}
	if got := custom.serviceName(); got != "custom-service" {
		t.Errorf("custom serviceName() = %q, want %q", got, "custom-service")
	}

	// All of these fail validation before invoking zalando/go-keyring.
	if err := kr.Set("unsupported", "synthetic-token"); err == nil {
		t.Error("OSKeyring.Set unsupported provider: expected error")
	}
	if err := kr.Set("github", "   "); err == nil {
		t.Error("OSKeyring.Set empty token: expected error")
	}
	if _, err := kr.Get("unsupported"); err == nil {
		t.Error("OSKeyring.Get unsupported provider: expected error")
	}
	if err := kr.Delete("unsupported"); err == nil {
		t.Error("OSKeyring.Delete unsupported provider: expected error")
	}
}

func TestOSKeyringWithMockBackend(t *testing.T) {
	// Use go-keyring's built-in in-memory mock so no real OS keyring is touched.
	keyring.MockInit()

	kr := OSKeyring{Service: "seehy-seegit-test"}

	if _, err := kr.Get("github"); !errors.Is(err, ErrSecretNotFound) {
		t.Fatalf("Get missing = %v, want ErrSecretNotFound", err)
	}
	if err := kr.Delete("github"); !errors.Is(err, ErrSecretNotFound) {
		t.Fatalf("Delete missing = %v, want ErrSecretNotFound", err)
	}

	if err := kr.Set("GitHub.com", "synthetic-os-token"); err != nil {
		t.Fatalf("Set github: %v", err)
	}
	got, err := kr.Get("github")
	if err != nil {
		t.Fatalf("Get github: %v", err)
	}
	if got != "synthetic-os-token" {
		t.Fatalf("Get github = %q, want synthetic-os-token", got)
	}

	if err := kr.Delete("github.com"); err != nil {
		t.Fatalf("Delete github: %v", err)
	}
	if _, err := kr.Get("github"); !errors.Is(err, ErrSecretNotFound) {
		t.Fatalf("Get after Delete = %v, want ErrSecretNotFound", err)
	}

	// Simulate an OS keyring backend failure (e.g. locked keyring).
	backendErr := errors.New("keyring backend unavailable")
	keyring.MockInitWithError(backendErr)
	t.Cleanup(keyring.MockInit)

	if err := kr.Set("gitlab", "synthetic-gl-token"); !errors.Is(err, backendErr) {
		t.Fatalf("Set with backend error = %v, want wrapped %v", err, backendErr)
	}
	if _, err := kr.Get("gitlab"); !errors.Is(err, backendErr) {
		t.Fatalf("Get with backend error = %v, want wrapped %v", err, backendErr)
	}
	if err := kr.Delete("gitlab"); !errors.Is(err, backendErr) {
		t.Fatalf("Delete with backend error = %v, want wrapped %v", err, backendErr)
	}
}
