package engine

import (
	"context"
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/SeeHy-Labs/seegit/internal/selection"
)

// outputItem describes one exported path: a symlink when target is set,
// otherwise a regular file holding its own path as content.
type outputItem struct {
	path   string
	target string
}

func mustWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustSymlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

// stageItems writes items into a fresh source directory and returns it with the
// matching entries, in the given order.
func stageItems(t *testing.T, items []outputItem) (string, []Entry) {
	t.Helper()
	src := t.TempDir()
	entries := make([]Entry, 0, len(items))
	for _, it := range items {
		full := filepath.Join(src, filepath.FromSlash(it.path))
		if it.target != "" {
			mustSymlink(t, it.target, full)
			entries = append(entries, Entry{Path: it.path, Mode: "120000", Kind: KindSymlink})
			continue
		}
		mustWriteFile(t, full, it.path)
		entries = append(entries, Entry{Path: it.path, Mode: "100644", Kind: KindFile})
	}
	return src, entries
}

// assertLinksContained fails if any symlink below outDir resolves outside it.
func assertLinksContained(t *testing.T, outDir string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(outDir)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink == 0 {
			return nil
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil
		}
		if resolved != root && !strings.HasPrefix(resolved, root+string(filepath.Separator)) {
			t.Errorf("link %s resolves outside the output directory: %s", path, resolved)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func assertDirEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("directory %s outside the output was written to: %v", dir, entries)
	}
}

func TestExportRefusesLinkThroughLink(t *testing.T) {
	cases := []struct {
		name  string
		items []outputItem
	}{
		{"parent step after link", []outputItem{{"a/b/link", "../.."}, {"evil", "a/b/link/../victim"}}},
		{"inner link is relative to itself", []outputItem{{"a/b/link", "../.."}, {"a/evil", "b/link/../victim"}}},
		{"two links deep", []outputItem{{"a/b/one", "../.."}, {"a/b/two", "one"}, {"evil", "a/b/two/../victim"}}},
		{"link stays inside", []outputItem{{"real/file", ""}, {"dir", "real"}, {"evil", "dir/file"}}},
		{"inner link not selected", []outputItem{{"evil", "a/b/link/../victim"}}},
		{"parent step after file", []outputItem{{"a/file", ""}, {"evil", "a/file/../victim"}}},
	}
	for _, tc := range cases {
		for _, reversed := range []bool{false, true} {
			name := tc.name
			if reversed {
				name += " reversed"
			}
			t.Run(name, func(t *testing.T) {
				src, entries := stageItems(t, tc.items)
				if reversed {
					slices.Reverse(entries)
				}
				parent := t.TempDir()
				if err := os.Mkdir(filepath.Join(parent, "victim"), 0o755); err != nil {
					t.Fatal(err)
				}
				outDir := filepath.Join(parent, "out")

				_, _, err := exportSelected(src, outDir, entries, "")
				if !errors.Is(err, ErrSymlinkEscape) {
					t.Errorf("exportSelected error = %v, want ErrSymlinkEscape", err)
				}
				assertLinksContained(t, outDir)
				if left, err := os.ReadDir(outDir); err != nil || len(left) != 0 {
					t.Errorf("refused export left %v (err %v), want an empty output directory", left, err)
				}
			})
		}
	}
}

func TestExportRefusesLinkThroughExistingLink(t *testing.T) {
	cases := []struct {
		name             string
		linkAt, linkTo   string
		item             outputItem
		existingIsInside bool
	}{
		{"target passes through it", "a/b/link", "../..", outputItem{"evil", "a/b/link/../victim"}, true},
		{"target ends at an outside link", "old", "../victim", outputItem{"new", "old"}, false},
		{"link is created below it", "a/b/link", "../..", outputItem{"a/b/link/evil", "../../victim"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src, entries := stageItems(t, []outputItem{tc.item})
			parent := t.TempDir()
			if err := os.Mkdir(filepath.Join(parent, "victim"), 0o755); err != nil {
				t.Fatal(err)
			}
			outDir := filepath.Join(parent, "out")
			mustSymlink(t, tc.linkTo, filepath.Join(outDir, filepath.FromSlash(tc.linkAt)))

			_, _, err := exportSelected(src, outDir, entries, "")
			if !errors.Is(err, ErrSymlinkEscape) {
				t.Errorf("exportSelected error = %v, want ErrSymlinkEscape", err)
			}
			if tc.existingIsInside {
				assertLinksContained(t, outDir)
			}
			assertDirEmpty(t, filepath.Join(parent, "victim"))
		})
	}
}

