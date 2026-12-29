package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/build"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var listPackageTimeout = 300 * time.Second

const listPackageWaitDelay = 2 * time.Second

type finding struct {
	path    string
	line    int
	rule    string
	message string
}

var nolintPattern = regexp.MustCompile(`^[a-z0-9_-]+(?:,[a-z0-9_-]+)*$`)

func main() {
	audit := flag.Bool("audit", false, "report findings without failing")
	baselinePath := flag.String("baseline", defaultBaseline, "path of the EXTERNAL comment caps")
	flag.Parse()
	files, err := sourceFiles(flag.Args())
	if err != nil {
		fmt.Fprintln(os.Stderr, "commentcheck:", err)
		os.Exit(2)
	}
	limits, err := loadBaseline(*baselinePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "commentcheck:", err)
		os.Exit(2)
	}
	findings, err := checkSources(files, limits, flag.NArg() == 0)
	if err != nil {
		fmt.Fprintln(os.Stderr, "commentcheck:", err)
		os.Exit(2)
	}
	for _, item := range findings {
		if _, err := fmt.Fprintf(os.Stdout, "%s:%d: %s: %s\n", item.path, item.line, item.rule, item.message); err != nil {
			fmt.Fprintln(os.Stderr, "commentcheck:", err)
			os.Exit(2)
		}
	}
	if len(findings) > 0 && !*audit {
		if _, err := fmt.Fprintf(os.Stdout, "commentcheck: %d finding(s)\n", len(findings)); err != nil {
			fmt.Fprintln(os.Stderr, "commentcheck:", err)
			os.Exit(2)
		}
		os.Exit(1)
	}
}

func sourceFiles(args []string) ([]string, error) {
	if err := requireRepositoryRoot(); err != nil {
		return nil, err
	}
	if len(args) == 0 {
		paths, err := listFiles("")
		if err != nil {
			return nil, err
		}
		return cleanPaths(paths)
	}
	var paths []string
	for _, argument := range args {
		if skippedPath(filepath.ToSlash(filepath.Clean(argument))) {
			return nil, fmt.Errorf("%s is inside %s/, which is never checked", argument, skippedDirectory)
		}
		info, err := os.Stat(argument)
		if err != nil {
			return nil, fmt.Errorf("stat source %s: %w", argument, err)
		}
		if !info.IsDir() {
			paths = append(paths, argument)
			continue
		}
		listed, err := listFiles(argument)
		if err != nil {
			return nil, err
		}
		if len(listed) == 0 {
			return nil, fmt.Errorf("%s contains no files known to git", argument)
		}
		paths = append(paths, listed...)
	}
	return cleanPaths(paths)
}

func listFiles(directory string) ([]string, error) {
	args := []string{"ls-files", "-co", "--exclude-standard", "--deduplicate", "-z"}
	if directory != "" {
		args = append(args, "--", ":(literal)"+filepath.ToSlash(directory))
	}
	cmd := exec.CommandContext(context.Background(), "git", args...)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("list sources: %w", err)
	}
	paths := nullPaths(out)
	existing := paths[:0]
	for _, path := range paths {
		if _, err := os.Lstat(path); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("stat source %s: %w", path, err)
		}
		existing = append(existing, path)
	}
	return existing, nil
}

func requireRepositoryRoot() error {
	working, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("locate working directory: %w", err)
	}
	cmd := exec.CommandContext(context.Background(), "git", "rev-parse", "--show-toplevel")
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("locate repository root: %w", err)
	}
	root := strings.TrimSpace(string(out))
	if root == "" || filepath.Clean(working) != filepath.Clean(root) {
		return fmt.Errorf("run commentcheck from the repository root")
	}
	return nil
}

func nullPaths(out []byte) []string {
	raw := strings.Split(string(out), "\x00")
	paths := raw[:0]
	for _, path := range raw {
		if path != "" {
			paths = append(paths, path)
		}
	}
	return paths
}

func cleanPaths(paths []string) ([]string, error) {
	seen := map[string]bool{}
	var result []string
	for _, path := range paths {
		path = filepath.ToSlash(filepath.Clean(path))
		if seen[path] || skippedPath(path) {
			continue
		}
		if _, err := os.Lstat(path); err != nil {
			return nil, fmt.Errorf("stat source %s: %w", path, err)
		}
		seen[path] = true
		result = append(result, path)
	}
	sort.Strings(result)
	return result, nil
}

