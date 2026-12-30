package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseSemVer(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in      string
		want    SemVer
		wantErr bool
	}{
		{"v1.2.3", SemVer{1, 2, 3}, false},
		{"v0.0.0", SemVer{0, 0, 0}, false},
		{"1.2.3", SemVer{}, true},    // missing leading v
		{"v1.2", SemVer{}, true},     // too few parts
		{"v1.2.x", SemVer{}, true},   // non-numeric
		{"v1.2.3.4", SemVer{}, true}, // too many parts
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			t.Parallel()
			got, err := ParseSemVer(tt.in)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestSemVerApply(t *testing.T) {
	t.Parallel()

	base := SemVer{1, 2, 3}
	cases := map[bump]SemVer{
		bumpNone:  {1, 2, 3},
		bumpPatch: {1, 2, 4},
		bumpMinor: {1, 3, 0},
		bumpMajor: {2, 0, 0},
	}
	for b, want := range cases {
		assert.Equal(t, want, base.apply(b), "apply(%s)", b)
	}
}

func TestEntryValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		entry Entry
		valid bool
	}{
		{"good", Entry{Type: "feature", Description: "x", Modules: []string{"."}}, true},
		{"good with bump", Entry{Type: "bugfix", Bump: "minor", Description: "x", Modules: []string{"integrations/gin"}}, true},
		{"admin api client", Entry{Type: "feature", Description: "x", Modules: []string{"clients/adminapi"}}, true},
		{"bad type", Entry{Type: "nope", Description: "x", Modules: []string{"."}}, false},
		{"bad bump", Entry{Type: "feature", Bump: "huge", Description: "x", Modules: []string{"."}}, false},
		{"empty desc", Entry{Type: "feature", Description: "  ", Modules: []string{"."}}, false},
		{"multi-line desc", Entry{Type: "feature", Description: "x\ny", Modules: []string{"."}}, false},
		{"no modules", Entry{Type: "feature", Description: "x"}, false},
		{"unknown module", Entry{Type: "feature", Description: "x", Modules: []string{"integrations/fiber"}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			issues := tt.entry.Validate()
			assert.Equal(t, tt.valid, len(issues) == 0, "issues: %v", issues)
		})
	}
}

