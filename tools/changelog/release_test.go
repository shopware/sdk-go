package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fixture is a small copy of this repository's module layout with a bare
// repository as its remote. The tests change the working directory to it, so
// they cannot run in parallel.
type fixture struct {
	t     *testing.T
	root  string
	since string // the release-* tag of the first release
}

// newFixture creates the repository with all modules released as v0.1.0.
func newFixture(t *testing.T) *fixture {
	t.Helper()

	// Nothing may come from the network or from the developer's git settings.
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOPRIVATE", "")
	t.Setenv("GOWORK", "")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	f := &fixture{t: t, root: t.TempDir()}
	t.Chdir(f.root)

	const (
		clientPath = coreImportPath + "/clients/adminapi"
		ginPath    = coreImportPath + "/integrations/gin"
	)
	f.write("clients/adminapi/go.mod", "module "+clientPath+"\n\ngo 1.26.0\n")
	f.write("clients/adminapi/client.go", "package adminapi\n\nconst Name = \"client\"\n")
	f.write("go.mod", "module "+coreImportPath+"\n\ngo 1.26.0\n\nrequire "+clientPath+" v0.1.0\n")
	f.write("app/app.go", "package app\n\nimport \""+clientPath+"\"\n\nconst Name = adminapi.Name\n")
	f.write("integrations/gin/go.mod", "module "+ginPath+"\n\ngo 1.26.0\n\nrequire (\n\t"+
		coreImportPath+" v0.1.0\n\t"+clientPath+" v0.1.0\n)\n")
	f.write("integrations/gin/gin.go", "package gin\n\nimport (\n\t\""+coreImportPath+"/app\"\n\t\""+clientPath+
		"\"\n)\n\nconst Name = app.Name + adminapi.Name\n")
	f.write("examples/demo/go.mod", "module "+coreImportPath+"/examples/demo\n\ngo 1.26.0\n\nrequire "+ginPath+" v0.1.0\n\nrequire (\n\t"+
		coreImportPath+" v0.1.0 // indirect\n\t"+clientPath+" v0.1.0 // indirect\n)\n")
	f.write("examples/demo/main.go", "package main\n\nimport \""+ginPath+"\"\n\nfunc main() { println(gin.Name) }\n")
	f.write("go.work", "go 1.26.0\n\nuse (\n\t.\n\t./clients/adminapi\n\t./examples/demo\n\t./integrations/gin\n)\n")

	f.git("init", "--quiet", "--initial-branch=main")
	f.git("config", "user.name", "test")
	f.git("config", "user.email", "test@example.com")

	remote := t.TempDir()
	f.git("init", "--quiet", "--bare", remote)
	f.git("remote", "add", "origin", remote)

	// The first release goes through the same steps as any other.
	f.fragment("first", "release", "clients/adminapi", ".", "integrations/gin")
	f.commit("initial")
	f.prepareAndCommit()
	f.push()
	require.NoError(t, cmdPublish([]string{"--push"}))
	f.since = f.git("tag", "--list", "release-*")
	return f
}

func (f *fixture) git(args ...string) string {
	f.t.Helper()
	out, err := git(args...)
	require.NoError(f.t, err)
	return strings.TrimSpace(out)
}

func (f *fixture) write(path, content string) {
	f.t.Helper()
	full := filepath.Join(f.root, path)
	require.NoError(f.t, os.MkdirAll(filepath.Dir(full), 0o750))
	require.NoError(f.t, os.WriteFile(full, []byte(content), 0o600))
}

func (f *fixture) read(path string) string {
	f.t.Helper()
	b, err := os.ReadFile(filepath.Join(f.root, path))
	require.NoError(f.t, err)
	return string(b)
}

// fragment writes an entry in the same format as `changelog new`.
func (f *fixture) fragment(id, typ string, modules ...string) {
	f.t.Helper()
	data, err := json.MarshalIndent(Entry{Type: typ, Description: "Change " + id + ".", Modules: modules}, "", "  ")
	require.NoError(f.t, err)
	f.write(".changelog/"+id+".json", string(data)+"\n")
}

