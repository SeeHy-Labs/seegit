package engine

import (
	"context"
	"errors"
	"strings"

	"github.com/SeeHy-Labs/seegit/internal/config"
	"github.com/SeeHy-Labs/seegit/internal/selection"
)

// Sentinel errors returned by Engine implementations.
var (
	ErrOutputConflict = errors.New("output directory already exists and is not empty")
	ErrGitNotFound    = errors.New("git binary not found on PATH")
	ErrGitTooOld      = errors.New("git version is too old (minimum 2.37.0 required)")
	ErrEmptySelection = errors.New("selection is empty")
	ErrSymlinkEscape  = errors.New("symlink target escapes output directory")
	ErrAuthFailed     = errors.New("git authentication failed")
	ErrNetworkFailed  = errors.New("git network or host error")
	ErrUnsupportedSHA = errors.New("remote server does not support fetching arbitrary commit SHA")
)

// Source identifies a Git repository URL and optional ref (branch, tag, or commit SHA).
type Source struct {
	URL string
	Ref string
}

// Mode controls how selected files are delivered to the output directory.
type Mode int

const (
	// Export copies plain selected files without a .git directory.
	Export Mode = iota
	// SparseClone produces a self-contained sparse working copy with its own .git directory.
	SparseClone
)

// String returns a human-readable representation of Mode.
func (m Mode) String() string {
	switch m {
	case Export:
		return "export"
	case SparseClone:
		return "sparse-clone"
	default:
		return "unknown"
	}
}

// EntryKind classifies a Git tree entry.
type EntryKind int

const (
	KindFile EntryKind = iota
	KindDir
	KindSymlink
	KindSubmodule
)

// String returns a human-readable representation of EntryKind.
func (k EntryKind) String() string {
	switch k {
	case KindFile:
		return "file"
	case KindDir:
		return "dir"
	case KindSymlink:
		return "symlink"
	case KindSubmodule:
		return "submodule"
	default:
		return "unknown"
	}
}

// Entry represents a single entry returned by git ls-tree.
type Entry struct {
	Path       string
	Mode       string
	Kind       EntryKind
	Executable bool
}

// Tree holds the flat list of entries discovered in a repository tree.
type Tree struct {
	Entries []Entry
}

// FilterPrefix returns all entries under prefix (or matching prefix exactly).
// An empty prefix, ".", or "/" returns a copy of all entries.
func (t *Tree) FilterPrefix(prefix string) []Entry {
	if t == nil || len(t.Entries) == 0 {
		return nil
	}
	clean := strings.Trim(strings.TrimSpace(prefix), "/")
	if clean == "" || clean == "." {
		out := make([]Entry, len(t.Entries))
		copy(out, t.Entries)
		return out
	}
	dirPrefix := clean + "/"
	var out []Entry
	for _, e := range t.Entries {
		if e.Path == clean || strings.HasPrefix(e.Path, dirPrefix) {
			out = append(out, e)
		}
	}
	return out
}

// Event reports progress during a Fetch operation.
type Event struct {
	Stage   string  // "clone", "tree", "checkout", "lfs", "copy"
	Percent float64 // -1 when unknown
	Message string
}

// Result summarizes the outcome of a Fetch operation.
type Result struct {
	OutputDir    string
	FilesCopied  int
	MatchedPaths []string
	Warnings     []string
	LFSDetected  bool
	LFSPulled    bool
	ConeMode     bool
}

// PeekResult holds a bounded preview of a single file from a repository.
type PeekResult struct {
	Path      string
	Content   []byte
	IsBinary  bool
	Truncated bool
}

// Options configures GitEngine execution and safety behavior.
type Options struct {
	AllowFileProtocol bool
	Force             bool
	NonInteractive    bool
	StripPrefix       bool
	DryRun            bool
	GitBinary         string
	CacheDir          string
	CacheMaxBytes     int64
	NoCache           bool
	TokenResolver     TokenResolver
	SecretStore       config.SecretStore
}

// CacheStatus summarizes the state of the local blobless clone cache.
type CacheStatus struct {
	Dir        string
	RepoCount  int
	TotalBytes int64
}

// GitInfo describes the local Git and optional Git LFS installation.
type GitInfo struct {
	Binary     string
	Version    string
	Major      int
	Minor      int
	Patch      int
	HasLFS     bool
	LFSVersion string
}

// Engine defines the core Git operations for browsing and fetching repository subsets.
type Engine interface {
	CheckPreflight(ctx context.Context) (GitInfo, error)
	Tree(ctx context.Context, src Source) (*Tree, error)
	Fetch(ctx context.Context, src Source, sel selection.Selection, dir string, mode Mode, progress func(Event)) (*Result, error)
	ListRefs(ctx context.Context, rawURL string) ([]string, error)
	PeekFile(ctx context.Context, src Source, repoPath string, maxBytes int) (*PeekResult, error)
	CacheInfo(ctx context.Context) (CacheStatus, error)
	CacheClean(ctx context.Context) (CacheStatus, error)
}