func TestComputeReleases(t *testing.T) {
	t.Parallel()

	allTagged := map[string]SemVer{
		"clients/adminapi": {1, 0, 1},
		".":                {1, 2, 1},
		"integrations/gin": {1, 2, 1},
	}
	entry := func(typ string, modules ...string) Entry {
		return Entry{Type: typ, Description: "x", Modules: modules}
	}

	tests := []struct {
		name    string
		entries []Entry
		current map[string]SemVer
		want    []string // tags, in tagging order
	}{
		{
			name:    "no entries",
			current: allTagged,
		},
		{
			name: "the highest bump of a module wins",
			entries: []Entry{
				entry("bugfix", "integrations/gin"),
				entry("feature", "integrations/gin"),
				entry("documentation", "integrations/gin"),
			},
			current: allTagged,
			want:    []string{"integrations/gin/v1.3.0"},
		},
		{
			name: "entries listed dependents first come out in dependency order",
			entries: []Entry{
				entry("bugfix", "integrations/gin"), entry("feature", "."), entry("feature", "clients/adminapi"),
			},
			current: allTagged,
			want:    []string{"clients/adminapi/v1.1.0", "v1.3.0", "integrations/gin/v1.2.2"},
		},
		{
			name:    "a client release also releases core and gin as patches",
			entries: []Entry{entry("feature", "clients/adminapi")},
			current: allTagged,
			want:    []string{"clients/adminapi/v1.1.0", "v1.2.2", "integrations/gin/v1.2.2"},
		},
		{
			name:    "a core release also releases gin, but not the client",
			entries: []Entry{entry("bugfix", ".")},
			current: allTagged,
			want:    []string{"v1.2.2", "integrations/gin/v1.2.2"},
		},
		{
			name:    "a gin release releases nothing else",
			entries: []Entry{entry("bugfix", "integrations/gin")},
			current: allTagged,
			want:    []string{"integrations/gin/v1.2.2"},
		},
		{
			name:    "a dependent keeps the higher bump of its own entries",
			entries: []Entry{entry("bugfix", "."), entry("feature", "integrations/gin")},
			current: allTagged,
			want:    []string{"v1.2.2", "integrations/gin/v1.3.0"},
		},
		{
			name:    "a dependent that was never tagged is not released on its own",
			entries: []Entry{entry("feature", ".")},
			current: map[string]SemVer{".": {1, 2, 1}},
			want:    []string{"v1.3.0"},
		},
		{
			name:    "the first release of a module starts at zero",
			entries: []Entry{entry("feature", "integrations/gin")},
			current: map[string]SemVer{},
			want:    []string{"integrations/gin/v0.1.0"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			releases, err := ComputeReleases(tt.entries, tt.current)
			require.NoError(t, err)

			var got []string
			for _, r := range releases {
				got = append(got, r.Tag())
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// The tagging order relies on every module being listed after its
// dependencies in the registry.
func TestModules_RegistryFollowsDependencyOrder(t *testing.T) {
	t.Parallel()

	seen := map[string]bool{}
	for _, m := range Modules {
		for _, dep := range m.DependsOn {
			_, known := moduleByDir(dep)
			assert.True(t, known, "module %q depends on unknown module %q", m.Dir, dep)
			assert.True(t, seen[dep], "module %q is listed before its dependency %q", m.Dir, dep)
		}
		seen[m.Dir] = true
	}
}

func TestComputeReleases_MajorFails(t *testing.T) {
	t.Parallel()

	entries := []Entry{{Type: "feature", Bump: "major", Description: "breaking", Modules: []string{"."}, File: "abc.json"}}
	_, err := ComputeReleases(entries, map[string]SemVer{".": {1, 0, 0}})
	require.ErrorContains(t, err, ".changelog/abc.json requests a major release")
}

func TestRenderNotes_MatchesModuleHighlightsFormat(t *testing.T) {
	t.Parallel()

	entries := []Entry{
		{Type: "feature", Description: "Add slog-based request logging middleware.", Modules: []string{"."}},
		{Type: "bugfix", Description: "Fix HMAC validation for empty request bodies.", Modules: []string{"."}},
		{Type: "documentation", Description: "Document router group usage.", Modules: []string{"integrations/gin"}},
	}
	current := map[string]SemVer{".": {1, 0, 0}, "integrations/gin": {1, 0, 0}}
	releases, err := ComputeReleases(entries, current)
	require.NoError(t, err)

	want := "## Module Highlights\n" +
		"* `github.com/shopware/sdk-go`: v1.1.0\n" +
		"  * **Feature**: Add slog-based request logging middleware.\n" +
		"  * **Bug Fix**: Fix HMAC validation for empty request bodies.\n" +
		"* `github.com/shopware/sdk-go/integrations/gin`: integrations/gin/v1.0.1\n" +
		"  * **Documentation**: Document router group usage.\n" +
		"  * **Dependency**: Require `github.com/shopware/sdk-go` v1.1.0.\n"
	assert.Equal(t, want, RenderNotes(entries, releases, ""))
}

func TestRenderNotes_GeneralHighlightsOnlyFromInput(t *testing.T) {
	t.Parallel()

	entries := []Entry{{Type: "feature", Description: "New API.", Modules: []string{"."}}}
	releases, err := ComputeReleases(entries, map[string]SemVer{".": {1, 0, 0}})
	require.NoError(t, err)

	moduleHighlights := "## Module Highlights\n" +
		"* `github.com/shopware/sdk-go`: v1.1.0\n" +
		"  * **Feature**: New API.\n"

	assert.Equal(t, "## General Highlights\n\nSome **free** text.\n\n"+moduleHighlights,
		RenderNotes(entries, releases, "Some **free** text."))
	assert.Equal(t, moduleHighlights, RenderNotes(entries, releases, ""),
		"the section is omitted when no text is provided")
}
