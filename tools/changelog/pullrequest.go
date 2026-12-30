package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Labels that only maintainers can set on a pull request.
const (
	labelSkipChangelog = "skip-changelog"
	labelMajorRelease  = "major-release"
)

// titlePattern matches a conventional-commit title: type, optional scope and an
// optional "!" that marks a breaking change.
var titlePattern = regexp.MustCompile(`^\s*([A-Za-z]+)\s*(?:\([^)]*\))?\s*(!)?\s*:`)

// pullRequest is everything the changelog rules depend on.
type pullRequest struct {
	title  string
	labels []string
	// added are the entries the pull request adds.
	added []Entry
	// edited are the entries it changes.
	edited []Entry
	// changedModules are the published modules with changed code.
	changedModules []string
}

func cmdCheckPR(args []string) error {
	var base, title, labels string
	err := parseFlags(args, func(fs *flag.FlagSet) {
		fs.StringVar(&base, "base", "origin/main", "")
		fs.StringVar(&title, "title", "", "")
		fs.StringVar(&labels, "labels", "[]", "")
	})
	if err != nil {
		return err
	}

	pr := pullRequest{title: title}
	if err = json.Unmarshal([]byte(labels), &pr.labels); err != nil {
		return fmt.Errorf("--labels must be a JSON array of names: %w", err)
	}
	if pr.added, err = entriesChanged(base, "A"); err != nil {
		return err
	}
	if pr.edited, err = entriesChanged(base, "M"); err != nil {
		return err
	}
	if pr.changedModules, err = changedModules(base); err != nil {
		return err
	}

	warnings, err := pr.check()
	for _, w := range warnings {
		fmt.Fprintln(os.Stdout, annotation("warning", w))
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "ok: %d changelog entr%s added\n", len(pr.added), plural(len(pr.added)))
	return nil
}

// check applies the rules described in docs/CHANGELOG_AND_RELEASES.md. Warnings
// do not fail the pull request.
func (pr pullRequest) check() ([]string, error) {
	match := titlePattern.FindStringSubmatch(pr.title)
	if match == nil {
		return nil, errors.New("the pull request title needs a type, for example \"fix: ...\"")
	}
	breakingTitle := match[2] != ""
	majorEntry := slices.ContainsFunc(slices.Concat(pr.added, pr.edited), func(e Entry) bool {
		return e.effectiveBump() == bumpMajor
	})

	// A merged breaking change stops all releases until the major version is
	// published by hand, so it must not happen by accident.
	if (breakingTitle || majorEntry) && !slices.Contains(pr.labels, labelMajorRelease) {
		return nil, fmt.Errorf("this is a breaking change (\"!\" in the title or a %q entry). Major releases are done by hand and must be planned: "+
			"ask a maintainer for the %q label, or make the change backward compatible. See docs/RELEASING.md", bumpMajorName, labelMajorRelease)
	}
	if slices.Contains(pr.labels, labelSkipChangelog) {
		return nil, nil
	}
	if breakingTitle && !majorEntry {
		return nil, errors.New("a breaking change must add a \"major\" changelog entry (run `make changelog-new-major`)")
	}

	changeType := strings.ToLower(match[1])
	if slices.Contains([]string{"feat", "fix", "docs", "perf"}, changeType) && len(pr.added) == 0 {
		return nil, fmt.Errorf("a %q pull request must add a changelog entry (run `make changelog-new`). If users do not need to know about this change, "+
			"ask a maintainer for the %q label. See docs/CHANGELOG_AND_RELEASES.md", changeType, labelSkipChangelog)
	}
	return pr.unnamedModules(), nil
}

// unnamedModules warns about modules that changed but are in no added entry.
// Pull requests without entries, such as "chore", are not checked.
func (pr pullRequest) unnamedModules() []string {
	if len(pr.added) == 0 {
		return nil
	}
	var warnings []string
	for _, dir := range pr.changedModules {
		named := slices.ContainsFunc(pr.added, func(e Entry) bool { return slices.Contains(e.Modules, dir) })
		if !named {
			warnings = append(warnings, fmt.Sprintf("module %q has code changes, but no changelog entry of this pull request names it. "+
				"The change is then missing in its release notes, and the module may not be released at all. "+
				"Add it to \"modules\" if its users are affected.", dir))
		}
	}
	return warnings
}

// entriesChanged reads the fragments with the given git diff status since the
// branch left base.
func entriesChanged(base, status string) ([]Entry, error) {
	root, err := repoRoot()
	if err != nil {
		return nil, err
	}
	files, err := changedFiles(root, base, status, changelogDirName)
	if err != nil {
		return nil, err
	}
	var entries []Entry
	for _, f := range files {
		if path.Ext(f) != ".json" {
			continue
		}
		e, readErr := readEntry(filepath.Join(root, f))
		if readErr != nil {
			return nil, fmt.Errorf("%s: %w", f, readErr)
		}
		if issues := e.Validate(); len(issues) > 0 {
			return nil, fmt.Errorf("%s: %s", f, strings.Join(issues, "; "))
		}
		entries = append(entries, e)
	}
	return entries, nil
}

// changedModules returns the published modules whose code or requirements
// changed since the branch left base, in registry order. Tests do not count.
func changedModules(base string) ([]string, error) {
	root, err := repoRoot()
	if err != nil {
		return nil, err
	}
	files, err := changedFiles(root, base, "ACDMRT", ".")
	if err != nil {
		return nil, err
	}
	out, err := git("-C", root, "ls-files", "--", goModFile, "*/"+goModFile)
	if err != nil {
		return nil, err
	}
	allModules := map[string]bool{}
	for goMod := range strings.Lines(out) {
		allModules[path.Dir(strings.TrimSpace(goMod))] = true
	}

	changed := map[string]bool{}
	for _, f := range files {
		isCode := path.Ext(f) == ".go" && !strings.HasSuffix(f, "_test.go")
		if isCode || path.Base(f) == goModFile {
			changed[moduleOf(f, allModules)] = true
		}
	}
	var dirs []string
	for _, m := range Modules {
		if changed[m.Dir] {
			dirs = append(dirs, m.Dir)
		}
	}
	return dirs, nil
}

// moduleOf returns the innermost module directory that contains the file.
func moduleOf(file string, modules map[string]bool) string {
	dir := path.Dir(file)
	for dir != "." && !modules[dir] {
		dir = path.Dir(dir)
	}
	return dir
}

func changedFiles(root, base, status, pathspec string) ([]string, error) {
	out, err := git("-C", root, "diff", "--no-renames", "--name-only", "--diff-filter="+status, base+"...HEAD", "--", pathspec)
	if err != nil {
		return nil, err
	}
	var files []string
	for line := range strings.Lines(out) {
		files = append(files, strings.TrimSpace(line))
	}
	return files, nil
}

// annotation formats a message so that GitHub Actions shows it on the pull
// request, or as plain text everywhere else.
func annotation(level, message string) string {
	if os.Getenv("GITHUB_ACTIONS") != "true" {
		return level + ": " + message
	}
	return "::" + level + "::" + strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(message)
}
