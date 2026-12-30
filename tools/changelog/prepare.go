package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	releaseDirName = ".release"
	manifestPath   = releaseDirName + "/manifest.json"
	notesPath      = releaseDirName + "/notes.md"

	goModFile     = "go.mod"
	goWorkFile    = "go.work"
	goWorkSumFile = "go.work.sum"

	// replaceComment precedes the replace directives prepare writes to go.work.
	replaceComment = "// Versions of the latest release, written by `changelog prepare`. See docs/RELEASING.md."

	// Git only records the executable bit, so these do not affect the commit.
	dirMode  = 0o750
	fileMode = 0o600

	// maxPasses limits how often the release commit is rebuilt because go.work.sum
	// changed. The second pass starts with the final file, so it must be stable.
	maxPasses = 2
)

// Manifest describes one release. It is part of the release commit, so publish
// does not depend on the tags that exist when it runs.
type Manifest struct {
	// Since is the release-* tag the pending fragments were counted from.
	Since string `json:"since"`
	// General is the maintainer's text for the "General Highlights" section.
	General  string            `json:"general"`
	Releases []ManifestRelease `json:"releases"`
}

// ManifestRelease is one module version to tag.
type ManifestRelease struct {
	Dir        string `json:"dir"`
	ImportPath string `json:"importPath"`
	Version    string `json:"version"`
	Tag        string `json:"tag"`
}

func cmdPrepare(args []string) error {
	var generalFile string
	var check bool
	err := parseFlags(args, func(fs *flag.FlagSet) {
		fs.StringVar(&generalFile, "general", "", "")
		fs.BoolVar(&check, "check", false, "")
	})
	if err != nil {
		return err
	}

	if check {
		if err = checkPrepared(); err != nil {
			return err
		}
		fmt.Fprintln(os.Stdout, "ok: the release commit is up to date")
		return nil
	}

	// The release is computed from HEAD, so uncommitted work would be ignored
	// or overwritten.
	status, err := git("status", "--porcelain")
	if err != nil {
		return err
	}
	if status != "" {
		return fmt.Errorf("the working tree has uncommitted changes; commit or stash them first:\n%s", status)
	}

	var general *string
	if generalFile != "" {
		b, readErr := os.ReadFile(generalFile)
		if readErr != nil {
			return readErr
		}
		text := strings.TrimSpace(string(b))
		general = &text
	}

	p, err := prepare(general)
	if err != nil {
		return err
	}
	defer p.close()

	if err = p.copyTo(p.root); err != nil {
		return err
	}
	fmt.Fprintln(os.Stdout, "Prepared release:")
	for _, r := range p.releases {
		fmt.Fprintf(os.Stdout, "  %s\n", r.Tag())
	}
	fmt.Fprintf(os.Stdout, "Changed files:\n  %s\n", strings.Join(p.files, "\n  "))
	return nil
}

// checkPrepared reports an error unless preparing HEAD again changes nothing.
func checkPrepared() error {
	p, err := prepare(nil)
	if err != nil {
		return err
	}
	defer p.close()
	if len(p.files) > 0 {
		return fmt.Errorf("the release commit is out of date or was edited by hand; prepare the release again. Files that differ:\n  %s",
			strings.Join(p.files, "\n  "))
	}
	return nil
}

// preparation is a release commit built in a scratch clone of the repository.
//
// The clone makes it possible to compute the go.sum entries of versions that
// are not published yet: they are tagged there, and Go is told to fetch the
// repository from the clone. A module's checksum depends only on its files, so
// it is the same after the release.
type preparation struct {
	root     string // the repository being released
	tmp      string // everything below is removed by close
	clone    string // scratch clone of root
	modCache string // module cache that may contain unpublished versions
	base     string // commit the release is based on

	entries  []Entry
	releases []Release
	since    string
	targets  map[string]SemVer // version to require per module dir

	files []string // repo-relative files that differ from base
	goEnv goSettings
}

// goSettings are the user's Go settings that the scratch environment builds on.
type goSettings struct {
	ModCache string `json:"GOMODCACHE"`
	Proxy    string `json:"GOPROXY"`
	Private  string `json:"GOPRIVATE"`
}

// prepare builds the release commit for HEAD. A nil general keeps the text of
// the manifest at HEAD if that manifest belongs to the same release. The caller
// must close the result.
func prepare(general *string) (*preparation, error) {
	p := &preparation{}
	if err := p.build(general); err != nil {
		p.close()
		return nil, err
	}
	return p, nil
}

func (p *preparation) close() {
	if p.tmp != "" {
		// Best effort: a leftover temporary directory is harmless.
		_ = os.RemoveAll(p.tmp) //nolint:gosec // The path comes from os.MkdirTemp.
	}
}