func sortFindings(findings []finding) {
	sort.SliceStable(findings, func(i, j int) bool {
		if findings[i].path != findings[j].path {
			return findings[i].path < findings[j].path
		}
		return findings[i].line < findings[j].line
	})
}

type listedPackage struct {
	GoFiles           []string
	CgoFiles          []string
	IgnoredGoFiles    []string
	IgnoredOtherFiles []string
	CFiles            []string
	CXXFiles          []string
	MFiles            []string
	HFiles            []string
	FFiles            []string
	SFiles            []string
	SwigFiles         []string
	SwigCXXFiles      []string
	SysoFiles         []string
	TestGoFiles       []string
	XTestGoFiles      []string
	EmbedFiles        []string
}

func (p listedPackage) allFiles() []string {
	var files []string
	for _, group := range [][]string{
		p.GoFiles, p.CgoFiles, p.IgnoredGoFiles, p.IgnoredOtherFiles,
		p.CFiles, p.CXXFiles, p.MFiles, p.HFiles, p.FFiles, p.SFiles,
		p.SwigFiles, p.SwigCXXFiles, p.SysoFiles, p.TestGoFiles, p.XTestGoFiles,
	} {
		files = append(files, group...)
	}
	var have map[string]bool
	for _, file := range p.EmbedFiles {
		if !strings.Contains(file, "/") {
			if have == nil {
				have = make(map[string]bool, len(files))
				for _, existing := range files {
					have[existing] = true
				}
			}
			if have[file] {
				continue
			}
		}
		files = append(files, file)
	}
	return files
}

func packageEmbedFindings(paths []string, embedDirectories map[string]bool) ([]finding, error) {
	byDirectory := map[string][]string{}
	for _, path := range paths {
		directory := filepath.Dir(path)
		byDirectory[directory] = append(byDirectory[directory], path)
	}
	var findings []finding
	for directory, files := range byDirectory {
		if !embedDirectories[directory] {
			continue
		}
		for _, tags := range [][]string{nil, {"console"}} {
			listed, err := listPackage(directory, tags)
			if err != nil {
				return nil, err
			}
			if !validEmbedFileSet(listed.allFiles()) {
				findings = append(findings, finding{files[0], 1, ruleProhibited, "package file set collides case-insensitively or names an unsafe or reserved argument"})
				break
			}
		}
	}
	return findings, nil
}

func listPackage(directory string, tags []string) (listedPackage, error) {
	args := []string{"list", "-e", "-json"}
	if len(tags) > 0 {
		args = append(args, "-tags", strings.Join(tags, ","))
	}
	args = append(args, ".")
	ctx, cancel := context.WithTimeout(context.Background(), listPackageTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, "go", args...)
	command.Dir = directory
	command.WaitDelay = listPackageWaitDelay
	out, err := command.Output()
	if err != nil {
		var exitErr *exec.ExitError
		stderr := ""
		if errors.As(err, &exitErr) {
			stderr = strings.TrimSpace(string(exitErr.Stderr))
		}
		if ctx.Err() != nil {
			if stderr != "" {
				return listedPackage{}, fmt.Errorf("go list %s: %w after %s: %s", directory, ctx.Err(), listPackageTimeout, stderr)
			}
			return listedPackage{}, fmt.Errorf("go list %s: %w after %s", directory, ctx.Err(), listPackageTimeout)
		}
		if stderr != "" {
			return listedPackage{}, fmt.Errorf("go list %s: %w: %s", directory, err, stderr)
		}
		return listedPackage{}, fmt.Errorf("go list %s: %w", directory, err)
	}
	var listed listedPackage
	if err := json.Unmarshal(out, &listed); err != nil {
		return listedPackage{}, fmt.Errorf("decode go list %s: %w", directory, err)
	}
	return listed, nil
}

