package tui

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/SeeHy-Labs/seegit/internal/actions"
	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/providers"
	"github.com/SeeHy-Labs/seegit/internal/selection"
	"github.com/SeeHy-Labs/seegit/internal/tui/theme"
	"github.com/SeeHy-Labs/seegit/internal/updater"
)

func keyRune(r rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: r, Text: string(r)}
}

func keySpecial(code rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: code}
}

// execCmd runs a tea.Cmd synchronously in tests, unpacking tea.BatchMsg while
// skipping recurring spinner ticks so tests stay deterministic.
func execCmd(app *App, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	msg := cmd()
	switch m := msg.(type) {
	case nil, spinner.TickMsg:
		return
	case tea.BatchMsg:
		for _, sub := range m {
			execCmd(app, sub)
		}
	default:
		app.Update(m)
	}
}

func appSampleEntries() []engine.Entry {
	return []engine.Entry{
		{Path: "README.md", Mode: "100644", Kind: engine.KindFile},
		{Path: "scripts/build.sh", Mode: "100755", Kind: engine.KindFile, Executable: true},
		{Path: "src/app/main.go", Mode: "100644", Kind: engine.KindFile},
		{Path: "src/app/util.go", Mode: "100644", Kind: engine.KindFile},
		{Path: "docs/guide.md", Mode: "100644", Kind: engine.KindFile},
		{Path: "links/ref.txt", Mode: "120000", Kind: engine.KindSymlink},
		{Path: "submod", Mode: "160000", Kind: engine.KindSubmodule},
	}
}

func buildTUIFixtureRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())

	root := t.TempDir()
	workDir := filepath.Join(root, "work")
	bareDir := filepath.Join(root, "repo.git")

	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}

	runGit := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Fixture Author",
			"GIT_AUTHOR_EMAIL=fixture@example.invalid",
			"GIT_COMMITTER_NAME=Fixture Author",
			"GIT_COMMITTER_EMAIL=fixture@example.invalid",
			"GIT_CONFIG_NOSYSTEM=1",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}

	writeFile := func(rel, content string) {
		t.Helper()
		full := filepath.Join(workDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	runGit(workDir, "init", "-b", "main")
	runGit(workDir, "config", "user.name", "Fixture Author")
	runGit(workDir, "config", "user.email", "fixture@example.invalid")

	writeFile("README.md", "# TUI Fixture\n")
	writeFile("src/main.go", "package main\nfunc main() {}\n")
	writeFile("docs/intro.md", "# Intro\n")

	runGit(workDir, "add", "-A")
	runGit(workDir, "commit", "-m", "initial commit")

	runGit(root, "clone", "--bare", workDir, bareDir)
	runGit(bareDir, "config", "uploadpack.allowFilter", "true")

	bareURL := "file://" + filepath.ToSlash(bareDir)
	if runtime.GOOS == "windows" {
		bareURL = "file:///" + filepath.ToSlash(bareDir)
	}
	return bareURL
}

func TestBuildEquivalentCommand(t *testing.T) {
	sel, err := selection.New([]string{"src/", "docs/my guide.md"})
	if err != nil {
		t.Fatal(err)
	}

	got := BuildEquivalentCommand("seegit", "owner/repo", "v1.2.0", sel, engine.Export, "./out")
	want := "seegit get owner/repo --ref v1.2.0 'docs/my guide.md' src/ -o ./out"
	if got != want {
		t.Fatalf("BuildEquivalentCommand(Export) =\n  %q\nwant:\n  %q", got, want)
	}

	cloneSel, err := selection.New([]string{"src/"})
	if err != nil {
		t.Fatal(err)
	}
	gotClone := BuildEquivalentCommand("", "https://example.com/team/repo.git", "", cloneSel, engine.SparseClone, ".")
	wantClone := "seegit get https://example.com/team/repo.git --clone src/"
	if gotClone != wantClone {
		t.Fatalf("BuildEquivalentCommand(SparseClone) =\n  %q\nwant:\n  %q", gotClone, wantClone)
	}
}

func TestApp_OpenToBrowseFlow(t *testing.T) {
	app := NewApp(Config{
		BinName:     "seegit",
		RecentRepos: []string{"owner/recent"},
	})
	if app.screen != ScreenOpen {
		t.Fatalf("expected initial ScreenOpen, got %v", app.screen)
	}

	// Type URL "owner/demo" and press Enter.
	for _, r := range "owner/demo" {
		app.Update(keyRune(r))
	}
	_, cmd := app.Update(keySpecial(tea.KeyEnter))
	if cmd == nil {
		t.Fatal("expected loadTreeCmd on Enter from ScreenOpen")
	}
	if app.currentURL != "owner/demo" {
		t.Fatalf("expected currentURL=owner/demo, got %q", app.currentURL)
	}

	// Deliver treeLoadedMsg -> Browse screen populated.
	app.Update(treeLoadedMsg{
		url:     "owner/demo",
		ref:     "main",
		entries: appSampleEntries(),
	})
	if app.screen != ScreenBrowse {
		t.Fatalf("expected ScreenBrowse after treeLoadedMsg, got %v", app.screen)
	}
	if app.tree.Len() == 0 {
		t.Fatal("expected non-empty tree after treeLoadedMsg")
	}
	if app.repos[app.activeRepo].Status != StatusBrowsing {
		t.Fatalf("expected active repo StatusBrowsing, got %v", app.repos[app.activeRepo].Status)
	}
}

func TestApp_KeyboardNavigationAndControls(t *testing.T) {
	app := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "owner/demo",
		ThemeName:  "Catppuccin Mocha",
	})
	app.Update(tea.WindowSizeMsg{Width: 140, Height: 32})
	app.Update(treeLoadedMsg{url: "owner/demo", entries: appSampleEntries()})

	// Initial cursor is 0 ("docs/").
	if got := app.tree.CurrentRow().Path; got != "docs/" {
		t.Fatalf("expected first row docs/, got %q", got)
	}

	// j moves down, k moves up.
	app.Update(keyRune('j'))
	if app.tree.Cursor() != 1 {
		t.Fatalf("expected cursor 1 after j, got %d", app.tree.Cursor())
	}
	app.Update(keyRune('k'))
	if app.tree.Cursor() != 0 {
		t.Fatalf("expected cursor 0 after k, got %d", app.tree.Cursor())
	}

	// l expands docs/, h collapses it.
	lenBefore := app.tree.Len()
	app.Update(keyRune('l'))
	if app.tree.Len() <= lenBefore {
		t.Fatalf("expected expanded tree length > %d, got %d", lenBefore, app.tree.Len())
	}
	app.Update(keyRune('h'))
	if app.tree.Len() != lenBefore {
		t.Fatalf("expected collapsed tree length %d, got %d", lenBefore, app.tree.Len())
	}

	// Space toggles selection on docs/.
	app.Update(keySpecial(tea.KeySpace))
	if app.tree.CurrentRow().SelectState != SelectAll {
		t.Fatalf("expected docs/ SelectAll after Space, got %v", app.tree.CurrentRow().SelectState)
	}

	// a selects all under root.
	app.Update(keyRune('a'))
	if app.tree.SelectedCount() != len(appSampleEntries()) {
		t.Fatalf("expected all %d entries selected after a, got %d", len(appSampleEntries()), app.tree.SelectedCount())
	}
	// a again toggles all off.
	app.Update(keyRune('a'))
	if app.tree.SelectedCount() != 0 {
		t.Fatalf("expected 0 entries selected after second a, got %d", app.tree.SelectedCount())
	}

	// / enters fuzzy filter mode; typing "main" filters to src/app/main.go; Esc clears.
	app.Update(keyRune('/'))
	for _, r := range "main" {
		app.Update(keyRune(r))
	}
	if app.tree.Filter() != "main" {
		t.Fatalf("expected filter 'main', got %q", app.tree.Filter())
	}
	if app.tree.Len() == 0 || app.tree.CurrentRow().Path != "src/app/main.go" {
		t.Fatalf("expected fuzzy match src/app/main.go, got len=%d row=%v", app.tree.Len(), app.tree.CurrentRow())
	}
	app.Update(keySpecial(tea.KeyEscape))
	if app.tree.Filter() != "" {
		t.Fatalf("expected filter cleared on Esc, got %q", app.tree.Filter())
	}

	// p toggles preview pane.
	if !app.layout.ShowPreview {
		t.Fatal("expected preview visible by default at 140 cols")
	}
	app.Update(keyRune('p'))
	if app.layout.ShowPreview {
		t.Fatal("expected preview hidden after p")
	}
	app.Update(keyRune('p'))
	if !app.layout.ShowPreview {
		t.Fatal("expected preview visible after second p")
	}

	// ctrl+b collapses sidebar.
	if app.layout.SidebarCollapsed {
		t.Fatal("expected sidebar expanded by default at 140 cols")
	}
	app.Update(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	if !app.layout.SidebarCollapsed {
		t.Fatal("expected sidebar collapsed after ctrl+b")
	}
	app.Update(keyRune('['))
	if app.layout.SidebarCollapsed {
		t.Fatal("expected sidebar expanded after [")
	}

	// b enters ref switcher prompt, typing "v2.0" + Enter triggers reload cmd.
	app.Update(keyRune('b'))
	for _, r := range "v2.0" {
		app.Update(keyRune(r))
	}
	_, refCmd := app.Update(keySpecial(tea.KeyEnter))
	if refCmd == nil {
		t.Fatal("expected reload cmd after entering ref")
	}
	if app.currentRef != "v2.0" {
		t.Fatalf("expected currentRef=v2.0, got %q", app.currentRef)
	}

	// ? toggles help overlay, Esc closes it.
	app.Update(keyRune('?'))
	if !app.showHelp {
		t.Fatal("expected showHelp=true after ?")
	}
	if !strings.Contains(app.View().Content, "Keyboard & Mouse Reference") {
		t.Fatal("expected help overlay text in view")
	}
	app.Update(keySpecial(tea.KeyEscape))
	if app.showHelp {
		t.Fatal("expected showHelp=false after Esc")
	}

	// t cycles theme.
	firstTheme := app.palette.Name
	app.Update(keyRune('t'))
	if app.palette.Name == firstTheme {
		t.Fatalf("expected theme to change from %q after t", firstTheme)
	}
}

func TestApp_MouseInteractionsAndDividerDrag(t *testing.T) {
	app := NewApp(Config{
		BinName:     "seegit",
		InitialURL:  "owner/one",
		RecentRepos: []string{"owner/two"},
		ThemeName:   "Catppuccin Mocha",
	})
	app.Update(tea.WindowSizeMsg{Width: 140, Height: 32})
	app.Update(treeLoadedMsg{url: "owner/one", entries: appSampleEntries()})

	// 1. Click tree row 0 -> moves cursor and toggles selection.
	treeClickX := app.layout.Tree.X + 2
	treeClickY := app.layout.Tree.Y + 2 // row 0
	app.Update(tea.MouseClickMsg{X: treeClickX, Y: treeClickY, Button: tea.MouseLeft})
	if app.tree.Cursor() != 0 {
		t.Fatalf("expected cursor 0 after clicking tree row 0, got %d", app.tree.Cursor())
	}
	if app.tree.CurrentRow().SelectState != SelectAll {
		t.Fatalf("expected row 0 selected after mouse click, got %v", app.tree.CurrentRow().SelectState)
	}

	// 2. Click sidebar toggle -> collapses sidebar.
	togX := app.layout.SidebarToggle.X
	togY := app.layout.SidebarToggle.Y
	app.Update(tea.MouseClickMsg{X: togX, Y: togY, Button: tea.MouseLeft})
	if !app.layout.SidebarCollapsed {
		t.Fatal("expected sidebar collapsed after clicking toggle")
	}

	// Click toggle again -> expands sidebar.
	app.Update(tea.MouseClickMsg{X: app.layout.SidebarToggle.X, Y: app.layout.SidebarToggle.Y, Button: tea.MouseLeft})
	if app.layout.SidebarCollapsed {
		t.Fatal("expected sidebar expanded after second toggle click")
	}

	// 3. Click theme pill -> cycles theme.
	beforeTheme := app.palette.Name
	pillX := app.layout.ThemePill.X + 1
	pillY := app.layout.ThemePill.Y
	app.Update(tea.MouseClickMsg{X: pillX, Y: pillY, Button: tea.MouseLeft})
	if app.palette.Name == beforeTheme {
		t.Fatalf("expected theme to cycle from %q on ThemePill click", beforeTheme)
	}

	// 4. Drag divider between tree and preview -> updates splitRatio and DividerX.
	origDividerX := app.layout.DividerX
	app.Update(tea.MouseClickMsg{X: origDividerX, Y: app.layout.Tree.Y + 5, Button: tea.MouseLeft})
	if !app.draggingDivider {
		t.Fatal("expected draggingDivider=true after clicking DividerX")
	}
	targetX := origDividerX - 15
	app.Update(tea.MouseMotionMsg{X: targetX, Y: app.layout.Tree.Y + 5, Button: tea.MouseLeft})
	if app.layout.DividerX >= origDividerX {
		t.Fatalf("expected DividerX to move left from %d, got %d", origDividerX, app.layout.DividerX)
	}
	app.Update(tea.MouseReleaseMsg{X: targetX, Y: app.layout.Tree.Y + 5, Button: tea.MouseLeft})
	if app.draggingDivider {
		t.Fatal("expected draggingDivider=false after MouseReleaseMsg")
	}

	// 5. Click second repo in sidebar -> switches repo and returns load cmd.
	_, switchCmd := app.Update(tea.MouseClickMsg{
		X:      app.layout.Sidebar.X + 2,
		Y:      app.layout.Sidebar.Y + 3, // row index 1 = owner/two
		Button: tea.MouseLeft,
	})
	if switchCmd == nil {
		t.Fatal("expected loadTreeCmd when clicking second repo in sidebar")
	}
	if app.currentURL != "owner/two" {
		t.Fatalf("expected currentURL=owner/two after sidebar click, got %q", app.currentURL)
	}
}

func TestApp_FullBrowseReviewFetchFlow(t *testing.T) {
	bareURL := buildTUIFixtureRepo(t)
	eng := engine.New(engine.Options{
		AllowFileProtocol: true,
		NonInteractive:    true,
	})
	svc := actions.New(eng)

	app := NewApp(Config{
		BinName:    "seegit",
		InitialURL: bareURL,
		Service:    svc,
	})
	app.Update(tea.WindowSizeMsg{Width: 140, Height: 34})

	// Init triggers real actions.Service.List against the synthetic fixture repo.
	initCmd := app.Init()
	if initCmd == nil {
		t.Fatal("expected Init() to return loadTreeCmd")
	}
	execCmd(app, initCmd)
	if app.loadErr != nil {
		t.Fatalf("tree load failed: %v", app.loadErr)
	}
	if app.screen != ScreenBrowse {
		t.Fatalf("expected ScreenBrowse, got %v", app.screen)
	}

	// Select first folder ("docs/") with Space -> folder-only selection uses cone mode.
	app.Update(keySpecial(tea.KeySpace))
	sel, err := app.tree.BuildSelection()
	if err != nil || sel.IsEmpty() || !sel.UseCone() {
		t.Fatalf("expected non-empty cone selection, got %+v (err=%v)", sel, err)
	}

	// Press Enter -> Review screen.
	app.Update(keySpecial(tea.KeyEnter))
	if app.screen != ScreenReview {
		t.Fatalf("expected ScreenReview, got %v", app.screen)
	}

	// Export mode must NOT show cone-mode root-files warning.
	exportView := app.View().Content
	if !strings.Contains(exportView, "REVIEW") {
		t.Fatal("expected REVIEW mode pill in review screen")
	}
	if strings.Contains(exportView, "root-level repository files") {
		t.Fatal("did not expect cone-mode root-files warning in Export mode")
	}

	// Toggle mode to SparseClone via 'm' -> MUST show cone-mode root-files warning.
	app.Update(keyRune('m'))
	if app.mode != engine.SparseClone {
		t.Fatalf("expected SparseClone mode after m, got %v", app.mode)
	}
	cloneView := app.View().Content
	if !strings.Contains(cloneView, "root-level repository files") {
		t.Fatalf("expected cone-mode root-files warning in SparseClone mode:\n%s", cloneView)
	}

	// Toggle back to Export via Tab, set output directory to a temp path, and start Fetch!
	app.Update(keySpecial(tea.KeyTab))
	if app.mode != engine.Export {
		t.Fatalf("expected Export mode after Tab, got %v", app.mode)
	}

	outDir := filepath.Join(t.TempDir(), "exported")
	app.outDir = outDir

	_, fetchCmd := app.Update(keySpecial(tea.KeyEnter))
	if app.screen != ScreenFetch {
		t.Fatalf("expected ScreenFetch after Enter in Review, got %v", app.screen)
	}
	if fetchCmd == nil {
		t.Fatal("expected startFetchCmd on Enter from Review")
	}

	// Run fetchCmd synchronously and feed fetchDoneMsg back into the model.
	execCmd(app, fetchCmd)
	if app.fetchErr != nil {
		t.Fatalf("real fixture fetch failed: %v", app.fetchErr)
	}
	if app.fetchResult == nil || app.fetchResult.FilesCopied == 0 {
		t.Fatalf("expected files copied > 0, got %+v", app.fetchResult)
	}
	if app.repos[app.activeRepo].Status != StatusDone {
		t.Fatalf("expected repo StatusDone after fetch, got %v", app.repos[app.activeRepo].Status)
	}

	// Verify exported file exists on disk.
	if _, err := os.Stat(filepath.Join(outDir, "docs", "intro.md")); err != nil {
		t.Fatalf("expected exported docs/intro.md: %v", err)
	}

	fetchView := app.View().Content
	if !strings.Contains(fetchView, "FETCH") || !strings.Contains(fetchView, "Fetch Complete") || !strings.Contains(fetchView, "seegit get") {
		t.Fatalf("expected FETCH summary and equivalent command in view:\n%s", fetchView)
	}
}

func TestApp_ViewWidthsThemesAndNoColor(t *testing.T) {
	widths := []int{60, 100, 140}
	height := 30
	themes := []struct {
		name    string
		noColor bool
	}{
		{name: "Catppuccin Mocha", noColor: false},
		{name: "Terminal", noColor: false},
		{name: "Catppuccin Mocha", noColor: true},
	}

	for _, th := range themes {
		for _, w := range widths {
			label := th.name
			if th.noColor {
				label += "+NO_COLOR"
			}
			t.Run(label+"/"+strings.TrimSpace(theme.ByName(th.name).Name)+"/"+itoa(w), func(t *testing.T) {
				app := NewApp(Config{
					BinName:     "seegit",
					InitialURL:  "owner/demo",
					ThemeName:   th.name,
					NoColor:     th.noColor,
					RecentRepos: []string{"owner/other"},
				})
				app.Update(tea.WindowSizeMsg{Width: w, Height: height})
				app.Update(treeLoadedMsg{url: "owner/demo", entries: appSampleEntries()})
				app.Update(keySpecial(tea.KeySpace)) // select first item so preview command box renders

				v := app.View()
				if !v.AltScreen {
					t.Fatal("expected View.AltScreen = true")
				}
				if v.MouseMode != tea.MouseModeCellMotion {
					t.Fatalf("expected View.MouseMode = MouseModeCellMotion, got %v", v.MouseMode)
				}
				if strings.TrimSpace(v.Content) == "" {
					t.Fatal("expected non-empty rendered view")
				}

				gotW := lipgloss.Width(v.Content)
				gotH := lipgloss.Height(v.Content)
				if gotW > w {
					t.Errorf("rendered width %d exceeds terminal width %d", gotW, w)
				}
				if gotH > height {
					t.Errorf("rendered height %d exceeds terminal height %d", gotH, height)
				}
				if !strings.Contains(v.Content, "BROWSE") {
					t.Error("expected BROWSE mode pill in status bar")
				}
				if !strings.Contains(v.Content, th.name) {
					t.Errorf("expected theme name %q in status bar", th.name)
				}

				switch w {
				case 60:
					if !app.layout.SidebarCollapsed || app.layout.Sidebar.W != SidebarWidthCollapsed {
						t.Errorf("expected 5-col sidebar dot strip at 60 cols, got collapsed=%v w=%d", app.layout.SidebarCollapsed, app.layout.Sidebar.W)
					}
					if app.layout.ShowPreview {
						t.Error("expected preview hidden by default at 60 cols")
					}
				case 100:
					if app.layout.SidebarCollapsed {
						t.Error("expected expanded sidebar at 100 cols")
					}
					if app.layout.ShowPreview {
						t.Error("expected preview hidden by default at 100 cols")
					}
				case 140:
					if app.layout.SidebarCollapsed || !app.layout.ShowPreview {
						t.Errorf("expected 3 panes at 140 cols, got collapsed=%v showPreview=%v", app.layout.SidebarCollapsed, app.layout.ShowPreview)
					}
					if !strings.Contains(v.Content, "Preview") || !strings.Contains(v.Content, "Will run") {
						t.Error("expected Preview pane and Will run box at 140 cols")
					}
				}
			})
		}
	}
}

func TestApp_BracketedPaste(t *testing.T) {
	app := NewApp(Config{BinName: "seegit"})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 30})

	// Paste URL on Open screen (with surrounding whitespace/newline).
	app.Update(tea.PasteMsg{Content: "  https://github.com/pbakaus/impeccable\n"})
	if app.urlInput != "https://github.com/pbakaus/impeccable" {
		t.Fatalf("expected pasted URL, got %q", app.urlInput)
	}

	// Tab to Ref field and paste ref.
	app.Update(keySpecial(tea.KeyTab))
	app.Update(tea.PasteMsg{Content: "main\r\n"})
	if app.openRefInput != "main" {
		t.Fatalf("expected pasted ref 'main', got %q", app.openRefInput)
	}

	// Simulate loaded tree -> Browse screen, test paste into filter and ref switcher.
	app.Update(treeLoadedMsg{url: app.urlInput, ref: app.openRefInput, entries: appSampleEntries()})
	app.Update(keyRune('/'))
	app.Update(tea.PasteMsg{Content: "guide.md\n"})
	if app.filterInput != "guide.md" || app.tree.Filter() != "guide.md" {
		t.Fatalf("expected pasted filter 'guide.md', got filterInput=%q tree=%q", app.filterInput, app.tree.Filter())
	}
	app.Update(keySpecial(tea.KeyEsc))

	app.Update(keyRune('b'))
	app.refInput = ""
	app.Update(tea.PasteMsg{Content: "v1.2.3\n"})
	if app.refInput != "v1.2.3" {
		t.Fatalf("expected pasted refInput 'v1.2.3', got %q", app.refInput)
	}
	app.Update(keySpecial(tea.KeyEsc))

	// Select an item, go to Review, open output dir editor ('o'), and paste path.
	app.Update(keySpecial(tea.KeySpace))
	app.Update(keySpecial(tea.KeyEnter))
	app.Update(keyRune('o'))
	app.outDir = ""
	app.Update(tea.PasteMsg{Content: "./my-impeccable-parts\n"})
	if app.outDir != "./my-impeccable-parts" {
		t.Fatalf("expected pasted outDir './my-impeccable-parts', got %q", app.outDir)
	}
}

func itoa(n int) string {
	switch n {
	case 60:
		return "60"
	case 100:
		return "100"
	case 140:
		return "140"
	default:
		return "other"
	}
}

type stubMetaProvider struct {
	meta *providers.RepoMeta
	err  error
}

func (s *stubMetaProvider) Name() string      { return "stub" }
func (s *stubMetaProvider) Match(string) bool { return true }
func (s *stubMetaProvider) Meta(_ context.Context, _ engine.Source) (*providers.RepoMeta, error) {
	return s.meta, s.err
}

