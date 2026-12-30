package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPullRequestCheck(t *testing.T) {
	t.Parallel()

	fix := Entry{Type: "bugfix", Description: "x", Modules: []string{"."}}
	major := Entry{Type: "feature", Bump: "major", Description: "x", Modules: []string{"."}}

	tests := []struct {
		name         string
		pr           pullRequest
		errContains  string
		wantWarnings int
	}{
		{name: "entry added", pr: pullRequest{title: "fix(store): x", added: []Entry{fix}}},
		{name: "entry missing", pr: pullRequest{title: "feat: x"}, errContains: "make changelog-new"},
		{name: "scope does not hide the type", pr: pullRequest{title: "docs(readme): x"}, errContains: "must add a changelog entry"},
		{name: "entry not needed for this type", pr: pullRequest{title: "chore(deps): x", changedModules: []string{"."}}},
		{name: "entry skipped by a maintainer", pr: pullRequest{title: "fix: x", labels: []string{"go", labelSkipChangelog}}},
		{name: "no type", pr: pullRequest{title: "Fix the store"}, errContains: "needs a type"},

		{name: "breaking title", pr: pullRequest{title: "feat!: x", added: []Entry{major}}, errContains: labelMajorRelease},
		{name: "breaking title with scope", pr: pullRequest{title: "refactor(store)!: x"}, errContains: labelMajorRelease},
		{name: "major entry without a breaking title", pr: pullRequest{title: "chore: x", added: []Entry{major}}, errContains: labelMajorRelease},
		{name: "entry changed to major", pr: pullRequest{title: "chore: x", edited: []Entry{major}}, errContains: labelMajorRelease},
		{
			name:        "skipping the changelog does not allow a breaking change",
			pr:          pullRequest{title: "feat!: x", labels: []string{labelSkipChangelog}},
			errContains: labelMajorRelease,
		},
		{
			name:        "planned breaking change needs a major entry",
			pr:          pullRequest{title: "feat!: x", labels: []string{labelMajorRelease}, added: []Entry{fix}},
			errContains: "changelog-new-major",
		},
		{name: "planned breaking change", pr: pullRequest{title: "feat!: x", labels: []string{labelMajorRelease}, added: []Entry{major}}},

		{
			name:         "changed module is not named",
			pr:           pullRequest{title: "fix: x", added: []Entry{fix}, changedModules: []string{"clients/adminapi", "."}},
			wantWarnings: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			warnings, err := tt.pr.check()
			assert.Len(t, warnings, tt.wantWarnings)
			if tt.errContains != "" {
				require.ErrorContains(t, err, tt.errContains)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestCheckPR_ReadsBranch(t *testing.T) {
	f := newFixture(t)
	f.git("switch", "--quiet", "--create", "feature")
	f.write("clients/adminapi/client_test.go", "package adminapi\n")
	f.write("examples/demo/other.go", "package main\n")
	f.write("README.md", "docs\n")
	f.commit("chore: nothing published")
	modules, err := changedModules("origin/main")
	require.NoError(t, err)
	assert.Empty(t, modules, "tests, examples and docs do not count")

	f.write("clients/adminapi/new.go", "package adminapi\n")
	f.write("app/new.go", "package app\n")
	f.commit("feat: client and core")
	modules, err = changedModules("origin/main")
	require.NoError(t, err)
	assert.Equal(t, []string{"clients/adminapi", "."}, modules)

	require.ErrorContains(t, cmdCheckPR([]string{"--title", "feat: x"}), "must add a changelog entry")
	require.NoError(t, cmdCheckPR([]string{"--title", "feat: x", "--labels", `["skip-changelog"]`}))

	f.fragment("client", "feature", "clients/adminapi")
	f.commit("docs: changelog")
	added, err := entriesChanged("origin/main", "A")
	require.NoError(t, err)
	assert.Len(t, added, 1)
	require.NoError(t, cmdCheckPR([]string{"--title", "feat: x"}), "an unnamed module is only a warning")

	f.fragment("broken", "nope", ".")
	f.commit("docs: broken entry")
	require.ErrorContains(t, cmdCheckPR([]string{"--title", "feat: x"}), ".changelog/broken.json: invalid type")
}

func TestAnnotation(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	assert.Equal(t, "error: a\nb", annotation("error", "a\nb"))
	t.Setenv("GITHUB_ACTIONS", "true")
	assert.Equal(t, "::error::100%25%0Ab", annotation("error", "100%\nb"))
}
