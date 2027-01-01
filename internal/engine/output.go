package engine

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/SeeHy-Labs/seegit/internal/security"
)

// exportItem is one file or symlink to write below the output directory. Paths
// are slash-separated and relative to the checkout and the output directory.
type exportItem struct {
	srcRel string
	dstRel string
	mode   fs.FileMode
	isLink bool
	target string
}

// exportSelected copies the selected entries from the checkout at tmpDir into
// outDir. Everything below outDir is accessed through an os.Root, so a link
// inside it can never redirect a write, removal or chmod to another place.
//
// All links are checked before anything is written, and again once they exist,
// because only the filesystem knows which names it treats as equal.
func exportSelected(tmpDir, outDir string, selected []Entry, stripPrefix string) (int, []string, error) {
	if fi, err := os.Stat(outDir); err == nil && !fi.IsDir() {
		if err := os.Remove(outDir); err != nil {
			return 0, nil, fmt.Errorf("removing conflicting output file: %w", err)
		}
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return 0, nil, fmt.Errorf("creating output directory: %w", err)
	}

	src, err := os.OpenRoot(tmpDir)
	if err != nil {
		return 0, nil, fmt.Errorf("opening checkout: %w", err)
	}
	defer src.Close()
	out, err := os.OpenRoot(outDir)
	if err != nil {
		return 0, nil, fmt.Errorf("opening output directory: %w", err)
	}
	defer out.Close()

	files, links, warnings, err := planExport(src, selected, stripPrefix)
	if err != nil {
		return 0, warnings, err
	}

	planned := plannedLookup(out, files, links)
	for _, link := range links {
		if _, err := security.ResolveLink(outDir, link.dstRel, link.target, planned); err != nil {
			return 0, warnings, linkError(link, err)
		}
		fi, err := out.Lstat(filepath.FromSlash(link.dstRel))
		if err == nil && fi.IsDir() {
			return 0, warnings, fmt.Errorf("%w: a directory exists where symlink %q would be created", ErrOutputConflict, link.dstRel)
		}
	}

	copied := 0
	for _, file := range files {
		if err := writeFile(src, out, file); err != nil {
			return copied, warnings, outputError(out, file.dstRel, err)
		}
		copied++
	}
	for i, link := range links {
		if err := writeLink(out, link); err != nil {
			// Links written so far have not had their second check yet.
			removeLinks(out, links[:i])
			return copied, warnings, outputError(out, link.dstRel, err)
		}
	}

	existing := rootLookup(out)
	for _, link := range links {
		resolved, err := security.ResolveLink(outDir, link.dstRel, link.target, existing)
		if err != nil {
			removeLinks(out, links)
			return copied, warnings, linkError(link, err)
		}
		if _, err := out.Lstat(filepath.FromSlash(resolved)); errors.Is(err, fs.ErrNotExist) {
			warnings = append(warnings, fmt.Sprintf("dangling symlink %q -> %q (target not in selection)", link.srcRel, link.target))
		}
	}
	return copied + len(links), warnings, nil
}

// planExport validates the selected paths and reads their type from the
// checkout without touching the output directory.
func planExport(src *os.Root, selected []Entry, stripPrefix string) (files, links []exportItem, warnings []string, err error) {
	for _, entry := range selected {
		if entry.Kind == KindDir || entry.Kind == KindSubmodule {
			continue
		}

		srcRel, err := security.ValidateRepoPath(entry.Path)
		if err != nil {
			return nil, nil, warnings, err
		}
		item := exportItem{srcRel: srcRel, dstRel: srcRel}
		if stripped, ok := strings.CutPrefix(srcRel, stripPrefix); ok && stripped != "" {
			item.dstRel = stripped
		}

		fi, err := src.Lstat(filepath.FromSlash(srcRel))
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				warnings = append(warnings, fmt.Sprintf("selected path %q was not present in checkout", srcRel))
				continue
			}
			return nil, nil, warnings, err
		}

		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			item.isLink = true
			if item.target, err = src.Readlink(filepath.FromSlash(srcRel)); err != nil {
				return nil, nil, warnings, fmt.Errorf("reading symlink %q: %w", srcRel, err)
			}
			links = append(links, item)
		case fi.Mode().IsRegular():
			item.mode = 0o644
			if entry.Executable || fi.Mode()&0o111 != 0 {
				item.mode = 0o755
			}
			files = append(files, item)
		}
	}
	return files, links, warnings, nil
}