func TestApp_MetaLoadedPreviewAndPersistenceCallbacks(t *testing.T) {
	var openedRepos []string
	var themeChanges []string

	reg := providers.NewRegistry(&stubMetaProvider{
		meta: &providers.RepoMeta{
			Host:          "github.com",
			FullName:      "owner/demo",
			Description:   "Fast sparse Git browser",
			DefaultBranch: "main",
			FileSizes: map[string]int64{
				"README.md": 2048,
			},
		},
	})

	app := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "owner/demo",
		ThemeName:  "Catppuccin Mocha",
		Providers:  reg,
		OnRepoOpened: func(repoURL string) {
			openedRepos = append(openedRepos, repoURL)
		},
		OnThemeChange: func(themeName string) {
			themeChanges = append(themeChanges, themeName)
		},
	})
	app.Update(tea.WindowSizeMsg{Width: 140, Height: 34})

	// Init returns a non-nil batched command when Providers is configured.
	if cmd := app.Init(); cmd == nil {
		t.Fatal("expected Init() command when InitialURL and Providers are set")
	}

	// Failed treeLoadedMsg must NOT fire OnRepoOpened.
	app.Update(treeLoadedMsg{url: "owner/demo", err: errors.New("boom")})
	if len(openedRepos) != 0 {
		t.Fatalf("expected OnRepoOpened not called on error, got %v", openedRepos)
	}

	// Successful treeLoadedMsg fires OnRepoOpened.
	app.Update(treeLoadedMsg{url: "owner/demo", entries: appSampleEntries()})
	if len(openedRepos) != 1 || openedRepos[0] != "owner/demo" {
		t.Fatalf("expected OnRepoOpened([owner/demo]), got %v", openedRepos)
	}

	// Stale metaLoadedMsg for another repo is ignored.
	app.Update(metaLoadedMsg{
		url:  "owner/other",
		meta: &providers.RepoMeta{Description: "Wrong repo"},
	})
	if app.repoMeta != nil {
		t.Fatalf("expected stale metaLoadedMsg to be ignored, got %+v", app.repoMeta)
	}

	// Matching metaLoadedMsg populates preview with description, default branch, and file size.
	metaMsg := app.loadMetaCmd("owner/demo", "")()
	app.Update(metaMsg)
	if app.repoMeta == nil {
		t.Fatal("expected repoMeta to be populated")
	}

	// Navigate cursor to README.md so its file size renders in Preview.
	for i := 0; i < app.tree.Len(); i++ {
		if app.tree.CurrentRow() != nil && app.tree.CurrentRow().Path == "README.md" {
			break
		}
		app.Update(keyRune('j'))
	}
	if app.tree.CurrentRow() == nil || app.tree.CurrentRow().Path != "README.md" {
		t.Fatalf("failed to focus README.md, got %+v", app.tree.CurrentRow())
	}

	view := app.View().Content
	for _, want := range []string{"Fast sparse Git browser", "Default branch: main", "2.0 KiB"} {
		if !strings.Contains(view, want) {
			t.Errorf("preview view missing %q:\n%s", want, view)
		}
	}

	// Cycling theme via 't' fires OnThemeChange.
	app.Update(keyRune('t'))
	if len(themeChanges) != 1 || themeChanges[0] != app.palette.Name {
		t.Fatalf("expected OnThemeChange to fire with %q after 't', got %v", app.palette.Name, themeChanges)
	}

	// Clicking the theme pill also fires OnThemeChange.
	pillX := app.layout.ThemePill.X + 1
	pillY := app.layout.ThemePill.Y
	app.Update(tea.MouseClickMsg{X: pillX, Y: pillY, Button: tea.MouseLeft})
	if len(themeChanges) != 2 || themeChanges[1] != app.palette.Name {
		t.Fatalf("expected OnThemeChange to fire with %q after pill click, got %v", app.palette.Name, themeChanges)
	}
}

func TestApp_OpenScreenRenderingAndKeys(t *testing.T) {
	// Empty state (no recent repos).
	emptyApp := NewApp(Config{BinName: "seegit"})
	emptyApp.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	if cmd := emptyApp.Init(); cmd != nil {
		t.Fatal("expected nil Init() cmd on ScreenOpen")
	}
	emptyView := emptyApp.View().Content
	if !strings.Contains(emptyView, "Open Git Repository") || !strings.Contains(emptyView, "OPEN") {
		t.Fatalf("expected Open screen header and OPEN pill:\n%s", emptyView)
	}
	if strings.Contains(emptyView, "Recent repositories:") {
		t.Fatalf("did not expect Recent repositories section when empty:\n%s", emptyView)
	}
	// Enter with empty URL and no recent repos is a no-op.
	if _, cmd := emptyApp.Update(keySpecial(tea.KeyEnter)); cmd != nil {
		t.Fatal("expected nil cmd on Enter with empty URL and no recents")
	}

	// Open screen with recent repos, URL vs Ref focus, up/down, backspace, ctrl+u, esc, enter.
	app := NewApp(Config{
		BinName:     "seegit",
		RecentRepos: []string{"", "owner/alpha", "owner/alpha", "owner/beta"},
	})
	app.repos[0].Ref = "develop"
	app.Update(tea.WindowSizeMsg{Width: 100, Height: 28})

	// Render with URL field focused and recent repos.
	viewURL := app.View().Content
	if !strings.Contains(viewURL, "Recent repositories:") || !strings.Contains(viewURL, "owner/alpha") || !strings.Contains(viewURL, "owner/beta") {
		t.Fatalf("expected recent repos in Open screen:\n%s", viewURL)
	}

	// Type URL, backspace, ctrl+u.
	for _, r := range "owner/tmp" {
		app.Update(keyRune(r))
	}
	app.Update(keySpecial(tea.KeyBackspace))
	if app.urlInput != "owner/tm" {
		t.Fatalf("expected urlInput='owner/tm' after backspace, got %q", app.urlInput)
	}
	app.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	if app.urlInput != "" {
		t.Fatalf("expected empty urlInput after ctrl+u, got %q", app.urlInput)
	}

	// Tab to Ref field, render Ref focused, type, backspace, ctrl+u.
	app.Update(keySpecial(tea.KeyTab))
	if app.openField != 1 {
		t.Fatalf("expected openField=1 after Tab, got %d", app.openField)
	}
	for _, r := range "v1.0" {
		app.Update(keyRune(r))
	}
	viewRef := app.View().Content
	if !strings.Contains(viewRef, "v1.0▌") {
		t.Fatalf("expected Ref cursor in Open screen:\n%s", viewRef)
	}
	app.Update(keySpecial(tea.KeyBackspace))
	if app.openRefInput != "v1." {
		t.Fatalf("expected openRefInput='v1.' after backspace, got %q", app.openRefInput)
	}
	app.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	if app.openRefInput != "" {
		t.Fatalf("expected empty openRefInput after ctrl+u, got %q", app.openRefInput)
	}

	// Recent cursor down/up with bounds clamping.
	app.Update(keySpecial(tea.KeyDown))
	if app.recentCursor != 1 {
		t.Fatalf("expected recentCursor=1 after down, got %d", app.recentCursor)
	}
	app.Update(keySpecial(tea.KeyDown)) // clamped at len-1
	if app.recentCursor != 1 {
		t.Fatalf("expected recentCursor clamped at 1, got %d", app.recentCursor)
	}
	app.Update(keySpecial(tea.KeyUp))
	if app.recentCursor != 0 {
		t.Fatalf("expected recentCursor=0 after up, got %d", app.recentCursor)
	}

	// Render error state on Open screen.
	app.loadErr = errors.New("network unreachable")
	if !strings.Contains(app.View().Content, "network unreachable") {
		t.Fatal("expected loadErr displayed on Open screen")
	}

	// Esc quits from Open screen.
	if _, cmd := app.Update(keySpecial(tea.KeyEscape)); cmd == nil {
		t.Fatal("expected quit cmd on Esc from Open screen")
	}

	// Enter with empty URL opens the highlighted recent repo (preserving its Ref).
	_, openCmd := app.Update(keySpecial(tea.KeyEnter))
	if openCmd == nil {
		t.Fatal("expected loadRepoCmd on Enter with recent repo")
	}
	if app.screen != ScreenBrowse || app.currentURL != "owner/alpha" || app.currentRef != "develop" {
		t.Fatalf("unexpected state after opening recent repo: screen=%v url=%q ref=%q", app.screen, app.currentURL, app.currentRef)
	}
}

func TestApp_FetchScreenAndKeys(t *testing.T) {
	app := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "owner/demo",
		ThemeName:  "Catppuccin Mocha",
	})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	app.Update(treeLoadedMsg{url: "owner/demo", entries: appSampleEntries()})
	app.Update(keySpecial(tea.KeySpace))
	app.screen = ScreenFetch
	app.fetching = true
	app.mode = engine.SparseClone
	app.force = true

	// 1. In-progress with 0 events renders "Preparing fetch...".
	if !strings.Contains(app.View().Content, "Preparing fetch...") {
		t.Fatalf("expected 'Preparing fetch...' when no events yet:\n%s", app.View().Content)
	}

	// 2. Deliver fetchProgressMsg events (both indeterminate and percentage).
	app.Update(fetchProgressMsg{event: engine.Event{Stage: "clone", Percent: -1, Message: "starting"}})
	for i := 0; i < 9; i++ {
		app.Update(fetchProgressMsg{event: engine.Event{Stage: "checkout", Percent: float64(i * 10), Message: "files"}})
	}
	inProgView := app.View().Content
	if !strings.Contains(inProgView, "Fetching...") || !strings.Contains(inProgView, "[checkout] 80% files") {
		t.Fatalf("expected progress events in fetch screen:\n%s", inProgView)
	}

	// Enter while still fetching should NOT leave ScreenFetch.
	app.Update(keySpecial(tea.KeyEnter))
	if app.screen != ScreenFetch {
		t.Fatalf("expected Enter while fetching to remain on ScreenFetch, got %v", app.screen)
	}

	// 3. Deliver fetchDoneMsg with error.
	app.Update(fetchDoneMsg{err: errors.New("permission denied")})
	if app.fetching {
		t.Fatal("expected fetching=false after fetchDoneMsg")
	}
	if app.repos[app.activeRepo].Status != StatusError {
		t.Fatalf("expected StatusError after failed fetch, got %v", app.repos[app.activeRepo].Status)
	}
	errView := app.View().Content
	if !strings.Contains(errView, "Fetch Failed") || !strings.Contains(errView, "permission denied") {
		t.Fatalf("expected Fetch Failed view:\n%s", errView)
	}

	// 4. Deliver fetchDoneMsg with warnings, cone mode, and LFS (pulled and not pulled).
	app.Update(fetchDoneMsg{
		result: &engine.Result{
			OutputDir:   "./out",
			FilesCopied: 4,
			ConeMode:    true,
			LFSDetected: true,
			LFSPulled:   false,
			Warnings:    []string{"skipped submodule submod"},
		},
	})
	warnView := app.View().Content
	for _, want := range []string{"Fetch Complete", "pointers detected", "cone mode", "skipped submodule submod", "--force"} {
		if !strings.Contains(warnView, want) {
			t.Errorf("completed fetch view missing %q:\n%s", want, warnView)
		}
	}

	app.fetchResult.LFSPulled = true
	if !strings.Contains(app.View().Content, "Git LFS:      pulled") {
		t.Fatal("expected 'Git LFS:      pulled' when LFSPulled=true")
	}

	// 5. handleFetchKey: ?, t, enter -> browse, esc -> browse, q -> quit.
	app.Update(keyRune('?'))
	if !app.showHelp {
		t.Fatal("expected showHelp=true on ? in ScreenFetch")
	}
	app.Update(keyRune('?'))
	if app.showHelp {
		t.Fatal("expected showHelp=false on second ?")
	}

	beforeTheme := app.palette.Name
	app.Update(keyRune('t'))
	if app.palette.Name == beforeTheme {
		t.Fatal("expected theme to cycle on t in ScreenFetch")
	}

	app.Update(keySpecial(tea.KeyEnter))
	if app.screen != ScreenBrowse {
		t.Fatalf("expected Enter after fetch done to return to ScreenBrowse, got %v", app.screen)
	}

	app.screen = ScreenFetch
	app.Update(keySpecial(tea.KeyEscape))
	if app.screen != ScreenBrowse {
		t.Fatalf("expected Esc to return to ScreenBrowse, got %v", app.screen)
	}

	app.screen = ScreenFetch
	if _, cmd := app.Update(keyRune('q')); cmd == nil {
		t.Fatal("expected tea.Quit on q in ScreenFetch")
	}

	// Zero dimensions guard in renderFetchScreen.
	if got := renderFetchScreen("seegit", "o/r", "", selection.Selection{}, engine.Export, ".", false, false, nil, nil, nil, 0, 0, app.styles); got != "" {
		t.Fatalf("expected empty string for zero-size renderFetchScreen, got %q", got)
	}
}

func TestApp_ReviewScreenKeysAndOutDirEdit(t *testing.T) {
	app := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "owner/demo",
		InitialRef: "main",
	})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 22})
	app.Update(treeLoadedMsg{url: "owner/demo", ref: "main", entries: appSampleEntries()})
	app.Update(keyRune('a')) // select all
	app.Update(keySpecial(tea.KeyEnter))
	if app.screen != ScreenReview {
		t.Fatalf("expected ScreenReview, got %v", app.screen)
	}

	// f toggles force.
	app.Update(keyRune('f'))
	if !app.force {
		t.Fatal("expected force=true after f")
	}
	reviewView := app.View().Content
	if !strings.Contains(reviewView, "[x]") || !strings.Contains(reviewView, "--force") {
		t.Fatalf("expected [x] and --force in Review screen:\n%s", reviewView)
	}

	// o enters output dir edit mode; type, backspace, enter exits edit mode.
	app.Update(keyRune('o'))
	if app.inputMode != inputOutDir {
		t.Fatalf("expected inputOutDir after o, got %v", app.inputMode)
	}
	if !strings.Contains(app.View().Content, "▌") {
		t.Fatal("expected cursor in output dir editor")
	}
	app.Update(keyRune('X'))
	if !strings.HasSuffix(app.outDir, "X") {
		t.Fatalf("expected outDir to end with X, got %q", app.outDir)
	}
	app.Update(keySpecial(tea.KeyBackspace))
	if strings.HasSuffix(app.outDir, "X") {
		t.Fatalf("expected X removed after backspace, got %q", app.outDir)
	}
	app.Update(keySpecial(tea.KeyEnter))
	if app.inputMode != inputNone {
		t.Fatalf("expected inputNone after Enter in outDir edit, got %v", app.inputMode)
	}

	// Re-enter outDir edit and exit with Esc.
	app.Update(keyRune('o'))
	app.Update(keySpecial(tea.KeyEscape))
	if app.inputMode != inputNone {
		t.Fatalf("expected inputNone after Esc in outDir edit, got %v", app.inputMode)
	}

	// ?, t, q, esc on Review screen.
	app.Update(keyRune('?'))
	if !app.showHelp {
		t.Fatal("expected showHelp=true on ? in Review")
	}
	app.Update(keyRune('q')) // q closes help overlay when showHelp is true
	if app.showHelp {
		t.Fatal("expected showHelp=false on q while help is open")
	}

	beforeTheme := app.palette.Name
	app.Update(keyRune('t'))
	if app.palette.Name == beforeTheme {
		t.Fatal("expected theme cycle on t in Review")
	}

	if _, cmd := app.Update(keyRune('q')); cmd == nil {
		t.Fatal("expected quit cmd on q in Review")
	}

	app.Update(keySpecial(tea.KeyEscape))
	if app.screen != ScreenBrowse {
		t.Fatalf("expected Esc to return to ScreenBrowse, got %v", app.screen)
	}

	// renderReviewScreen edge cases: zero size, empty outDir, truncated path list.
	if got := renderReviewScreen("seegit", "o/r", "", selection.Selection{}, engine.Export, "", false, false, 0, 0, app.styles); got != "" {
		t.Fatalf("expected empty string for zero-size renderReviewScreen, got %q", got)
	}
	manySel, _ := selection.New([]string{"a.go", "b.go", "c.go", "d.go", "e.go"})
	shortReview := renderReviewScreen("seegit", "o/r", "v1", manySel, engine.Export, "", false, false, 80, 18, app.styles)
	if !strings.Contains(shortReview, "... and") {
		t.Fatalf("expected truncated path list indicator:\n%s", shortReview)
	}
}

func TestApp_TreePaneStatesBrowseKeysAndMouseWheel(t *testing.T) {
	app := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "owner/demo",
	})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 28})

	// 1. Loading state.
	if !strings.Contains(app.View().Content, "Loading repository tree...") {
		t.Fatal("expected loading state in tree pane")
	}

	// 2. Load error state.
	app.Update(treeLoadedMsg{url: "owner/demo", err: errors.New("404 not found")})
	if !strings.Contains(app.View().Content, "404 not found") {
		t.Fatal("expected load error in tree pane")
	}

	// 3. Empty tree state.
	app.Update(treeLoadedMsg{url: "owner/demo", entries: nil})
	if !strings.Contains(app.View().Content, "Empty tree") {
		t.Fatal("expected 'Empty tree' in tree pane")
	}

	// 4. Populate tree, test filter prompt + no matching paths + backspace + enter + esc.
	app.Update(treeLoadedMsg{url: "owner/demo", ref: "main", entries: appSampleEntries()})
	app.Update(keyRune('/'))
	for _, r := range "zzz" {
		app.Update(keyRune(r))
	}
	filterView := app.View().Content
	if !strings.Contains(filterView, "Filter: /zzz▌") || !strings.Contains(filterView, "No matching paths") {
		t.Fatalf("expected active filter prompt and 'No matching paths':\n%s", filterView)
	}
	app.Update(keySpecial(tea.KeyBackspace))
	if app.filterInput != "zz" {
		t.Fatalf("expected filterInput='zz' after backspace, got %q", app.filterInput)
	}
	app.Update(keySpecial(tea.KeyEnter)) // keeps filter active outside input mode
	if app.inputMode != inputNone || app.tree.Filter() != "zz" {
		t.Fatalf("expected filter kept after Enter, got mode=%v filter=%q", app.inputMode, app.tree.Filter())
	}
	if !strings.Contains(app.View().Content, "[/zz]") {
		t.Fatal("expected active filter badge [/zz] in tree header")
	}
	app.Update(keySpecial(tea.KeyEscape)) // clears active filter
	if app.tree.Filter() != "" {
		t.Fatalf("expected filter cleared on Esc, got %q", app.tree.Filter())
	}

	// 5. Active ref picker modal + typing + backspace + esc.
	app.Update(keyRune('b'))
	for _, r := range "main" {
		app.Update(keyRune(r))
	}
	app.Update(keySpecial(tea.KeyBackspace))
	refPromptView := app.View().Content
	if !strings.Contains(refPromptView, "Switch Ref") || !strings.Contains(refPromptView, "mai▌") {
		t.Fatalf("expected active ref picker modal:\n%s", refPromptView)
	}
	app.Update(keySpecial(tea.KeyEscape))
	if app.inputMode != inputNone {
		t.Fatal("expected ref prompt closed on Esc")
	}

	// 6. Browse navigation keys: G, g, pgdown, pgup, MouseWheelDown, MouseWheelUp, q, ctrl+c.
	app.Update(keyRune('G'))
	if app.tree.Cursor() != app.tree.Len()-1 {
		t.Fatalf("expected cursor at bottom after G, got %d", app.tree.Cursor())
	}
	app.Update(keyRune('g'))
	if app.tree.Cursor() != 0 {
		t.Fatalf("expected cursor at top after g, got %d", app.tree.Cursor())
	}
	app.Update(keySpecial(tea.KeyPgDown))
	app.Update(keySpecial(tea.KeyPgUp))
	if app.tree.Cursor() != 0 {
		t.Fatalf("expected cursor back at 0 after pgup, got %d", app.tree.Cursor())
	}

	app.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if app.tree.Cursor() != 1 {
		t.Fatalf("expected cursor=1 after MouseWheelDown, got %d", app.tree.Cursor())
	}
	app.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if app.tree.Cursor() != 0 {
		t.Fatalf("expected cursor=0 after MouseWheelUp, got %d", app.tree.Cursor())
	}

	if _, cmd := app.Update(keyRune('q')); cmd == nil {
		t.Fatal("expected quit cmd on q in Browse")
	}
	if _, cmd := app.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}); cmd == nil {
		t.Fatal("expected quit cmd on ctrl+c")
	}

	// 7. Nil service & provider error paths in async commands.
	if msg := app.loadTreeCmd("owner/demo", "")(); msg.(treeLoadedMsg).err == nil {
		t.Fatal("expected error from loadTreeCmd when Service is nil")
	}
	if cmd := app.loadMetaCmd("owner/demo", ""); cmd != nil {
		t.Fatal("expected nil cmd from loadMetaCmd when Providers is nil")
	}
	app.cfg.Providers = providers.NewRegistry(&stubMetaProvider{err: errors.New("api down")})
	if msg := app.loadMetaCmd("owner/demo", "")(); msg.(metaLoadedMsg).meta != nil {
		t.Fatal("expected nil meta on provider error")
	}
	app.Update(keySpecial(tea.KeySpace))
	if msg := app.startFetchCmd()(); msg.(fetchDoneMsg).err == nil {
		t.Fatal("expected error from startFetchCmd when Service is nil")
	}

	// Zero-size guards.
	app.width, app.height = 0, 0
	if got := app.renderContent(); got != "" {
		t.Fatalf("expected empty renderContent on zero size, got %q", got)
	}
	if got := app.renderTreePane(0, 0); got != "" {
		t.Fatalf("expected empty renderTreePane on zero size, got %q", got)
	}
}