func (p *preparation) build(general *string) error {
	if err := p.plan(); err != nil {
		return err
	}
	if err := p.createClone(); err != nil {
		return err
	}
	if err := p.writeReleaseFiles(general); err != nil {
		return err
	}

	stable := false
	for pass := 0; pass < maxPasses && !stable; pass++ {
		if err := p.commitRelease(); err != nil {
			return err
		}
		// go.work.sum is part of the core module, so a change made by this build
		// invalidates the checksums computed above.
		var err error
		if stable, err = p.buildWorkspace(); err != nil {
			return err
		}
	}
	if !stable {
		return fmt.Errorf("%s keeps changing while the release is prepared", goWorkSumFile)
	}
	if err := p.buildAsConsumer(); err != nil {
		return err
	}

	out, err := p.git("diff", "--name-only", p.base, "HEAD")
	if err != nil {
		return err
	}
	p.files = strings.Fields(out)
	return nil
}

// plan computes the releases and the version every module must require.
func (p *preparation) plan() error {
	var err error
	if p.root, err = repoRoot(); err != nil {
		return err
	}
	if p.entries, p.releases, p.since, err = load(""); err != nil {
		return err
	}
	if len(p.releases) == 0 {
		return errNothingToRelease(p.since)
	}
	if p.targets, err = currentVersions(); err != nil {
		return err
	}
	for _, r := range p.releases {
		p.targets[r.Module.Dir] = r.Next
	}
	return nil
}

func (p *preparation) createClone() error {
	out, err := git("rev-parse", "HEAD")
	if err != nil {
		return err
	}
	p.base = strings.TrimSpace(out)

	if p.tmp, err = os.MkdirTemp("", "changelog-prepare-"); err != nil {
		return err
	}
	p.clone = filepath.Join(p.tmp, "repo")
	p.modCache = filepath.Join(p.tmp, "modcache")

	if out, err = (command{dir: p.root}).run("go", "env", "-json", "GOMODCACHE", "GOPROXY", "GOPRIVATE"); err != nil {
		return err
	}
	if err = json.Unmarshal([]byte(out), &p.goEnv); err != nil {
		return fmt.Errorf("parse go env: %w", err)
	}

	if _, err = git("init", "--quiet", p.clone); err != nil {
		return err
	}
	// Fetch instead of clone: HEAD may be detached, as in a CI checkout.
	if _, err = p.git("fetch", "--quiet", p.root, "+HEAD:refs/heads/prepare", "+refs/tags/*:refs/tags/*"); err != nil {
		return err
	}
	_, err = p.git("checkout", "--quiet", "prepare")
	return err
}

// writeReleaseFiles writes the files that belong to the core module but do not
// depend on any checksum.
func (p *preparation) writeReleaseFiles(general *string) error {
	previous, err := readManifest(filepath.Join(p.clone, manifestPath))
	if err != nil {
		return err
	}
	m := Manifest{Since: p.since}
	switch {
	case general != nil:
		m.General = *general
	case previous != nil && previous.Since == p.since:
		m.General = previous.General
	}
	for _, r := range p.releases {
		m.Releases = append(m.Releases, ManifestRelease{
			Dir: r.Module.Dir, ImportPath: r.Module.ImportPath, Version: r.Next.String(), Tag: r.Tag(),
		})
	}

	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err = enc.Encode(m); err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Join(p.clone, releaseDirName), dirMode); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(p.clone, manifestPath), b.Bytes(), fileMode); err != nil {
		return err
	}
	notes := RenderNotes(p.entries, p.releases, m.General)
	if err = os.WriteFile(filepath.Join(p.clone, notesPath), []byte(notes), fileMode); err != nil {
		return err
	}

	goWork := filepath.Join(p.clone, goWorkFile)
	content, err := os.ReadFile(goWork)
	if err != nil {
		return err
	}
	return os.WriteFile(goWork, []byte(replaceReleased(string(content), p.releases, p.targets)), fileMode)
}

// readManifest returns nil when the file does not exist.
func readManifest(path string) (*Manifest, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil //nolint:nilnil // No manifest is the normal state before the first release.
	}
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err = json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &m, nil
}