func scanGo(s *scan, source []byte) (bool, error) {
	path := s.path
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, source, parser.ParseComments)
	if err != nil {
		return false, fmt.Errorf("parse Go source: %w", err)
	}
	buildSeen := false
	embeds := false
	docs := newSDKDocs(path, file)
	for _, group := range file.Comments {
		for _, comment := range group.List {
			start := fset.PositionFor(comment.Pos(), false).Offset
			if start < 0 || start >= len(source) {
				return false, fmt.Errorf("locate original Go comment")
			}
			line := fset.PositionFor(comment.Pos(), false).Line
			if source[start] == '/' && start+1 < len(source) && source[start+1] == '*' {
				s.prohibit(line, comment.Text)
				continue
			}
			end := start
			for end < len(source) && source[end] != '\n' {
				end++
			}
			raw := string(source[start:end])
			if s.external(line, raw, "//", "") {
				continue
			}
			if end < len(source) && strings.HasSuffix(raw, "\r") {
				raw = strings.TrimSuffix(raw, "\r")
			}
			atLineStart := start == 0 || source[start-1] == '\n'
			allowed := functionalDirectiveAt(comment.Pos(), raw)
			directive, _ := ast.ParseDirective(comment.Pos(), raw)
			if directive.Tool == "go" {
				switch directive.Name {
				case "build":
					allowed = allowed && comment.Pos() < file.Package && !buildSeen
					buildSeen = true
				case "generate":
					allowed = allowed && atLineStart
				case "embed":
					embeds = true
					allowed = allowed && validEmbedPosition(path, file, fset, source, start, end)
				}
			}
			if allowed || docs.allows(group, comment.Pos(), raw) {
				continue
			}
			s.prohibit(line, raw)
		}
	}
	return embeds, nil
}

func validEmbedPosition(filename string, file *ast.File, fset *token.FileSet, source []byte, start, end int) bool {
	lineStart := strings.LastIndexByte(string(source[:start]), '\n') + 1
	if strings.TrimSpace(string(source[lineStart:start])) != "" {
		return false
	}
	importsEmbed := false
	for _, item := range file.Imports {
		name, err := strconv.Unquote(item.Path.Value)
		if err == nil && name == "embed" {
			importsEmbed = true
		}
	}
	if !importsEmbed {
		return false
	}
	attached := false
	for _, declaration := range file.Decls {
		group, ok := declaration.(*ast.GenDecl)
		if !ok || group.Tok != token.VAR {
			continue
		}
		for _, item := range group.Specs {
			variable, ok := item.(*ast.ValueSpec)
			if !ok || len(variable.Names) != 1 || variable.Type == nil || len(variable.Values) != 0 {
				continue
			}
			position := group.Pos()
			if group.Lparen.IsValid() {
				if start <= fset.PositionFor(group.Lparen, false).Offset {
					continue
				}
				position = variable.Pos()
			}
			offset := fset.PositionFor(position, false).Offset
			if offset < end {
				continue
			}
			gapValid := true
			for _, line := range strings.Split(string(source[end:offset]), "\n") {
				line = strings.TrimSpace(line)
				if line != "" && !strings.HasPrefix(line, "//") {
					gapValid = false
					break
				}
			}
			attached = attached || gapValid
		}
	}
	if !attached {
		return false
	}
	directive, _ := ast.ParseDirective(token.Pos(1), string(source[start:end]))
	arguments, err := directive.ParseArgs()
	if err != nil {
		return false
	}
	strict := inDefaultBuild(filename)
	for _, argument := range arguments {
		if strict {
			if !validEmbedTargets(filepath.Dir(filename), argument.Arg) {
				return false
			}
			continue
		}
		if !validEmbedLooseTargets(filepath.Dir(filename), argument.Arg) {
			return false
		}
	}
	return true
}

func validEmbedFileSet(files []string) bool {
	folded := map[string]string{}
	for _, file := range files {
		if !embedSafeArg(file) || strings.HasPrefix(file, "_cgo_") {
			return false
		}
		fold := embedToFold(file)
		if folded[fold] != "" {
			return false
		}
		folded[fold] = file
	}
	return true
}

func embedSafeArg(name string) bool {
	if name == "" {
		return false
	}
	first := name[0]
	return '0' <= first && first <= '9' || 'A' <= first && first <= 'Z' || 'a' <= first && first <= 'z' || first == '.' || first == '_' || first == '/' || first >= utf8.RuneSelf
}

func embedToFold(s string) string {
	var builder strings.Builder
	for _, r := range s {
		for {
			previous := r
			r = unicode.SimpleFold(previous)
			if r <= previous {
				break
			}
		}
		if 'A' <= r && r <= 'Z' {
			r += 'a' - 'A'
		}
		builder.WriteRune(r)
	}
	return builder.String()
}

func inDefaultBuild(filename string) bool {
	match, err := build.Default.MatchFile(filepath.Dir(filename), filepath.Base(filename))
	return err == nil && match
}

func validEmbedPatternNames(pattern string) bool {
	trimmed := strings.TrimPrefix(pattern, "all:")
	if trimmed == "" || strings.HasPrefix(trimmed, "/") {
		return false
	}
	for _, name := range strings.Split(trimmed, "/") {
		if name == "" || name == "." || name == ".." {
			return false
		}
		if !validEmbedPatternName(name) {
			return false
		}
	}
	return true
}