func TestTUI_EnumsHelpersAndFormatting(t *testing.T) {
	// dropLastRune: empty, ASCII, multi-byte UTF-8 / Hebrew, emoji.
	runeTests := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"a", ""},
		{"abc", "ab"},
		{"שלום", "שלו"},
		{"hi🎉", "hi"},
	}
	for _, tc := range runeTests {
		if got := dropLastRune(tc.in); got != tc.want {
			t.Errorf("dropLastRune(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Screen.String() & Screen.PillLabel().
	screenCases := []struct {
		s    Screen
		str  string
		pill string
	}{
		{ScreenOpen, "open", "OPEN"},
		{ScreenBrowse, "browse", "BROWSE"},
		{ScreenReview, "review", "REVIEW"},
		{ScreenFetch, "fetch", "FETCH"},
		{Screen(99), "unknown", "SEEGIT"},
	}
	for _, tc := range screenCases {
		if got := tc.s.String(); got != tc.str {
			t.Errorf("Screen(%d).String() = %q, want %q", tc.s, got, tc.str)
		}
		if got := tc.s.PillLabel(); got != tc.pill {
			t.Errorf("Screen(%d).PillLabel() = %q, want %q", tc.s, got, tc.pill)
		}
	}

	// Breakpoint.String().
	bpCases := []struct {
		bp   Breakpoint
		want string
	}{
		{BreakpointNarrow, "narrow"},
		{BreakpointMedium, "medium"},
		{BreakpointWide, "wide"},
		{Breakpoint(99), "narrow"},
	}
	for _, tc := range bpCases {
		if got := tc.bp.String(); got != tc.want {
			t.Errorf("Breakpoint(%d).String() = %q, want %q", tc.bp, got, tc.want)
		}
	}

	// RepoStatus.String() and statusDot for all 5 states.
	styles := theme.NewStyles(theme.Default(), true)
	statusCases := []struct {
		st   RepoStatus
		want string
		dot  string
	}{
		{StatusIdle, "idle", "○"},
		{StatusBrowsing, "browsing", "●"},
		{StatusFetching, "fetching", "●"},
		{StatusDone, "done", "●"},
		{StatusError, "error", "●"},
	}
	for _, tc := range statusCases {
		if got := tc.st.String(); got != tc.want {
			t.Errorf("RepoStatus(%d).String() = %q, want %q", tc.st, got, tc.want)
		}
		if got := statusDot(tc.st, styles); !strings.Contains(got, tc.dot) {
			t.Errorf("statusDot(%v) = %q, want %q", tc.st, got, tc.dot)
		}
	}

	// SelectState.String() and plainSelectMark.
	selCases := []struct {
		st   SelectState
		str  string
		mark string
	}{
		{SelectNone, "none", "[ ]"},
		{SelectPartial, "partial", "[-]"},
		{SelectAll, "all", "[x]"},
	}
	for _, tc := range selCases {
		if got := tc.st.String(); got != tc.str {
			t.Errorf("SelectState(%d).String() = %q, want %q", tc.st, got, tc.str)
		}
		if got := plainSelectMark(tc.st); got != tc.mark {
			t.Errorf("plainSelectMark(%v) = %q, want %q", tc.st, got, tc.mark)
		}
	}

	// preview.formatBytes across all units.
	byteCases := []struct {
		n    int64
		want string
	}{
		{0, "0 B"},
		{512, "512 B"},
		{1024, "1.0 KiB"},
		{1024 * 1024, "1.0 MiB"},
		{2 * 1024 * 1024 * 1024, "2.0 GiB"},
		{1024 * 1024 * 1024 * 1024, "1.0 TiB"},
	}
	for _, tc := range byteCases {
		if got := formatBytes(tc.n); got != tc.want {
			t.Errorf("formatBytes(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}

	// RepoItem.DisplayLabel, repoLabel, defaultOutDirName, shellQuote, statusbar/sidebar/preview edge cases.
	if got := (RepoItem{URL: "owner/repo", Label: "Custom"}).DisplayLabel(); got != "Custom" {
		t.Errorf("DisplayLabel(custom) = %q, want Custom", got)
	}
	if got := repoLabel(""); got != "(empty)" {
		t.Errorf("repoLabel('') = %q, want (empty)", got)
	}
	if got := repoLabel("git@github.com:org/tool.git"); got != "org/tool" {
		t.Errorf("repoLabel(scp) = %q, want org/tool", got)
	}
	if got := repoLabel("solo"); got != "solo" {
		t.Errorf("repoLabel(solo) = %q, want solo", got)
	}
	if got := defaultOutDirName(""); got != "out" {
		t.Errorf("defaultOutDirName('') = %q, want out", got)
	}
	if got := defaultOutDirName("solo"); got != "solo" {
		t.Errorf("defaultOutDirName('solo') = %q, want solo", got)
	}
	if got := shellQuote(""); got != "''" {
		t.Errorf("shellQuote('') = %q, want ''", got)
	}
	if got := shellQuote("it's ok"); got != `'it'\''s ok'` {
		t.Errorf("shellQuote(quote) = %q", got)
	}
	if got := themePillText(""); !strings.Contains(got, theme.Default().Name) {
		t.Errorf("themePillText('') = %q, want default theme name", got)
	}
	if got := renderStatusBar(ScreenBrowse, "hints", "Nord", 0, styles); got != "" {
		t.Errorf("renderStatusBar(width=0) = %q, want empty", got)
	}
	if got := renderStatusBar(ScreenBrowse, "hints", "Catppuccin Mocha", 10, styles); got == "" {
		t.Error("expected non-empty narrow renderStatusBar")
	}
	if got := renderSidebar(nil, -1, false, true, 24, 10, styles); !strings.Contains(got, "No repos yet") {
		t.Errorf("expected 'No repos yet' in empty sidebar:\n%s", got)
	}
	if got := renderSidebar([]RepoItem{{URL: "a/b", Status: StatusIdle}}, 0, true, false, 3, 6, styles); got == "" {
		t.Error("expected non-empty narrow collapsed sidebar")
	}
	if got := renderSidebar(nil, -1, false, false, 0, 0, styles); got != "" {
		t.Error("expected empty sidebar for zero size")
	}
	if got := renderPreview(nil, nil, "seegit", "", "", selection.Selection{}, engine.Export, "", true, 40, 15, styles); !strings.Contains(got, "No item focused") {
		t.Errorf("expected 'No item focused' in empty preview:\n%s", got)
	}
	if got := renderPreview(nil, nil, "seegit", "", "", selection.Selection{}, engine.Export, "", false, 0, 0, styles); got != "" {
		t.Error("expected empty preview for zero size")
	}
	for _, row := range []TreeRow{
		{Path: "run.sh", Kind: engine.KindFile, Mode: "100755", Executable: true},
		{Path: "link", Kind: engine.KindSymlink, Mode: "120000"},
		{Path: "sub", Kind: engine.KindSubmodule, Mode: "160000"},
	} {
		out := renderPreview(&row, nil, "seegit", "o/r", "", selection.Selection{}, engine.Export, "", false, 50, 15, styles)
		if !strings.Contains(out, row.Path) {
			t.Errorf("renderPreview missing %q", row.Path)
		}
	}
}

func TestApp_GUIPolishTopBarHoverScrollbarToastAndModals(t *testing.T) {
	// Build a larger tree (> 20 entries) so proportional scrollbar triggers.
	entries := append([]engine.Entry{}, appSampleEntries()...)
	for i := 0; i < 30; i++ {
		entries = append(entries, engine.Entry{
			Path: "src/pkg/file_" + string(rune('a'+i%26)) + "_" + itoa(i) + ".go",
			Mode: "100644",
			Kind: engine.KindFile,
		})
	}

	app := NewApp(Config{
		BinName:     "seegit",
		InitialURL:  "owner/demo",
		InitialRef:  "main",
		ThemeName:   "Catppuccin Mocha",
		RecentRepos: []string{"owner/second"},
	})
	app.Update(tea.WindowSizeMsg{Width: 140, Height: 24})
	app.Update(treeLoadedMsg{url: "owner/demo", ref: "main", entries: entries})
	app.Update(metaLoadedMsg{
		url: "owner/demo",
		meta: &providers.RepoMeta{
			FullName:      "owner/demo",
			DefaultBranch: "main",
			FileSizes: map[string]int64{
				"README.md":        4096,
				"docs/guide.md":    2048,
				"scripts/build.sh": 1024,
			},
		},
	})

	// 1. Top bar renders brand, repo, branch pill, and disabled Export button when 0 selected.
	view0 := app.View().Content
	for _, want := range []string{"◆ SeeGit", "owner/demo", "⎇ main", "Export →"} {
		if !strings.Contains(view0, want) {
			t.Errorf("top bar missing %q:\n%s", want, view0)
		}
	}

	// Clicking ActionBtn with 0 selected is a no-op.
	app.Update(tea.MouseClickMsg{X: app.layout.ActionBtn.X + 1, Y: app.layout.ActionBtn.Y, Button: tea.MouseLeft})
	if app.screen != ScreenBrowse {
		t.Fatalf("expected ScreenBrowse when clicking disabled ActionBtn, got %v", app.screen)
	}

	// 2. Select all -> top bar shows selection badge with count + estimated byte size.
	app.Update(keyRune('a'))
	viewSel := app.View().Content
	if !strings.Contains(viewSel, "selected") || !strings.Contains(viewSel, "7.0 KiB") {
		t.Errorf("expected selection badge with estimated size 7.0 KiB in top bar:\n%s", viewSel)
	}

	// 3. Expand src/ and src/pkg/ -> tree guides (├─ / │ ) and proportional scrollbar (┃ / │).
	for i := 0; i < app.tree.Len(); i++ {
		if app.tree.CurrentRow() != nil && app.tree.CurrentRow().Path == "src/" {
			app.Update(keyRune('l')) // expand src/
			app.Update(keyRune('j')) // move to app/ or pkg/
			break
		}
		app.Update(keyRune('j'))
	}
	for i := 0; i < app.tree.Len(); i++ {
		if app.tree.CurrentRow() != nil && app.tree.CurrentRow().Path == "src/pkg/" {
			app.Update(keyRune('l')) // expand src/pkg/
			break
		}
		app.Update(keyRune('j'))
	}
	treeView := app.View().Content
	for _, want := range []string{"├─", "┃", "◆"} {
		if !strings.Contains(treeView, want) {
			t.Errorf("expected tree guide/scrollbar/icon %q in view:\n%s", want, treeView)
		}
	}

	// 4. Mouse hover tracking over ActionBtn, OpenBtn, SidebarRow, TreeRow.
	app.Update(tea.MouseMotionMsg{X: app.layout.ActionBtn.X + 1, Y: app.layout.ActionBtn.Y})
	if !app.hoverActionBtn {
		t.Error("expected hoverActionBtn=true")
	}
	_ = app.View().Content

	app.Update(tea.MouseMotionMsg{X: app.layout.OpenBtn.X + 1, Y: app.layout.OpenBtn.Y})
	if !app.hoverOpenBtn || app.hoverActionBtn {
		t.Error("expected hoverOpenBtn=true and hoverActionBtn=false")
	}
	_ = app.View().Content

	app.Update(tea.MouseMotionMsg{X: app.layout.Sidebar.X + 2, Y: app.layout.Sidebar.Y + 3})
	if app.hoverSidebarRow != 1 {
		t.Errorf("expected hoverSidebarRow=1, got %d", app.hoverSidebarRow)
	}
	_ = app.View().Content

	app.Update(tea.MouseMotionMsg{X: app.layout.Tree.X + 2, Y: app.layout.Tree.Y + 3})
	if app.hoverTreeRow != 1 {
		t.Errorf("expected hoverTreeRow=1, got %d", app.hoverTreeRow)
	}
	_ = app.View().Content

	// 5. Clicking ActionBtn with selection > 0 transitions to ScreenReview.
	app.Update(tea.MouseClickMsg{X: app.layout.ActionBtn.X + 1, Y: app.layout.ActionBtn.Y, Button: tea.MouseLeft})
	if app.screen != ScreenReview {
		t.Fatalf("expected ScreenReview after clicking ActionBtn, got %v", app.screen)
	}
	reviewView := app.View().Content
	if !strings.Contains(reviewView, "Export") || !strings.Contains(reviewView, "Sparse Clone") {
		t.Errorf("expected segmented mode toggle in Review modal:\n%s", reviewView)
	}

	// 6. Press 'y' in Review -> OSC 52 copy command + "Copied!" toast pill; toastClearMsg clears it.
	_, copyCmd := app.Update(keyRune('y'))
	if copyCmd == nil {
		t.Fatal("expected clipboard + tick cmd on 'y'")
	}
	if app.toastMsg != "Copied!" {
		t.Fatalf("expected toastMsg='Copied!', got %q", app.toastMsg)
	}
	if !strings.Contains(app.View().Content, "Copied!") {
		t.Error("expected 'Copied!' toast pill in status bar")
	}
	app.Update(toastClearMsg{id: app.toastID})
	if app.toastMsg != "" {
		t.Fatalf("expected toast cleared after toastClearMsg, got %q", app.toastMsg)
	}

	// Return to Browse, test 'y' in Browse and 'O' + OpenBtn click -> Open modal -> Esc back to Browse.
	app.Update(keySpecial(tea.KeyEscape))
	if app.screen != ScreenBrowse {
		t.Fatalf("expected ScreenBrowse, got %v", app.screen)
	}
	if _, cmd := app.Update(keyRune('y')); cmd == nil {
		t.Fatal("expected copy cmd on 'y' in Browse")
	}
	app.Update(keyRune('O'))
	if app.screen != ScreenOpen {
		t.Fatalf("expected ScreenOpen after 'O', got %v", app.screen)
	}
	app.Update(keySpecial(tea.KeyEscape))
	if app.screen != ScreenBrowse {
		t.Fatalf("expected Esc from Open modal to return to ScreenBrowse when repo is active, got %v", app.screen)
	}

	// Click + Open button in sidebar.
	app.Update(tea.MouseClickMsg{X: app.layout.OpenBtn.X + 1, Y: app.layout.OpenBtn.Y, Button: tea.MouseLeft})
	if app.screen != ScreenOpen {
		t.Fatalf("expected ScreenOpen after clicking sidebar OpenBtn, got %v", app.screen)
	}
	app.Update(keySpecial(tea.KeyEscape))

	// 7. Spinner ticks during loadingTree and fetching + progress bar (indeterminate and determinate).
	app.screen = ScreenFetch
	app.fetching = true
	tickMsg := app.spinner.Tick()
	_, nextTick := app.Update(tickMsg)
	if nextTick == nil {
		t.Fatal("expected next spinner tick cmd while fetching")
	}
	indetView := app.View().Content
	if !strings.Contains(indetView, "█") || !strings.Contains(indetView, "░") {
		t.Errorf("expected indeterminate block progress bar while fetching:\n%s", indetView)
	}
	app.Update(fetchProgressMsg{event: engine.Event{Stage: "checkout", Percent: 50, Message: "halfway"}})
	detView := app.View().Content
	if !strings.Contains(detView, "50%") || !strings.Contains(detView, "█") {
		t.Errorf("expected determinate 50%% progress bar:\n%s", detView)
	}
	if _, cmd := app.Update(keyRune('y')); cmd == nil {
		t.Fatal("expected copy cmd on 'y' in Fetch")
	}

	// 8. Verify zero width/height overflows across 60, 100, 140 cols for all screens & modals & NO_COLOR.
	screens := []struct {
		name     string
		screen   Screen
		showHelp bool
	}{
		{"open", ScreenOpen, false},
		{"browse", ScreenBrowse, false},
		{"review", ScreenReview, false},
		{"fetch", ScreenFetch, false},
		{"help", ScreenBrowse, true},
	}
	for _, noColor := range []bool{false, true} {
		app.cfg.NoColor = noColor
		app.styles = theme.NewStyles(app.palette, noColor)
		for _, w := range []int{60, 100, 140} {
			h := 24
			app.Update(tea.WindowSizeMsg{Width: w, Height: h})
			for _, sc := range screens {
				app.screen = sc.screen
				app.showHelp = sc.showHelp
				out := app.View().Content
				if gotW := lipgloss.Width(out); gotW > w {
					t.Errorf("screen=%s noColor=%v w=%d: rendered width %d exceeds %d", sc.name, noColor, w, gotW, w)
				}
				if gotH := lipgloss.Height(out); gotH > h {
					t.Errorf("screen=%s noColor=%v w=%d: rendered height %d exceeds %d", sc.name, noColor, w, gotH, h)
				}
			}
		}
	}

	// Zero-width guard for renderTopBar.
	if got := renderTopBar(ScreenBrowse, "o/r", "main", 1, 100, true, false, 0, app.styles); got != "" {
		t.Errorf("expected empty renderTopBar for width=0, got %q", got)
	}
}

func TestApp_QOL_DeepLinkAutoSelect(t *testing.T) {
	// 1. InitialURL with a GitHub browser deep-link parses repo URL, ref, and pendingSelectPath.
	app := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "https://github.com/acme/demo/tree/v2.0/src/app",
	})
	if app.currentURL != "https://github.com/acme/demo.git" {
		t.Fatalf("currentURL = %q, want https://github.com/acme/demo.git", app.currentURL)
	}
	if app.currentRef != "v2.0" {
		t.Fatalf("currentRef = %q, want v2.0", app.currentRef)
	}
	if app.pendingSelectPath != "src/app/" {
		t.Fatalf("pendingSelectPath = %q, want src/app/", app.pendingSelectPath)
	}

	app.Update(treeLoadedMsg{
		url:     app.currentURL,
		ref:     app.currentRef,
		entries: appSampleEntries(),
	})
	if app.pendingSelectPath != "" {
		t.Fatalf("expected pendingSelectPath cleared after treeLoadedMsg, got %q", app.pendingSelectPath)
	}
	if row := app.tree.CurrentRow(); row == nil || row.Path != "src/app/" || row.SelectState != SelectAll {
		t.Fatalf("expected src/app/ focused and selected, got %+v", row)
	}

	// 2. Opening a GitLab blob deep-link from ScreenOpen also resolves URL, ref, and file selection.
	openApp := NewApp(Config{BinName: "seegit"})
	openApp.Update(tea.PasteMsg{Content: "https://gitlab.com/team/sub/repo/-/blob/release/docs/guide.md"})
	openApp.Update(keySpecial(tea.KeyEnter))
	if openApp.currentURL != "https://gitlab.com/team/sub/repo.git" || openApp.currentRef != "release" || openApp.pendingSelectPath != "docs/guide.md" {
		t.Fatalf("unexpected open deep-link resolution: url=%q ref=%q path=%q", openApp.currentURL, openApp.currentRef, openApp.pendingSelectPath)
	}
	openApp.Update(treeLoadedMsg{
		url:     openApp.currentURL,
		ref:     openApp.currentRef,
		entries: appSampleEntries(),
	})
	if row := openApp.tree.CurrentRow(); row == nil || row.Path != "docs/guide.md" || row.SelectState != SelectAll {
		t.Fatalf("expected docs/guide.md focused and selected, got %+v", row)
	}
}

func TestApp_QOL_RefPickerModal(t *testing.T) {
	app := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "owner/demo",
		InitialRef: "main",
	})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	app.Update(treeLoadedMsg{url: "owner/demo", ref: "main", entries: appSampleEntries()})

	// Press 'b' to open Switch Ref modal.
	_, cmd := app.Update(keyRune('b'))
	if cmd == nil {
		t.Fatal("expected loadRefsCmd on 'b'")
	}
	if app.inputMode != inputRef || !app.loadingRefs {
		t.Fatalf("expected inputRef + loadingRefs=true, got mode=%v loading=%v", app.inputMode, app.loadingRefs)
	}

	// Deliver refsLoadedMsg.
	app.Update(refsLoadedMsg{
		url:  "owner/demo",
		refs: []string{"dev", "main", "v1.0.0", "v2.0.0"},
	})
	if app.loadingRefs {
		t.Fatal("expected loadingRefs=false after refsLoadedMsg")
	}
	view := app.View().Content
	for _, want := range []string{"Switch Ref", "dev", "main", "v1.0.0", "v2.0.0"} {
		if !strings.Contains(view, want) {
			t.Errorf("ref picker view missing %q:\n%s", want, view)
		}
	}

	// Filter to "v" -> ["dev", "v1.0.0", "v2.0.0"]; test ↓, ↓, ↑, ↓ -> "v2.0.0", Enter selects it.
	app.Update(keyRune('v'))
	app.Update(keySpecial(tea.KeyDown))
	app.Update(keySpecial(tea.KeyDown))
	app.Update(keySpecial(tea.KeyUp))
	app.Update(keySpecial(tea.KeyDown))
	_, reloadCmd := app.Update(keySpecial(tea.KeyEnter))
	if reloadCmd == nil {
		t.Fatal("expected reload cmd when selecting ref from picker")
	}
	if app.currentRef != "v2.0.0" {
		t.Fatalf("currentRef = %q, want v2.0.0", app.currentRef)
	}
	if app.inputMode != inputNone {
		t.Fatalf("expected inputNone after selecting ref, got %v", app.inputMode)
	}
}

func TestApp_QOL_FilePeekTextAndBinary(t *testing.T) {
	app := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "owner/demo",
		InitialRef: "main",
	})
	app.Update(tea.WindowSizeMsg{Width: 140, Height: 32})
	app.Update(treeLoadedMsg{url: "owner/demo", ref: "main", entries: appSampleEntries()})

	// Hide preview first to verify 'v' forces it open.
	app.Update(keyRune('p'))
	if app.layout.ShowPreview {
		t.Fatal("expected preview hidden after 'p'")
	}

	// Move cursor to README.md (a non-dir row).
	for app.tree.CurrentRow() != nil && app.tree.CurrentRow().Path != "README.md" {
		app.Update(keyRune('j'))
	}
	if app.tree.CurrentRow() == nil || app.tree.CurrentRow().Path != "README.md" {
		t.Fatal("failed to focus README.md")
	}

	// Press 'v' -> forces preview open and returns peek cmd.
	_, cmd := app.Update(keyRune('v'))
	if cmd == nil {
		t.Fatal("expected peekFileCmd on 'v'")
	}
	if !app.layout.ShowPreview {
		t.Fatal("expected 'v' to force preview pane open")
	}
	if !strings.Contains(app.View().Content, "Loading file preview...") {
		t.Error("expected loading file preview indicator")
	}

	// Deliver text peek result (truncated) -> renders Markdown by default, 'm' toggles raw.
	app.Update(filePeekedMsg{
		path: "README.md",
		res: &engine.PeekResult{
			Path:      "README.md",
			Content:   []byte("# Hello World\nLine 2\n"),
			IsBinary:  false,
			Truncated: true,
		},
	})
	textView := stripControlAndANSI(app.View().Content)
	if !strings.Contains(textView, "Hello World") || !strings.Contains(textView, "[md]") || !strings.Contains(textView, "(truncated)") {
		t.Errorf("expected Markdown preview + truncated note:\n%s", textView)
	}
	if strings.Contains(textView, "# Hello World") {
		t.Errorf("expected rendered Markdown without raw '#' heading:\n%s", textView)
	}
	app.Update(keyRune('m'))
	if !app.previewRawMode {
		t.Fatal("expected previewRawMode=true after pressing 'm'")
	}
	rawView := stripControlAndANSI(app.View().Content)
	if !strings.Contains(rawView, "# Hello World") || !strings.Contains(rawView, "[raw]") || !strings.Contains(rawView, "(truncated)") {
		t.Errorf("expected raw preview + [raw] badge after 'm':\n%s", rawView)
	}
	app.Update(keyRune('m'))
	if app.previewRawMode {
		t.Fatal("expected previewRawMode=false after second 'm'")
	}
	app.Update(keyRune('m')) // Leave rawMode=true to verify cursor move resets it.

	// Deliver binary peek result.
	app.Update(filePeekedMsg{
		path: "README.md",
		res: &engine.PeekResult{
			Path:     "README.md",
			Content:  []byte{0x00, 0x01, 0x02},
			IsBinary: true,
		},
	})
	binView := app.View().Content
	if !strings.Contains(binView, "Binary file") {
		t.Errorf("expected 'Binary file' notice:\n%s", binView)
	}

	// Peek error and raw mode are cleared when moving cursor.
	app.Update(filePeekedMsg{path: "README.md", err: errors.New("blob missing")})
	if app.peekErr == nil {
		t.Fatal("expected peekErr set")
	}
	app.Update(keyRune('k'))
	if app.peekErr != nil {
		t.Fatal("expected peekErr cleared on cursor move")
	}
	if app.previewRawMode {
		t.Fatal("expected previewRawMode reset on cursor move")
	}
}