func (f *fixture) commit(message string) {
	f.t.Helper()
	f.git("add", "--all")
	f.git("commit", "--quiet", "--message", message)
}

// push updates main on the remote, like a merged pull request.
func (f *fixture) push() {
	f.t.Helper()
	f.git("push", "--quiet", "origin", "main")
}

func (f *fixture) prepareAndCommit(args ...string) {
	f.t.Helper()
	require.NoError(f.t, cmdPrepare(args))
	f.commit("chore(release): prepare")
}

func (f *fixture) remoteTags() map[string]string {
	f.t.Helper()
	tags, err := remoteTags()
	require.NoError(f.t, err)
	return tags
}

func (f *fixture) requires(module string) map[string]string {
	f.t.Helper()
	got := map[string]string{}
	for _, m := range Modules {
		v, found, err := parseRequiredVersion([]byte(f.read(module+"/go.mod")), m.ImportPath)
		require.NoError(f.t, err)
		if found {
			got[m.Dir] = v.String()
		}
	}
	return got
}

func TestPrepare_ClientReleaseUpdatesEveryDependent(t *testing.T) {
	f := newFixture(t)
	f.fragment("client", "feature", "clients/adminapi")
	f.commit("feat: client")

	require.NoError(t, cmdPrepare(nil))

	assert.Equal(t, map[string]string{"clients/adminapi": "v0.2.0"}, f.requires("."))
	assert.Equal(t, map[string]string{"clients/adminapi": "v0.2.0", ".": "v0.1.1"}, f.requires("integrations/gin"))
	assert.Equal(t, map[string]string{"clients/adminapi": "v0.2.0", ".": "v0.1.1", "integrations/gin": "v0.1.1"},
		f.requires("examples/demo"))
	assert.Contains(t, f.read("integrations/gin/go.sum"), coreImportPath+" v0.1.1 h1:")

	goWork := f.read("go.work")
	assert.Contains(t, goWork, "replace github.com/shopware/sdk-go v0.1.1 => .\n")
	assert.Contains(t, goWork, "replace github.com/shopware/sdk-go/clients/adminapi v0.2.0 => ./clients/adminapi\n")
	assert.NotContains(t, goWork, "v0.1.0", "the replaces of the previous release are dropped")

	m, err := readManifest(manifestPath)
	require.NoError(t, err)
	require.NotNil(t, m)
	assert.Equal(t, f.since, m.Since)
	assert.Equal(t, ManifestRelease{
		Dir: "clients/adminapi", ImportPath: coreImportPath + "/clients/adminapi", Version: "v0.2.0", Tag: "clients/adminapi/v0.2.0",
	}, m.Releases[0])
	assert.Contains(t, f.read(notesPath), "Require `github.com/shopware/sdk-go/clients/adminapi` v0.2.0.")
}

func TestPrepare_GinReleaseRequiresLatestPublishedVersions(t *testing.T) {
	f := newFixture(t)
	f.fragment("gin", "bugfix", "integrations/gin")
	f.commit("fix: gin")

	require.NoError(t, cmdPrepare(nil))

	assert.Equal(t, map[string]string{"clients/adminapi": "v0.1.0", ".": "v0.1.0"}, f.requires("integrations/gin"))
	goWork := f.read("go.work")
	assert.Equal(t, 1, strings.Count(goWork, "replace "), "only gin is released:\n%s", goWork)
}