func validEmbedLooseTargets(directory, pattern string) bool {
	if !validEmbedPatternNames(pattern) {
		return false
	}
	matches, err := fs.Glob(os.DirFS(directory), strings.TrimPrefix(pattern, "all:"))
	if err != nil || len(matches) == 0 {
		return true
	}
	return validEmbedTargets(directory, pattern)
}

type embedGlobElement struct {
	chars []rune
	any   bool
}

func validEmbedPatternName(name string) bool {
	elements, ok := parseEmbedGlobSegment(name)
	if !ok || len(elements) == 0 {
		return false
	}
	exact := make([]rune, 0, len(elements))
	fixed := true
	for _, element := range elements {
		if element.any {
			fixed = false
			continue
		}
		safe := false
		for _, candidate := range element.chars {
			if embedFileNameOK(candidate) {
				safe = true
			}
		}
		if !safe {
			return false
		}
		if len(element.chars) != 1 {
			fixed = false
			continue
		}
		exact = append(exact, element.chars[0])
	}
	if fixed {
		return validEmbedName(string(exact))
	}
	last := elements[len(elements)-1]
	if !last.any && len(last.chars) == 1 && last.chars[0] == '.' {
		return false
	}
	return true
}

func parseEmbedGlobSegment(name string) ([]embedGlobElement, bool) {
	runes := []rune(name)
	elements := make([]embedGlobElement, 0, len(runes))
	for index := 0; index < len(runes); index++ {
		switch runes[index] {
		case '\\':
			if index+1 >= len(runes) {
				return nil, false
			}
			index++
			elements = append(elements, embedGlobElement{chars: []rune{runes[index]}})
		case '*', '?':
			elements = append(elements, embedGlobElement{any: true})
		case '[':
			element, next, ok := parseEmbedGlobClass(runes, index)
			if !ok {
				return nil, false
			}
			elements = append(elements, element)
			index = next
		default:
			elements = append(elements, embedGlobElement{chars: []rune{runes[index]}})
		}
	}
	return elements, true
}

func parseEmbedGlobClass(runes []rune, start int) (embedGlobElement, int, bool) {
	index := start + 1
	wide := false
	if index < len(runes) && runes[index] == '^' {
		wide = true
		index++
	}
	chars := make([]rune, 0, 8)
	nrange := 0
	for {
		if index < len(runes) && runes[index] == ']' && nrange > 0 {
			index++
			break
		}
		low, next, ok := embedGlobEscaped(runes, index)
		if !ok {
			return embedGlobElement{}, index, false
		}
		high := low
		if next < len(runes) && runes[next] == '-' {
			if high, next, ok = embedGlobEscaped(runes, next+1); !ok {
				return embedGlobElement{}, index, false
			}
		}
		if high >= low {
			if high-low > 64 {
				wide = true
			} else {
				for candidate := low; candidate <= high; candidate++ {
					chars = append(chars, candidate)
				}
			}
		}
		index = next
		nrange++
	}
	if wide {
		return embedGlobElement{any: true}, index - 1, true
	}
	return embedGlobElement{chars: chars}, index - 1, true
}

func embedGlobEscaped(runes []rune, index int) (rune, int, bool) {
	if index >= len(runes) || runes[index] == '-' || runes[index] == ']' {
		return 0, index, false
	}
	if runes[index] == '\\' {
		index++
		if index >= len(runes) {
			return 0, index, false
		}
	}
	return runes[index], index + 1, true
}

var embedBadWindowsNames = []string{
	"CON", "PRN", "AUX", "NUL",
	"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
	"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9",
}

func embedFileNameOK(r rune) bool {
	if r < utf8.RuneSelf {
		const allowed = "!#$%&()+,-.=@[]^_{}~ "
		if '0' <= r && r <= '9' || 'A' <= r && r <= 'Z' || 'a' <= r && r <= 'z' {
			return true
		}
		return strings.ContainsRune(allowed, r)
	}
	return unicode.IsLetter(r)
}

