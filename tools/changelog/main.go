package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

const changelogDirName = ".changelog"

const (
	// minArgs is the program name plus a command.
	minArgs = 2
	// exitUsage is the exit code for a missing or unknown command.
	exitUsage = 2
)

// changelogDir returns the absolute .changelog directory, anchored to the git
// repository root so the tool works regardless of the current directory.
func changelogDir() (string, error) {
	root, err := repoRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, changelogDirName), nil
}

func main() {
	if len(os.Args) < minArgs {
		usage()
		os.Exit(exitUsage)
	}
	var err error
	switch os.Args[1] {
	case "new":
		err = cmdNew(os.Args[2:])
	case "validate":
		err = cmdValidate(os.Args[2:])
	case "plan":
		err = cmdPlan(os.Args[2:])
	case "gen":
		err = cmdGen(os.Args[2:])
	case "check-pr":
		err = cmdCheckPR(os.Args[2:])
	case "prepare":
		err = cmdPrepare(os.Args[2:])
	case "publish":
		err = cmdPublish(os.Args[2:])
	case "-h", "--help", "help":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(exitUsage)
	}
	if errors.Is(err, flag.ErrHelp) {
		usage()
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, annotation("error", err.Error()))
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `changelog — manage release changelog fragments

Usage:
  changelog new [--type T --bump B --modules a,b --description "..."] [--major]
      Create a .changelog/<id>.json fragment. Interactive when flags are omitted
      (the interactive flow assumes a non-breaking change). --major forces a
      major bump (equivalent to --bump major).
  changelog validate [files...]
      Validate fragments (default: all under .changelog/). Used by CI.
  changelog check-pr --title <title> [--labels <JSON array>] [--base <ref>]
      Check that the current branch has the changelog entries a pull request
      with this title needs. Used by CI; the base defaults to origin/main.
  changelog plan [--since <ref>]
      Print the modules that would be released and their next versions.
  changelog gen [--since <ref>] [--general <file>]
      Print the GitHub Release body (Module Highlights) to stdout.
  changelog prepare [--general <file>] [--check]
      Write everything the release commit needs: versions in go.mod, go.sum and
      go.work, .release/manifest.json and .release/notes.md. With --check only
      verify that the current commit already contains exactly that.
  changelog publish [--push]
      Verify the release commit (HEAD) and list the tags described by its
      manifest. With --push create them and push them in one atomic operation.

--since defaults to the latest release-* tag.

Fragment types: feature, bugfix, documentation, dependency, release
See docs/CHANGELOG_AND_RELEASES.md.
`)
}

// ---- new -------------------------------------------------------------------

func cmdNew(args []string) error {
	var typeF, bumpF, modulesF, descF string
	// --major is sugar for --bump major. The interactive flow never prompts for
	// it; breaking changes go through the dedicated `new --major` path.
	var major bool
	err := parseFlags(args, func(fs *flag.FlagSet) {
		fs.StringVar(&typeF, "type", "", "")
		fs.StringVar(&bumpF, "bump", "", "")
		fs.StringVar(&modulesF, "modules", "", "")
		fs.StringVar(&descF, "description", "", "")
		fs.BoolVar(&major, "major", false, "")
	})
	if err != nil {
		return err
	}

	interactive := typeF == "" && descF == "" && modulesF == ""
	if interactive {
		typeF, modulesF, descF = promptNew()
	}
	if major {
		bumpF = bumpMajorName
	}

	mods := splitCSV(modulesF)
	e := Entry{Type: typeF, Bump: bumpF, Description: strings.TrimSpace(descF), Modules: mods}
	if issues := e.Validate(); len(issues) > 0 {
		return fmt.Errorf("invalid entry:\n\t%s", strings.Join(issues, "\n\t"))
	}

	id, err := newID()
	if err != nil {
		return err
	}
	dir, err := changelogDir()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	path := filepath.Join(dir, id+".json")
	data, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "created %s\n%s\n", path, data)
	return nil
}

// promptNew asks for the type, modules and description, returned in that order.
func promptNew() (string, string, string) {
	r := bufio.NewReader(os.Stdin)

	fmt.Fprintf(os.Stdout, "Module(s) [%s] (comma-separated): ", strings.Join(moduleDirs(), ", "))
	modulesF := readLine(r)

	fmt.Fprint(os.Stdout, "Type [feature, bugfix, documentation, dependency, release]: ")
	typeF := strings.TrimSpace(readLine(r))

	fmt.Fprint(os.Stdout, "Description: ")
	descF := readLine(r)
	return typeF, modulesF, descF
}

func readLine(r *bufio.Reader) string {
	s, _ := r.ReadString('\n')
	return strings.TrimRight(s, "\r\n")
}

func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// ---- validate --------------------------------------------------------------

