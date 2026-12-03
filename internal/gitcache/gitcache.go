// Package gitcache keeps clones of git repositories in a cache and writes
// the tree of one of their commits into a directory. The factory's
// registry uses it for definitions that live in a repository, and the
// skills for those a definition takes from another repository.
package gitcache

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var unsafeChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// FullSHA matches a full 40-character commit SHA.
var FullSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Key is a directory name for a source in a cache.
func Key(source string) string { return unsafeChars.ReplaceAllString(source, "_") }

// Clone clones the source, without checking anything out, into dir.
func Clone(source, dir string) error {
	_, err := git("", "clone", "--quiet", "--no-checkout", SourceURL(source), dir)
	return err
}

// Fetch updates a clone's remote branches and tags.
func Fetch(clone string) error {
	_, err := git(clone, "fetch", "--quiet", "--prune", "--tags", "origin")
	return err
}

// Checkout writes the tree of the commit sha of the source into
// <cache>/<key>/<sha> and returns that directory, cloning or fetching only
// when the commit is not there yet.
func Checkout(cache, source, sha string) (string, error) {
	if !FullSHA.MatchString(sha) {
		return "", fmt.Errorf("%s: %q is not a full 40-character commit SHA", source, sha)
	}
	base := filepath.Join(cache, Key(source))
	dir := filepath.Join(base, sha)
	if _, err := os.Stat(dir); err == nil {
		return dir, nil
	}
	clone := filepath.Join(base, "repo")
	if _, err := os.Stat(clone); errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(base, 0o755); err != nil {
			return "", err
		}
		if err := Clone(source, clone); err != nil {
			return "", err
		}
	} else if _, err := git(clone, "cat-file", "-e", sha+"^{commit}"); err != nil {
		if err := Fetch(clone); err != nil {
			return "", err
		}
	}
	if _, err := Resolve(clone, sha); err != nil {
		return "", err
	}
	temp := dir + ".partial"
	os.RemoveAll(temp)
	if err := Extract(clone, sha, temp); err != nil {
		os.RemoveAll(temp)
		return "", err
	}
	return dir, os.Rename(temp, dir)
}

// GitProtocol says how to clone from a host given as host/owner/repo: "ssh"
// or "https". It follows gh, which already has the user's credentials for
// one of them, so a private repository clones as the user's own checkouts do.
var GitProtocol = func(host string) string {
	out, err := exec.Command("gh", "config", "get", "git_protocol", "-h", host).Output()
	if err != nil {
		return "https"
	}
	return strings.TrimSpace(string(out))
}

// sourceURL turns host/owner/repo into an SSH or HTTPS URL, as GitProtocol
// says; anything that already looks like a URL or a path is cloned as it is.
func SourceURL(source string) string {
	if strings.Contains(source, "://") || strings.HasPrefix(source, "git@") || filepath.IsAbs(source) || strings.HasPrefix(source, ".") {
		return source
	}
	source = strings.TrimSuffix(source, ".git")
	host, path, _ := strings.Cut(source, "/")
	if GitProtocol(host) == "ssh" {
		return "git@" + host + ":" + path + ".git"
	}
	return "https://" + source + ".git"
}

func Resolve(clone, ref string) (string, error) {
	if FullSHA.MatchString(ref) {
		if _, err := git(clone, "cat-file", "-e", ref+"^{commit}"); err != nil {
			return "", fmt.Errorf("commit %s is not in the repository", ref)
		}
		return ref, nil
	}
	target := "origin/HEAD"
	if ref != "" {
		target = "origin/" + ref
		if _, err := git(clone, "rev-parse", "--verify", "--quiet", target); err != nil {
			target = "refs/tags/" + ref
		}
	}
	out, err := git(clone, "rev-parse", "--verify", target+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("ref %q not found in the repository", ref)
	}
	return strings.TrimSpace(out), nil
}

// extract writes the tree of a commit into dir without touching the clone's
// index, so concurrent syncs of the same repository do not collide.
func Extract(clone, sha, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	archive := exec.Command("git", "-C", clone, "archive", "--format=tar", sha)
	unpack := exec.Command("tar", "-x", "-C", dir)
	pipe, err := archive.StdoutPipe()
	if err != nil {
		return err
	}
	unpack.Stdin = pipe
	var stderr bytes.Buffer
	archive.Stderr = &stderr
	unpack.Stderr = &stderr
	if err := unpack.Start(); err != nil {
		return err
	}
	if err := archive.Run(); err != nil {
		return fmt.Errorf("git archive %s: %w: %s", sha, err, strings.TrimSpace(stderr.String()))
	}
	if err := unpack.Wait(); err != nil {
		return fmt.Errorf("tar: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func git(dir string, args ...string) (string, error) {
	if dir != "" {
		args = append([]string{"-C", dir}, args...)
	}
	cmd := exec.Command("git", args...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}