// replaceReleased returns the go.work content with one replace directive per
// released module. The versions are not published yet, and Go needs the go.mod
// of every version the modules require.
//
// Directives of earlier releases are dropped: those versions are published. One
// for a module without any version in known is kept, because a maintainer added
// it for a module that is not released yet.
func replaceReleased(goWork string, releases []Release, known map[string]SemVer) string {
	var kept []string
	for line := range strings.SplitSeq(goWork, "\n") {
		if line == replaceComment || replacesKnownModule(line, known) {
			continue
		}
		kept = append(kept, line)
	}

	var b strings.Builder
	b.WriteString(strings.TrimRight(strings.Join(kept, "\n"), "\n"))
	b.WriteString("\n\n" + replaceComment + "\n")
	for _, r := range releases {
		target := "."
		if r.Module.Dir != "." {
			target = "./" + r.Module.Dir
		}
		fmt.Fprintf(&b, "replace %s %s => %s\n", r.Module.ImportPath, r.Next, target)
	}
	return b.String()
}

func replacesKnownModule(line string, known map[string]SemVer) bool {
	fields := strings.Fields(line)
	if len(fields) < 2 || fields[0] != "replace" {
		return false
	}
	for _, m := range Modules {
		if _, ok := known[m.Dir]; ok && m.ImportPath == fields[1] {
			return true
		}
	}
	return false
}

// commitRelease updates every go.mod and go.sum and leaves a single commit on
// top of base that carries all module tags.
func (p *preparation) commitRelease() error {
	// Dependencies first: a module's checksum covers its go.mod and go.sum, so
	// they must be final before a dependent records it.
	for _, r := range p.releases {
		if err := p.updateModule(r.Module.Dir); err != nil {
			return err
		}
		if err := p.commit(); err != nil {
			return err
		}
		if err := p.tag(r); err != nil {
			return err
		}
	}
	unpublished, err := p.unpublishedModules()
	if err != nil {
		return err
	}
	for _, dir := range unpublished {
		if err = p.updateModule(dir); err != nil {
			return err
		}
	}

	if _, err = p.git("reset", "--quiet", "--soft", p.base); err != nil {
		return err
	}
	if err = p.commit(); err != nil {
		return err
	}
	for _, r := range p.releases {
		if err = p.tag(r); err != nil {
			return err
		}
	}
	return nil
}

func (p *preparation) commit() error {
	if _, err := p.git("add", "--all"); err != nil {
		return err
	}
	_, err := p.git("commit", "--quiet", "--allow-empty", "--message", "release")
	return err
}

func (p *preparation) tag(r Release) error {
	_, err := p.git("tag", "--force", r.Tag())
	return err
}

// updateModule makes the module in dir require the target versions.
func (p *preparation) updateModule(dir string) error {
	goMod, err := os.ReadFile(filepath.Join(p.clone, dir, goModFile))
	if err != nil {
		return err
	}

	edit := []string{"mod", "edit"}
	requiresReleased := false
	for _, m := range Modules {
		target, known := p.targets[m.Dir]
		required, found, parseErr := parseRequiredVersion(goMod, m.ImportPath)
		if parseErr != nil {
			return fmt.Errorf("%s/%s: %w", dir, goModFile, parseErr)
		}
		if !known || !found {
			continue
		}
		if required != target {
			edit = append(edit, fmt.Sprintf("-require=%s@%s", m.ImportPath, target))
		}
		if p.isReleased(m.Dir) {
			requiresReleased = true
		}
	}

	edited := len(edit) > len([]string{"mod", "edit"})
	if !edited && !requiresReleased {
		return nil
	}
	goCmd := p.goCommand(dir, "off", p.clone)
	if edited {
		if _, err = goCmd.run("go", edit...); err != nil {
			return err
		}
	}
	// When HEAD is an earlier version of this release commit, its checksums may
	// be outdated, and Go would refuse them instead of updating them.
	if err = p.dropChecksums(dir); err != nil {
		return err
	}
	_, err = goCmd.run("go", "mod", "tidy")
	return err
}

func (p *preparation) isReleased(dir string) bool {
	return slices.ContainsFunc(p.releases, func(r Release) bool { return r.Module.Dir == dir })
}

// dropChecksums removes the go.sum lines of the versions being released.
func (p *preparation) dropChecksums(dir string) error {
	path := filepath.Join(p.clone, dir, "go.sum")
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var kept strings.Builder
	for line := range strings.Lines(string(content)) {
		outdated := slices.ContainsFunc(p.releases, func(r Release) bool {
			prefix := r.Module.ImportPath + " " + r.Next.String()
			return strings.HasPrefix(line, prefix+" ") || strings.HasPrefix(line, prefix+"/"+goModFile+" ")
		})
		if !outdated {
			kept.WriteString(line)
		}
	}
	return os.WriteFile(path, []byte(kept.String()), fileMode)
}