func TestPrepare_IsRepeatableAndDetectsStaleCommit(t *testing.T) {
	f := newFixture(t)
	f.fragment("core", "bugfix", ".")
	f.commit("fix: core")
	general := filepath.Join(t.TempDir(), "general.md")
	require.NoError(t, os.WriteFile(general, []byte("Read <this> first.\n"), 0o600))
	f.prepareAndCommit("--general", general)

	require.NoError(t, checkPrepared())
	assert.Contains(t, f.read(notesPath), "Read <this> first.")

	// A file of the core module changes its checksum, although no version does.
	f.write("README.md", "changed\n")
	f.commit("docs: readme")
	require.ErrorContains(t, checkPrepared(), "integrations/gin/go.sum")

	// A new fragment changes the versions.
	f.fragment("core-feature", "feature", ".")
	f.commit("feat: core")
	require.ErrorContains(t, checkPrepared(), "out of date")

	f.prepareAndCommit()
	require.NoError(t, checkPrepared())
	assert.Equal(t, "v0.2.0", f.requires("integrations/gin")["."])
	assert.Contains(t, f.read(notesPath), "Read <this> first.", "the text is kept within one release")
}

// Deleting old fragments must not hide new ones that look similar to Git.
func TestLoad_CountsNewFragmentsAfterCleanup(t *testing.T) {
	f := newFixture(t)
	require.NoError(t, os.Remove(".changelog/first.json"))
	f.commit("chore: remove released fragments")
	f.fragment("third", "release", "clients/adminapi", ".", "integrations/gin")
	f.commit("feat: third")
	require.NotEmpty(t, f.git("diff", "--name-only", "--diff-filter=R", f.since, "HEAD", "--", ".changelog"),
		"the test needs fragments that Git takes for a rename")

	entries, _, _, err := load("")
	require.NoError(t, err)
	assert.Len(t, entries, 1)

	// Until the release, an entry can be corrected or removed.
	f.fragment("third", "bugfix", ".")
	f.commit("docs: correct the entry")
	entries, _, _, err = load("")
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "bugfix", entries[0].Type)

	require.NoError(t, os.Remove(".changelog/third.json"))
	f.commit("revert: third")
	entries, _, _, err = load("")
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestCommands_RejectUnknownArguments(t *testing.T) {
	f := newFixture(t)
	f.fragment("core", "bugfix", ".")
	f.commit("fix: core")

	commands := map[string]func([]string) error{
		"new": cmdNew, "plan": cmdPlan, "gen": cmdGen, "prepare": cmdPrepare, "publish": cmdPublish,
	}
	for name, run := range commands {
		require.ErrorContains(t, run([]string{"--unknown", "x"}), "not defined", name)
		require.ErrorContains(t, run([]string{"extra"}), "unexpected argument", name)
	}
}

func TestPrepare_Errors(t *testing.T) {
	f := newFixture(t)
	require.ErrorContains(t, cmdPrepare(nil), "nothing to release")

	f.fragment("core", "bugfix", ".")
	require.ErrorContains(t, cmdPrepare(nil), "uncommitted changes")
}

func TestPublish(t *testing.T) {
	f := newFixture(t)
	f.fragment("client", "bugfix", "clients/adminapi")
	f.commit("fix: client")
	f.prepareAndCommit()
	before := f.remoteTags()

	require.ErrorContains(t, cmdPublish([]string{"--push"}), "is not on origin/main")

	f.push()
	for _, args := range [][]string{nil, {"--push=false"}} {
		require.NoError(t, cmdPublish(args))
		assert.Equal(t, before, f.remoteTags(), "nothing is pushed without --push")
	}

	require.NoError(t, cmdPublish([]string{"--push"}))
	head := f.git("rev-parse", "HEAD")
	umbrella := f.git("tag", "--points-at", "HEAD", "release-*")
	published := f.remoteTags()
	for _, tag := range []string{"clients/adminapi/v0.1.1", "v0.1.1", "integrations/gin/v0.1.1", umbrella} {
		assert.Equal(t, head, published[tag], tag)
	}
	assert.Equal(t, "sdk-go v0.1.1", f.git("tag", "--list", "--format=%(contents:subject)", "v0.1.1"))

	// Running it again, for example after a failed later step, changes nothing.
	require.NoError(t, cmdPublish([]string{"--push"}))
	assert.Equal(t, published, f.remoteTags())

	// The manifest stays on main, but it never tags a later commit.
	f.write("README.md", "later\n")
	f.commit("docs: later")
	f.push()
	require.ErrorContains(t, cmdPublish([]string{"--push"}), "already exists on another commit")
}