// rootLookup reports what currently exists below root.
func rootLookup(root *os.Root) security.LinkLookup {
	return func(rel string) (security.PathKind, string, error) {
		name := filepath.FromSlash(rel)
		fi, err := root.Lstat(name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return security.PathMissing, "", nil
		case err != nil:
			// A parent that is a file also means there is nothing here.
			if parent := path.Dir(rel); parent != "." {
				if pfi, perr := root.Lstat(filepath.FromSlash(parent)); perr == nil && pfi.Mode().IsRegular() {
					return security.PathMissing, "", nil
				}
			}
			return security.PathMissing, "", err
		case fi.IsDir():
			return security.PathDir, "", nil
		case fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0:
			// Windows junctions are reported as irregular files.
			target, err := root.Readlink(name)
			return security.PathLink, target, err
		default:
			return security.PathOther, "", nil
		}
	}
}

// plannedLookup reports what will exist below root once files and links have
// been written.
func plannedLookup(root *os.Root, files, links []exportItem) security.LinkLookup {
	items := make(map[string]exportItem, len(files)+len(links))
	dirs := make(map[string]bool)
	for _, group := range [][]exportItem{files, links} {
		for _, item := range group {
			items[item.dstRel] = item
			for dir := path.Dir(item.dstRel); dir != "." && !dirs[dir]; dir = path.Dir(dir) {
				dirs[dir] = true
			}
		}
	}
	existing := rootLookup(root)
	return func(rel string) (security.PathKind, string, error) {
		if item, ok := items[rel]; ok {
			if item.isLink {
				return security.PathLink, item.target, nil
			}
			return security.PathOther, "", nil
		}
		kind, target, err := existing(rel)
		if err == nil && kind == security.PathMissing && dirs[rel] {
			kind = security.PathDir
		}
		return kind, target, err
	}
}

func writeFile(src, out *os.Root, item exportItem) error {
	in, err := src.Open(filepath.FromSlash(item.srcRel))
	if err != nil {
		return err
	}
	defer in.Close()

	name, err := prepareOutputPath(out, item.dstRel)
	if err != nil {
		return err
	}
	f, err := out.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, item.mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, in); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(item.mode); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func writeLink(out *os.Root, item exportItem) error {
	name, err := prepareOutputPath(out, item.dstRel)
	if err != nil {
		return err
	}
	return out.Symlink(item.target, name)
}

// prepareOutputPath creates the parent directories of rel and removes whatever
// file or link is at rel, without following it.
func prepareOutputPath(out *os.Root, rel string) (string, error) {
	name := filepath.FromSlash(rel)
	if dir := filepath.Dir(name); dir != "." {
		if err := out.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
	}
	if err := out.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return name, nil
}

func removeLinks(out *os.Root, links []exportItem) {
	for _, link := range links {
		name := filepath.FromSlash(link.dstRel)
		if fi, err := out.Lstat(name); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
			_ = out.Remove(name)
		}
	}
}

func linkError(link exportItem, err error) error {
	if errors.Is(err, security.ErrLinkEscape) {
		return fmt.Errorf("%w: %s -> %s: %w", ErrSymlinkEscape, link.srcRel, link.target, err)
	}
	return fmt.Errorf("validating symlink %q: %w", link.srcRel, err)
}

// outputError explains a failed write below a link that already existed in the
// output directory; os.Root refuses those that lead out of it.
func outputError(out *os.Root, rel string, err error) error {
	lookup := rootLookup(out)
	for i, r := range rel {
		if r != '/' {
			continue
		}
		if kind, target, lookupErr := lookup(rel[:i]); lookupErr == nil && kind == security.PathLink {
			return fmt.Errorf("%w: cannot write %q below existing link %q -> %q: %w", ErrSymlinkEscape, rel, rel[:i], target, err)
		}
	}
	return fmt.Errorf("writing %q: %w", rel, err)
}