func TestExportDoesNotWriteThroughExistingLink(t *testing.T) {
	for _, target := range []string{"relative", "absolute"} {
		t.Run(target, func(t *testing.T) {
			src, entries := stageItems(t, []outputItem{
				{"evil/payload.txt", ""},
			})
			parent := t.TempDir()
			victim := filepath.Join(parent, "victim")
			if err := os.Mkdir(victim, 0o755); err != nil {
				t.Fatal(err)
			}
			linkTo := victim
			if target == "relative" {
				linkTo = filepath.Join("..", "victim")
			}
			outDir := filepath.Join(parent, "out")
			mustSymlink(t, linkTo, filepath.Join(outDir, "evil"))

			_, _, err := exportSelected(src, outDir, entries, "")
			if !errors.Is(err, ErrSymlinkEscape) {
				t.Errorf("exportSelected error = %v, want ErrSymlinkEscape", err)
			}
			assertDirEmpty(t, victim)
		})
	}
}

func TestExportReplacesExistingLinkInsteadOfFollowingIt(t *testing.T) {
	src, entries := stageItems(t, []outputItem{{"file.txt", ""}, {"link.txt", "file.txt"}})
	parent := t.TempDir()
	outside := filepath.Join(parent, "outside.txt")
	mustWriteFile(t, outside, "untouched")
	outDir := filepath.Join(parent, "out")
	mustSymlink(t, filepath.Join("..", "outside.txt"), filepath.Join(outDir, "file.txt"))
	mustSymlink(t, filepath.Join("..", "outside.txt"), filepath.Join(outDir, "link.txt"))

	if _, _, err := exportSelected(src, outDir, entries, ""); err != nil {
		t.Fatalf("exportSelected failed: %v", err)
	}
	if got, err := os.ReadFile(outside); err != nil || string(got) != "untouched" {
		t.Errorf("outside file = %q, %v; want it untouched", got, err)
	}
	for _, name := range []string{"file.txt", "link.txt"} {
		if got, err := os.ReadFile(filepath.Join(outDir, name)); err != nil || string(got) != "file.txt" {
			t.Errorf("%s = %q, %v; want exported content", name, got, err)
		}
	}
	assertLinksContained(t, outDir)
}

func TestExportKeepsLinksInsideOutput(t *testing.T) {
	src, entries := stageItems(t, []outputItem{
		{"lib/v1/data.txt", ""},
		{"lib/v1/up.txt", "../../top.txt"},
		{"current", "lib/v1"},
		{"slash", "lib/v1/"},
		{"dotted", "./lib/./v1/data.txt"},
		{"through-real-dir", "lib/../top.txt"},
		{"chain-a", "chain-b"},
		{"chain-b", "top.txt"},
		{"self/root", ".."},
		{"missing", "lib/none.txt"},
		{"loop", "loop"},
		{"top.txt", ""},
	})
	outDir := filepath.Join(t.TempDir(), "out")
	// The second pass overwrites the output of the first one.
	for pass := range 2 {
		copied, warnings, err := exportSelected(src, outDir, entries, "")
		if err != nil {
			t.Fatalf("pass %d: exportSelected failed: %v", pass, err)
		}
		if copied != len(entries) {
			t.Errorf("pass %d: copied = %d, want %d", pass, copied, len(entries))
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], `"missing"`) {
			t.Errorf("pass %d: warnings = %v, want one for the dangling link", pass, warnings)
		}
		for path, want := range map[string]string{
			"lib/v1/up.txt":    "top.txt",
			"current/data.txt": "lib/v1/data.txt",
			"slash/data.txt":   "lib/v1/data.txt",
			"dotted":           "lib/v1/data.txt",
			"through-real-dir": "top.txt",
			"chain-a":          "top.txt",
			"self/root":        "",
		} {
			full := filepath.Join(outDir, filepath.FromSlash(path))
			if want == "" {
				if fi, err := os.Stat(full); err != nil || !fi.IsDir() {
					t.Errorf("pass %d: %s is not a usable directory link: %v", pass, path, err)
				}
				continue
			}
			if got, err := os.ReadFile(full); err != nil || string(got) != want {
				t.Errorf("pass %d: %s = %q, %v; want %q", pass, path, got, err, want)
			}
		}
		assertLinksContained(t, outDir)
	}
}