func TestApp_QOL_SelectionErgonomicsAndReviewFeatures(t *testing.T) {
	app := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "owner/demo",
		InitialRef: "main",
	})
	app.Update(tea.WindowSizeMsg{Width: 140, Height: 34})
	app.Update(treeLoadedMsg{url: "owner/demo", ref: "main", entries: appSampleEntries()})

	// 'e' expands subtree, 'C' collapses subtree.
	initialLen := app.tree.Len()
	// Focus "src/" (contains src/app/{main.go,util.go}).
	for app.tree.CurrentRow() != nil && app.tree.CurrentRow().Path != "src/" {
		app.Update(keyRune('j'))
	}
	app.Update(keyRune('e'))
	if app.tree.Len() <= initialLen+1 {
		t.Fatalf("expected 'e' to expand src/ and src/app/, len=%d initial=%d", app.tree.Len(), initialLen)
	}
	app.Update(keyRune('C'))
	if app.tree.Len() != initialLen {
		t.Fatalf("expected 'C' to collapse src/ subtree back to %d, got %d", initialLen, app.tree.Len())
	}

	// Select "src/", toggle 'S' (selected-only) -> header shows [SELECTED], only src/ visible.
	app.Update(keySpecial(tea.KeySpace))
	app.Update(keyRune('S'))
	if !app.tree.SelectedOnly() {
		t.Fatal("expected SelectedOnly=true after 'S'")
	}
	if app.tree.Len() != 1 || app.tree.CurrentRow().Path != "src/" {
		t.Fatalf("expected only src/ visible in selected-only mode, got len=%d", app.tree.Len())
	}
	if !strings.Contains(app.View().Content, "[SELECTED]") {
		t.Error("expected [SELECTED] badge in tree pane header")
	}

	// 'c' clears selection and shows "Selection cleared" toast.
	_, toastCmd := app.Update(keyRune('c'))
	if toastCmd == nil {
		t.Fatal("expected toast clear cmd on 'c'")
	}
	if app.tree.SelectedCount() != 0 {
		t.Fatalf("expected 0 selected after 'c', got %d", app.tree.SelectedCount())
	}
	if app.toastMsg != "Selection cleared" {
		t.Fatalf("toastMsg = %q, want 'Selection cleared'", app.toastMsg)
	}
	app.Update(keyRune('S')) // disable selected-only

	// Select "src/" again and enter Review -> smart default outDir should be "./src".
	for app.tree.CurrentRow() != nil && app.tree.CurrentRow().Path != "src/" {
		app.Update(keyRune('j'))
	}
	app.Update(keySpecial(tea.KeySpace))
	app.Update(keySpecial(tea.KeyEnter))
	if app.screen != ScreenReview {
		t.Fatalf("expected ScreenReview, got %v", app.screen)
	}
	if app.outDir != "./src" {
		t.Fatalf("smart default outDir = %q, want ./src", app.outDir)
	}

	// Toggle 'x' (--strip-prefix) in Export mode -> reflected in Review card, destination preview, & command.
	app.Update(keyRune('x'))
	if !app.stripPrefix {
		t.Fatal("expected stripPrefix=true after 'x'")
	}
	reviewView := app.View().Content
	if !strings.Contains(reviewView, "--strip-prefix") {
		t.Errorf("expected --strip-prefix in Review view:\n%s", reviewView)
	}
	if !strings.Contains(reviewView, `Stripping prefix "src/"`) || !strings.Contains(reviewView, "./src/") {
		t.Errorf("expected strip-prefix destination preview in Review view:\n%s", reviewView)
	}

	// Point outDir to a non-empty temp dir -> live warning shown until 'f' enables --force.
	nonEmpty := t.TempDir()
	if err := os.WriteFile(filepath.Join(nonEmpty, "existing.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.outDir = nonEmpty
	warnView := app.View().Content
	if !strings.Contains(warnView, "Target folder is not empty") {
		t.Errorf("expected live non-empty dir warning in Review:\n%s", warnView)
	}
	app.Update(keyRune('f'))
	forcedView := app.View().Content
	if strings.Contains(forcedView, "Target folder is not empty") {
		t.Errorf("expected non-empty dir warning cleared when --force enabled:\n%s", forcedView)
	}

	// Fetch complete resolves relative paths and clips them to the card width.
	t.Chdir(t.TempDir())

	app.screen = ScreenFetch
	app.fetching = false
	app.fetchErr = nil
	app.fetchResult = &engine.Result{
		OutputDir:   "./rel-out",
		FilesCopied: 2,
	}
	absExpected, err := filepath.Abs("./rel-out")
	if err != nil {
		t.Fatal(err)
	}
	_, innerW, _ := modalCardStyle(app.width, app.height, 84, app.styles)
	wantPath := truncateCell(absExpected, max(1, innerW-14))
	fetchDoneView := app.View().Content
	if !strings.Contains(fetchDoneView, wantPath) {
		t.Errorf("expected resolved output path %q in Fetch complete view:\n%s", wantPath, fetchDoneView)
	}
}

type stubUpdater struct {
	method    updater.InstallMethod
	checkInfo *updater.ReleaseInfo
	checkErr  error
	applyErr  error
	checks    int
	applies   int
	lastVer   string
}

func (s *stubUpdater) Check(_ context.Context, currentVersion string) (*updater.ReleaseInfo, error) {
	s.checks++
	s.lastVer = currentVersion
	if s.checkErr != nil {
		return nil, s.checkErr
	}
	if s.checkInfo == nil {
		return &updater.ReleaseInfo{
			CurrentVersion: currentVersion,
			LatestVersion:  currentVersion,
			InstallMethod:  s.InstallMethod(),
			SelfUpdatable:  true,
		}, nil
	}
	copyInfo := *s.checkInfo
	return &copyInfo, nil
}

func (s *stubUpdater) Apply(_ context.Context, _ *updater.ReleaseInfo) error {
	s.applies++
	return s.applyErr
}

func (s *stubUpdater) InstallMethod() updater.InstallMethod {
	if s.method != "" {
		return s.method
	}
	return updater.InstallStandalone
}

func moveSettingsCursorTo(t *testing.T, app *App, kind settingsItemKind) {
	t.Helper()
	items := app.settingsItems()
	target := -1
	for i, it := range items {
		if it.kind == kind {
			target = i
			break
		}
	}
	if target < 0 {
		t.Fatalf("settings item kind %v not found in %+v", kind, items)
	}
	for app.settingsCursor < target {
		app.Update(keyRune('j'))
	}
	for app.settingsCursor > target {
		app.Update(keyRune('k'))
	}
	if app.settingsCursor != target {
		t.Fatalf("settingsCursor = %d, want %d", app.settingsCursor, target)
	}
}

func TestApp_SettingsOpenClosePreservesStateAndGearButton(t *testing.T) {
	app := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "owner/demo",
		ThemeName:  "Catppuccin Mocha",
		Version:    "v0.9.0",
	})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	app.Update(treeLoadedMsg{url: "owner/demo", ref: "main", entries: appSampleEntries()})

	// Select first item (docs/) and move cursor to second item (scripts/).
	app.Update(keySpecial(tea.KeySpace))
	app.Update(keyRune('j'))
	if app.tree.SelectedCount() != 1 || app.tree.Cursor() != 1 {
		t.Fatalf("unexpected pre-settings state: selected=%d cursor=%d", app.tree.SelectedCount(), app.tree.Cursor())
	}

	// Press ',' to open Settings on ScreenBrowse.
	app.Update(keyRune(','))
	if !app.showSettings {
		t.Fatal("expected showSettings=true after ','")
	}
	view := app.View().Content
	for _, want := range []string{"Settings", "Themes", "Updates", "Cache", "v0.9.0", "standalone"} {
		if !strings.Contains(view, want) {
			t.Errorf("settings view missing %q:\n%s", want, view)
		}
	}

	// Background wheel and pane clicks must NOT mutate tree while Settings is open.
	app.Update(tea.MouseClickMsg{X: app.layout.Tree.X + 2, Y: app.layout.Tree.Y + 3, Button: tea.MouseLeft})
	if app.tree.SelectedCount() != 1 {
		t.Fatalf("tree selection changed while Settings open: got %d", app.tree.SelectedCount())
	}

	// Press ',' again to close Settings -> Browse state preserved.
	app.Update(keyRune(','))
	if app.showSettings {
		t.Fatal("expected showSettings=false after second ','")
	}
	if app.tree.SelectedCount() != 1 || app.tree.Cursor() != 1 {
		t.Fatalf("tree state lost after closing Settings: selected=%d cursor=%d", app.tree.SelectedCount(), app.tree.Cursor())
	}

	// Hover & click TopBar SettingsBtn (⚙) on ScreenBrowse -> opens and Esc closes.
	app.Update(tea.MouseMotionMsg{X: app.layout.SettingsBtn.X + 1, Y: app.layout.SettingsBtn.Y})
	if !app.hoverSettingsBtn {
		t.Fatal("expected hoverSettingsBtn=true when hovering SettingsBtn")
	}
	app.Update(tea.MouseClickMsg{X: app.layout.SettingsBtn.X + 1, Y: app.layout.SettingsBtn.Y, Button: tea.MouseLeft})
	if !app.showSettings {
		t.Fatal("expected showSettings=true after clicking SettingsBtn")
	}
	app.Update(keySpecial(tea.KeyEscape))
	if app.showSettings {
		t.Fatal("expected showSettings=false after Esc")
	}
	if app.tree.SelectedCount() != 1 || app.tree.Cursor() != 1 {
		t.Fatalf("tree state lost after Esc from Settings: selected=%d cursor=%d", app.tree.SelectedCount(), app.tree.Cursor())
	}

	// Verify SettingsBtn works on ScreenOpen too (and ',' types into URL input instead of stealing text).
	app.Update(keyRune('O'))
	if app.screen != ScreenOpen {
		t.Fatalf("expected ScreenOpen, got %v", app.screen)
	}
	if !strings.Contains(app.View().Content, settingsButtonGlyph) {
		t.Fatal("expected Settings gear glyph on ScreenOpen TopBar")
	}
	app.Update(keyRune(','))
	if app.showSettings || app.urlInput != "," {
		t.Fatalf("expected ',' on ScreenOpen to append to urlInput, got showSettings=%v urlInput=%q", app.showSettings, app.urlInput)
	}
	app.Update(tea.MouseMotionMsg{X: app.layout.SettingsBtn.X + 1, Y: app.layout.SettingsBtn.Y})
	if !app.hoverSettingsBtn {
		t.Fatal("expected hoverSettingsBtn=true on ScreenOpen")
	}
	app.Update(tea.MouseClickMsg{X: app.layout.SettingsBtn.X + 1, Y: app.layout.SettingsBtn.Y, Button: tea.MouseLeft})
	if !app.showSettings {
		t.Fatal("expected clicking SettingsBtn on ScreenOpen to open Settings")
	}
	app.Update(keyRune(','))
	if app.showSettings {
		t.Fatal("expected ',' while Settings is open over ScreenOpen to close Settings")
	}

	// Verify gear button width <= 3 cells in both colored and NO_COLOR styles.
	for _, nc := range []bool{false, true} {
		st := theme.NewStyles(theme.Default(), nc)
		for _, hover := range []bool{false, true} {
			for _, open := range []bool{false, true} {
				btn := renderSettingsButton(hover, open, 60, st)
				if w := lipgloss.Width(btn); w != settingsButtonWidth {
					t.Errorf("noColor=%v hover=%v open=%v: gear button width = %d, want %d", nc, hover, open, w, settingsButtonWidth)
				}
			}
		}
	}
}

func TestApp_SettingsLiveThemeSelection(t *testing.T) {
	var themeChanges []string
	app := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "owner/demo",
		ThemeName:  "Catppuccin Mocha",
		OnThemeChange: func(name string) {
			themeChanges = append(themeChanges, name)
		},
	})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	app.Update(treeLoadedMsg{url: "owner/demo", entries: appSampleEntries()})

	app.Update(keyRune(','))
	allThemes := theme.Names()
	if len(allThemes) != 6 {
		t.Fatalf("expected 6 themes, got %d", len(allThemes))
	}

	// Navigate down through themes 1..5 and activate each with Enter / Space.
	for i := 1; i < len(allThemes); i++ {
		app.Update(keySpecial(tea.KeyDown))
		if i%2 == 1 {
			app.Update(keySpecial(tea.KeyEnter))
		} else {
			app.Update(keySpecial(tea.KeySpace))
		}
		if app.palette.Name != allThemes[i] || app.styles.Palette.Name != allThemes[i] {
			t.Fatalf("theme index %d: got palette=%q styles=%q, want %q", i, app.palette.Name, app.styles.Palette.Name, allThemes[i])
		}
	}

	// Left/Right on currently selected theme cycles previous/next live.
	app.Update(keySpecial(tea.KeyRight)) // wraps from Terminal -> Catppuccin Mocha
	if app.palette.Name != allThemes[0] {
		t.Fatalf("expected wrap to %q on Right, got %q", allThemes[0], app.palette.Name)
	}
	app.Update(keySpecial(tea.KeyLeft)) // wraps back to Terminal
	if app.palette.Name != allThemes[len(allThemes)-1] {
		t.Fatalf("expected wrap back to %q on Left, got %q", allThemes[len(allThemes)-1], app.palette.Name)
	}

	// Confirm radio marker and callback count (5 down selections + 2 left/right = 7).
	if len(themeChanges) != 7 {
		t.Fatalf("OnThemeChange called %d times (%v), want 7", len(themeChanges), themeChanges)
	}
	if !strings.Contains(app.View().Content, "(●) "+allThemes[len(allThemes)-1]) {
		t.Fatalf("expected active radio marker on %q", allThemes[len(allThemes)-1])
	}
}

func TestApp_SettingsUpdatesSelfUpdateAndManaged(t *testing.T) {
	// 1. Standalone / Self-updatable flow: auto-check toggle, manual check (up-to-date, error, update available), apply update.
	var autoCheckChanges []bool
	var checkedTimes []time.Time
	upd := &stubUpdater{
		method: updater.InstallStandalone,
		checkInfo: &updater.ReleaseInfo{
			CurrentVersion:  "v1.0.0",
			LatestVersion:   "v1.0.0",
			UpdateAvailable: false,
			InstallMethod:   updater.InstallStandalone,
			SelfUpdatable:   true,
		},
	}

	app := NewApp(Config{
		BinName:          "seegit",
		Version:          "v1.0.0",
		InitialURL:       "owner/demo",
		Updater:          upd,
		AutoCheckUpdates: true,
		OnAutoCheckChange: func(enabled bool) {
			autoCheckChanges = append(autoCheckChanges, enabled)
		},
		OnUpdateChecked: func(ts time.Time) {
			checkedTimes = append(checkedTimes, ts)
		},
	})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	app.Update(treeLoadedMsg{url: "owner/demo", entries: appSampleEntries()})

	app.Update(keyRune(','))

	// Toggle AutoCheckUpdates off and back on.
	moveSettingsCursorTo(t, app, settingsItemAutoCheck)
	app.Update(keySpecial(tea.KeySpace))
	if app.autoCheckUpdates {
		t.Fatal("expected autoCheckUpdates=false after Space")
	}
	if !strings.Contains(app.View().Content, "[ ] Auto-check for updates on startup") {
		t.Fatal("expected unchecked [ ] auto-check box")
	}
	app.Update(keySpecial(tea.KeyEnter))
	if !app.autoCheckUpdates {
		t.Fatal("expected autoCheckUpdates=true after Enter")
	}
	if len(autoCheckChanges) != 2 || autoCheckChanges[0] || !autoCheckChanges[1] {
		t.Fatalf("unexpected OnAutoCheckChange history: %v", autoCheckChanges)
	}

	// Trigger Check for Updates Now -> shows Checking... while running -> Up to date after msg.
	moveSettingsCursorTo(t, app, settingsItemCheckUpdates)
	_, checkCmd := app.Update(keySpecial(tea.KeyEnter))
	if checkCmd == nil || !app.checkingUpdate {
		t.Fatal("expected checkingUpdate=true and non-nil cmd")
	}
	if !strings.Contains(app.View().Content, "Checking...") {
		t.Fatalf("expected 'Checking...' while update check in progress:\n%s", app.View().Content)
	}
	execCmd(app, checkCmd)
	if app.checkingUpdate || upd.checks != 1 {
		t.Fatalf("expected checkingUpdate=false and 1 check, got checking=%v checks=%d", app.checkingUpdate, upd.checks)
	}
	if len(checkedTimes) != 1 {
		t.Fatalf("expected OnUpdateChecked called once, got %d", len(checkedTimes))
	}
	if !strings.Contains(app.View().Content, "Up to date") {
		t.Fatalf("expected 'Up to date' status:\n%s", app.View().Content)
	}

	// Manual check error renders error without firing OnUpdateChecked.
	upd.checkErr = errors.New("rate limit exceeded")
	_, errCmd := app.Update(keySpecial(tea.KeyEnter))
	execCmd(app, errCmd)
	if app.updateErr == nil || !strings.Contains(app.View().Content, "rate limit exceeded") {
		t.Fatalf("expected manual check error rendered, got err=%v\n%s", app.updateErr, app.View().Content)
	}
	if len(checkedTimes) != 1 {
		t.Fatalf("expected OnUpdateChecked not called on error, got %d", len(checkedTimes))
	}

	// Update available (self-updatable) -> shows badge on TopBar and [ Install Update v1.2.3 ].
	upd.checkErr = nil
	upd.checkInfo = &updater.ReleaseInfo{
		CurrentVersion:  "v1.0.0",
		LatestVersion:   "v1.2.3",
		UpdateAvailable: true,
		InstallMethod:   updater.InstallStandalone,
		SelfUpdatable:   true,
	}
	_, availCmd := app.Update(keySpecial(tea.KeyEnter))
	execCmd(app, availCmd)
	availView := app.View().Content
	for _, want := range []string{"Update available: v1.2.3", "[ Install Update v1.2.3 ]", "↑ v1.2.3"} {
		if !strings.Contains(availView, want) {
			t.Errorf("update-available view missing %q:\n%s", want, availView)
		}
	}

	// Trigger Install Update -> apply error first, then success.
	moveSettingsCursorTo(t, app, settingsItemInstallUpdate)
	upd.applyErr = errors.New("checksum mismatch")
	_, applyErrCmd := app.Update(keySpecial(tea.KeyEnter))
	execCmd(app, applyErrCmd)
	if app.updateApplied || app.updateErr == nil || !strings.Contains(app.View().Content, "checksum mismatch") {
		t.Fatalf("expected apply error displayed and updateApplied=false")
	}

	upd.applyErr = nil
	_, applyCmd := app.Update(keySpecial(tea.KeyEnter))
	if applyCmd == nil || !app.applyingUpdate {
		t.Fatal("expected applyingUpdate=true and non-nil cmd")
	}
	execCmd(app, applyCmd)
	if app.applyingUpdate || !app.updateApplied {
		t.Fatalf("expected updateApplied=true after Apply, got applying=%v applied=%v", app.applyingUpdate, app.updateApplied)
	}
	if app.toastMsg != "Updated! Restart seegit" {
		t.Fatalf("toastMsg = %q, want 'Updated! Restart seegit'", app.toastMsg)
	}
	doneView := app.View().Content
	if !strings.Contains(doneView, "Updated to v1.2.3 — restart seegit to use new version") {
		t.Fatalf("expected restart notice in Settings:\n%s", doneView)
	}
	if strings.Contains(doneView, "↑ v1.2.3") {
		t.Fatalf("did not expect TopBar update badge after updateApplied:\n%s", doneView)
	}

	// 2. Managed install (SelfUpdatable == false) -> displays UpgradeHint and NO Install button.
	managedUpd := &stubUpdater{
		method: updater.InstallHomebrew,
		checkInfo: &updater.ReleaseInfo{
			CurrentVersion:  "v1.0.0",
			LatestVersion:   "v1.3.0",
			UpdateAvailable: true,
			InstallMethod:   updater.InstallHomebrew,
			SelfUpdatable:   false,
			UpgradeHint:     "brew upgrade seegit",
		},
	}
	managedApp := NewApp(Config{
		BinName:    "seegit",
		Version:    "v1.0.0",
		InitialURL: "owner/demo",
		Updater:    managedUpd,
	})
	managedApp.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	managedApp.Update(treeLoadedMsg{url: "owner/demo", entries: appSampleEntries()})
	managedApp.Update(keyRune(','))
	moveSettingsCursorTo(t, managedApp, settingsItemCheckUpdates)
	_, mCmd := managedApp.Update(keySpecial(tea.KeyEnter))
	execCmd(managedApp, mCmd)

	mView := managedApp.View().Content
	if !strings.Contains(mView, "Install: homebrew") || !strings.Contains(mView, "Upgrade via: brew upgrade seegit") {
		t.Fatalf("expected managed upgrade hint in view:\n%s", mView)
	}
	if strings.Contains(mView, "[ Install Update") {
		t.Fatalf("did not expect Install Update button for managed install:\n%s", mView)
	}
}