func TestPublish_RejectedTagPublishesNothing(t *testing.T) {
	f := newFixture(t)
	f.fragment("client", "bugfix", "clients/adminapi")
	f.commit("fix: client")
	f.prepareAndCommit()
	f.push()
	before := f.remoteTags()

	hook := filepath.Join(f.git("remote", "get-url", "origin"), "hooks", "update")
	require.NoError(t, os.MkdirAll(filepath.Dir(hook), 0o750))
	require.NoError(t, os.WriteFile(hook, []byte("#!/bin/sh\ncase \"$1\" in refs/tags/integrations/*) exit 1;; esac\n"), 0o700))
	require.Error(t, cmdPublish([]string{"--push"}))
	assert.Equal(t, before, f.remoteTags())

	require.NoError(t, os.Remove(hook))
	require.NoError(t, cmdPublish([]string{"--push"}), "a retry works")
	assert.Contains(t, f.remoteTags(), "integrations/gin/v0.1.1")
}

func TestUmbrellaTag(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 30, 23, 59, 0, 0, time.UTC)
	existing := map[string]string{}
	for _, want := range []string{"release-2026-12-30", "release-2026-12-30.2", "release-2026-12-30.3"} {
		got := umbrellaTag(now, existing)
		assert.Equal(t, want, got)
		existing[got] = "commit"
	}
}

func TestIsPublished(t *testing.T) {
	t.Parallel()

	m := Manifest{Releases: []ManifestRelease{{Tag: "v1.1.0"}, {Tag: "integrations/gin/v1.1.0"}}}
	tests := []struct {
		name        string
		remote      string
		want        bool
		errContains string
	}{
		{
			name:   "nothing published",
			remote: "old\trefs/tags/v1.0.0\nold\trefs/tags/release-2026-01-01\n",
		},
		{
			name: "everything published, annotated and lightweight tags",
			remote: "obj\trefs/tags/v1.1.0\nhead\trefs/tags/v1.1.0^{}\n" +
				"head\trefs/tags/integrations/gin/v1.1.0\nhead\trefs/tags/release-2026-01-02\n",
			want: true,
		},
		{
			name:        "partly published",
			remote:      "head\trefs/tags/v1.1.0\n",
			errContains: "missing tags: integrations/gin/v1.1.0, release-*",
		},
		{
			name:        "version taken by another commit",
			remote:      "obj\trefs/tags/v1.1.0\nother\trefs/tags/v1.1.0^{}\n",
			errContains: "another commit (other)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := isPublished(m, "head", parseRemoteTags(tt.remote))
			if tt.errContains != "" {
				require.ErrorContains(t, err, tt.errContains)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestReplaceReleased_KeepsReplaceOfUnreleasedModule(t *testing.T) {
	t.Parallel()

	const work = "go 1.26.0\n\nuse .\n\n" +
		"replace github.com/shopware/sdk-go/integrations/gin v0.1.0 => ./integrations/gin\n" +
		"replace github.com/shopware/sdk-go v1.0.0 => .\n" +
		"replace example.com/other => ../other\n"
	core, known := moduleByDir(".")
	require.True(t, known)

	next := SemVer{1, 1, 0}
	got := replaceReleased(work, []Release{{Module: core, Next: next}}, map[string]SemVer{".": next})

	want := "go 1.26.0\n\nuse .\n\n" +
		"replace github.com/shopware/sdk-go/integrations/gin v0.1.0 => ./integrations/gin\n" +
		"replace example.com/other => ../other\n\n" +
		replaceComment + "\n" +
		"replace github.com/shopware/sdk-go v1.1.0 => .\n"
	assert.Equal(t, want, got)
	assert.Equal(t, want, replaceReleased(got, []Release{{Module: core, Next: next}}, map[string]SemVer{".": next}))
}
