package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"
)

const (
	// umbrellaPrefix starts the tag that carries the GitHub Release.
	umbrellaPrefix = "release-"

	remoteName    = "origin"
	releaseBranch = "main"
)

func cmdPublish(args []string) error {
	var push bool
	if err := parseFlags(args, func(fs *flag.FlagSet) { fs.BoolVar(&push, "push", false, "") }); err != nil {
		return err
	}

	m, err := manifestAtHead()
	if err != nil {
		return err
	}
	out, err := git("rev-parse", "HEAD")
	if err != nil {
		return err
	}
	head := strings.TrimSpace(out)
	tags, err := remoteTags()
	if err != nil {
		return err
	}

	published, err := isPublished(m, head, tags)
	if err != nil {
		return err
	}
	if published {
		fmt.Fprintf(os.Stdout, "Already published: all tags are on %s.\n", head)
		return nil
	}

	if push {
		if _, err = git("merge-base", "--is-ancestor", head, remoteName+"/"+releaseBranch); err != nil {
			return fmt.Errorf("%s is not on %s/%s; merge the release pull request and fetch first: %w", head, remoteName, releaseBranch, err)
		}
	}
	if err = checkPrepared(); err != nil {
		return err
	}

	umbrella := umbrellaTag(time.Now().UTC(), tags)
	fmt.Fprintf(os.Stdout, "Tags for %s:\n", head)
	for _, r := range m.Releases {
		fmt.Fprintf(os.Stdout, "  %s\n", r.Tag)
	}
	fmt.Fprintf(os.Stdout, "  %s\n", umbrella)
	if !push {
		fmt.Fprintln(os.Stdout, "Nothing was pushed. Run again with --push to publish.")
		return nil
	}
	if err = pushTags(m, umbrella, head); err != nil {
		return err
	}
	fmt.Fprintln(os.Stdout, "Published.")
	return nil
}

func manifestAtHead() (Manifest, error) {
	out, err := git("show", "HEAD:"+manifestPath)
	if err != nil {
		return Manifest{}, fmt.Errorf("HEAD is not a release commit: %w", err)
	}
	var m Manifest
	if err = json.Unmarshal([]byte(out), &m); err != nil {
		return Manifest{}, fmt.Errorf("%s: %w", manifestPath, err)
	}
	if len(m.Releases) == 0 {
		return Manifest{}, fmt.Errorf("%s lists no releases", manifestPath)
	}
	return m, nil
}

// remoteTags returns the commit of every tag on the remote. The remote decides
// what is published: local tags may be missing or left over.
func remoteTags() (map[string]string, error) {
	out, err := git("ls-remote", "--tags", remoteName)
	if err != nil {
		return nil, err
	}
	return parseRemoteTags(out), nil
}

// parseRemoteTags reads `git ls-remote --tags` output. An annotated tag has two
// lines; the one ending in ^{} names the commit.
func parseRemoteTags(out string) map[string]string {
	tags := map[string]string{}
	peeled := map[string]string{}
	for line := range strings.Lines(out) {
		sha, ref, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok {
			continue
		}
		name := strings.TrimPrefix(ref, "refs/tags/")
		if base, isPeeled := strings.CutSuffix(name, "^{}"); isPeeled {
			peeled[base] = sha
		} else {
			tags[name] = sha
		}
	}
	for name, sha := range peeled {
		tags[name] = sha
	}
	return tags
}

// isPublished reports whether all tags of the release are on head. Any other
// existing tag is an error: a published version cannot be moved.
func isPublished(m Manifest, head string, tags map[string]string) (bool, error) {
	var missing []string
	for _, r := range m.Releases {
		commit, exists := tags[r.Tag]
		switch {
		case !exists:
			missing = append(missing, r.Tag)
		case commit != head:
			return false, fmt.Errorf("tag %s already exists on another commit (%s)", r.Tag, commit)
		}
	}
	umbrella := false
	for name, commit := range tags {
		if commit == head && strings.HasPrefix(name, umbrellaPrefix) {
			umbrella = true
		}
	}
	if !umbrella {
		missing = append(missing, umbrellaPrefix+"*")
	}

	switch len(missing) {
	case 0:
		return true, nil
	case len(m.Releases) + 1:
		return false, nil
	default:
		return false, fmt.Errorf("the release is only partly published, missing tags: %s; create them by hand on %s",
			strings.Join(missing, ", "), head)
	}
}

// umbrellaTag returns release-YYYY-MM-DD, with a counter from the second release
// of a day on: release-YYYY-MM-DD.2.
func umbrellaTag(now time.Time, existing map[string]string) string {
	base := umbrellaPrefix + now.Format(time.DateOnly)
	tag := base
	for n := 2; ; n++ {
		if _, taken := existing[tag]; !taken {
			return tag
		}
		tag = fmt.Sprintf("%s.%d", base, n)
	}
}

// pushTags creates the annotated tags and pushes all of them or none.
func pushTags(m Manifest, umbrella, head string) error {
	type newTag struct{ name, message string }
	tags := make([]newTag, 0, len(m.Releases)+1)
	for _, r := range m.Releases {
		name := r.Dir
		if name == "." {
			name = "sdk-go"
		}
		tags = append(tags, newTag{r.Tag, name + " " + r.Version})
	}
	tags = append(tags, newTag{umbrella, "Release (" + strings.TrimPrefix(umbrella, umbrellaPrefix) + ")"})

	var created []string
	push := []string{"push", "--atomic", remoteName}
	var err error
	for _, t := range tags {
		if _, err = git("tag", "--annotate", t.name, "--message", t.message, head); err != nil {
			break
		}
		created = append(created, t.name)
		push = append(push, "refs/tags/"+t.name)
	}
	if err == nil {
		_, err = git(push...)
	}
	if err != nil && len(created) > 0 {
		// Without this, a retry would fail on the leftover local tags.
		_, cleanupErr := git(append([]string{"tag", "--delete"}, created...)...)
		err = errors.Join(err, cleanupErr)
	}
	return err
}