func TestApp_SettingsCacheLimitAndCleanCache(t *testing.T) {
	cacheDir := t.TempDir()
	for _, repo := range []string{"aaa", "bbb"} {
		dir := filepath.Join(cacheDir, repo)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "pack"), []byte("hello"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	eng := engine.New(engine.Options{
		CacheDir:       cacheDir,
		NonInteractive: true,
	})
	svc := actions.New(eng)

	var cacheMaxChanges []int64
	app := NewApp(Config{
		BinName:       "seegit",
		InitialURL:    "owner/demo",
		Service:       svc,
		CacheMaxBytes: 1 << 30, // 1 GiB
		OnCacheMaxChange: func(maxBytes int64) {
			cacheMaxChanges = append(cacheMaxChanges, maxBytes)
		},
	})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	app.Update(treeLoadedMsg{url: "owner/demo", entries: appSampleEntries()})

	app.Update(keyRune(','))
	moveSettingsCursorTo(t, app, settingsItemCacheLimit)

	// Cycle forward: 1 GiB -> 2 GiB -> 5 GiB -> 512 MiB -> 1 GiB, and backward -> 512 MiB.
	app.Update(keySpecial(tea.KeyRight))
	app.Update(keySpecial(tea.KeyEnter))
	app.Update(keySpecial(tea.KeySpace))
	app.Update(keySpecial(tea.KeyRight))
	app.Update(keySpecial(tea.KeyLeft))

	wantSeq := []int64{2 << 30, 5 << 30, 512 << 20, 1 << 30, 512 << 20}
	if len(cacheMaxChanges) != len(wantSeq) {
		t.Fatalf("cacheMaxChanges = %v, want %v", cacheMaxChanges, wantSeq)
	}
	for i, want := range wantSeq {
		if cacheMaxChanges[i] != want {
			t.Errorf("cacheMaxChanges[%d] = %d, want %d", i, cacheMaxChanges[i], want)
		}
	}
	if !strings.Contains(app.View().Content, "512 MiB") {
		t.Fatalf("expected '512 MiB' in cache limit row:\n%s", app.View().Content)
	}

	// Clean Cache Now -> invokes Service.CacheClean, shows toast and inline feedback.
	moveSettingsCursorTo(t, app, settingsItemCleanCache)
	_, cleanCmd := app.Update(keySpecial(tea.KeyEnter))
	if cleanCmd == nil || !app.cleaningCache {
		t.Fatal("expected cleaningCache=true and non-nil cmd")
	}
	execCmd(app, cleanCmd)
	if app.cleaningCache {
		t.Fatal("expected cleaningCache=false after CacheClean")
	}
	if app.toastMsg != "Cleaned 2 cached repos" {
		t.Fatalf("toastMsg = %q, want 'Cleaned 2 cached repos'", app.toastMsg)
	}
	if !strings.Contains(app.View().Content, "Cleaned 2 cached repos") {
		t.Fatalf("expected inline cache clean feedback:\n%s", app.View().Content)
	}

	// Clean again when empty -> 0 cached repos.
	_, cleanEmptyCmd := app.Update(keySpecial(tea.KeyEnter))
	execCmd(app, cleanEmptyCmd)
	if app.toastMsg != "Cleaned 0 cached repos" {
		t.Fatalf("toastMsg = %q, want 'Cleaned 0 cached repos'", app.toastMsg)
	}
	if !strings.Contains(app.View().Content, "Cache is empty (0 repos)") {
		t.Fatalf("expected empty cache inline feedback:\n%s", app.View().Content)
	}

	// Nil service error path.
	app.cfg.Service = nil
	_, cleanErrCmd := app.Update(keySpecial(tea.KeyEnter))
	execCmd(app, cleanErrCmd)
	if app.cacheCleanErr == nil || app.toastMsg != "Cache clean failed" {
		t.Fatalf("expected cache clean failure toast & err, got err=%v toast=%q", app.cacheCleanErr, app.toastMsg)
	}
}

func TestApp_PassiveStartupAutoCheck(t *testing.T) {
	// 1. Success: ShouldAutoCheckNow == true sets update badge on TopBar and records check time.
	var checked []time.Time
	upd := &stubUpdater{
		checkInfo: &updater.ReleaseInfo{
			CurrentVersion:  "v1.0.0",
			LatestVersion:   "v2.0.0",
			UpdateAvailable: true,
			InstallMethod:   updater.InstallStandalone,
			SelfUpdatable:   true,
		},
	}
	app := NewApp(Config{
		BinName:            "seegit",
		Version:            "v1.0.0",
		Updater:            upd,
		AutoCheckUpdates:   true,
		ShouldAutoCheckNow: true,
		OnUpdateChecked: func(ts time.Time) {
			checked = append(checked, ts)
		},
	})
	app.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	initCmd := app.Init()
	if initCmd == nil {
		t.Fatal("expected non-nil Init() cmd when ShouldAutoCheckNow is true")
	}
	execCmd(app, initCmd)
	if upd.checks != 1 || len(checked) != 1 {
		t.Fatalf("expected 1 passive check and 1 OnUpdateChecked, got checks=%d checked=%d", upd.checks, len(checked))
	}
	if !strings.Contains(app.View().Content, "↑ v2.0.0") {
		t.Fatalf("expected TopBar update badge '↑ v2.0.0':\n%s", app.View().Content)
	}

	// 2. Passive error is ignored silently (no error displayed, OnUpdateChecked not called).
	errUpd := &stubUpdater{checkErr: errors.New("offline")}
	errApp := NewApp(Config{
		BinName:            "seegit",
		Version:            "v1.0.0",
		InitialURL:         "owner/demo",
		Updater:            errUpd,
		AutoCheckUpdates:   true,
		ShouldAutoCheckNow: true,
		OnUpdateChecked: func(ts time.Time) {
			t.Fatalf("OnUpdateChecked must not be called on passive error")
		},
	})
	errApp.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	execCmd(errApp, errApp.Init())
	if errApp.updateErr != nil {
		t.Fatalf("expected passive update error ignored silently, got %v", errApp.updateErr)
	}
	errApp.Update(tea.MouseClickMsg{X: errApp.layout.SettingsBtn.X + 1, Y: errApp.layout.SettingsBtn.Y, Button: tea.MouseLeft})
	if strings.Contains(errApp.View().Content, "offline") {
		t.Fatalf("did not expect passive error shown in Settings:\n%s", errApp.View().Content)
	}
}

func TestApp_SettingsModalBoundsAcrossWidthsThemesAndScrolling(t *testing.T) {
	themes := []struct {
		name    string
		noColor bool
	}{
		{name: "Catppuccin Mocha", noColor: false},
		{name: "Terminal", noColor: false},
		{name: "Catppuccin Mocha", noColor: true},
	}
	widths := []int{60, 100, 140}
	heights := []int{22, 30}

	for _, th := range themes {
		for _, w := range widths {
			for _, h := range heights {
				app := NewApp(Config{
					BinName:    "seegit",
					Version:    "v1.0.0",
					InitialURL: "owner/demo",
					InitialRef: "main",
					ThemeName:  th.name,
					NoColor:    th.noColor,
					Updater: &stubUpdater{
						method: updater.InstallStandalone,
					},
				})
				app.Update(tea.WindowSizeMsg{Width: w, Height: h})
				app.Update(treeLoadedMsg{url: "owner/demo", ref: "main", entries: appSampleEntries()})
				app.Update(keySpecial(tea.KeySpace))
				app.Update(updateCheckedMsg{
					passive: true,
					info: &updater.ReleaseInfo{
						CurrentVersion:  "v1.0.0",
						LatestVersion:   "v1.4.0",
						UpdateAvailable: true,
						InstallMethod:   updater.InstallStandalone,
						SelfUpdatable:   true,
					},
				})

				// Closed Settings bounds (with update badge on TopBar).
				closedView := app.View().Content
				if gotW := lipgloss.Width(closedView); gotW > w {
					t.Errorf("closed theme=%s noColor=%v %dx%d: width %d > %d", th.name, th.noColor, w, h, gotW, w)
				}
				if gotH := lipgloss.Height(closedView); gotH > h {
					t.Errorf("closed theme=%s noColor=%v %dx%d: height %d > %d", th.name, th.noColor, w, h, gotH, h)
				}

				// Open Settings bounds at top and scrolled all the way to Cache at bottom.
				app.Update(keyRune(','))
				openTop := app.View().Content
				if gotW := lipgloss.Width(openTop); gotW > w {
					t.Errorf("open-top theme=%s noColor=%v %dx%d: width %d > %d", th.name, th.noColor, w, h, gotW, w)
				}
				if gotH := lipgloss.Height(openTop); gotH > h {
					t.Errorf("open-top theme=%s noColor=%v %dx%d: height %d > %d", th.name, th.noColor, w, h, gotH, h)
				}

				app.Update(keyRune('G')) // jump to last item (Clean Cache Now)
				openBottom := app.View().Content
				if gotW := lipgloss.Width(openBottom); gotW > w {
					t.Errorf("open-bottom theme=%s noColor=%v %dx%d: width %d > %d", th.name, th.noColor, w, h, gotW, w)
				}
				if gotH := lipgloss.Height(openBottom); gotH > h {
					t.Errorf("open-bottom theme=%s noColor=%v %dx%d: height %d > %d", th.name, th.noColor, w, h, gotH, h)
				}
				if !strings.Contains(openBottom, "[ Clean Cache Now ]") {
					t.Errorf("expected scrolled bottom item '[ Clean Cache Now ]' visible at %dx%d:\n%s", w, h, openBottom)
				}
			}
		}
	}
}

type stubLocalEngine struct {
	tree               *engine.Tree
	refs               []string
	overview           *engine.RepoOverview
	inspectCalls       int
	checkoutCalls      int
	lastCheckout       string
	checkoutErr        error
	listTreeRefs       []string
	listRefsCalled     int
	peekCalls          int
	lastPeekPath       string
	lastPeekMaxBytes   int
	peekResult         *engine.PeekResult
	peekErr            error
	localPeekCalls     int
	lastLocalPeekDir   string
	lastLocalPeekRef   string
	lastLocalPeekPath  string
	lastLocalPeekMax   int
	localPeekResult    *engine.PeekResult
	localPeekErr       error
	commitsBranch      []engine.CommitSummary
	commitsAll         []engine.CommitSummary
	listCommitsCalls   int
	listCommitsOpts    []engine.CommitListOptions
	listCommitsErr     error
	commitDetails      map[string]*engine.CommitDetail
	inspectCommitCalls []string
	inspectCommitErr   error
}

func (s *stubLocalEngine) CheckPreflight(_ context.Context) (engine.GitInfo, error) {
	return engine.GitInfo{Binary: "git", Version: "git version 2.45.0", Major: 2, Minor: 45}, nil
}

func (s *stubLocalEngine) Tree(_ context.Context, src engine.Source) (*engine.Tree, error) {
	s.listTreeRefs = append(s.listTreeRefs, src.Ref)
	if s.tree != nil {
		return s.tree, nil
	}
	return &engine.Tree{Entries: appSampleEntries()}, nil
}

func (s *stubLocalEngine) Fetch(_ context.Context, _ engine.Source, _ selection.Selection, _ string, _ engine.Mode, _ func(engine.Event)) (*engine.Result, error) {
	return &engine.Result{}, nil
}

func (s *stubLocalEngine) CacheInfo(_ context.Context) (engine.CacheStatus, error) {
	return engine.CacheStatus{}, nil
}

func (s *stubLocalEngine) CacheClean(_ context.Context) (engine.CacheStatus, error) {
	return engine.CacheStatus{}, nil
}

func (s *stubLocalEngine) ListRefs(_ context.Context, _ string) ([]string, error) {
	s.listRefsCalled++
	return s.refs, nil
}

func (s *stubLocalEngine) PeekFile(_ context.Context, _ engine.Source, path string, maxBytes int) (*engine.PeekResult, error) {
	s.peekCalls++
	s.lastPeekPath = path
	s.lastPeekMaxBytes = maxBytes
	if s.peekErr != nil {
		return nil, s.peekErr
	}
	if s.peekResult != nil {
		return s.peekResult, nil
	}
	return &engine.PeekResult{Path: path}, nil
}

func (s *stubLocalEngine) PeekLocalFile(_ context.Context, dir, ref, path string, maxBytes int) (*engine.PeekResult, error) {
	s.localPeekCalls++
	s.lastLocalPeekDir = dir
	s.lastLocalPeekRef = ref
	s.lastLocalPeekPath = path
	s.lastLocalPeekMax = maxBytes
	if s.localPeekErr != nil {
		return nil, s.localPeekErr
	}
	if s.localPeekResult != nil {
		return s.localPeekResult, nil
	}
	return &engine.PeekResult{Path: path}, nil
}

func (s *stubLocalEngine) ListLocalCommits(_ context.Context, _ string, opts engine.CommitListOptions) ([]engine.CommitSummary, error) {
	s.listCommitsCalls++
	s.listCommitsOpts = append(s.listCommitsOpts, opts)
	if s.listCommitsErr != nil {
		return nil, s.listCommitsErr
	}
	if opts.AllBranches && s.commitsAll != nil {
		return s.commitsAll, nil
	}
	return s.commitsBranch, nil
}

func (s *stubLocalEngine) InspectLocalCommit(_ context.Context, _ string, sha string) (*engine.CommitDetail, error) {
	s.inspectCommitCalls = append(s.inspectCommitCalls, sha)
	if s.inspectCommitErr != nil {
		return nil, s.inspectCommitErr
	}
	if s.commitDetails != nil {
		if d, ok := s.commitDetails[sha]; ok {
			return d, nil
		}
	}
	return nil, nil
}

func (s *stubLocalEngine) InspectLocalRepo(_ context.Context, _ string, _ int) (*engine.RepoOverview, error) {
	s.inspectCalls++
	return s.overview, nil
}

func (s *stubLocalEngine) CheckoutBranch(_ context.Context, _, branch string) error {
	s.checkoutCalls++
	s.lastCheckout = branch
	return s.checkoutErr
}

type stubCommitProvider struct {
	matchHost      string
	items          []providers.RemoteCommitItem
	listErr        error
	listCalls      int
	listRefs       []string
	extrasBySHA    map[string]*providers.CommitProviderExtras
	extrasErrBySHA map[string]error
	extrasErr      error
	getExtrasCalls []string
}

func (p *stubCommitProvider) Name() string { return "stub-commits" }

func (p *stubCommitProvider) Match(rawURL string) bool {
	return strings.Contains(rawURL, p.matchHost)
}

func (p *stubCommitProvider) Meta(_ context.Context, _ engine.Source) (*providers.RepoMeta, error) {
	return nil, nil
}

func (p *stubCommitProvider) ListCommits(_ context.Context, _ string, ref string, _ int) ([]providers.RemoteCommitItem, error) {
	p.listCalls++
	p.listRefs = append(p.listRefs, ref)
	return p.items, p.listErr
}

func (p *stubCommitProvider) GetCommitExtras(_ context.Context, _ string, sha string) (*providers.CommitProviderExtras, error) {
	p.getExtrasCalls = append(p.getExtrasCalls, sha)
	var ex *providers.CommitProviderExtras
	if p.extrasBySHA != nil {
		ex = p.extrasBySHA[sha]
	}
	if p.extrasErrBySHA != nil {
		if err, ok := p.extrasErrBySHA[sha]; ok {
			return ex, err
		}
	}
	if p.extrasErr != nil {
		return ex, p.extrasErr
	}
	return ex, nil
}

type stubIssueProvider struct {
	matchHost    string
	items        []providers.IssueItem
	itemsByState map[string][]providers.IssueItem
	err          error
	calls        int
	states       []string
}

func (p *stubIssueProvider) Name() string { return "stub-github" }

func (p *stubIssueProvider) Match(rawURL string) bool {
	return strings.Contains(rawURL, p.matchHost)
}

func (p *stubIssueProvider) Meta(_ context.Context, _ engine.Source) (*providers.RepoMeta, error) {
	return nil, nil
}

func (p *stubIssueProvider) ListIssues(_ context.Context, _ string, state string, _ int) ([]providers.IssueItem, error) {
	p.calls++
	p.states = append(p.states, state)
	if p.itemsByState != nil {
		if items, ok := p.itemsByState[state]; ok {
			return items, p.err
		}
	}
	return p.items, p.err
}

func sampleRepoOverview() *engine.RepoOverview {
	return &engine.RepoOverview{
		IsLocal:       true,
		RootPath:      "/workspace/seegit",
		OriginURL:     "https://github.com/SeeHy-Labs/seegit.git",
		CurrentBranch: "main",
		DirtyCount:    3,
		Branches: []engine.BranchInfo{
			{Name: "main", ShortHash: "abc1234", Upstream: "origin/main", Ahead: 2, Behind: 1, IsCurrent: true},
			{Name: "feat/graph", ShortHash: "def5678", Merged: true},
			{Name: "origin/release", ShortHash: "9876543", IsRemote: true},
		},
		Commits: []engine.CommitNode{
			{Graph: "● ", ShortHash: "abc1234", Refs: []string{"HEAD -> main", "origin/main"}, Author: "Alice", Date: "2 hours ago", Subject: "Add 3-tab mission control TUI"},
			{Graph: "│╲"},
			{Graph: "│ ● ", ShortHash: "def5678", Refs: []string{"feat/graph"}, Author: "Bob", Date: "5 hours ago", Subject: "Render Unicode commit graph"},
			{Graph: "│╱"},
			{Graph: "● ", ShortHash: "1112223", Author: "Alice", Date: "1 day ago", Subject: "Initial commit"},
		},
		Worktrees: []engine.WorktreeInfo{
			{Path: "/workspace/seegit", Branch: "main", Head: "abc1234", IsMain: true},
			{Path: "/workspace/seegit-wt", Branch: "feat/graph", Head: "def5678", IsMain: false},
		},
	}
}

func sampleIssueItems() []providers.IssueItem {
	return []providers.IssueItem{
		{
			Number:     42,
			Title:      "Add 3-tab Mission Control TUI",
			State:      "open",
			IsPR:       true,
			Draft:      false,
			Author:     "alice",
			Labels:     []string{"enhancement", "tui"},
			URL:        "https://github.com/SeeHy-Labs/seegit/pull/42",
			Body:       "Implements Files, Branches & Graph, and Issues & PRs tabs in SeeGit.",
			HeadBranch: "feat/mission-control",
			CreatedAt:  "2026-12-01T10:00:00Z",
			Comments:   5,
		},
		{
			Number:     41,
			Title:      "WIP: Experiment with split pane",
			State:      "open",
			IsPR:       true,
			Draft:      true,
			Author:     "bob",
			Labels:     []string{"wip"},
			URL:        "https://github.com/SeeHy-Labs/seegit/pull/41",
			Body:       "Draft pull request for layout experiments.",
			HeadBranch: "exp/split-pane",
			CreatedAt:  "2026-11-30T09:00:00Z",
			Comments:   1,
		},
		{
			Number:    40,
			Title:     "Fix narrow terminal wrapping",
			State:     "open",
			IsPR:      false,
			Author:    "carol",
			Labels:    []string{"bug"},
			URL:       "https://github.com/SeeHy-Labs/seegit/issues/40",
			Body:      "Long lines should cleanly truncate without overflowing 60-col terminals.",
			CreatedAt: "2026-11-29T08:00:00Z",
			Comments:  3,
		},
	}
}

func TestApp_MissionControlTabSwitchingPreservesFilesSelection(t *testing.T) {
	eng := &stubLocalEngine{
		overview: sampleRepoOverview(),
		refs:     []string{"main", "dev"},
	}
	prov := &stubIssueProvider{matchHost: "github.com", items: sampleIssueItems()}

	app := NewApp(Config{
		BinName:      "seegit",
		InitialURL:   "https://github.com/SeeHy-Labs/seegit",
		InitialRef:   "main",
		LocalRepoDir: "/workspace/seegit",
		Service:      actions.New(eng),
		Providers:    providers.NewRegistry(prov),
	})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	app.Update(treeLoadedMsg{url: app.currentURL, ref: "main", entries: appSampleEntries()})

	// Select first item in Tab 1 (Files).
	app.Update(keySpecial(tea.KeySpace))
	wantSelected := app.tree.SelectedCount()
	if wantSelected == 0 {
		t.Fatal("expected at least 1 selected file before switching tabs")
	}

	// Switch to Tab 2 (Branches), Tab 3 (Issues), and back to Tab 1 (Files).
	_, cmd2 := app.Update(keyRune('2'))
	if app.browseTab != TabBranches {
		t.Fatalf("browseTab = %v, want TabBranches", app.browseTab)
	}
	execCmd(app, cmd2)

	_, cmd3 := app.Update(keyRune('3'))
	if app.browseTab != TabIssues {
		t.Fatalf("browseTab = %v, want TabIssues", app.browseTab)
	}
	execCmd(app, cmd3)

	app.Update(keyRune('1'))
	if app.browseTab != TabFiles {
		t.Fatalf("browseTab = %v, want TabFiles", app.browseTab)
	}
	if got := app.tree.SelectedCount(); got != wantSelected {
		t.Fatalf("SelectedCount after tab round-trip = %d, want %d", got, wantSelected)
	}

	// Verify '2' does not switch tabs while typing in filter input.
	app.Update(keyRune('/'))
	app.Update(keyRune('2'))
	if app.browseTab != TabFiles {
		t.Fatalf("expected browseTab to stay TabFiles while in filter mode, got %v", app.browseTab)
	}
	app.Update(keySpecial(tea.KeyEsc))

	// Verify Help overlay includes 1/2/3 and Tab 2/3 shortcuts.
	app.Update(keyRune('?'))
	helpView := app.View().Content
	for _, want := range []string{"1 / 2 / 3", "Tab 2 Branches", "Tab 3 Issues"} {
		if !strings.Contains(helpView, want) {
			t.Errorf("expected help overlay to contain %q:\n%s", want, helpView)
		}
	}
}

func TestApp_Tab2BranchesAndGraph_LocalRepoAndCheckout(t *testing.T) {
	eng := &stubLocalEngine{
		overview: sampleRepoOverview(),
	}
	app := NewApp(Config{
		BinName:      "seegit",
		InitialURL:   "https://github.com/SeeHy-Labs/seegit",
		InitialRef:   "main",
		LocalRepoDir: "/workspace/seegit",
		Service:      actions.New(eng),
	})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	app.Update(treeLoadedMsg{url: app.currentURL, ref: "main", entries: appSampleEntries()})

	// Switch to Tab 2 -> triggers InspectLocalRepo.
	_, cmd := app.Update(keyRune('2'))
	execCmd(app, cmd)
	if eng.inspectCalls != 1 {
		t.Fatalf("expected 1 InspectLocalRepo call, got %d", eng.inspectCalls)
	}

	view := app.View().Content
	for _, want := range []string{
		"3 modified",
		"* main",
		"↑2",
		"↓1",
		"[merged]",
		"[remote]",
		"Worktrees (2)",
		"●",
		"abc1234",
		"HEAD -> main",
		"Add 3-tab mission control TUI",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("Tab 2 view missing %q:\n%s", want, view)
		}
	}

	// Navigate to second branch ("feat/graph") and toggle to commit graph and back.
	app.Update(keyRune('j'))
	if app.branchCursor != 1 {
		t.Fatalf("branchCursor = %d, want 1", app.branchCursor)
	}
	app.Update(keySpecial(tea.KeyTab))
	if !app.focusGraph {
		t.Fatal("expected focusGraph=true after Tab")
	}
	app.Update(keyRune('j'))
	if app.graphCursor != 1 {
		t.Fatalf("graphCursor = %d, want 1", app.graphCursor)
	}
	app.Update(keySpecial(tea.KeyTab))
	if app.focusGraph {
		t.Fatal("expected focusGraph=false after second Tab")
	}

	// Press Enter on local branch "feat/graph" -> triggers CheckoutBranch + toast + refresh.
	_, checkoutCmd := app.Update(keySpecial(tea.KeyEnter))
	execCmd(app, checkoutCmd)
	if eng.checkoutCalls != 1 || eng.lastCheckout != "feat/graph" {
		t.Fatalf("checkout calls=%d last=%q, want 1 and feat/graph", eng.checkoutCalls, eng.lastCheckout)
	}
	if app.currentRef != "feat/graph" {
		t.Fatalf("currentRef = %q, want feat/graph", app.currentRef)
	}
	if !strings.Contains(app.toastMsg, "feat/graph") {
		t.Fatalf("expected toast mentioning feat/graph, got %q", app.toastMsg)
	}

	// Press 'r' to refresh.
	beforeInspect := eng.inspectCalls
	_, refreshCmd := app.Update(keyRune('r'))
	execCmd(app, refreshCmd)
	if eng.inspectCalls != beforeInspect+1 {
		t.Fatalf("expected InspectLocalRepo called on refresh, got %d -> %d", beforeInspect, eng.inspectCalls)
	}

	// Remote-only fallback (no LocalRepoDir).
	remoteEng := &stubLocalEngine{refs: []string{"main", "release/v2"}}
	remoteApp := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "https://github.com/SeeHy-Labs/seegit",
		InitialRef: "main",
		Service:    actions.New(remoteEng),
	})
	remoteApp.Update(tea.WindowSizeMsg{Width: 110, Height: 28})
	remoteApp.Update(treeLoadedMsg{url: remoteApp.currentURL, ref: "main", entries: appSampleEntries()})
	_, rcmd := remoteApp.Update(keyRune('2'))
	execCmd(remoteApp, rcmd)
	if remoteEng.listRefsCalled != 1 {
		t.Fatalf("expected ListRefs called once, got %d", remoteEng.listRefsCalled)
	}
	remoteView := remoteApp.View().Content
	if !strings.Contains(remoteView, "inside a local Git repo") || !strings.Contains(remoteView, "release/v2") {
		t.Errorf("expected local-repo hint and remote ref in remote-only Tab 2:\n%s", remoteView)
	}

	// Select second remote ref and press Enter -> switches currentRef and loads TabFiles.
	remoteApp.Update(keyRune('j'))
	_, switchCmd := remoteApp.Update(keySpecial(tea.KeyEnter))
	if remoteApp.browseTab != TabFiles || remoteApp.currentRef != "release/v2" {
		t.Fatalf("expected TabFiles at release/v2, got tab=%v ref=%q", remoteApp.browseTab, remoteApp.currentRef)
	}
	execCmd(remoteApp, switchCmd)
}

func TestApp_Tab3IssuesAndPRs_FilterCopyAndBrowsePR(t *testing.T) {
	eng := &stubLocalEngine{}
	prov := &stubIssueProvider{
		matchHost: "github.com",
		items:     sampleIssueItems(),
	}
	app := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "https://github.com/SeeHy-Labs/seegit",
		InitialRef: "main",
		Service:    actions.New(eng),
		Providers:  providers.NewRegistry(prov),
	})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	app.Update(treeLoadedMsg{url: app.currentURL, ref: "main", entries: appSampleEntries()})

	// Switch to Tab 3 -> loads issues & PRs.
	_, cmd := app.Update(keyRune('3'))
	execCmd(app, cmd)
	if prov.calls != 1 {
		t.Fatalf("expected 1 ListIssues call, got %d", prov.calls)
	}

	view := app.View().Content
	for _, want := range []string{
		"[All]",
		"[Issues]",
		"[PRs]",
		"#42",
		"[PR]",
		"[DRAFT]",
		"[ISSUE]",
		"Add 3-tab Mission Control TUI",
		"@alice",
		"2026-12-01",
		"feat/mission-control",
		"https://github.com/SeeHy-Labs/seegit/pull/42",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("Tab 3 view missing %q:\n%s", want, view)
		}
	}

	// Cycle filter with 'f': All -> Issues -> PRs -> All.
	app.Update(keyRune('f'))
	if app.issueFilter != issueFilterIssues {
		t.Fatalf("issueFilter = %v, want issueFilterIssues", app.issueFilter)
	}
	issuesOnlyView := app.View().Content
	if !strings.Contains(issuesOnlyView, "#40") || strings.Contains(issuesOnlyView, "#42") {
		t.Errorf("expected only issue #40 under Issues filter:\n%s", issuesOnlyView)
	}

	app.Update(keyRune('f'))
	if app.issueFilter != issueFilterPRs {
		t.Fatalf("issueFilter = %v, want issueFilterPRs", app.issueFilter)
	}
	prsOnlyView := app.View().Content
	if !strings.Contains(prsOnlyView, "#42") || strings.Contains(prsOnlyView, "#40") {
		t.Errorf("expected only PRs under PRs filter:\n%s", prsOnlyView)
	}

	// Press 'y' to copy URL -> sets toast and returns clipboard batch cmd.
	_, copyCmd := app.Update(keyRune('y'))
	if copyCmd == nil {
		t.Fatal("expected non-nil clipboard command on 'y'")
	}
	if app.toastMsg != "Copied URL!" {
		t.Fatalf("toastMsg = %q, want 'Copied URL!'", app.toastMsg)
	}

	// Press Enter on PR #42 -> jumps to TabFiles at HeadBranch "feat/mission-control".
	_, enterCmd := app.Update(keySpecial(tea.KeyEnter))
	if app.browseTab != TabFiles {
		t.Fatalf("browseTab = %v, want TabFiles after Enter on PR", app.browseTab)
	}
	if app.currentRef != "feat/mission-control" {
		t.Fatalf("currentRef = %q, want feat/mission-control", app.currentRef)
	}
	execCmd(app, enterCmd)
	if len(eng.listTreeRefs) == 0 || eng.listTreeRefs[len(eng.listTreeRefs)-1] != "feat/mission-control" {
		t.Fatalf("expected loadRepoCmd for feat/mission-control, got refs %v", eng.listTreeRefs)
	}

	// Unsupported host shows clean note.
	unsupportedApp := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "https://git.example.invalid/team/repo.git",
		InitialRef: "main",
		Service:    actions.New(eng),
		Providers:  providers.NewRegistry(prov),
	})
	unsupportedApp.Update(tea.WindowSizeMsg{Width: 100, Height: 26})
	unsupportedApp.Update(treeLoadedMsg{url: unsupportedApp.currentURL, ref: "main", entries: appSampleEntries()})
	_, ucmd := unsupportedApp.Update(keyRune('3'))
	execCmd(unsupportedApp, ucmd)
	uView := unsupportedApp.View().Content
	if !strings.Contains(uView, "GitHub") || !strings.Contains(uView, "GitLab") {
		t.Errorf("expected GitHub/GitLab unsupported note:\n%s", uView)
	}
}

func TestApp_Tabs2And3_ZeroOverflowAcrossWidthsAndThemes(t *testing.T) {
	themes := []struct {
		name    string
		noColor bool
	}{
		{name: "Catppuccin Mocha", noColor: false},
		{name: "Catppuccin Mocha", noColor: true},
	}
	widths := []int{60, 100, 140}
	heights := []int{22, 30}
	tabs := []BrowseTab{TabBranches, TabIssues}

	for _, th := range themes {
		for _, w := range widths {
			for _, h := range heights {
				for _, tab := range tabs {
					app := NewApp(Config{
						BinName:      "seegit",
						InitialURL:   "https://github.com/SeeHy-Labs/seegit",
						InitialRef:   "main",
						LocalRepoDir: "/workspace/seegit",
						InitialTab:   tab,
						ThemeName:    th.name,
						NoColor:      th.noColor,
					})
					app.Update(tea.WindowSizeMsg{Width: w, Height: h})
					app.Update(treeLoadedMsg{url: app.currentURL, ref: "main", entries: appSampleEntries()})
					app.Update(overviewLoadedMsg{
						localDir: app.localRepoDir,
						url:      app.currentURL,
						overview: sampleRepoOverview(),
					})
					app.Update(issuesLoadedMsg{
						url:   app.currentURL,
						items: sampleIssueItems(),
					})

					view := app.View().Content
					if gotW := lipgloss.Width(view); gotW > w {
						t.Errorf("tab=%s theme=%s noColor=%v %dx%d: width %d > %d", tab, th.name, th.noColor, w, h, gotW, w)
					}
					if gotH := lipgloss.Height(view); gotH > h {
						t.Errorf("tab=%s theme=%s noColor=%v %dx%d: height %d > %d", tab, th.name, th.noColor, w, h, gotH, h)
					}
					for lineIdx, line := range strings.Split(view, "\n") {
						if lw := lipgloss.Width(line); lw > w {
							t.Errorf("tab=%s theme=%s noColor=%v %dx%d line %d width %d > %d: %q",
								tab, th.name, th.noColor, w, h, lineIdx, lw, w, line)
						}
					}
				}
			}
		}
	}
}