// unpublishedModules returns the workspace modules that are not in the registry,
// such as the examples.
func (p *preparation) unpublishedModules() ([]string, error) {
	out, err := command{dir: p.clone}.run("go", "work", "edit", "-json")
	if err != nil {
		return nil, err
	}
	var work struct {
		Use []struct {
			DiskPath string `json:"DiskPath"`
		} `json:"Use"`
	}
	if err = json.Unmarshal([]byte(out), &work); err != nil {
		return nil, fmt.Errorf("parse %s: %w", goWorkFile, err)
	}
	var dirs []string
	for _, u := range work.Use {
		dir := filepath.ToSlash(filepath.Clean(u.DiskPath))
		if _, published := moduleByDir(dir); !published {
			dirs = append(dirs, dir)
		}
	}
	return dirs, nil
}

// buildWorkspace builds every module the way CI does before the release: through
// go.work, with only the published versions available. It reports false if that
// changed go.work.sum.
func (p *preparation) buildWorkspace() (bool, error) {
	if err := p.forgetModules(); err != nil {
		return false, err
	}
	if err := p.buildAll(filepath.Join(p.clone, goWorkFile), p.root); err != nil {
		return false, err
	}
	out, err := p.git("status", "--porcelain")
	if err != nil {
		return false, err
	}
	return out == "", nil
}

// buildAsConsumer builds every module without go.work, against the tagged
// release commit, with all checksums verified. This is what users get.
func (p *preparation) buildAsConsumer() error {
	if err := p.forgetModules(); err != nil {
		return err
	}
	return p.buildAll("off", p.clone)
}

func (p *preparation) buildAll(goWork, source string) error {
	dirs, err := p.unpublishedModules()
	if err != nil {
		return err
	}
	for _, m := range Modules {
		dirs = append(dirs, m.Dir)
	}
	for _, dir := range dirs {
		if _, err = p.goCommand(dir, goWork, source).run("go", "build", "-o", os.DevNull, "./..."); err != nil {
			return fmt.Errorf("build %s: %w", dir, err)
		}
	}
	return nil
}

// forgetModules removes this repository's modules from the scratch module cache,
// so that the next command fetches them again.
func (p *preparation) forgetModules() error {
	owner, name := filepath.Split(filepath.FromSlash(coreImportPath))
	paths := []string{filepath.Join(p.modCache, "cache", "download", owner, name), filepath.Join(p.modCache, owner, name)}
	extracted, err := filepath.Glob(filepath.Join(p.modCache, owner, name+"@*"))
	if err != nil {
		return err
	}
	for _, path := range append(paths, extracted...) {
		if err = os.RemoveAll(path); err != nil {
			return err
		}
	}
	return nil
}

// goCommand runs Go in a module of the clone. Go fetches the modules of this
// repository from source. Everything is stored in the scratch module cache, so
// unpublished versions never reach the user's own cache.
func (p *preparation) goCommand(dir, goWork, source string) command {
	cached := url.URL{Scheme: "file", Path: filepath.ToSlash(filepath.Join(p.goEnv.ModCache, "cache", "download"))}
	private := coreImportPath
	if p.goEnv.Private != "" {
		private += "," + p.goEnv.Private
	}
	return command{
		dir: filepath.Join(p.clone, dir),
		env: []string{
			"GOWORK=" + goWork,
			"GOFLAGS=-modcacherw", // lets close remove the cache
			"GOMODCACHE=" + p.modCache,
			"GOPROXY=" + cached.String() + "," + p.goEnv.Proxy,
			"GOPRIVATE=" + private,
			"GONOPROXY=" + private,
			"GONOSUMDB=" + private,
			"GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=url.file://" + filepath.ToSlash(source) + ".insteadOf",
			"GIT_CONFIG_VALUE_0=https://" + coreImportPath,
		},
	}
}

// git runs git in the clone, independent of the user's identity, signing and
// hook settings.
func (p *preparation) git(args ...string) (string, error) {
	fixed := []string{
		"-c", "user.name=changelog", "-c", "user.email=changelog@localhost",
		"-c", "commit.gpgSign=false", "-c", "tag.gpgSign=false",
		"-c", "core.hooksPath=" + os.DevNull, "-c", "core.autocrlf=false",
	}
	return command{dir: p.clone}.run("git", append(fixed, args...)...)
}

// copyTo copies the changed files to another checkout of base.
func (p *preparation) copyTo(root string) error {
	from, err := os.OpenRoot(p.clone)
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer to.Close()

	for _, f := range p.files {
		b, readErr := from.ReadFile(f)
		if readErr != nil {
			return readErr
		}
		if err = to.MkdirAll(filepath.Dir(f), dirMode); err != nil {
			return err
		}
		if err = to.WriteFile(f, b, fileMode); err != nil { // keeps the mode of an existing file
			return err
		}
	}
	return nil
}