func validEmbedName(name string) bool {
	switch name {
	case "", ".bzr", ".hg", ".git", ".svn":
		return false
	}
	if !utf8.ValidString(name) || strings.Contains(name, "//") || strings.HasSuffix(name, "/") {
		return false
	}
	if strings.Count(name, ".") == len(name) || strings.HasSuffix(name, ".") {
		return false
	}
	for _, r := range name {
		if !embedFileNameOK(r) {
			return false
		}
	}
	short := name
	if index := strings.Index(short, "."); index >= 0 {
		short = short[:index]
	}
	for _, bad := range embedBadWindowsNames {
		if strings.EqualFold(bad, short) {
			return false
		}
	}
	return true
}

func validEmbedTargets(directory, pattern string) bool {
	includeHidden := strings.HasPrefix(pattern, "all:")
	matches, err := fs.Glob(os.DirFS(directory), strings.TrimPrefix(pattern, "all:"))
	if err != nil || len(matches) == 0 {
		return false
	}
	for _, match := range matches {
		filename := directory
		var info fs.FileInfo
		for _, name := range strings.Split(match, "/") {
			if !validEmbedName(name) {
				return false
			}
			filename = filepath.Join(filename, name)
			info, err = os.Lstat(filename)
			if err != nil || !info.Mode().IsRegular() && !info.IsDir() {
				return false
			}
			if info.IsDir() {
				if _, err := os.Stat(filepath.Join(filename, "go.mod")); err == nil {
					return false
				}
			}
		}
		if info.IsDir() && !embedDirectoryHasFiles(filename, includeHidden) {
			return false
		}
	}
	return true
}

func embedDirectoryHasFiles(directory string, includeHidden bool) bool {
	files, err := embedDirectoryFiles(directory, "", includeHidden)
	return err == nil && len(files) > 0
}

func embedDirectoryFiles(directory, prefix string, includeHidden bool) ([]string, error) {
	var files []string
	err := filepath.WalkDir(directory, func(filename string, entry fs.DirEntry, err error) error {
		if err != nil || filename == directory {
			return err
		}
		name := entry.Name()
		hidden := strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
		bad := !validEmbedName(name)
		if entry.IsDir() {
			if bad || (hidden && !includeHidden) {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(filename, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		if bad {
			if hidden {
				return nil
			}
			return fmt.Errorf("invalid embed file name: %s", name)
		}
		if hidden && !includeHidden {
			return nil
		}
		relative, err := filepath.Rel(directory, filename)
		if err != nil {
			return fmt.Errorf("relative embed path %s: %w", filename, err)
		}
		files = append(files, path.Join(prefix, filepath.ToSlash(relative)))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk embed directory %s: %w", directory, err)
	}
	return files, nil
}

func functionalDirectiveAt(pos token.Pos, text string) bool {
	directive, ok := ast.ParseDirective(pos, text)
	if !ok {
		return false
	}
	if directive.Tool == "nolint" {
		if directive.Args != "" || !nolintPattern.MatchString(directive.Name) {
			return false
		}
		for _, linter := range strings.Split(directive.Name, ",") {
			if linter == "all" {
				return false
			}
		}
		return true
	}
	if directive.Tool != "go" {
		return false
	}
	switch directive.Name {
	case "build":
		_, err := constraint.Parse(text)
		return err == nil
	case "generate":
		return validGenerate(text)
	case "embed":
		if !utf8.ValidString(directive.Args) {
			return false
		}
		arguments, err := directive.ParseArgs()
		if err != nil || len(arguments) == 0 {
			return false
		}
		for _, argument := range arguments {
			pattern := strings.TrimPrefix(argument.Arg, "all:")
			if !fs.ValidPath(pattern) || pattern == "." {
				return false
			}
			if _, err := path.Match(pattern, ""); err != nil {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func validGenerate(text string) bool {
	args := strings.TrimPrefix(text, "//go:generate")
	if args == "" || args[0] != ' ' && args[0] != '\t' {
		return false
	}
	args = strings.Trim(args, " \t")
	if args == "" || !utf8.ValidString(args) {
		return false
	}
	for args != "" {
		if args[0] == '"' {
			end := 1
			for end < len(args) {
				if args[end] == '\\' {
					end += 2
					continue
				}
				if args[end] == '"' {
					break
				}
				end++
			}
			if end >= len(args) {
				return false
			}
			end++
			if _, err := strconv.Unquote(args[:end]); err != nil {
				return false
			}
			if end < len(args) && args[end] != ' ' && args[end] != '\t' {
				return false
			}
			args = args[end:]
		} else {
			end := strings.IndexAny(args, " \t")
			if end < 0 {
				return true
			}
			args = args[end:]
		}
		args = strings.TrimLeft(args, " \t")
	}
	return true
}