func TestExportWritesBelowExistingLinkInsideOutput(t *testing.T) {
	src, entries := stageItems(t, []outputItem{{"dir/file.txt", ""}})
	outDir := filepath.Join(t.TempDir(), "out")
	if err := os.MkdirAll(filepath.Join(outDir, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, "real", filepath.Join(outDir, "dir"))

	if _, _, err := exportSelected(src, outDir, entries, ""); err != nil {
		t.Fatalf("exportSelected failed: %v", err)
	}
	assertExists(t, filepath.Join(outDir, "real", "file.txt"))
}

func TestExportIntoLinkedOutputDirectory(t *testing.T) {
	src, entries := stageItems(t, []outputItem{{"dir/file.txt", ""}, {"link", "dir/file.txt"}})
	parent := t.TempDir()
	if err := os.Mkdir(filepath.Join(parent, "real-out"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, "real-out", filepath.Join(parent, "out"))

	if _, _, err := exportSelected(src, filepath.Join(parent, "out"), entries, ""); err != nil {
		t.Fatalf("exportSelected failed: %v", err)
	}
	assertExists(t, filepath.Join(parent, "real-out", "link"))
}

func TestExportDoesNotReplaceDirectoryWithLink(t *testing.T) {
	src, entries := stageItems(t, []outputItem{{"file.txt", ""}, {"dir", "file.txt"}})
	outDir := filepath.Join(t.TempDir(), "out")
	if err := os.MkdirAll(filepath.Join(outDir, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := exportSelected(src, outDir, entries, ""); !errors.Is(err, ErrOutputConflict) {
		t.Fatalf("exportSelected error = %v, want ErrOutputConflict", err)
	}
}

func TestExportOverwritesReadOnlyFile(t *testing.T) {
	src, entries := stageItems(t, []outputItem{{"run.sh", ""}})
	entries[0].Executable = true
	outDir := filepath.Join(t.TempDir(), "out")
	existing := filepath.Join(outDir, "run.sh")
	mustWriteFile(t, existing, "old content that is longer")
	if err := os.Chmod(existing, 0o444); err != nil {
		t.Fatal(err)
	}
	if _, _, err := exportSelected(src, outDir, entries, ""); err != nil {
		t.Fatalf("exportSelected failed: %v", err)
	}
	if got, err := os.ReadFile(existing); err != nil || string(got) != "run.sh" {
		t.Errorf("content = %q, %v", got, err)
	}
	if fi, err := os.Stat(existing); err != nil {
		t.Fatal(err)
	} else if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o755 {
		t.Errorf("mode = %v, want 0755", fi.Mode().Perm())
	}
}

// TestFetchForceTwiceStaysInsideOutput runs two full fetches into one output
// directory, where the second revision has a directory at the path of a link in
// the first.
func TestFetchForceTwiceStaysInsideOutput(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	configureFixtureGit(t)
	work := filepath.Join(t.TempDir(), "work")
	mustSymlink(t, "../..", filepath.Join(work, "a", "b", "link"))
	mustSymlink(t, "a/b/link/../victim", filepath.Join(work, "evil"))
	mustWriteFile(t, filepath.Join(work, "ok.txt"), "ok")
	runFixtureGit(t, work, "init", "-b", "main")
	runFixtureGit(t, work, "config", "uploadpack.allowFilter", "true")
	runFixtureGit(t, work, "config", "uploadpack.allowAnySHA1InWant", "true")
	runFixtureGit(t, work, "add", "-A")
	runFixtureGit(t, work, "commit", "-m", "first")
	runFixtureGit(t, work, "checkout", "-b", "second")
	if err := os.Remove(filepath.Join(work, "evil")); err != nil {
		t.Fatal(err)
	}
	mustWriteFile(t, filepath.Join(work, "evil", "payload.txt"), "payload")
	runFixtureGit(t, work, "add", "-A")
	runFixtureGit(t, work, "commit", "-m", "second")

	url := "file://" + filepath.ToSlash(work)
	if runtime.GOOS == "windows" {
		url = "file:///" + filepath.ToSlash(work)
	}
	sel, err := selection.New([]string{"a/", "evil", "evil/", "ok.txt"})
	if err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	victim := filepath.Join(parent, "victim")
	if err := os.Mkdir(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(parent, "out")
	eng := New(Options{AllowFileProtocol: true, Force: true, NonInteractive: true})

	if _, err := eng.Fetch(context.Background(), Source{URL: url, Ref: "main"}, sel, outDir, Export, nil); !errors.Is(err, ErrSymlinkEscape) {
		t.Errorf("first fetch error = %v, want ErrSymlinkEscape", err)
	}
	assertLinksContained(t, outDir)

	if _, err := eng.Fetch(context.Background(), Source{URL: url, Ref: "second"}, sel, outDir, Export, nil); err != nil {
		t.Errorf("second fetch failed: %v", err)
	}
	assertDirEmpty(t, victim)
	assertExists(t, filepath.Join(outDir, "evil", "payload.txt"))
}

// TestExportRandomLinksStayContained exports random trees of files and links
// several times into the same directory and checks containment after each.
func TestExportRandomLinksStayContained(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	names := []string{"a", "b", "c"}
	steps := []string{"a", "b", "c", "..", "..", "."}
	accepted := 0
	for range 300 {
		parent := t.TempDir()
		for _, name := range names {
			if err := os.Mkdir(filepath.Join(parent, name), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		outDir := filepath.Join(parent, "out")
		for range 3 {
			tree := map[string]outputItem{}
			for range 5 {
				parts := make([]string, 1+rng.IntN(3))
				for i := range parts {
					parts[i] = names[rng.IntN(len(names))]
				}
				it := outputItem{path: strings.Join(parts, "/")}
				if rng.IntN(4) > 0 {
					target := make([]string, 1+rng.IntN(4))
					for i := range target {
						target[i] = steps[rng.IntN(len(steps))]
					}
					it.target = strings.Join(target, "/")
				}
				// A path cannot be both a directory and something else.
				clash := false
				for p := range tree {
					clash = clash || p == it.path || strings.HasPrefix(p, it.path+"/") || strings.HasPrefix(it.path, p+"/")
				}
				if !clash {
					tree[it.path] = it
				}
			}
			items := make([]outputItem, 0, len(tree))
			for _, it := range tree {
				items = append(items, it)
			}
			src, entries := stageItems(t, items)
			if _, _, err := exportSelected(src, outDir, entries, ""); err == nil {
				accepted++
			}
			assertLinksContained(t, outDir)
			for _, name := range names {
				assertDirEmpty(t, filepath.Join(parent, name))
			}
			if t.Failed() {
				t.Fatalf("items: %+v", items)
			}
		}
	}
	if accepted == 0 {
		t.Fatal("every random tree was refused; the test checks nothing")
	}
}
