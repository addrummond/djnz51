package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/addrummond/djnz51/internal/cpp"
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/target"
	"github.com/bmatcuk/doublestar/v4"
	"github.com/pelletier/go-toml/v2"
)

const configName = "djnz51.toml"

var configNames = []string{".djnz51.local.toml", ".git/djnz51.toml", configName, ".djnz51.toml"}

func isConfigPath(path string) bool {
	return slices.Contains(configNames, filepath.Base(path))
}

// Linked worktrees and submodules store a gitdir pointer in .git.
func (files *fileSet) gitConfig(dir string) string {
	git := filepath.Join(dir, ".git")
	if marker := files.lookup(git); marker.err == nil {
		path, ok := strings.CutPrefix(marker.text, "gitdir: ")
		path = strings.TrimRight(path, "\r\n")
		if !ok || path == "" || strings.ContainsAny(path, "\r\n\x00") {
			return ""
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		git = path
	}
	return filepath.Join(git, configName)
}

func (files *fileSet) projectConfig(dir string) (string, fileContent) {
	for _, name := range configNames {
		path := filepath.Join(dir, name)
		if name == ".git/djnz51.toml" {
			path = files.gitConfig(dir)
			if path == "" {
				continue
			}
		}
		if raw := files.lookup(path); !errors.Is(raw.err, fs.ErrNotExist) {
			return path, raw
		}
	}
	return "", fileContent{err: fs.ErrNotExist}
}

type config struct {
	Target      string   `toml:"target"`
	Sources     []string `toml:"sources"`
	SourceGlobs []string `toml:"source_globs"`
	Includes    []string `toml:"includes"`
	Defines     []string `toml:"defines"`
	Threads     int      `toml:"max-threads"`
	Recursion   int      `toml:"recursion-stack"`
	Stdout      string   `toml:"stdout"`
}
type project struct {
	config
	root, raw string
	profile   target.Profile
	model     ir.MemoryModel
}

func loadConfig(root, raw string, loose bool) (*project, error) {
	p := &project{root: root, raw: raw}
	if loose {
		p.Target = "efm8bb3"
	} else {
		if err := toml.NewDecoder(strings.NewReader(raw)).DisallowUnknownFields().Decode(&p.config); err != nil {
			return nil, err
		}
	}
	dev, err := target.Parse(p.Target)
	if err != nil {
		return nil, err
	}
	p.profile = dev
	if p.Threads != 0 && (p.Threads < 2 || p.Threads > 16) {
		return nil, errors.New("max-threads must be 0 or 2..16")
	}
	if p.Recursion < 0 || p.Recursion > dev.AllocatableXDATA() {
		return nil, fmt.Errorf("recursion-stack outside XDATA capacity 0..%d", dev.AllocatableXDATA())
	}
	switch p.Stdout {
	case "":
	case "c2d":
		if !dev.EFM8SB1() {
			return nil, errors.New("stdout=c2d requires EFM8SB1")
		}
	case "semihosting":
		if !dev.CIP51() {
			return nil, errors.New("semihosting requires an EFM8 target")
		}
	default:
		return nil, fmt.Errorf("unknown stdout provider %q", p.Stdout)
	}
	for _, paths := range [][]string{p.Sources, p.Includes} {
		for i, path := range paths {
			if path == "" || strings.IndexByte(path, 0) >= 0 {
				return nil, fmt.Errorf("invalid path %q", path)
			}
			if !filepath.IsAbs(path) {
				path = filepath.Join(root, path)
			}
			paths[i] = filepath.Clean(path)
		}
	}
	// planProjects keeps the first occurrence of each source, so explicit
	// files take priority over globs when choosing a header's caller.
	for _, pattern := range p.SourceGlobs {
		glob := strings.TrimPrefix(pattern, "./")
		if !fs.ValidPath(glob) || strings.ContainsAny(glob, "\x00\\") || filepath.VolumeName(glob) != "" {
			return nil, fmt.Errorf("source_globs: expected a project-relative pattern, got %q", pattern)
		}
		matches, err := doublestar.Glob(os.DirFS(root), glob, doublestar.WithFilesOnly(),
			doublestar.WithNoFollow(), doublestar.WithFailOnIOErrors())
		if err != nil {
			return nil, fmt.Errorf("source_globs: %q: %w", pattern, err)
		}
		slices.Sort(matches)
		for _, match := range matches {
			if strings.EqualFold(filepath.Ext(match), ".c") {
				p.Sources = append(p.Sources, filepath.Join(root, match))
			}
		}
	}
	for _, def := range p.Defines {
		if _, _, err := cpp.ParseDefine(def); err != nil {
			return nil, fmt.Errorf("defines: %w", err)
		}
	}
	p.Defines = cpp.Predefines(dev.Defines(), p.Defines, cpp.SourceOptions{Threads: p.Threads, C2D: p.Stdout == "c2d", Semihosting: p.Stdout == "semihosting"})
	p.model = ir.MemoryModel{Threads: p.Threads, RecursionStack: p.Recursion, FarPointers: dev.FarPointers(), XDATABytes: dev.AllocatableXDATA()}
	return p, nil
}

func configIssues(text string, err error) []diagnostic {
	var decode *toml.DecodeError
	var unknown *toml.StrictMissingError
	var result []diagnostic
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	add := func(at *toml.DecodeError, message string) {
		d := diagnostic{Severity: 1, Source: "djnz51", Message: message}
		if at != nil {
			n, col := at.Position()
			if n > 0 && n <= len(lines) {
				d.Range = span{bytePosition(lines, n, col), bytePosition(lines, n, len(lines[n-1])+1)}
			}
		}
		result = append(result, d)
	}
	switch {
	case errors.As(err, &unknown):
		for i := range unknown.Errors {
			at := &unknown.Errors[i]
			add(at, fmt.Sprintf("unknown project option %q", strings.Join(at.Key(), ".")))
		}
	case errors.As(err, &decode):
		add(decode, err.Error())
	default:
		add(nil, err.Error())
	}
	return result
}

type plan struct {
	projects map[string]*project
	owners   map[string]string // configured root of each open document
	keys     []unitKey
	headers  []unitKey
	issues   reports
}

func planProjects(roots []string, docs snapshot) plan {
	out := plan{projects: map[string]*project{}, owners: map[string]string{}, issues: reports{}}
	seen := map[unitKey]bool{}
	add := func(p *project, path string, header bool) {
		k := unitKey{p.root, path, p.raw}
		if seen[k] {
			return
		}
		seen[k] = true
		if header {
			out.headers = append(out.headers, k)
		} else {
			out.keys = append(out.keys, k)
		}
	}
	paths := make([]string, 0, len(docs))
	for path := range docs {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	files := fileSet{open: docs, disk: map[string]fileContent{}}
	for _, path := range paths {
		isConfig := isConfigPath(path)
		ext := strings.ToLower(filepath.Ext(path))
		if !isConfig && ext != ".c" && ext != ".h" {
			continue
		}
		root := workspaceRoot(roots, path)
		dir := filepath.Dir(path)
		if isConfig && filepath.Base(path) == configName {
			if filepath.Base(dir) == ".git" {
				dir = filepath.Dir(dir)
			} else if root == "" {
				for _, candidate := range roots {
					if files.gitConfig(candidate) == path {
						root, dir = candidate, candidate
						break
					}
				}
			}
		}
		// Cache directories have no build configuration of their own.
		if cachedHeader(path) != "" && len(roots) > 0 {
			root, dir = roots[0], roots[0]
		}
		var configPath string
		var raw fileContent
		for {
			configPath, raw = files.projectConfig(dir)
			if !errors.Is(raw.err, fs.ErrNotExist) {
				break
			}
			if dir == root || dir == filepath.Dir(dir) {
				if root == "" {
					dir = filepath.Dir(path)
				}
				break
			}
			dir = filepath.Dir(dir)
		}
		p, ok := out.projects[dir]
		if !ok {
			loose := errors.Is(raw.err, fs.ErrNotExist)
			var err error
			if raw.err != nil && !loose {
				err = raw.err
			} else {
				p, err = loadConfig(dir, raw.text, loose)
			}
			out.projects[dir] = p
			if err != nil {
				uri := fileURI(configPath)
				out.issues[uri] = configIssues(raw.text, err)
				continue
			}
			for _, src := range p.Sources {
				add(p, src, false)
			}
		}
		if p != nil && !isConfig {
			out.owners[path] = p.root
			add(p, path, ext == ".h")
		}
	}
	return out
}