func cmdValidate(args []string) error {
	files := args
	if len(files) == 0 {
		var err error
		if files, err = allFragmentFiles(); err != nil {
			return err
		}
	}
	var problems []string
	for _, f := range files {
		e, err := readEntry(f)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", f, err))
			continue
		}
		for _, iss := range e.Validate() {
			problems = append(problems, fmt.Sprintf("%s: %s", f, iss))
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("invalid changelog fragments:\n\t%s", strings.Join(problems, "\n\t"))
	}
	fmt.Fprintf(os.Stdout, "ok: %d fragment(s) valid\n", len(files))
	return nil
}

// ---- plan ------------------------------------------------------------------

func cmdPlan(args []string) error {
	var since, format string
	err := parseFlags(args, func(fs *flag.FlagSet) {
		fs.StringVar(&since, "since", "", "")
		fs.StringVar(&format, "format", "", "")
	})
	if err != nil {
		return err
	}

	entries, releases, since, err := load(since)
	if err != nil {
		return err
	}
	if len(releases) == 0 {
		return errNothingToRelease(since)
	}

	if format == "json" {
		type jsonRelease struct {
			Dir        string `json:"dir"`
			ImportPath string `json:"importPath"`
			Tag        string `json:"tag"`
			Next       string `json:"next"`
			Bump       string `json:"bump"`
		}
		out := make([]jsonRelease, 0, len(releases))
		for _, r := range releases {
			out = append(out, jsonRelease{
				Dir: r.Module.Dir, ImportPath: r.Module.ImportPath,
				Tag: r.Tag(), Next: r.Next.String(), Bump: r.Bump.String(),
			})
		}
		b, marshalErr := json.Marshal(out)
		if marshalErr != nil {
			return marshalErr
		}
		fmt.Fprintln(os.Stdout, string(b))
		return nil
	}

	fmt.Fprintf(os.Stdout, "Pending fragments: %d\n", len(entries))
	fmt.Fprintln(os.Stdout, "Modules to release:")
	for _, r := range releases {
		reason := fmt.Sprintf("%d entr%s", r.EntryCount, plural(r.EntryCount))
		if r.EntryCount == 0 {
			reason = "dependency update"
		}
		fmt.Fprintf(os.Stdout, "  %-48s %s -> %s (%s, %s)\n", r.Module.ImportPath, r.Current, r.Next, r.Bump, reason)
	}
	return nil
}

// ---- gen -------------------------------------------------------------------

func cmdGen(args []string) error {
	var since, generalFile string
	err := parseFlags(args, func(fs *flag.FlagSet) {
		fs.StringVar(&since, "since", "", "")
		fs.StringVar(&generalFile, "general", "", "")
	})
	if err != nil {
		return err
	}

	entries, releases, since, err := load(since)
	if err != nil {
		return err
	}
	if len(releases) == 0 {
		return errNothingToRelease(since)
	}
	var general string
	if generalFile != "" {
		b, readErr := os.ReadFile(generalFile)
		if readErr != nil {
			return readErr
		}
		general = string(b)
	}
	fmt.Fprint(os.Stdout, RenderNotes(entries, releases, general))
	return nil
}

// ---- shared load -----------------------------------------------------------

// load gathers pending fragments and computes the releases against the current
// module tags. An empty since means the latest release-* tag, or every fragment
// before the first release. The ref actually used is returned.
func load(since string) ([]Entry, []Release, string, error) {
	if since == "" {
		var err error
		if since, err = latestReleaseTag(); err != nil {
			return nil, nil, "", err
		}
	}
	files, err := fragmentsSince(since)
	if err != nil {
		return nil, nil, "", err
	}
	var entries []Entry
	var problems []string
	for _, f := range files {
		e, readErr := readEntry(f)
		if readErr != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", f, readErr))
			continue
		}
		if iss := e.Validate(); len(iss) > 0 {
			problems = append(problems, fmt.Sprintf("%s: %s", f, strings.Join(iss, "; ")))
			continue
		}
		e.File = filepath.Base(f)
		entries = append(entries, e)
	}
	if len(problems) > 0 {
		return nil, nil, "", fmt.Errorf("invalid fragments:\n\t%s", strings.Join(problems, "\n\t"))
	}

	current, err := currentVersions()
	if err != nil {
		return nil, nil, "", err
	}
	releases, err := ComputeReleases(entries, current)
	if err != nil {
		return nil, nil, "", err
	}
	return entries, releases, since, nil
}

// latestReleaseTag returns the newest release-* tag in the history of HEAD, or
// "" before the first release.
func latestReleaseTag() (string, error) {
	out, err := git("for-each-ref", "--merged=HEAD", "--sort=-creatordate", "--format=%(refname:short)", "refs/tags/"+umbrellaPrefix+"*")
	if err != nil {
		return "", err
	}
	tag, _, _ := strings.Cut(out, "\n")
	return tag, nil
}

func errNothingToRelease(since string) error {
	return fmt.Errorf("nothing to release: no committed fragments since %s", describeSince(since))
}