func TestApp_Wave2_TabCachingAndForceRefresh(t *testing.T) {
	eng := &stubLocalEngine{
		overview: sampleRepoOverview(),
		refs:     []string{"main", "dev"},
	}
	prov := &stubIssueProvider{matchHost: "github.com", items: sampleIssueItems()}

	app := NewApp(Config{
		BinName:      "seegit",
		InitialURL:   "https://github.com/SeeHy-Labs/seegit",
		InitialRef:   "main",
		LocalRepoDir: "/workspace/seegit",
		Service:      actions.New(eng),
		Providers:    providers.NewRegistry(prov),
	})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	app.Update(treeLoadedMsg{url: app.currentURL, ref: "main", entries: appSampleEntries()})

	// First visit to Tab 2 -> fetches overview.
	_, cmd2 := app.Update(keyRune('2'))
	execCmd(app, cmd2)
	if eng.inspectCalls != 1 {
		t.Fatalf("expected 1 InspectLocalRepo call on first Tab 2 visit, got %d", eng.inspectCalls)
	}

	// Switch to Tab 1 and back to Tab 2 -> served from cache (no re-fetch).
	app.Update(keyRune('1'))
	_, cmd2Cached := app.Update(keyRune('2'))
	if cmd2Cached != nil {
		t.Fatal("expected nil cmd on cached Tab 2 switch")
	}
	if eng.inspectCalls != 1 {
		t.Fatalf("expected cached Tab 2 not to re-fetch, got inspectCalls=%d", eng.inspectCalls)
	}

	// Press 'r' on Tab 2 -> forces fresh reload.
	_, cmd2Reload := app.Update(keyRune('r'))
	execCmd(app, cmd2Reload)
	if eng.inspectCalls != 2 {
		t.Fatalf("expected InspectLocalRepo called on 'r' refresh, got %d", eng.inspectCalls)
	}

	// First visit to Tab 3 -> fetches issues.
	_, cmd3 := app.Update(keyRune('3'))
	execCmd(app, cmd3)
	if prov.calls != 1 {
		t.Fatalf("expected 1 ListIssues call on first Tab 3 visit, got %d", prov.calls)
	}

	// Switch to Tab 1 and back to Tab 3 -> served from cache.
	app.Update(keyRune('1'))
	_, cmd3Cached := app.Update(keyRune('3'))
	if cmd3Cached != nil {
		t.Fatal("expected nil cmd on cached Tab 3 switch")
	}
	if prov.calls != 1 {
		t.Fatalf("expected cached Tab 3 not to re-fetch, got calls=%d", prov.calls)
	}

	// Press 'r' on Tab 3 -> forces fresh reload.
	_, cmd3Reload := app.Update(keyRune('r'))
	execCmd(app, cmd3Reload)
	if prov.calls != 2 {
		t.Fatalf("expected ListIssues called on 'r' refresh, got %d", prov.calls)
	}

	// Switch ref to "dev" -> misses cache for (url, "dev", localDir), fetches once.
	_, refCmd := app.Update(keySpecial(tea.KeyEnter)) // PR #42 has HeadBranch "feat/mission-control"
	execCmd(app, refCmd)
	if app.currentRef != "feat/mission-control" {
		t.Fatalf("currentRef = %q, want feat/mission-control", app.currentRef)
	}
	_, cmd3NewRef := app.Update(keyRune('3'))
	execCmd(app, cmd3NewRef)
	if prov.calls != 3 {
		t.Fatalf("expected ListIssues re-fetch for new ref, got calls=%d", prov.calls)
	}

	// Switch back to "main" -> hits cache for "main" without re-fetching.
	execCmd(app, app.switchToRefInFilesTab("main"))
	_, cmd3BackToMain := app.Update(keyRune('3'))
	if cmd3BackToMain != nil {
		t.Fatal("expected cache hit when returning to ref main")
	}
	if prov.calls != 3 {
		t.Fatalf("expected prov.calls to remain 3 on cache hit, got %d", prov.calls)
	}

	// Remote-only Tab 2 caching (branchRemoteRefs).
	remoteEng := &stubLocalEngine{refs: []string{"main", "release/v2"}}
	remoteApp := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "https://github.com/SeeHy-Labs/seegit",
		InitialRef: "main",
		Service:    actions.New(remoteEng),
	})
	remoteApp.Update(tea.WindowSizeMsg{Width: 110, Height: 28})
	remoteApp.Update(treeLoadedMsg{url: remoteApp.currentURL, ref: "main", entries: appSampleEntries()})
	_, r2 := remoteApp.Update(keyRune('2'))
	execCmd(remoteApp, r2)
	if remoteEng.listRefsCalled != 1 {
		t.Fatalf("expected 1 ListRefs call, got %d", remoteEng.listRefsCalled)
	}
	remoteApp.Update(keyRune('1'))
	_, r2Cached := remoteApp.Update(keyRune('2'))
	if r2Cached != nil || remoteEng.listRefsCalled != 1 {
		t.Fatalf("expected cached remote refs without re-fetch, got cmd=%v calls=%d", r2Cached, remoteEng.listRefsCalled)
	}
	_, r2Refresh := remoteApp.Update(keyRune('r'))
	execCmd(remoteApp, r2Refresh)
	if remoteEng.listRefsCalled != 2 {
		t.Fatalf("expected ListRefs called on 'r', got %d", remoteEng.listRefsCalled)
	}
}

func TestApp_Wave2_Tab2CommitGraphEnter(t *testing.T) {
	ov := sampleRepoOverview()
	ov.Commits[0].Hash = "abc1234567890abcdef1234567890abcdef123456"

	eng := &stubLocalEngine{overview: ov}
	app := NewApp(Config{
		BinName:      "seegit",
		InitialURL:   "https://github.com/SeeHy-Labs/seegit",
		InitialRef:   "main",
		LocalRepoDir: "/workspace/seegit",
		Service:      actions.New(eng),
	})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	app.Update(treeLoadedMsg{url: app.currentURL, ref: "main", entries: appSampleEntries()})

	_, cmd2 := app.Update(keyRune('2'))
	execCmd(app, cmd2)

	// Focus commit graph.
	app.Update(keySpecial(tea.KeyTab))
	if !app.focusGraph {
		t.Fatal("expected focusGraph=true after Tab")
	}

	// Move to connector row (index 1: "│╲") -> Enter should be a no-op (not checkout).
	app.Update(keyRune('j'))
	_, connCmd := app.Update(keySpecial(tea.KeyEnter))
	if connCmd != nil || app.browseTab != TabBranches || eng.checkoutCalls != 0 {
		t.Fatalf("expected no-op on graph connector row, got cmd=%v tab=%v checkouts=%d", connCmd, app.browseTab, eng.checkoutCalls)
	}

	// Move to commit row (index 2: ShortHash "def5678", empty Hash -> uses ShortHash).
	app.Update(keyRune('j'))
	_, shaCmd := app.Update(keySpecial(tea.KeyEnter))
	if app.browseTab != TabFiles {
		t.Fatalf("expected TabFiles after Enter on commit row, got %v", app.browseTab)
	}
	if app.currentRef != "def5678" {
		t.Fatalf("currentRef = %q, want def5678", app.currentRef)
	}
	execCmd(app, shaCmd)
	if len(eng.listTreeRefs) == 0 || eng.listTreeRefs[len(eng.listTreeRefs)-1] != "def5678" {
		t.Fatalf("expected Tree loaded for def5678, got %v", eng.listTreeRefs)
	}

	// Also verify full Hash is preferred when set (index 0).
	_, back2 := app.Update(keyRune('2'))
	execCmd(app, back2)
	app.Update(keyRune('k'))
	app.Update(keyRune('k'))
	_, fullHashCmd := app.Update(keySpecial(tea.KeyEnter))
	if app.currentRef != ov.Commits[0].Hash {
		t.Fatalf("expected full Hash %q, got %q", ov.Commits[0].Hash, app.currentRef)
	}
	execCmd(app, fullHashCmd)

	// Local-only repo (currentURL == "") -> shows helpful toast and stays on Tab 2.
	localApp := NewApp(Config{
		BinName:      "seegit",
		LocalRepoDir: "/workspace/seegit",
		InitialTab:   TabBranches,
		Service:      actions.New(eng),
	})
	localApp.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	execCmd(localApp, localApp.Init())
	localApp.Update(keySpecial(tea.KeyTab))
	_, toastCmd := localApp.Update(keySpecial(tea.KeyEnter))
	if toastCmd == nil {
		t.Fatal("expected toast cmd when pressing Enter on graph without remote URL")
	}
	if localApp.browseTab != TabBranches {
		t.Fatalf("expected to stay on TabBranches, got %v", localApp.browseTab)
	}
	if !strings.Contains(localApp.toastMsg, "No remote URL") {
		t.Fatalf("expected helpful no-remote-URL toast, got %q", localApp.toastMsg)
	}
}

func TestApp_Wave2_Tab3StateCycleBodyScrollAndOpenURL(t *testing.T) {
	var bodyBuilder strings.Builder
	for i := 1; i <= 30; i++ {
		bodyBuilder.WriteString("Detail line ")
		bodyBuilder.WriteByte(byte('0' + (i / 10)))
		bodyBuilder.WriteByte(byte('0' + (i % 10)))
		bodyBuilder.WriteString(" describing issue behavior.\n\n")
	}

	openItems := []providers.IssueItem{
		{
			Number:    101,
			Title:     "Long open issue with scrollable body",
			State:     "open",
			Author:    "alice",
			URL:       "https://github.com/SeeHy-Labs/seegit/issues/101",
			Body:      bodyBuilder.String(),
			CreatedAt: "2026-12-01T10:00:00Z",
		},
		{
			Number:    102,
			Title:     "Unsafe URL issue",
			State:     "open",
			Author:    "mallory",
			URL:       "http://github.com/SeeHy-Labs/seegit/issues/102",
			Body:      "Short body",
			CreatedAt: "2026-12-02T10:00:00Z",
		},
	}
	closedItems := []providers.IssueItem{
		{
			Number:    88,
			Title:     "Previously closed bug",
			State:     "closed",
			Author:    "bob",
			URL:       "https://github.com/SeeHy-Labs/seegit/issues/88",
			Body:      "Resolved in v0.5.0",
			CreatedAt: "2026-11-15T10:00:00Z",
		},
	}

	prov := &stubIssueProvider{
		matchHost: "github.com",
		itemsByState: map[string][]providers.IssueItem{
			"open":   openItems,
			"closed": closedItems,
			"all":    append(append([]providers.IssueItem{}, openItems...), closedItems...),
		},
	}

	var openedURLs []string
	var openErr error
	app := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "https://github.com/SeeHy-Labs/seegit",
		InitialRef: "main",
		Service:    actions.New(&stubLocalEngine{}),
		Providers:  providers.NewRegistry(prov),
		OpenURL: func(u string) error {
			openedURLs = append(openedURLs, u)
			return openErr
		},
	})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	app.Update(treeLoadedMsg{url: app.currentURL, ref: "main", entries: appSampleEntries()})

	// Open Tab 3 -> loads "open".
	_, cmd3 := app.Update(keyRune('3'))
	execCmd(app, cmd3)
	if len(prov.states) != 1 || prov.states[0] != "open" {
		t.Fatalf("expected initial ListIssues state=open, got %v", prov.states)
	}
	vOpen := app.View().Content
	if !strings.Contains(vOpen, "State:") || !strings.Contains(vOpen, "[Open]") {
		t.Fatalf("expected active state badge [Open] in Tab 3:\n%s", vOpen)
	}

	// Scroll issue detail body down with 'J' and 'pgdown', then up with 'K' and 'pgup'.
	if !strings.Contains(vOpen, "Detail line 01") {
		t.Fatalf("expected first body line visible initially:\n%s", vOpen)
	}
	app.Update(keyRune('J'))
	if app.issueDetailScroll != 1 {
		t.Fatalf("expected issueDetailScroll=1 after J, got %d", app.issueDetailScroll)
	}
	app.Update(keySpecial(tea.KeyPgDown))
	if app.issueDetailScroll <= 1 {
		t.Fatalf("expected issueDetailScroll > 1 after pgdown, got %d", app.issueDetailScroll)
	}
	scrolledView := app.View().Content
	if strings.Contains(scrolledView, "Detail line 01") {
		t.Fatalf("expected Detail line 01 scrolled off screen:\n%s", scrolledView)
	}
	app.Update(keySpecial(tea.KeyPgUp))
	app.Update(keyRune('K'))
	if app.issueDetailScroll != 0 {
		t.Fatalf("expected issueDetailScroll back to 0 after pgup+K, got %d", app.issueDetailScroll)
	}

	// Open valid https:// URL with 'o'.
	_, openCmd := app.Update(keyRune('o'))
	execCmd(app, openCmd)
	if len(openedURLs) != 1 || openedURLs[0] != "https://github.com/SeeHy-Labs/seegit/issues/101" {
		t.Fatalf("openedURLs = %v, want [#101]", openedURLs)
	}
	if app.toastMsg != "Opened in browser" {
		t.Fatalf("toastMsg = %q, want 'Opened in browser'", app.toastMsg)
	}

	// Move cursor to #102 (http:// URL) -> resets detail scroll & rejects non-https URL.
	app.Update(keyRune('J'))
	app.Update(keyRune('j'))
	if app.issueDetailScroll != 0 {
		t.Fatalf("expected issueDetailScroll reset on cursor move, got %d", app.issueDetailScroll)
	}
	_, badURLCmd := app.Update(keyRune('o'))
	if badURLCmd == nil {
		t.Fatal("expected toast clear cmd on invalid URL")
	}
	if len(openedURLs) != 1 {
		t.Fatalf("expected OpenURL NOT called for http:// URL, got %v", openedURLs)
	}
	if !strings.Contains(app.toastMsg, "Invalid or unsupported URL") {
		t.Fatalf("expected invalid URL toast, got %q", app.toastMsg)
	}

	// Verify validateHTTPSURL rejects javascript: and file:// schemes strictly.
	for _, bad := range []string{"", "http://example.com", "file:///etc/passwd", "javascript:alert(1)", "https://example.com/\nfoo"} {
		if _, err := validateHTTPSURL(bad); err == nil {
			t.Errorf("validateHTTPSURL(%q) unexpectedly succeeded", bad)
		}
	}

	// OpenURL failure surfaces error toast.
	app.Update(keyRune('k'))
	openErr = errors.New("no browser")
	_, failOpenCmd := app.Update(keyRune('o'))
	execCmd(app, failOpenCmd)
	if !strings.Contains(app.toastMsg, "Open failed: no browser") {
		t.Fatalf("expected Open failed toast, got %q", app.toastMsg)
	}

	// Cycle state with 's': open -> closed -> all -> open.
	_, s1 := app.Update(keyRune('s'))
	execCmd(app, s1)
	if app.issueState != issueStateClosed || prov.states[len(prov.states)-1] != "closed" {
		t.Fatalf("expected state=closed after first 's', got %v / %v", app.issueState, prov.states)
	}
	vClosed := app.View().Content
	if !strings.Contains(vClosed, "[Closed]") || !strings.Contains(vClosed, "Previously closed bug") {
		t.Fatalf("expected [Closed] badge and closed issue:\n%s", vClosed)
	}

	// Switching 1 -> 3 while on closed uses cache without re-fetching.
	callsBeforeSwitch := prov.calls
	app.Update(keyRune('1'))
	_, back3 := app.Update(keyRune('3'))
	if back3 != nil || prov.calls != callsBeforeSwitch {
		t.Fatalf("expected cached closed issues on 1->3, got cmd=%v calls=%d->%d", back3, callsBeforeSwitch, prov.calls)
	}

	_, s2 := app.Update(keyRune('s'))
	execCmd(app, s2)
	if app.issueState != issueStateAll || prov.states[len(prov.states)-1] != "all" {
		t.Fatalf("expected state=all after second 's', got %v / %v", app.issueState, prov.states)
	}
	if !strings.Contains(app.View().Content, "[All]") {
		t.Fatalf("expected [All] state badge:\n%s", app.View().Content)
	}

	_, s3 := app.Update(keyRune('s'))
	execCmd(app, s3)
	if app.issueState != issueStateOpen || prov.states[len(prov.states)-1] != "open" {
		t.Fatalf("expected state=open after third 's', got %v / %v", app.issueState, prov.states)
	}
}

func TestApp_Wave2_ScrollableFilePreviewAndHelpOverlay(t *testing.T) {
	app := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "owner/demo",
		InitialRef: "main",
	})
	app.Update(tea.WindowSizeMsg{Width: 140, Height: 24})
	app.Update(treeLoadedMsg{url: "owner/demo", ref: "main", entries: appSampleEntries()})

	// Move cursor to README.md and peek a 35-line file.
	for app.tree.CurrentRow() != nil && app.tree.CurrentRow().Path != "README.md" {
		app.Update(keyRune('j'))
	}
	var content strings.Builder
	for i := 1; i <= 35; i++ {
		content.WriteString("Preview line ")
		content.WriteByte(byte('0' + (i / 10)))
		content.WriteByte(byte('0' + (i % 10)))
		content.WriteByte('\n')
	}
	app.Update(keyRune('v'))
	app.Update(filePeekedMsg{
		path: "README.md",
		res: &engine.PeekResult{
			Path:    "README.md",
			Content: []byte(content.String()),
		},
	})

	initialView := app.View().Content
	if !strings.Contains(initialView, "Preview line 01") || strings.Contains(initialView, "Preview line 35") {
		t.Fatalf("expected top of peeked file visible:\n%s", initialView)
	}

	// Scroll down directly from Tree pane with 'J' and back with 'K'.
	app.Update(keyRune('J'))
	if app.previewScroll != 1 {
		t.Fatalf("expected previewScroll=1 after J, got %d", app.previewScroll)
	}
	if strings.Contains(app.View().Content, "Preview line 01") {
		t.Fatalf("expected Preview line 01 scrolled out after J:\n%s", app.View().Content)
	}
	app.Update(keyRune('K'))
	if app.previewScroll != 0 {
		t.Fatalf("expected previewScroll=0 after K, got %d", app.previewScroll)
	}

	// Focus Preview pane with Tab, scroll with pgdown/G/g/k/j, and return with Esc.
	app.Update(keySpecial(tea.KeyTab))
	if app.focus != focusPreview {
		t.Fatalf("expected focus=focusPreview after Tab, got %v", app.focus)
	}
	app.Update(keyRune('G'))
	if app.previewScroll == 0 {
		t.Fatal("expected previewScroll > 0 after G in Preview pane")
	}
	bottomView := app.View().Content
	if !strings.Contains(bottomView, "Preview line 35") {
		t.Fatalf("expected Preview line 35 visible at bottom:\n%s", bottomView)
	}
	app.Update(keyRune('k'))
	if app.previewScroll >= app.previewMaxScroll() {
		t.Fatalf("expected previewScroll decremented after k, got %d (max %d)", app.previewScroll, app.previewMaxScroll())
	}
	app.Update(keyRune('g'))
	if app.previewScroll != 0 {
		t.Fatalf("expected previewScroll=0 after g, got %d", app.previewScroll)
	}
	app.Update(keySpecial(tea.KeyPgDown))
	if app.previewScroll == 0 {
		t.Fatal("expected previewScroll > 0 after pgdown in Preview pane")
	}
	app.Update(keySpecial(tea.KeyEsc))
	if app.focus != focusTree {
		t.Fatalf("expected focus=focusTree after Esc, got %v", app.focus)
	}

	// Moving cursor to a different row resets previewScroll to 0.
	if app.previewScroll == 0 {
		t.Fatal("expected non-zero previewScroll before cursor move")
	}
	app.Update(keyRune('k'))
	if app.previewScroll != 0 {
		t.Fatalf("expected previewScroll reset to 0 on cursor move, got %d", app.previewScroll)
	}

	// Toggling preview off with 'p' while focused on Preview returns focus to Tree.
	app.Update(keySpecial(tea.KeyTab))
	if app.focus != focusPreview {
		t.Fatal("expected focusPreview before 'p'")
	}
	app.Update(keyRune('p'))
	if app.layout.ShowPreview || app.focus != focusTree {
		t.Fatalf("expected preview hidden and focusTree after 'p', got show=%v focus=%v", app.layout.ShowPreview, app.focus)
	}

	// Verify '?' help modal documents all Wave 2 shortcuts and fits cleanly.
	app.Update(keyRune('?'))
	helpView := app.View().Content
	for _, want := range []string{"Preview scroll", "J/K", "open/closed/all", "o: open URL", "commit", "/: filter"} {
		if !strings.Contains(helpView, want) {
			t.Errorf("help overlay missing %q:\n%s", want, helpView)
		}
	}
	if gotW := lipgloss.Width(helpView); gotW > 140 {
		t.Errorf("help overlay width %d > 140", gotW)
	}
	if gotH := lipgloss.Height(helpView); gotH > 24 {
		t.Errorf("help overlay height %d > 24", gotH)
	}
}

func typeString(app *App, s string) {
	for _, r := range s {
		app.Update(keyRune(r))
	}
}

