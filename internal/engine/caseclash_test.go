package engine

import (
	"slices"
	"strings"
	"testing"
)

func TestCaseClashDetection(t *testing.T) {
	t.Run("empty and blank paths return nil", func(t *testing.T) {
		if clashes := DetectCaseClashes(nil); clashes != nil {
			t.Fatalf("DetectCaseClashes(nil) = %+v, want nil", clashes)
		}
		if clashes := DetectCaseClashes([]string{"", "   ", ".", "./", "/"}); len(clashes) != 0 {
			t.Fatalf("DetectCaseClashes(blank entries) = %+v, want none", clashes)
		}
	})

	t.Run("clean non-clashing paths", func(t *testing.T) {
		paths := []string{
			"README.md",
			"cmd/seegit/main.go",
			"internal/engine/engine.go",
			"internal/engine/types.go",
			"docs/guide.md",
		}
		clashes := DetectCaseClashes(paths)
		if len(clashes) != 0 {
			t.Fatalf("DetectCaseClashes() = %+v, want none", clashes)
		}
		if warnings := FormatCaseClashWarnings(clashes); len(warnings) != 0 {
			t.Fatalf("FormatCaseClashWarnings() = %v, want empty", warnings)
		}
	})

	t.Run("duplicate identical paths are not clashes", func(t *testing.T) {
		paths := []string{
			"docs/README.md",
			"./docs/README.md",
			"docs\\README.md",
		}
		if clashes := DetectCaseClashes(paths); len(clashes) != 0 {
			t.Fatalf("DetectCaseClashes() = %+v, want none", clashes)
		}
	})

	t.Run("file-level case clash", func(t *testing.T) {
		paths := []string{
			"docs/readme.md",
			"docs/README.md",
			"docs/Other.md",
		}
		clashes := DetectCaseClashes(paths)
		if len(clashes) != 1 {
			t.Fatalf("len(clashes) = %d, want 1 (%+v)", len(clashes), clashes)
		}
		if clashes[0].Lower != "docs/readme.md" {
			t.Errorf("Lower = %q, want docs/readme.md", clashes[0].Lower)
		}
		wantPaths := []string{"docs/README.md", "docs/readme.md"}
		if !slices.Equal(clashes[0].Paths, wantPaths) {
			t.Errorf("Paths = %v, want %v", clashes[0].Paths, wantPaths)
		}
	})

	t.Run("directory-level case clash", func(t *testing.T) {
		paths := []string{
			"Src/a.go",
			"src/b.go",
		}
		clashes := DetectCaseClashes(paths)
		if len(clashes) != 1 {
			t.Fatalf("len(clashes) = %d, want 1 (%+v)", len(clashes), clashes)
		}
		if clashes[0].Lower != "src" {
			t.Errorf("Lower = %q, want src", clashes[0].Lower)
		}
		wantPaths := []string{"Src", "src"}
		if !slices.Equal(clashes[0].Paths, wantPaths) {
			t.Errorf("Paths = %v, want %v", clashes[0].Paths, wantPaths)
		}
	})

	t.Run("file and directory case clash", func(t *testing.T) {
		paths := []string{
			"Docs",
			"docs/index.md",
		}
		clashes := DetectCaseClashes(paths)
		if len(clashes) != 1 {
			t.Fatalf("len(clashes) = %d, want 1 (%+v)", len(clashes), clashes)
		}
		if clashes[0].Lower != "docs" || !slices.Equal(clashes[0].Paths, []string{"Docs", "docs"}) {
			t.Errorf("unexpected clash: %+v", clashes[0])
		}
	})

	t.Run("unicode case folding", func(t *testing.T) {
		paths := []string{
			"Café.txt",
			"café.txt",
			"Ω/alpha.go",
			"ω/beta.go",
		}
		clashes := DetectCaseClashes(paths)
		if len(clashes) != 2 {
			t.Fatalf("len(clashes) = %d, want 2 (%+v)", len(clashes), clashes)
		}
		if clashes[0].Lower != "café.txt" || !slices.Equal(clashes[0].Paths, []string{"Café.txt", "café.txt"}) {
			t.Errorf("clashes[0] = %+v, unexpected", clashes[0])
		}
		if clashes[1].Lower != "ω" || !slices.Equal(clashes[1].Paths, []string{"Ω", "ω"}) {
			t.Errorf("clashes[1] = %+v, unexpected", clashes[1])
		}
	})

	t.Run("deterministic sorting and formatted warnings", func(t *testing.T) {
		paths := []string{
			"z/file.txt",
			"Z/other.txt",
			"a/ReadMe.md",
			"a/readme.md",
		}
		clashes := DetectCaseClashes(paths)
		if len(clashes) != 2 {
			t.Fatalf("len(clashes) = %d, want 2 (%+v)", len(clashes), clashes)
		}
		if clashes[0].Lower != "a/readme.md" || clashes[1].Lower != "z" {
			t.Fatalf("unexpected order: %+v", clashes)
		}

		warnings := FormatCaseClashWarnings(clashes)
		if len(warnings) != 2 {
			t.Fatalf("len(warnings) = %d, want 2", len(warnings))
		}
		for _, w := range warnings {
			if !strings.Contains(w, "Windows/macOS") {
				t.Errorf("warning %q missing Windows/macOS context", w)
			}
		}
		if !strings.Contains(warnings[0], "a/ReadMe.md, a/readme.md") {
			t.Errorf("warnings[0] = %q, missing clashing paths", warnings[0])
		}
	})
}