// parseRequiredVersion finds the version required for importPath in go.mod
// content, handling both the block form ("<path> vX.Y.Z" inside require (...))
// and the single-line form ("require <path> vX.Y.Z").
func parseRequiredVersion(content []byte, importPath string) (SemVer, bool, error) {
	for _, line := range strings.Split(string(content), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		var verField string
		switch {
		case len(fields) >= 2 && fields[0] == importPath:
			verField = fields[1]
		case len(fields) >= 3 && fields[0] == "require" && fields[1] == importPath:
			verField = fields[2]
		default:
			continue
		}
		v, err := ParseSemVer(verField)
		if err != nil {
			return SemVer{}, false, fmt.Errorf("bad version for %s: %w", importPath, err)
		}
		return v, true, nil
	}
	return SemVer{}, false, nil
}

// ---- fragment IO -----------------------------------------------------------

func allFragmentFiles() ([]string, error) {
	dir, err := changelogDir()
	if err != nil {
		return nil, err
	}
	matches, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)
	return matches, nil
}

// fragmentsSince returns the absolute paths of fragment files added since ref.
// When ref is empty it falls back to every current fragment (first release).
func fragmentsSince(ref string) ([]string, error) {
	if ref == "" {
		return allFragmentFiles()
	}
	root, err := repoRoot()
	if err != nil {
		return nil, err
	}
	// Run the diff *at the repo root* with a repo-relative pathspec. This makes
	// the result independent of the caller's working directory. Without
	// --no-renames, Git may report a new fragment as the renamed copy of a similar
	// one deleted since ref, and the filter would drop it.
	out, err := git("-C", root, "diff", "--no-renames", "--diff-filter=A", "--name-only", ref+"..HEAD", "--", changelogDirName)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasSuffix(line, ".json") {
			files = append(files, filepath.Join(root, line)) // names are repo-root-relative
		}
	}
	sort.Strings(files)
	return files, nil
}

func readEntry(path string) (Entry, error) {
	b, err := os.ReadFile(path) //nolint:gosec // The path comes from the maintainer running this local tool.
	if err != nil {
		return Entry{}, err
	}
	var e Entry
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&e); err != nil {
		return Entry{}, fmt.Errorf("parse: %w", err)
	}
	return e, nil
}

// ---- git / versions --------------------------------------------------------

// currentVersions returns the highest existing tag version per module (zero
// value v0.0.0 for a module that was never tagged).
func currentVersions() (map[string]SemVer, error) {
	out, err := git("tag", "--list")
	if err != nil {
		return nil, err
	}
	tags := strings.Split(strings.TrimSpace(out), "\n")
	res := map[string]SemVer{}
	for _, m := range Modules {
		var vs []SemVer
		for _, t := range tags {
			t = strings.TrimSpace(t)
			if t == "" {
				continue
			}
			rest, ok := stripModulePrefix(t, m)
			if !ok {
				continue
			}
			v, parseErr := ParseSemVer(rest)
			if parseErr != nil {
				continue
			}
			vs = append(vs, v)
		}
		if highest, ok := MaxSemVer(vs); ok {
			res[m.Dir] = highest
		}
	}
	return res, nil
}

// stripModulePrefix returns the semver portion of a tag if it belongs to the
// module. For core it must be a bare vX.Y.Z (no other prefix). For prefixed
// modules the tag must start with the prefix.
func stripModulePrefix(tag string, m Module) (string, bool) {
	if m.TagPrefix == "" {
		// Core: bare "vX.Y.Z", must not contain a slash (that would be another module).
		if strings.Contains(tag, "/") || !strings.HasPrefix(tag, "v") {
			return "", false
		}
		return tag, true
	}
	if !strings.HasPrefix(tag, m.TagPrefix) {
		return "", false
	}
	return strings.TrimPrefix(tag, m.TagPrefix), true
}

// repoRoot returns the absolute path of the git repository root.
func repoRoot() (string, error) {
	root, err := git("rev-parse", "--show-toplevel")
	return strings.TrimSpace(root), err
}

// git runs git in the current directory.
func git(args ...string) (string, error) {
	return command{}.run("git", args...)
}

// command describes where and how to run a program: in dir (the current
// directory when empty), with env added to the environment.
type command struct {
	dir string
	env []string
}

// run returns the standard output. The error contains the standard error.
func (c command) run(name string, args ...string) (string, error) {
	cmd := exec.CommandContext(context.Background(), name, args...)
	cmd.Dir = c.dir
	cmd.Env = append(os.Environ(), c.env...)
	var out, errb strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

// ---- small helpers ---------------------------------------------------------

// parseFlags parses the flags registered by define. Unknown flags and leftover
// arguments are errors: a mistyped flag must not change what is released.
func parseFlags(args []string, define func(*flag.FlagSet)) error {
	fs := flag.NewFlagSet("changelog", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // main reports the error
	define(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	return nil
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func describeSince(since string) string {
	if since == "" {
		return "repository start"
	}
	return since
}

func plural(n int) string {
	if n == 1 {
		return "y"
	}
	return "ies"
}