func TestApp_Wave3_Tab3IssuesTextFilter(t *testing.T) {
	eng := &stubLocalEngine{}
	items := sampleIssueItems()
	items[2].Body = strings.Repeat("Long lines should cleanly truncate without overflowing 60-col terminals.\n\n", 20)
	prov := &stubIssueProvider{
		matchHost: "github.com",
		items:     items,
	}
	app := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "https://github.com/SeeHy-Labs/seegit",
		InitialRef: "main",
		Service:    actions.New(eng),
		Providers:  providers.NewRegistry(prov),
	})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	app.Update(treeLoadedMsg{url: app.currentURL, ref: "main", entries: appSampleEntries()})

	_, cmd3 := app.Update(keyRune('3'))
	execCmd(app, cmd3)

	// Move cursor to #40 (index 2) and scroll detail before filtering.
	app.Update(keyRune('j'))
	app.Update(keyRune('j'))
	app.Update(keyRune('J'))
	if app.issueCursor != 2 || app.issueDetailScroll != 1 {
		t.Fatalf("expected cursor=2 detailScroll=1 before filter, got cursor=%d scroll=%d", app.issueCursor, app.issueDetailScroll)
	}

	// Press '/' to enter issue filter input mode.
	app.Update(keyRune('/'))
	if app.inputMode != inputIssueFilter {
		t.Fatalf("inputMode = %v, want inputIssueFilter", app.inputMode)
	}

	// Typing digits (like '4', '1') stays in TabIssues and filters by #number.
	typeString(app, "#41")
	if app.browseTab != TabIssues {
		t.Fatalf("expected browseTab to remain TabIssues while typing filter, got %v", app.browseTab)
	}
	if app.issueCursor != 0 || app.issueDetailScroll != 0 {
		t.Fatalf("expected cursor & detailScroll reset on filter edit, got cursor=%d scroll=%d", app.issueCursor, app.issueDetailScroll)
	}
	vNum := app.View().Content
	if !strings.Contains(vNum, "Filter: /#41") || !strings.Contains(vNum, "(1/3)") {
		t.Errorf("expected live filter query and match count in header:\n%s", vNum)
	}
	if !strings.Contains(vNum, "Experiment with split pane") || strings.Contains(vNum, "Add 3-tab Mission Control TUI") || strings.Contains(vNum, "Fix narrow terminal wrapping") {
		t.Errorf("expected only #41 matched for '#41':\n%s", vNum)
	}

	// Backspace edits filter; '4' matches all 3 (#42, #41, #40); ctrl+u clears.
	app.Update(keySpecial(tea.KeyBackspace))
	app.Update(keySpecial(tea.KeyBackspace))
	if app.issueFilterInput != "#" {
		t.Fatalf("issueFilterInput = %q after backspaces, want '#'", app.issueFilterInput)
	}
	app.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	if app.issueFilterInput != "" {
		t.Fatalf("issueFilterInput = %q after ctrl+u, want empty", app.issueFilterInput)
	}

	// Filter by title (case-insensitive).
	typeString(app, "MISSION CONTROL")
	vTitle := app.View().Content
	if !strings.Contains(vTitle, "#42") || strings.Contains(vTitle, "#41") || strings.Contains(vTitle, "#40") {
		t.Errorf("expected only #42 for title filter:\n%s", vTitle)
	}

	// Esc inside inputIssueFilter exits input mode AND clears the filter.
	app.Update(keySpecial(tea.KeyEsc))
	if app.inputMode != inputNone || app.issueFilterInput != "" {
		t.Fatalf("expected inputNone and cleared query on Esc, got mode=%v query=%q", app.inputMode, app.issueFilterInput)
	}
	if got := len(app.filteredIssues()); got != 3 {
		t.Fatalf("expected all 3 items restored after Esc, got %d", got)
	}

	// Filter by author (both plain name and @name).
	app.Update(keyRune('/'))
	typeString(app, "CAROL")
	if got := app.filteredIssues(); len(got) != 1 || got[0].Number != 40 {
		t.Fatalf("expected #40 for author 'CAROL', got %+v", got)
	}
	app.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	typeString(app, "@BOB")
	if got := app.filteredIssues(); len(got) != 1 || got[0].Number != 41 {
		t.Fatalf("expected #41 for author '@BOB', got %+v", got)
	}

	// Filter by label (case-insensitive) and keep with Enter.
	app.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	typeString(app, "ENHANCEMENT")
	app.Update(keySpecial(tea.KeyEnter))
	if app.inputMode != inputNone {
		t.Fatalf("expected inputNone after Enter, got %v", app.inputMode)
	}
	if app.issueFilterInput != "ENHANCEMENT" {
		t.Fatalf("expected kept query 'ENHANCEMENT', got %q", app.issueFilterInput)
	}
	vKept := app.View().Content
	if !strings.Contains(vKept, "(1/3)") || !strings.Contains(vKept, "[/ENHANCEMENT]") {
		t.Errorf("expected kept filter indicator in header:\n%s", vKept)
	}
	if got := app.filteredIssues(); len(got) != 1 || got[0].Number != 42 {
		t.Fatalf("expected #42 for label 'ENHANCEMENT', got %+v", got)
	}

	// Esc in normal TabIssues mode clears kept filter.
	app.Update(keySpecial(tea.KeyEsc))
	if app.issueFilterInput != "" || len(app.filteredIssues()) != 3 {
		t.Fatalf("expected Esc to clear kept filter, got query=%q len=%d", app.issueFilterInput, len(app.filteredIssues()))
	}

	// Compose '/' filter with 'f' (All -> Issues -> PRs).
	app.Update(keyRune('/'))
	typeString(app, "4")
	app.Update(keySpecial(tea.KeyEnter))
	if got := len(app.filteredIssues()); got != 3 {
		t.Fatalf("expected 3 items matching '4' under All, got %d", got)
	}
	app.Update(keyRune('f')) // Issues only
	if got := app.filteredIssues(); len(got) != 1 || got[0].Number != 40 {
		t.Fatalf("expected only #40 under Issues + '4', got %+v", got)
	}
	app.Update(keyRune('f')) // PRs only
	if got := app.filteredIssues(); len(got) != 2 || got[0].Number != 42 || got[1].Number != 41 {
		t.Fatalf("expected #42,#41 under PRs + '4', got %+v", got)
	}

	// Empty match state under PRs + label 'bug' renders cleanly and safely handles actions.
	app.Update(keyRune('/'))
	app.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	typeString(app, "bug")
	app.Update(keySpecial(tea.KeyEnter))
	vEmpty := app.View().Content
	if !strings.Contains(vEmpty, "(0/3)") || !strings.Contains(vEmpty, `match "bug"`) {
		t.Errorf("expected empty filtered message for 'bug' under PRs:\n%s", vEmpty)
	}
	app.Update(keyRune('j'))
	app.Update(keyRune('o'))
	app.Update(keyRune('y'))
	app.Update(keySpecial(tea.KeyEnter))
	if app.issueCursor != 0 || app.browseTab != TabIssues {
		t.Fatalf("expected safe no-op on empty filtered list, got cursor=%d tab=%v", app.issueCursor, app.browseTab)
	}

	// Reset 'f' to All and test PasteMsg in inputIssueFilter + zero overflow at narrow width.
	app.Update(keyRune('f'))
	app.Update(keySpecial(tea.KeyEsc))
	app.Update(keyRune('/'))
	app.Update(tea.PasteMsg{Content: "carol\n"})
	if app.issueFilterInput != "carol" {
		t.Fatalf("expected pasted filter 'carol', got %q", app.issueFilterInput)
	}
	if got := app.filteredIssues(); len(got) != 1 || got[0].Number != 40 {
		t.Fatalf("expected #40 after paste filter, got %+v", got)
	}

	app.Update(tea.WindowSizeMsg{Width: 60, Height: 22})
	narrowView := app.View().Content
	if gotW := lipgloss.Width(narrowView); gotW > 60 {
		t.Errorf("narrow filtered view width %d > 60", gotW)
	}
	if gotH := lipgloss.Height(narrowView); gotH > 22 {
		t.Errorf("narrow filtered view height %d > 22", gotH)
	}

	// Compose kept '/' filter with 's' state cycling (open -> closed -> all).
	stateProv := &stubIssueProvider{
		matchHost: "github.com",
		itemsByState: map[string][]providers.IssueItem{
			"open":   sampleIssueItems(),
			"closed": {{Number: 99, Title: "Closed tui regression", State: "closed", Author: "carol", Labels: []string{"tui"}}},
		},
	}
	stateApp := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "https://github.com/SeeHy-Labs/seegit",
		InitialRef: "main",
		Service:    actions.New(eng),
		Providers:  providers.NewRegistry(stateProv),
	})
	stateApp.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	stateApp.Update(treeLoadedMsg{url: stateApp.currentURL, ref: "main", entries: appSampleEntries()})
	_, scmd := stateApp.Update(keyRune('3'))
	execCmd(stateApp, scmd)

	stateApp.Update(keyRune('/'))
	typeString(stateApp, "tui")
	stateApp.Update(keySpecial(tea.KeyEnter))
	if got := stateApp.filteredIssues(); len(got) != 1 || got[0].Number != 42 {
		t.Fatalf("expected #42 for 'tui' in open state, got %+v", got)
	}
	_, cycleCmd := stateApp.Update(keyRune('s'))
	execCmd(stateApp, cycleCmd)
	if stateApp.issueState != issueStateClosed {
		t.Fatalf("expected issueStateClosed, got %v", stateApp.issueState)
	}
	if got := stateApp.filteredIssues(); len(got) != 1 || got[0].Number != 99 {
		t.Fatalf("expected #99 for 'tui' in closed state, got %+v", got)
	}
	if stateApp.issueCursor != 0 {
		t.Fatalf("expected issueCursor=0 within bounds, got %d", stateApp.issueCursor)
	}
}

func TestApp_Polish_FocusPreviewResetOnShrink(t *testing.T) {
	app := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "owner/demo",
		InitialRef: "main",
	})
	app.Update(tea.WindowSizeMsg{Width: 140, Height: 30})
	app.Update(treeLoadedMsg{url: "owner/demo", ref: "main", entries: appSampleEntries()})

	for app.tree.CurrentRow() != nil && app.tree.CurrentRow().Path != "README.md" {
		app.Update(keyRune('j'))
	}
	app.Update(filePeekedMsg{
		url:    "owner/demo",
		ref:    "main",
		path:   "README.md",
		hasKey: true,
		res:    &engine.PeekResult{Path: "README.md", Content: []byte("line 1\nline 2\nline 3\n")},
	})

	app.Update(keySpecial(tea.KeyTab))
	if app.focus != focusPreview {
		t.Fatalf("expected focusPreview after Tab, got %v", app.focus)
	}

	// Shrink below BreakpointWideMin (120) so preview hides automatically.
	app.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if app.layout.ShowPreview {
		t.Fatal("expected ShowPreview=false at width 100")
	}
	if app.focus != focusTree {
		t.Fatalf("expected focus reset to focusTree when preview hides, got %v", app.focus)
	}
	if strings.Contains(app.statusHints(), "Files/Preview") {
		t.Fatalf("expected statusHints not to show hidden preview focus, got %q", app.statusHints())
	}

	// 'j' should move the tree cursor rather than being swallowed by hidden preview.
	beforeCursor := app.tree.Cursor()
	app.Update(keyRune('j'))
	if app.tree.Cursor() != beforeCursor+1 {
		t.Fatalf("expected tree cursor to advance from %d to %d, got %d", beforeCursor, beforeCursor+1, app.tree.Cursor())
	}
}

func TestApp_Polish_SwitchRepoResetsTabAndIsolatesLocalRepoDir(t *testing.T) {
	eng := &stubLocalEngine{
		overview: sampleRepoOverview(),
		refs:     []string{"main", "v2"},
	}
	app := NewApp(Config{
		BinName:      "seegit",
		InitialURL:   "https://github.com/SeeHy-Labs/seegit",
		InitialRef:   "main",
		LocalRepoDir: "/workspace/seegit",
		Service:      actions.New(eng),
	})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	app.Update(treeLoadedMsg{url: app.currentURL, ref: "main", entries: appSampleEntries()})

	// Enter Tab 2 (Branches) -> inspects local repo once.
	_, cmd2 := app.Update(keyRune('2'))
	execCmd(app, cmd2)
	if eng.inspectCalls != 1 {
		t.Fatalf("expected 1 InspectLocalRepo call, got %d", eng.inspectCalls)
	}

	// Open a different repo from ScreenOpen while on Tab 2.
	app.Update(keyRune('O'))
	typeString(app, "https://github.com/other/repo")
	_, openCmd := app.Update(keySpecial(tea.KeyEnter))
	if app.browseTab != TabFiles {
		t.Fatalf("expected browseTab reset to TabFiles on repo open, got %v", app.browseTab)
	}
	if app.localRepoDir != "" {
		t.Fatalf("expected localRepoDir cleared when opening different repo, got %q", app.localRepoDir)
	}
	execCmd(app, openCmd)
	app.Update(treeLoadedMsg{url: "https://github.com/other/repo", entries: appSampleEntries()})

	// Switch to Tab 2 on the new repo -> must use remote ListRefs, NOT old localRepoDir.
	_, otherTab2Cmd := app.Update(keyRune('2'))
	execCmd(app, otherTab2Cmd)
	if eng.inspectCalls != 1 {
		t.Fatalf("expected InspectLocalRepo not called for other repo, got %d", eng.inspectCalls)
	}
	if eng.listRefsCalled != 1 {
		t.Fatalf("expected ListRefs called for other repo, got %d", eng.listRefsCalled)
	}

	// Switch back to Tab 1 and click initial repo (row 0) in sidebar -> restores initialLocalDir & TabFiles.
	app.Update(keyRune('1'))
	sbX := app.layout.Sidebar.X + 2
	sbY := app.layout.Sidebar.Y + 2
	_, sbCmd := app.Update(tea.MouseClickMsg{X: sbX, Y: sbY, Button: tea.MouseLeft})
	if app.browseTab != TabFiles {
		t.Fatalf("expected TabFiles after sidebar switch, got %v", app.browseTab)
	}
	if app.localRepoDir != "/workspace/seegit" {
		t.Fatalf("expected localRepoDir restored for initial repo, got %q", app.localRepoDir)
	}
	execCmd(app, sbCmd)
}

func TestApp_Polish_StaleAsyncMessagesAndFilterMouseClicks(t *testing.T) {
	app := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "owner/demo",
		InitialRef: "main",
	})
	app.Update(tea.WindowSizeMsg{Width: 140, Height: 30})
	app.Update(treeLoadedMsg{url: "owner/demo", ref: "main", entries: appSampleEntries()})

	// Select first item so Export -> button is enabled.
	app.Update(keySpecial(tea.KeySpace))
	for app.tree.CurrentRow() != nil && app.tree.CurrentRow().Path != "README.md" {
		app.Update(keyRune('j'))
	}
	app.Update(filePeekedMsg{
		url:    "owner/demo",
		ref:    "main",
		path:   "README.md",
		hasKey: true,
		res:    &engine.PeekResult{Path: "README.md", Content: []byte("current readme\n")},
	})

	// Stale filePeekedMsg for another repo/ref or path must not clobber current preview.
	app.Update(filePeekedMsg{
		url:    "owner/other",
		ref:    "main",
		path:   "README.md",
		hasKey: true,
		res:    &engine.PeekResult{Path: "README.md", Content: []byte("stale repo\n")},
	})
	app.Update(filePeekedMsg{
		url:    "owner/demo",
		ref:    "main",
		path:   "go.mod",
		hasKey: true,
		err:    errors.New("stale error"),
	})
	if app.peekErr != nil || app.peekedFile == nil || string(app.peekedFile.Content) != "current readme\n" {
		t.Fatalf("stale filePeekedMsg clobbered preview: peekErr=%v peeked=%+v", app.peekErr, app.peekedFile)
	}

	// Stale treeLoadedMsg while loading a new repo must not stop loadingTree or overwrite entries.
	app.switchRepo("owner/new", "main", "")
	app.Update(treeLoadedMsg{
		url:     "owner/demo",
		ref:     "main",
		hasKey:  true,
		entries: appSampleEntries(),
	})
	if !app.loadingTree || app.currentURL != "owner/new" {
		t.Fatalf("stale treeLoadedMsg clobbered loading state: loading=%v url=%q", app.loadingTree, app.currentURL)
	}
	app.Update(treeLoadedMsg{url: "owner/new", ref: "main", hasKey: true, entries: appSampleEntries()})
	app.Update(keySpecial(tea.KeySpace))

	// Clicking Open or Export while inputFilter is active clears inputMode.
	app.Update(keyRune('/'))
	if app.inputMode != inputFilter {
		t.Fatalf("expected inputFilter, got %v", app.inputMode)
	}
	app.Update(tea.MouseClickMsg{X: app.layout.OpenBtn.X + 1, Y: app.layout.OpenBtn.Y, Button: tea.MouseLeft})
	if app.screen != ScreenOpen || app.inputMode != inputNone {
		t.Fatalf("expected ScreenOpen and inputNone after clicking Open, got screen=%v input=%v", app.screen, app.inputMode)
	}
	app.Update(keySpecial(tea.KeyEsc))

	app.Update(keyRune('/'))
	app.Update(tea.MouseClickMsg{X: app.layout.ActionBtn.X + 1, Y: app.layout.ActionBtn.Y, Button: tea.MouseLeft})
	if app.screen != ScreenReview || app.inputMode != inputNone {
		t.Fatalf("expected ScreenReview and inputNone after clicking Export, got screen=%v input=%v", app.screen, app.inputMode)
	}
}

func TestApp_Polish_ScrollClampOnResizeAndIssuesWheel(t *testing.T) {
	// 1. Preview scroll clamps stale offset before applying delta after terminal grows taller.
	app := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "owner/demo",
		InitialRef: "main",
	})
	app.Update(tea.WindowSizeMsg{Width: 140, Height: 20})
	app.Update(treeLoadedMsg{url: "owner/demo", ref: "main", entries: appSampleEntries()})
	for app.tree.CurrentRow() != nil && app.tree.CurrentRow().Path != "README.md" {
		app.Update(keyRune('j'))
	}
	var content strings.Builder
	for i := 1; i <= 40; i++ {
		content.WriteString("Line of peeked file\n")
	}
	app.Update(filePeekedMsg{
		url:    "owner/demo",
		ref:    "main",
		path:   "README.md",
		hasKey: true,
		res:    &engine.PeekResult{Path: "README.md", Content: []byte(content.String())},
	})
	app.Update(keySpecial(tea.KeyTab))
	app.Update(keyRune('G'))
	shortMax := app.previewMaxScroll()
	if shortMax <= 0 {
		t.Fatalf("expected positive shortMax, got %d", shortMax)
	}

	app.Update(tea.WindowSizeMsg{Width: 140, Height: 30})
	tallMax := app.previewMaxScroll()
	if tallMax >= shortMax {
		t.Fatalf("expected tallMax (%d) < shortMax (%d)", tallMax, shortMax)
	}
	app.Update(keyRune('K'))
	if app.previewScroll != tallMax-1 {
		t.Fatalf("expected previewScroll=%d after K on shrunk maxScroll, got %d", tallMax-1, app.previewScroll)
	}

	// 2. Tab 3 Issues detail wheel scroll vs list cursor wheel scroll + detail clamp on resize.
	var bodyBuilder strings.Builder
	for i := 1; i <= 35; i++ {
		bodyBuilder.WriteString("Issue detail paragraph line.\n\n")
	}
	prov := &stubIssueProvider{
		matchHost: "github.com",
		items: []providers.IssueItem{
			{Number: 1, Title: "First issue", State: "open", Author: "alice", Body: bodyBuilder.String()},
			{Number: 2, Title: "Second issue", State: "open", Author: "bob", Body: "Short"},
		},
	}
	issueApp := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "https://github.com/SeeHy-Labs/seegit",
		InitialRef: "main",
		Providers:  providers.NewRegistry(prov),
	})
	issueApp.Update(tea.WindowSizeMsg{Width: 120, Height: 22})
	issueApp.Update(treeLoadedMsg{url: issueApp.currentURL, ref: "main", entries: appSampleEntries()})
	_, cmd3 := issueApp.Update(keyRune('3'))
	execCmd(issueApp, cmd3)

	listW, _ := issuesPaneWidths(120)
	// Wheel down in detail pane scrolls detail body without moving issueCursor.
	issueApp.Update(tea.MouseWheelMsg{X: listW + 2, Y: 5, Button: tea.MouseWheelDown})
	if issueApp.issueDetailScroll != 1 || issueApp.issueCursor != 0 {
		t.Fatalf("expected detail wheel scroll=1 cursor=0, got scroll=%d cursor=%d", issueApp.issueDetailScroll, issueApp.issueCursor)
	}
	// Wheel down in list pane moves issueCursor.
	issueApp.Update(tea.MouseWheelMsg{X: 4, Y: 5, Button: tea.MouseWheelDown})
	if issueApp.issueCursor != 1 {
		t.Fatalf("expected issueCursor=1 after list wheel down, got %d", issueApp.issueCursor)
	}

	// Scroll issue #1 to bottom, resize taller, and press 'K' -> clamps before -1.
	issueApp.Update(keyRune('k'))
	_, shortIssueMax := issueApp.issueDetailBounds()
	issueApp.issueDetailScroll = shortIssueMax
	issueApp.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	_, tallIssueMax := issueApp.issueDetailBounds()
	if tallIssueMax >= shortIssueMax {
		t.Fatalf("expected tallIssueMax (%d) < shortIssueMax (%d)", tallIssueMax, shortIssueMax)
	}
	issueApp.Update(keyRune('K'))
	if issueApp.issueDetailScroll != tallIssueMax-1 {
		t.Fatalf("expected issueDetailScroll=%d after K on shrunk maxScroll, got %d", tallIssueMax-1, issueApp.issueDetailScroll)
	}
}

func execCmdFollow(app *App, cmd tea.Cmd, maxSteps int) {
	if cmd == nil || maxSteps <= 0 {
		return
	}
	msg := cmd()
	switch m := msg.(type) {
	case nil, spinner.TickMsg, toastClearMsg:
		return
	case tea.BatchMsg:
		for _, sub := range m {
			execCmdFollow(app, sub, maxSteps-1)
		}
	default:
		_, next := app.Update(m)
		execCmdFollow(app, next, maxSteps-1)
	}
}

func makeTestPNGBytes(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: uint8(x * 16), G: uint8(y * 16), B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func TestApp_Wave1_ImagePreviewPeekCapAndHexToggle(t *testing.T) {
	pngBytes := makeTestPNGBytes(16, 16)
	eng := &stubLocalEngine{
		tree: &engine.Tree{
			Entries: []engine.Entry{
				{Path: "README.md", Mode: "100644", Kind: engine.KindFile},
				{Path: "assets/logo.png", Mode: "100644", Kind: engine.KindFile},
			},
		},
		peekResult: &engine.PeekResult{
			Path:     "assets/logo.png",
			Content:  pngBytes,
			IsBinary: true,
		},
		localPeekErr: errors.New("not on disk"),
	}

	app := NewApp(Config{
		BinName:      "seegit",
		InitialURL:   "https://github.com/SeeHy-Labs/seegit",
		InitialRef:   "",
		LocalRepoDir: "/workspace/seegit",
		Service:      actions.New(eng),
	})
	app.Update(tea.WindowSizeMsg{Width: 140, Height: 22})
	app.Update(treeLoadedMsg{url: app.currentURL, ref: "", entries: eng.tree.Entries})

	// Focus README.md and peek -> uses 64 KiB cap; tries PeekLocalFile when ref=="" and falls back to PeekFile on error.
	for i := 0; i < 10 && app.tree.CurrentRow() != nil && app.tree.CurrentRow().Path != "README.md"; i++ {
		app.Update(keyRune('j'))
	}
	if app.tree.CurrentRow() == nil || app.tree.CurrentRow().Path != "README.md" {
		t.Fatal("failed to focus README.md")
	}
	_, mdCmd := app.Update(keyRune('v'))
	execCmd(app, mdCmd)
	if eng.localPeekCalls != 1 || eng.lastLocalPeekMax != defaultPeekMaxBytes {
		t.Fatalf("expected local peek with 64 KiB cap, got calls=%d max=%d", eng.localPeekCalls, eng.lastLocalPeekMax)
	}
	if eng.peekCalls != 1 || eng.lastPeekMaxBytes != defaultPeekMaxBytes {
		t.Fatalf("expected fallback PeekFile with 64 KiB cap, got calls=%d max=%d", eng.peekCalls, eng.lastPeekMaxBytes)
	}

	// Expand assets/ and move to assets/logo.png and peek -> uses engine.DefaultImagePeekMaxBytes (2 MiB).
	for i := 0; i < 10 && app.tree.CurrentRow() != nil && app.tree.CurrentRow().Path != "assets/"; i++ {
		app.Update(keyRune('k'))
	}
	app.Update(keyRune('l'))
	for i := 0; i < 10 && app.tree.CurrentRow() != nil && app.tree.CurrentRow().Path != "assets/logo.png"; i++ {
		app.Update(keyRune('j'))
	}
	if app.tree.CurrentRow() == nil || app.tree.CurrentRow().Path != "assets/logo.png" {
		t.Fatal("failed to focus assets/logo.png")
	}
	eng.localPeekErr = nil
	eng.localPeekResult = &engine.PeekResult{
		Path:     "assets/logo.png",
		Content:  pngBytes,
		IsBinary: true,
	}
	_, imgCmd := app.Update(keyRune('v'))
	execCmd(app, imgCmd)
	if eng.lastLocalPeekMax != engine.DefaultImagePeekMaxBytes {
		t.Fatalf("expected image peek cap %d, got %d", engine.DefaultImagePeekMaxBytes, eng.lastLocalPeekMax)
	}

	imgView := app.View().Content
	if !strings.Contains(imgView, "PNG · 16×16") || !strings.Contains(imgView, "(m: hex)") {
		t.Errorf("expected PNG metadata + (m: hex) hint:\n%s", imgView)
	}

	// Toggle 'm' to hex/meta mode and verify J/K scrolling works on rawMetaLines.
	app.Update(keyRune('m'))
	if !app.previewRawMode {
		t.Fatal("expected previewRawMode=true after 'm' on image")
	}
	hexView := app.View().Content
	if !strings.Contains(hexView, "[hex]") || !strings.Contains(hexView, "Format:") {
		t.Errorf("expected [hex] and Format metadata in raw image view:\n%s", hexView)
	}
	app.Update(keyRune('J'))
	if app.previewScroll != 1 {
		t.Fatalf("expected previewScroll=1 after J in hex view, got %d", app.previewScroll)
	}
	app.Update(keyRune('K'))
	if app.previewScroll != 0 {
		t.Fatalf("expected previewScroll=0 after K in hex view, got %d", app.previewScroll)
	}

	// Toggle 'm' back to image mode -> resets previewRawMode and previewScroll.
	app.Update(keyRune('J'))
	app.Update(keyRune('m'))
	if app.previewRawMode || app.previewScroll != 0 {
		t.Fatalf("expected previewRawMode=false and scroll=0, got raw=%v scroll=%d", app.previewRawMode, app.previewScroll)
	}

	// Truncated oversized image shows 2 MiB preview cap warning.
	app.Update(filePeekedMsg{
		url:    app.currentURL,
		ref:    app.currentRef,
		path:   "assets/logo.png",
		hasKey: true,
		res: &engine.PeekResult{
			Path:      "assets/logo.png",
			Content:   []byte{0x89, 0x50, 0x4e, 0x47},
			IsBinary:  true,
			Truncated: true,
		},
	})
	truncView := app.View().Content
	if !strings.Contains(truncView, "2 MiB preview cap") {
		t.Errorf("expected 2 MiB preview cap warning:\n%s", truncView)
	}
}

func sampleLocalCommitsFixture() ([]engine.CommitSummary, []engine.CommitSummary, map[string]*engine.CommitDetail) {
	sha1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	sha2 := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	sha3 := "cccccccccccccccccccccccccccccccccccccccc"

	branchCommits := []engine.CommitSummary{
		{
			Hash:          sha1,
			ShortHash:     "aaaaaaa",
			AuthorName:    "Alice",
			AuthorEmail:   "alice@example.invalid",
			AuthorDate:    "2026-12-06T12:00:00Z",
			AuthorRel:     "2 hours ago",
			CommitterName: "Alice",
			CommitterRel:  "2 hours ago",
			Subject:       "Add rich preview & commits tab",
			Body:          "# Summary\n\nImplements **Markdown** preview.",
			Refs:          []string{"HEAD -> main"},
			FilesChanged:  2,
			Additions:     45,
			Deletions:     10,
			PushStatus:    engine.PushUnpushed,
			UpstreamRef:   "origin/main",
		},
		{
			Hash:         sha2,
			ShortHash:    "bbbbbbb",
			AuthorName:   "Bob",
			AuthorRel:    "1 day ago",
			Subject:      "Fix scrollbar boundary",
			FilesChanged: 1,
			Additions:    5,
			Deletions:    2,
			PushStatus:   engine.PushSynced,
			UpstreamRef:  "origin/main",
		},
	}

	allCommits := append([]engine.CommitSummary{}, branchCommits...)
	allCommits = append(allCommits, engine.CommitSummary{
		Hash:         sha3,
		ShortHash:    "ccccccc",
		AuthorName:   "Carol",
		AuthorRel:    "3 days ago",
		Subject:      "Experiment on feature branch",
		Refs:         []string{"feat/experimental"},
		FilesChanged: 1,
		Additions:    12,
		Deletions:    0,
		PushStatus:   engine.PushLocalOnly,
	})

	var bodyLines strings.Builder
	bodyLines.WriteString("Detailed commit description.\n\n")
	for i := 1; i <= 35; i++ {
		bodyLines.WriteString("Commit body line ")
		bodyLines.WriteByte(byte('0' + (i / 10)))
		bodyLines.WriteByte(byte('0' + (i % 10)))
		bodyLines.WriteString("\n\n")
	}

	details := map[string]*engine.CommitDetail{
		sha1: {
			Summary: branchCommits[0],
			Trailers: []string{
				"Signed-off-by: Alice <alice@example.invalid>",
			},
			ContainedIn: []string{"main"},
			Files: []engine.CommitFileStat{
				{Path: "internal/tui/app.go", Status: "M", Additions: 30, Deletions: 5},
				{Path: "internal/tui/preview.go", Status: "M", Additions: 15, Deletions: 5},
			},
			Patch:      "diff --git a/internal/tui/app.go b/internal/tui/app.go\n@@ -1,2 +1,3 @@\n+added line\n-removed line\n",
			TotalFiles: 2,
			TotalAdd:   45,
			TotalDel:   10,
		},
		sha2: {
			Summary: commitSummaryWithBody(branchCommits[1], bodyLines.String()),
			Files: []engine.CommitFileStat{
				{Path: "internal/tui/layout.go", Status: "M", Additions: 5, Deletions: 2},
			},
			Patch:      "diff --git a/internal/tui/layout.go b/internal/tui/layout.go\n@@ -10,2 +10,3 @@\n+fix line\n",
			TotalFiles: 1,
			TotalAdd:   5,
			TotalDel:   2,
		},
		sha3: {
			Summary: allCommits[2],
			Files: []engine.CommitFileStat{
				{Path: "exp.txt", Status: "A", Additions: 12, Deletions: 0},
			},
			TotalFiles: 1,
			TotalAdd:   12,
			TotalDel:   0,
		},
	}
	return branchCommits, allCommits, details
}

func commitSummaryWithBody(s engine.CommitSummary, body string) engine.CommitSummary {
	s.Body = body
	return s
}

func TestApp_Wave2A_Tab4CommitsLocalWorkflow(t *testing.T) {
	branchCommits, allCommits, details := sampleLocalCommitsFixture()
	eng := &stubLocalEngine{
		overview: &engine.RepoOverview{
			IsLocal:    true,
			RootPath:   "/workspace/seegit",
			DirtyCount: 2,
		},
		commitsBranch: branchCommits,
		commitsAll:    allCommits,
		commitDetails: details,
	}

	app := NewApp(Config{
		BinName:      "seegit",
		InitialURL:   "https://github.com/SeeHy-Labs/seegit",
		InitialRef:   "main",
		LocalRepoDir: "/workspace/seegit",
		Service:      actions.New(eng),
	})
	app.Update(tea.WindowSizeMsg{Width: 130, Height: 34})
	app.Update(treeLoadedMsg{url: app.currentURL, ref: "main", entries: appSampleEntries()})

	// Switch to Tab 4 ('4') -> loads local commits + hydrates focused commit detail.
	_, cmd4 := app.Update(keyRune('4'))
	if app.browseTab != TabCommits {
		t.Fatalf("browseTab = %v, want TabCommits", app.browseTab)
	}
	execCmdFollow(app, cmd4, 5)
	if eng.listCommitsCalls != 1 {
		t.Fatalf("expected 1 ListLocalCommits call, got %d", eng.listCommitsCalls)
	}
	if len(eng.inspectCommitCalls) != 1 || eng.inspectCommitCalls[0] != branchCommits[0].Hash {
		t.Fatalf("expected InspectLocalCommit for sha1, got %v", eng.inspectCommitCalls)
	}
	v1 := stripControlAndANSI(app.View().Content)
	if !strings.Contains(v1, "4:Commits") || !strings.Contains(v1, "Add rich preview") || !strings.Contains(v1, "M:2") {
		t.Errorf("expected Tab 4 commits list with dirty count M:2:\n%s", v1)
	}
	if !strings.Contains(v1, "Signed-off-by: Alice") || !strings.Contains(v1, "internal/tui/app.go") {
		t.Errorf("expected hydrated commit detail with trailer and changed files:\n%s", v1)
	}

	// Toggle 'd' diff mode -> renders unified patch diff.
	app.Update(keyRune('d'))
	if !app.commitsShowDiff {
		t.Fatal("expected commitsShowDiff=true after 'd'")
	}
	diffView := stripControlAndANSI(app.View().Content)
	if !strings.Contains(diffView, "Commit Inspector [Diff]") || !strings.Contains(diffView, "+added line") {
		t.Errorf("expected diff view with patch lines:\n%s", diffView)
	}
	app.Update(keyRune('d'))

	// Move cursor down ('j') to sha2 (scrollable body) and hydrate via debounce tick.
	_, jCmd := app.Update(keyRune('j'))
	if app.commitsCursor != 1 {
		t.Fatalf("expected commitsCursor=1 after j, got %d", app.commitsCursor)
	}
	execCmdFollow(app, jCmd, 5)
	if app.commitsLocalDetail == nil || app.commitsLocalDetail.Summary.Hash != branchCommits[1].Hash {
		t.Fatalf("expected sha2 hydrated, got %+v", app.commitsLocalDetail)
	}

	// Scroll detail pane with J, K, ctrl+d, ctrl+u.
	app.Update(keyRune('J'))
	if app.commitsDetailScroll != 1 {
		t.Fatalf("expected commitsDetailScroll=1 after J, got %d", app.commitsDetailScroll)
	}
	app.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	if app.commitsDetailScroll <= 1 {
		t.Fatalf("expected commitsDetailScroll > 1 after ctrl+d, got %d", app.commitsDetailScroll)
	}
	app.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	app.Update(keyRune('K'))
	if app.commitsDetailScroll != 0 {
		t.Fatalf("expected commitsDetailScroll back to 0 after ctrl+u + K, got %d", app.commitsDetailScroll)
	}

	// Mouse wheel: detail pane scrolls when X >= listW, list moves when X < listW.
	listW, _ := commitsPaneWidths(130)
	app.Update(tea.MouseWheelMsg{X: listW + 2, Y: 5, Button: tea.MouseWheelDown})
	if app.commitsDetailScroll != 1 || app.commitsCursor != 1 {
		t.Fatalf("expected detail wheel scroll=1 cursor=1, got scroll=%d cursor=%d", app.commitsDetailScroll, app.commitsCursor)
	}
	_, wheelListCmd := app.Update(tea.MouseWheelMsg{X: 4, Y: 5, Button: tea.MouseWheelUp})
	if app.commitsCursor != 0 || app.commitsDetailScroll != 0 {
		t.Fatalf("expected cursor=0 scroll=0 on list wheel up, got cursor=%d scroll=%d", app.commitsCursor, app.commitsDetailScroll)
	}
	// sha1 is already cached -> no debounce cmd returned!
	if wheelListCmd != nil {
		t.Fatalf("expected nil cmd when returning to cached sha1, got %v", wheelListCmd)
	}

	// Toggle 'a' (allBranches=true) -> fetches allCommits and shows [All] pill.
	_, aCmd := app.Update(keyRune('a'))
	if !app.commitsAllBranches {
		t.Fatal("expected commitsAllBranches=true after 'a'")
	}
	execCmdFollow(app, aCmd, 5)
	if len(eng.listCommitsOpts) < 2 || !eng.listCommitsOpts[1].AllBranches {
		t.Fatalf("expected AllBranches=true in ListLocalCommits opts, got %+v", eng.listCommitsOpts)
	}
	allView := stripControlAndANSI(app.View().Content)
	if !strings.Contains(allView, "[All]") || !strings.Contains(allView, "ccccccc") || !strings.Contains(allView, "Experiment on featur") {
		t.Errorf("expected [All] scope and branch-only commit:\n%s", allView)
	}

	// '/' live filter (including digit '4' not switching tab) and PasteMsg.
	app.Update(keyRune('/'))
	if app.inputMode != inputCommitsFilter {
		t.Fatalf("expected inputCommitsFilter, got %v", app.inputMode)
	}
	typeString(app, "carol")
	if app.browseTab != TabCommits {
		t.Fatalf("expected to stay in TabCommits while filtering, got %v", app.browseTab)
	}
	if got := app.filteredCommits(); len(got) != 1 || got[0].Hash != allCommits[2].Hash {
		t.Fatalf("expected 1 commit matching 'carol', got %+v", got)
	}
	app.Update(keySpecial(tea.KeyEsc))
	if app.inputMode != inputNone || app.commitsFilterInput != "" {
		t.Fatalf("expected filter cleared on Esc, got mode=%v q=%q", app.inputMode, app.commitsFilterInput)
	}
	app.Update(keyRune('/'))
	app.Update(tea.PasteMsg{Content: "scrollbar\n"})
	app.Update(keySpecial(tea.KeyEnter))
	if got := app.filteredCommits(); len(got) != 1 || got[0].Hash != branchCommits[1].Hash {
		t.Fatalf("expected sha2 after paste filter, got %+v", got)
	}
	app.Update(keySpecial(tea.KeyEsc)) // clear kept filter

	// 'y' copies full SHA with toast.
	app.Update(keyRune('g'))
	_, yCmd := app.Update(keyRune('y'))
	if yCmd == nil || app.toastMsg != "Copied SHA!" {
		t.Fatalf("expected Copied SHA! toast on 'y', got cmd=%v toast=%q", yCmd, app.toastMsg)
	}

	// Narrow mode (< BreakpointMediumMin): Enter toggles narrowDetailOpen, Esc returns to list.
	app.Update(tea.WindowSizeMsg{Width: 70, Height: 24})
	app.Update(keySpecial(tea.KeyEnter))
	if !app.commitsNarrowDetailOpen || app.browseTab != TabCommits {
		t.Fatalf("expected narrowDetailOpen=true in narrow TabCommits, got open=%v tab=%v", app.commitsNarrowDetailOpen, app.browseTab)
	}
	app.Update(keySpecial(tea.KeyEsc))
	if app.commitsNarrowDetailOpen {
		t.Fatal("expected narrowDetailOpen=false after Esc")
	}

	// Wide mode: 'r' force-refreshes list + focused commit.
	app.Update(tea.WindowSizeMsg{Width: 130, Height: 24})
	callsBeforeR := eng.listCommitsCalls
	inspectsBeforeR := len(eng.inspectCommitCalls)
	_, rCmd := app.Update(keyRune('r'))
	execCmdFollow(app, rCmd, 5)
	if eng.listCommitsCalls != callsBeforeR+1 || len(eng.inspectCommitCalls) != inspectsBeforeR+1 {
		t.Fatalf("expected 'r' to reload list & focused commit, list=%d->%d inspect=%d->%d",
			callsBeforeR, eng.listCommitsCalls, inspectsBeforeR, len(eng.inspectCommitCalls))
	}

	// Wide mode: Enter browses commit SHA in 1:Files.
	_, enterCmd := app.Update(keySpecial(tea.KeyEnter))
	if app.browseTab != TabFiles || app.currentRef != branchCommits[0].Hash {
		t.Fatalf("expected TabFiles at %s, got tab=%v ref=%q", branchCommits[0].Hash, app.browseTab, app.currentRef)
	}
	execCmd(app, enterCmd)

	// Switch back to Tab 4 -> verify cache hit (no extra listCommitsCalls on '4' after ref change? ref changed so new key,
	// let's switch back to "main" and confirm cache hit!).
	execCmd(app, app.switchToRefInFilesTab("main"))
	callsBeforeCached4 := eng.listCommitsCalls
	_, cached4Cmd := app.Update(keyRune('4'))
	execCmdFollow(app, cached4Cmd, 5)
	if eng.listCommitsCalls != callsBeforeCached4 {
		t.Fatalf("expected Tab 4 cache hit for main, got listCommitsCalls %d->%d", callsBeforeCached4, eng.listCommitsCalls)
	}

	// Local-only repo (no currentURL) shows toast on Enter instead of browsing files.
	localOnlyApp := NewApp(Config{
		BinName:      "seegit",
		LocalRepoDir: "/workspace/seegit",
		InitialTab:   TabCommits,
		Service:      actions.New(eng),
	})
	localOnlyApp.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	execCmdFollow(localOnlyApp, localOnlyApp.Init(), 5)
	_, noURLCmd := localOnlyApp.Update(keySpecial(tea.KeyEnter))
	if noURLCmd == nil || localOnlyApp.browseTab != TabCommits || !strings.Contains(localOnlyApp.toastMsg, "No remote URL") {
		t.Fatalf("expected No remote URL toast on Enter, got cmd=%v tab=%v toast=%q", noURLCmd, localOnlyApp.browseTab, localOnlyApp.toastMsg)
	}
}

func TestApp_Wave2A_Tab4CommitsRemoteProviderCIAndDebounce(t *testing.T) {
	sha1 := "1111111111111111111111111111111111111111"
	sha2 := "2222222222222222222222222222222222222222"

	prov := &stubCommitProvider{
		matchHost: "github.com",
		items: []providers.RemoteCommitItem{
			{
				Hash:         sha1,
				ShortHash:    "1111111",
				Subject:      "Release v0.6.0",
				AuthorName:   "Alice",
				AuthorDate:   "2026-12-06T12:00:00Z",
				CommitURL:    "https://github.com/SeeHy-Labs/seegit/commit/" + sha1,
				Additions:    20,
				Deletions:    5,
				FilesChanged: 2,
			},
			{
				Hash:         sha2,
				ShortHash:    "2222222",
				Subject:      "Unsafe URL commit",
				AuthorName:   "Bob",
				AuthorDate:   "2026-12-05T12:00:00Z",
				CommitURL:    "http://github.com/SeeHy-Labs/seegit/commit/" + sha2,
				Additions:    3,
				Deletions:    1,
				FilesChanged: 1,
			},
		},
		extrasBySHA: map[string]*providers.CommitProviderExtras{
			sha1: {
				CommitURL:    "https://github.com/SeeHy-Labs/seegit/commit/" + sha1,
				OverallCheck: providers.CheckSuccess,
				Checks: []providers.CommitCheckRun{
					{Name: "ci/test", Status: "completed", Conclusion: "success", State: providers.CheckSuccess},
				},
				LinkedPRs: []providers.CommitLinkedPR{
					{Number: 77, Title: "Release v0.6.0", State: "merged"},
				},
				Comments: []providers.CommitComment{
					{Author: "reviewer", Body: "Looks **great**!", CreatedAt: "2026-12-06T13:00:00Z"},
				},
			},
			sha2: {
				CommitURL:    "http://github.com/SeeHy-Labs/seegit/commit/" + sha2,
				OverallCheck: providers.CheckFailure,
				Checks: []providers.CommitCheckRun{
					{Name: "ci/lint", Status: "completed", Conclusion: "failure", State: providers.CheckFailure},
				},
			},
		},
	}

	var openedURLs []string
	app := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "https://github.com/SeeHy-Labs/seegit",
		InitialRef: "main",
		Service:    actions.New(&stubLocalEngine{}),
		Providers:  providers.NewRegistry(prov),
		OpenURL: func(u string) error {
			openedURLs = append(openedURLs, u)
			return nil
		},
	})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 26})
	app.Update(treeLoadedMsg{url: app.currentURL, ref: "main", entries: appSampleEntries()})

	// Open Tab 4 -> calls remote ListCommits + immediate GetCommitExtras for sha1.
	_, cmd4 := app.Update(keyRune('4'))
	execCmdFollow(app, cmd4, 5)
	if prov.listCalls != 1 {
		t.Fatalf("expected 1 ListCommits call, got %d", prov.listCalls)
	}
	if len(prov.getExtrasCalls) != 1 || prov.getExtrasCalls[0] != sha1 {
		t.Fatalf("expected GetCommitExtras for sha1, got %v", prov.getExtrasCalls)
	}
	v1 := app.View().Content
	if !strings.Contains(v1, "ci/test") || !strings.Contains(v1, "#77") || !strings.Contains(v1, "✓") {
		t.Errorf("expected hydrated CI check, linked PR #77, and ✓ badge:\n%s", v1)
	}

	// 'o' opens https:// commit URL.
	_, openCmd := app.Update(keyRune('o'))
	execCmd(app, openCmd)
	if len(openedURLs) != 1 || openedURLs[0] != "https://github.com/SeeHy-Labs/seegit/commit/"+sha1 {
		t.Fatalf("openedURLs = %v, want sha1 commit URL", openedURLs)
	}

	// Move cursor to sha2 -> returns debounce tick; stale seq is ignored, valid seq hydrates sha2.
	staleSeq := app.commitsDebounceSeq
	_, debCmd := app.Update(keyRune('j'))
	if debCmd == nil {
		t.Fatal("expected debounce cmd when moving to uncached sha2")
	}
	if len(prov.getExtrasCalls) != 1 {
		t.Fatalf("expected GetCommitExtras not called synchronously before debounce, got %v", prov.getExtrasCalls)
	}
	// Stale seq must be ignored.
	app.Update(commitInspectDebounceMsg{seq: staleSeq, url: app.currentURL, sha: sha2})
	if len(prov.getExtrasCalls) != 1 {
		t.Fatalf("expected stale debounce seq ignored, got %v", prov.getExtrasCalls)
	}
	// Execute actual debounce cmd -> hydrates sha2.
	execCmdFollow(app, debCmd, 5)
	if len(prov.getExtrasCalls) != 2 || prov.getExtrasCalls[1] != sha2 {
		t.Fatalf("expected GetCommitExtras for sha2 after debounce, got %v", prov.getExtrasCalls)
	}
	v2 := app.View().Content
	if !strings.Contains(v2, "ci/lint") || !strings.Contains(v2, "✗") {
		t.Errorf("expected failure CI badge and ci/lint job for sha2:\n%s", v2)
	}

	// 'o' on http:// commit URL rejects invalid scheme.
	app.Update(keyRune('o'))
	if !strings.Contains(app.toastMsg, "Invalid or unsupported URL") || len(openedURLs) != 1 {
		t.Fatalf("expected invalid URL rejection for http:// commit URL, toast=%q opened=%v", app.toastMsg, openedURLs)
	}

	// Enter browses sha2 in 1:Files.
	app.Update(keySpecial(tea.KeyEnter))
	if app.browseTab != TabFiles || app.currentRef != sha2 {
		t.Fatalf("expected TabFiles at %s, got tab=%v ref=%q", sha2, app.browseTab, app.currentRef)
	}

	// Zero overflow across widths and themes/NoColor on TabCommits.
	for _, noColor := range []bool{false, true} {
		for _, dims := range [][2]int{{60, 22}, {100, 24}, {140, 30}} {
			w, h := dims[0], dims[1]
			zApp := NewApp(Config{
				BinName:    "seegit",
				InitialURL: "https://github.com/SeeHy-Labs/seegit",
				InitialRef: "main",
				InitialTab: TabCommits,
				NoColor:    noColor,
				Providers:  providers.NewRegistry(prov),
			})
			zApp.Update(tea.WindowSizeMsg{Width: w, Height: h})
			zApp.Update(treeLoadedMsg{url: zApp.currentURL, ref: "main", entries: appSampleEntries()})
			zApp.Update(commitsLoadedMsg{
				url:           zApp.currentURL,
				ref:           "main",
				hasKey:        true,
				isLocal:       false,
				remoteCommits: prov.items,
			})
			view := zApp.View().Content
			if gotW := lipgloss.Width(view); gotW > w {
				t.Errorf("TabCommits noColor=%v %dx%d: width %d > %d", noColor, w, h, gotW, w)
			}
			if gotH := lipgloss.Height(view); gotH > h {
				t.Errorf("TabCommits noColor=%v %dx%d: height %d > %d", noColor, w, h, gotH, h)
			}
		}
	}

	// Unsupported remote host renders empty/unsupported message cleanly.
	unsupApp := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "https://example.com/org/repo",
		InitialRef: "main",
		Service:    actions.New(&stubLocalEngine{}),
		Providers:  providers.NewRegistry(prov),
	})
	unsupApp.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	unsupApp.Update(treeLoadedMsg{url: unsupApp.currentURL, ref: "main", entries: appSampleEntries()})
	_, uCmd := unsupApp.Update(keyRune('4'))
	execCmdFollow(unsupApp, uCmd, 5)
	if !strings.Contains(unsupApp.View().Content, "GitHub") {
		t.Errorf("expected unsupported remote provider message:\n%s", unsupApp.View().Content)
	}
}

func TestApp_Wave2A_Tab4CommitsRateLimitAndDebounceSpinnerReset(t *testing.T) {
	sha1 := "1111111111111111111111111111111111111111"
	sha2 := "2222222222222222222222222222222222222222"

	prov := &stubCommitProvider{
		matchHost: "github.com",
		items: []providers.RemoteCommitItem{
			{Hash: sha1, ShortHash: "1111111", Subject: "Rate-limited commit", AuthorName: "Alice"},
			{Hash: sha2, ShortHash: "2222222", Subject: "Second commit", AuthorName: "Bob"},
		},
		extrasBySHA: map[string]*providers.CommitProviderExtras{
			sha1: {
				CommitURL:    "https://github.com/SeeHy-Labs/seegit/commit/" + sha1,
				OverallCheck: providers.CheckPending,
				RateLimited:  true,
				Checks: []providers.CommitCheckRun{
					{Name: "ci/partial", Status: "in_progress", State: providers.CheckPending},
				},
			},
			sha2: {
				CommitURL:    "https://github.com/SeeHy-Labs/seegit/commit/" + sha2,
				OverallCheck: providers.CheckSuccess,
			},
		},
		extrasErrBySHA: map[string]error{
			sha1: errors.New("API rate limit exceeded (403)"),
		},
	}

	app := NewApp(Config{
		BinName:    "seegit",
		InitialURL: "https://github.com/SeeHy-Labs/seegit",
		InitialRef: "main",
		Service:    actions.New(&stubLocalEngine{}),
		Providers:  providers.NewRegistry(prov),
	})
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	app.Update(treeLoadedMsg{url: app.currentURL, ref: "main", entries: appSampleEntries()})

	// Open Tab 4 -> receives rate-limited partial extras + non-nil error.
	_, cmd4 := app.Update(keyRune('4'))
	execCmdFollow(app, cmd4, 5)

	if app.commitsExtras == nil || !app.commitsExtras.RateLimited {
		t.Fatalf("expected commitsExtras with RateLimited=true, got %+v", app.commitsExtras)
	}
	if app.commitsExtrasErr == nil {
		t.Fatal("expected commitsExtrasErr preserved")
	}
	v := stripControlAndANSI(app.View().Content)
	if !strings.Contains(v, "[rate-limited]") || !strings.Contains(v, "Rate limited by provider API") || !strings.Contains(v, "ci/partial") {
		t.Errorf("expected [rate-limited] badge, warning, and partial check:\n%s", v)
	}
	// Rate-limited response must not be cached, so 'r' retries GetCommitExtras.
	if _, cached := app.commitsExtrasCache[commitExtrasCacheKey{url: app.currentURL, sha: sha1}]; cached {
		t.Fatal("expected rate-limited extras not cached in commitsExtrasCache")
	}

	// Clear error and verify 'r' succeeds & caches on retry.
	delete(prov.extrasErrBySHA, sha1)
	prov.extrasBySHA[sha1].RateLimited = false
	prov.extrasBySHA[sha1].OverallCheck = providers.CheckSuccess
	_, rCmd := app.Update(keyRune('r'))
	execCmdFollow(app, rCmd, 5)
	if len(prov.getExtrasCalls) != 2 {
		t.Fatalf("expected 2 GetCommitExtras calls after refresh retry, got %d", len(prov.getExtrasCalls))
	}
	if _, cached := app.commitsExtrasCache[commitExtrasCacheKey{url: app.currentURL, sha: sha1}]; !cached {
		t.Fatal("expected successful retry cached in commitsExtrasCache")
	}

	// Move cursor to sha2 (sets commitsExtrasLoading=true while debouncing), then switch to Tab 1 before debounce fires.
	app.Update(keyRune('j'))
	seq := app.commitsDebounceSeq
	if !app.commitsExtrasLoading {
		t.Fatal("expected commitsExtrasLoading=true while debounce pending")
	}
	app.Update(keyRune('1'))
	app.Update(commitInspectDebounceMsg{seq: seq, url: app.currentURL, sha: sha2})
	if app.commitsExtrasLoading || app.commitsDetailLoading {
		t.Fatalf("expected loading flags cleared when stale debounce fires off-tab, got detail=%v extras=%v",
			app.commitsDetailLoading, app.commitsExtrasLoading)
	}
	if _, tickCmd := app.Update(spinner.TickMsg{}); tickCmd != nil {
		t.Fatal("expected spinner.TickMsg to stop once debounce cleared loading flags")
	}
}
