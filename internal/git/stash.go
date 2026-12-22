package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	ggit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
)

const stashRefName = "refs/stash"

// ErrNoStashes reports that refs/stash does not exist.
var ErrNoStashes = errors.New("no Git stash entries found")

// ErrInvalidStashIndex reports an out-of-range stash@{index}.
var ErrInvalidStashIndex = errors.New("invalid stash index")

// StashInfo describes one stash@{index} entry.
type StashInfo struct {
	Index   int
	Hash    string
	Message string
	Branch  string
	Time    time.Time
}

// StashOptions configures a stash creation.
type StashOptions struct {
	// Message overrides the default "WIP on branch: <branch>" subject.
	Message string
	// IncludeUntracked also stashes untracked files (git stash -u).
	IncludeUntracked bool
	// Author overrides the stash commit author; defaults to the global
	// Git identity.
	Author object.Signature
}

// rawCommit is the parsed plumbing-level commit text.
type rawCommit struct {
	tree    string
	parents []string
	author  string
	when    time.Time
	message string
}

// Stashes lists stash@{N} entries from newest to oldest.
func (s *repositoryService) Stashes(ctx context.Context, repoPath string) ([]StashInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	repo, _, err := openRepository(repoPath)
	if err != nil {
		return nil, err
	}
	chain, err := stashChain(repo)
	if err != nil {
		return nil, err
	}
	infos := make([]StashInfo, 0, len(chain))
	for index, hash := range chain {
		raw, err := readRawCommit(repo, hash)
		if err != nil {
			return nil, fmt.Errorf("read stash@{%d}: %w", index, err)
		}
		infos = append(infos, StashInfo{
			Index:   index,
			Hash:    hash.String(),
			Message: stashSubject(raw),
			Branch:  stashBranch(raw),
			Time:    raw.when,
		})
	}
	return infos, nil
}

// Stash snapshots the worktree (and untracked files when requested) into a
// new stash@{0} commit whose first parent is the previous stash entry.
func (s *repositoryService) Stash(ctx context.Context, repoPath string, opts StashOptions) (plumbing.Hash, error) {
	if err := ctx.Err(); err != nil {
		return plumbing.ZeroHash, err
	}
	repo, worktree, err := openRepository(repoPath)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	status, err := worktree.Status()
	if err != nil {
		return plumbing.ZeroHash, fmt.Errorf("read worktree status: %w", err)
	}
	files, err := stashFiles(repo, status, repoPath, opts.IncludeUntracked)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if len(files) == 0 {
		return plumbing.ZeroHash, errors.New("nothing to stash: worktree and index are clean")
	}
	treeHash, err := buildStashTree(repo, files)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	headRef, err := repo.Storer.Reference(plumbing.HEAD)
	if err != nil {
		return plumbing.ZeroHash, fmt.Errorf("read HEAD: %w", err)
	}
	headCommit := plumbing.ZeroHash
	if target, resolveErr := repo.Storer.Reference(headRef.Target()); resolveErr == nil && target != nil {
		headCommit = target.Hash()
	}
	if headCommit == plumbing.ZeroHash {
		return plumbing.ZeroHash, errors.New("repository has no commits; stash requires at least one commit")
	}
	previous, err := stashChain(repo)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	parents := headCommit
	if len(previous) > 0 {
		parents = previous[0]
	}
	subject := opts.Message
	if subject == "" {
		branch := stashBranchFromRef(repo, headRef)
		subject = fmt.Sprintf("WIP on %s", branch)
	}
	identity, err := stashIdentity(repo, opts.Author)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	authorLine := fmt.Sprintf("%s <%s> %d +0000", identity.name, identity.email, identity.when.Unix())
	commitHash, err := encodeCommit(repo, treeHash, parents, authorLine, identity.when, subject)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if err := repo.Storer.SetReference(plumbing.NewHashReference(plumbing.ReferenceName(stashRefName), commitHash)); err != nil {
		return plumbing.ZeroHash, fmt.Errorf("set refs/stash: %w", err)
	}
	// git stash leaves the worktree clean while untracked files stay put:
	// re-apply the HEAD tree over the worktree (tracked files revert, new
	// untracked files are never deleted).
	headTree, err := commitTree(repo, headCommit)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if err := applyTreeToWorktree(repo, headTree, treeHash, repoPath); err != nil {
		return plumbing.ZeroHash, err
	}
	return commitHash, nil
}

// commitTree resolves a commit object to its tree hash.
func commitTree(repo *ggit.Repository, commit plumbing.Hash) (plumbing.Hash, error) {
	if commit == plumbing.ZeroHash {
		return plumbing.ZeroHash, nil
	}
	raw, err := readRawCommit(repo, commit)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	return plumbing.NewHash(raw.tree), nil
}

// StashApply restores a stash entry without dropping it.
func (s *repositoryService) StashApply(ctx context.Context, repoPath string, index int) error {
	return s.checkoutStash(ctx, repoPath, index, false)
}

// StashPop restores a stash entry and drops it afterwards.
func (s *repositoryService) StashPop(ctx context.Context, repoPath string, index int) error {
	return s.checkoutStash(ctx, repoPath, index, true)
}

// StashDrop removes a stash entry. Dropping an entry in the middle of the
// chain re-encodes its descendants without it; dropping the last entry
// removes refs/stash.
func (s *repositoryService) StashDrop(ctx context.Context, repoPath string, index int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	repo, _, err := openRepository(repoPath)
	if err != nil {
		return err
	}
	chain, err := stashChain(repo)
	if err != nil {
		return err
	}
	if index < 0 || index >= len(chain) {
		return fmt.Errorf("%w: %d of %d", ErrInvalidStashIndex, index, len(chain))
	}
	headRaw, err := readRawCommit(repo, chain[len(chain)-1])
	if err != nil {
		return fmt.Errorf("read chain tail: %w", err)
	}
	headCommit, err := parseHash(headRaw.parents[0])
	if err != nil {
		return err
	}
	type keptCommit struct {
		tree    string
		message string
		author  string
		when    time.Time
	}
	var kept []keptCommit
	for i, hash := range chain {
		if i == index {
			continue
		}
		raw, err := readRawCommit(repo, hash)
		if err != nil {
			return fmt.Errorf("read stash entry: %w", err)
		}
		kept = append(kept, keptCommit{
			tree:    raw.tree,
			message: stripStashTrailer(raw.message),
			author:  raw.author,
			when:    raw.when,
		})
	}
	var hashes []plumbing.Hash
	parent := headCommit
	for i := len(kept) - 1; i >= 0; i-- {
		hash, err := encodeCommit(repo, plumbing.NewHash(kept[i].tree), parent, kept[i].author, kept[i].when, kept[i].message)
		if err != nil {
			return fmt.Errorf("rewrite stash chain: %w", err)
		}
		hashes = append([]plumbing.Hash{hash}, hashes...)
		parent = hash
	}
	if len(hashes) == 0 {
		return deleteReference(repo, stashRefName)
	}
	if err := repo.Storer.SetReference(plumbing.NewHashReference(plumbing.ReferenceName(stashRefName), hashes[0])); err != nil {
		return fmt.Errorf("set refs/stash: %w", err)
	}
	return nil
}

// stripStashTrailer removes the internal trailer from a stash message.
func stripStashTrailer(message string) string {
	trimmed := strings.TrimSpace(message)
	return strings.TrimSuffix(trimmed, "\n"+stashTrailer)
}

// checkoutStash restores stash@{index} into the worktree, then optionally
// drops the entry. HEAD is restored to its original state afterwards.
func (s *repositoryService) checkoutStash(ctx context.Context, repoPath string, index int, drop bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	repo, _, err := openRepository(repoPath)
	if err != nil {
		return err
	}
	chain, err := stashChain(repo)
	if err != nil {
		return err
	}
	if index < 0 || index >= len(chain) {
		return fmt.Errorf("%w: %d of %d", ErrInvalidStashIndex, index, len(chain))
	}
	headRef, err := repo.Storer.Reference(plumbing.HEAD)
	if err != nil {
		return fmt.Errorf("read HEAD: %w", err)
	}
	target := chain[index]
	// Restore the worktree and index from the stash tree, then put HEAD
	// back; tracked deletions hidden in the stash are removed first.
	headCommit := plumbing.ZeroHash
	if headRef.Target() != "" {
		if targetRef, resolveErr := repo.Storer.Reference(headRef.Target()); resolveErr == nil && targetRef != nil {
			headCommit = targetRef.Hash()
		}
	}
	headTree, err := commitTree(repo, headCommit)
	if err != nil {
		return err
	}
	stashTree, err := commitTree(repo, target)
	if err != nil {
		return err
	}
	if err := applyTreeToWorktree(repo, stashTree, headTree, repoPath); err != nil {
		return fmt.Errorf("apply stash@{%d}: %w", index, err)
	}
	if drop {
		return s.StashDrop(ctx, repoPath, index)
	}
	return nil
}

// stashFiles collects blob hashes for every non-deleted worktree file, plus
// untracked files when includeUntracked is set.
func stashFiles(repo *ggit.Repository, status ggit.Status, repoPath string, includeUntracked bool) (map[string]stashFile, error) {
	files := map[string]stashFile{}
	for path, file := range status {
		if file.Worktree == ggit.Deleted {
			continue
		}
		if file.Staging == ggit.Untracked && file.Worktree == ggit.Untracked {
			continue // untracked files only enter with IncludeUntracked
		}
		blob, err := writeBlob(repo, repoPath, path)
		if err != nil {
			return nil, fmt.Errorf("stash %q: %w", path, err)
		}
		files[path] = blob
	}
	if includeUntracked {
		for path, file := range status {
			if file.Staging != ggit.Untracked || file.Worktree != ggit.Untracked {
				continue
			}
			if _, ok := files[path]; ok {
				continue
			}
			blob, err := writeBlob(repo, repoPath, path)
			if err != nil {
				return nil, fmt.Errorf("stash untracked %q: %w", path, err)
			}
			files[path] = blob
		}
	}
	return files, nil
}

type stashFile struct {
	mode filemode.FileMode
	hash plumbing.Hash
}

func writeBlob(repo *ggit.Repository, repoPath, path string) (stashFile, error) {
	blob, err := os.ReadFile(filepath.Join(repoPath, path))
	if err != nil {
		return stashFile{}, err
	}
	object := repo.Storer.NewEncodedObject()
	object.SetType(plumbing.BlobObject)
	writer, err := object.Writer()
	if err != nil {
		return stashFile{}, err
	}
	if _, err := writer.Write(blob); err != nil {
		return stashFile{}, err
	}
	if err := writer.Close(); err != nil {
		return stashFile{}, err
	}
	hash, err := repo.Storer.SetEncodedObject(object)
	if err != nil {
		return stashFile{}, err
	}
	return stashFile{mode: filemode.Regular, hash: hash}, nil
}

// buildStashTree encodes the nested tree object for the file set.
func buildStashTree(repo *ggit.Repository, files map[string]stashFile) (plumbing.Hash, error) {
	entries, err := buildStashEntries(repo, files, "")
	if err != nil {
		return plumbing.ZeroHash, err
	}
	sortTreeEntries(entries)
	object := repo.Storer.NewEncodedObject()
	object.SetType(plumbing.TreeObject)
	writer, err := object.Writer()
	if err != nil {
		return plumbing.ZeroHash, err
	}
	var buf bytes.Buffer
	for _, entry := range entries {
		fmt.Fprintf(&buf, "%s %s\x00", modeString(entry.mode), entry.name)
		buf.Write(entry.hash[:])
	}
	if _, err := writer.Write(buf.Bytes()); err != nil {
		return plumbing.ZeroHash, err
	}
	if err := writer.Close(); err != nil {
		return plumbing.ZeroHash, err
	}
	return repo.Storer.SetEncodedObject(object)
}

type stashTreeEntry struct {
	name string
	mode filemode.FileMode
	hash plumbing.Hash
}

func buildStashEntries(repo *ggit.Repository, files map[string]stashFile, prefix string) ([]stashTreeEntry, error) {
	grouped := map[string]map[string]stashFile{}
	var leaves []stashTreeEntry
	for path, file := range files {
		relative, ok := strings.CutPrefix(path, prefix)
		if !ok {
			continue
		}
		name, rest, hasRest := strings.Cut(relative, "/")
		if !hasRest {
			leaves = append(leaves, stashTreeEntry{name: name, mode: file.mode, hash: file.hash})
			continue
		}
		if grouped[name] == nil {
			grouped[name] = map[string]stashFile{}
		}
		grouped[name][rest] = file
	}
	entries := leaves
	for name, sub := range grouped {
		subHash, err := buildStashTree(repo, sub)
		if err != nil {
			return nil, err
		}
		entries = append(entries, stashTreeEntry{name: name, mode: filemode.Dir, hash: subHash})
	}
	return entries, nil
}

func sortTreeEntries(entries []stashTreeEntry) {
	sort.Slice(entries, func(i, j int) bool {
		left := entries[i].name
		right := entries[j].name
		if entries[i].mode == filemode.Dir {
			left += "/"
		}
		if entries[j].mode == filemode.Dir {
			right += "/"
		}
		return left < right
	})
}

// encodeCommit writes a commit object with the given parents.
func encodeCommit(repo *ggit.Repository, tree plumbing.Hash, parent plumbing.Hash, authorLine string, when time.Time, subject string) (plumbing.Hash, error) {
	buf := bytes.Buffer{}
	fmt.Fprintf(&buf, "tree %s\n", tree)
	if parent != plumbing.ZeroHash {
		fmt.Fprintf(&buf, "parent %s\n", parent)
	}
	fmt.Fprintf(&buf, "author %s\n", authorLine)
	fmt.Fprintf(&buf, "committer %s\n", authorLine)
	buf.WriteString("\n")
	buf.WriteString(subject)
	buf.WriteString("\n\n[gide-stash]\n")
	object := repo.Storer.NewEncodedObject()
	object.SetType(plumbing.CommitObject)
	writer, err := object.Writer()
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if _, err := writer.Write(buf.Bytes()); err != nil {
		return plumbing.ZeroHash, err
	}
	if err := writer.Close(); err != nil {
		return plumbing.ZeroHash, err
	}
	return repo.Storer.SetEncodedObject(object)
}

type objectIdentity struct {
	name  string
	email string
	when  time.Time
}

func stashIdentity(repo *ggit.Repository, override object.Signature) (objectIdentity, error) {
	name, email := override.Name, override.Email
	when := override.When
	if name == "" || email == "" {
		cfg, err := repo.ConfigScoped(config.GlobalScope)
		if err != nil {
			return objectIdentity{}, fmt.Errorf("read Git identity: %w", err)
		}
		if name == "" {
			name = cfg.User.Name
		}
		if email == "" {
			email = cfg.User.Email
		}
	}
	if strings.TrimSpace(name) == "" || strings.TrimSpace(email) == "" {
		return objectIdentity{}, ErrIdentityNotConfigured
	}
	if when.IsZero() {
		when = time.Now()
	}
	return objectIdentity{name: name, email: email, when: when}, nil
}

const stashTrailer = "[gide-stash]"

// isStashMessage reports whether a commit message marks a stash entry.
func isStashMessage(message string) bool {
	return strings.HasSuffix(strings.TrimSpace(message), stashTrailer)
}

// stashChain returns stash@{0..N} hashes, newest first. Only commits marked
// with the stash trailer join the chain; walking stops at the first parent
// that is ordinary HEAD history.
func stashChain(repo *ggit.Repository) ([]plumbing.Hash, error) {
	reference, err := repo.Storer.Reference(plumbing.ReferenceName(stashRefName))
	if err != nil {
		if errors.Is(err, plumbing.ErrReferenceNotFound) || strings.Contains(err.Error(), "reference not found") {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", stashRefName, err)
	}
	var chain []plumbing.Hash
	hash := reference.Hash()
	for hash != plumbing.ZeroHash {
		raw, err := readRawCommit(repo, hash)
		if err != nil {
			return nil, fmt.Errorf("read stash chain entry: %w", err)
		}
		if !isStashMessage(raw.message) {
			break
		}
		chain = append(chain, hash)
		if len(raw.parents) == 0 {
			break
		}
		hash, err = parseHash(raw.parents[0])
		if err != nil {
			return nil, err
		}
	}
	return chain, nil
}

func readRawCommit(repo *ggit.Repository, hash plumbing.Hash) (*rawCommit, error) {
	object, err := repo.Storer.EncodedObject(plumbing.CommitObject, hash)
	if err != nil {
		return nil, fmt.Errorf("read commit %s: %w", hash, err)
	}
	reader, err := object.Reader()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	body, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	raw := &rawCommit{}
	// Encoded objects carry body-only content: parse header lines until
	// the blank line separating headers from the message.
	for _, line := range strings.Split(string(body), "\n") {
		if line == "" {
			break
		}
		switch {
		case strings.HasPrefix(line, "tree "):
			raw.tree = strings.TrimPrefix(line, "tree ")
		case strings.HasPrefix(line, "parent "):
			raw.parents = append(raw.parents, strings.TrimPrefix(line, "parent "))
		case strings.HasPrefix(line, "author "):
			raw.author = strings.TrimPrefix(line, "author ")
			parts := strings.Fields(line)
			if len(parts) >= 4 {
				if timestamp, parseErr := strconv.ParseInt(parts[len(parts)-2], 10, 64); parseErr == nil {
					raw.when = time.Unix(timestamp, 0)
				}
			}
		}
	}
	if messageIndex := bytes.Index(body, []byte("\n\n")); messageIndex >= 0 {
		raw.message = string(body[messageIndex+2:])
	}
	return raw, nil
}

func parseHash(text string) (plumbing.Hash, error) {
	hash := plumbing.NewHash(text)
	if hash == plumbing.ZeroHash && !isZeroText(text) {
		return plumbing.ZeroHash, fmt.Errorf("parse parent hash %q", text)
	}
	return hash, nil
}

func isZeroText(text string) bool {
	return strings.TrimSpace(text) == "" || strings.TrimSpace(text) == plumbing.ZeroHash.String()
}

// stashSubject returns the first line of the stash message.
func stashSubject(raw *rawCommit) string {
	lines := strings.SplitN(strings.TrimSpace(raw.message), "\n", 2)
	return strings.TrimSpace(lines[0])
}

// stashBranch parses "WIP on branch: name" or "On branch: name" subjects.
func stashBranch(raw *rawCommit) string {
	subject := stashSubject(raw)
	if before, after, ok := strings.Cut(subject, "branch: "); ok {
		return strings.TrimSpace(before + after)
	}
	return ""
}

func stashBranchFromRef(repo *ggit.Repository, headRef *plumbing.Reference) string {
	if headRef == nil || headRef.Target() == "" {
		return "HEAD"
	}
	return headRef.Target().Short()
}

// treeFiles flattens a tree object into path -> file entries.
func treeFiles(repo *ggit.Repository, treeHash plumbing.Hash, prefix string, out map[string]stashFile) error {
	if treeHash == plumbing.ZeroHash {
		return nil
	}
	object, err := repo.Storer.EncodedObject(plumbing.TreeObject, treeHash)
	if err != nil {
		return fmt.Errorf("read tree %s: %w", treeHash, err)
	}
	reader, err := object.Reader()
	if err != nil {
		return err
	}
	defer reader.Close()
	body, err := io.ReadAll(reader)
	if err != nil {
		return err
	}
	for len(body) > 0 {
		modeEnd := bytes.IndexByte(body, ' ')
		if modeEnd < 0 {
			return fmt.Errorf("malformed tree entry in %s", treeHash)
		}
		mode := filemode.FileMode(parseTreeMode(string(body[:modeEnd])))
		nameEnd := bytes.IndexByte(body[modeEnd+1:], 0)
		if nameEnd < 0 {
			return fmt.Errorf("malformed tree entry in %s", treeHash)
		}
		name := string(body[modeEnd+1 : modeEnd+1+nameEnd])
		hashStart := modeEnd + 1 + nameEnd + 1
		if hashStart+len(plumbing.ZeroHash) > len(body) {
			return fmt.Errorf("malformed tree entry in %s", treeHash)
		}
		hashSize := len(plumbing.ZeroHash)
		var hash plumbing.Hash
		copy(hash[:], body[hashStart:hashStart+hashSize])
		name = filepath.ToSlash(filepath.Join(prefix, name))
		if mode == filemode.Dir {
			if err := treeFiles(repo, hash, name+"/", out); err != nil {
				return err
			}
		} else {
			out[name] = stashFile{mode: mode, hash: hash}
		}
		body = body[hashStart+len(plumbing.ZeroHash):]
	}
	return nil
}

func modeString(mode filemode.FileMode) string {
	switch mode {
	case filemode.Dir:
		return "40000"
	case filemode.Executable:
		return "100755"
	case filemode.Symlink:
		return "120000"
	default:
		return "100644"
	}
}

func parseTreeMode(text string) filemode.FileMode {
	switch text {
	case "40000":
		return filemode.Dir
	case "100755":
		return filemode.Executable
	case "120000":
		return filemode.Deprecated
	default:
		return filemode.Regular
	}
}

// applyTreeToWorktree writes tree content into the worktree and installs it
// as the index. Files tracked in base but absent from tree are deleted;
// files absent from base (untracked) are never touched.
func applyTreeToWorktree(repo *ggit.Repository, treeHash, baseHash plumbing.Hash, repoPath string) error {
	files := map[string]stashFile{}
	if err := treeFiles(repo, treeHash, "", files); err != nil {
		return err
	}
	base := map[string]stashFile{}
	if err := treeFiles(repo, baseHash, "", base); err != nil {
		return err
	}
	ordered := make([]treeFile, 0, len(files))
	for path, file := range files {
		blob, err := readBlob(repo, file.hash)
		if err != nil {
			return fmt.Errorf("read blob for %q: %w", path, err)
		}
		destination := filepath.Join(repoPath, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(destination, blob, 0o644); err != nil {
			return err
		}
		ordered = append(ordered, treeFile{path: path, stashFile: file})
	}
	for path := range base {
		if _, ok := files[path]; !ok {
			if err := os.Remove(filepath.Join(repoPath, filepath.FromSlash(path))); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	idx := &index.Index{Version: 2}
	for _, entry := range ordered {
		idx.Entries = append(idx.Entries, &index.Entry{Name: entry.path, Hash: entry.hash, Mode: entry.mode})
	}
	return repo.Storer.SetIndex(idx)
}

type treeFile struct {
	path string
	stashFile
}

func readBlob(repo *ggit.Repository, hash plumbing.Hash) ([]byte, error) {
	object, err := repo.Storer.EncodedObject(plumbing.BlobObject, hash)
	if err != nil {
		return nil, fmt.Errorf("read blob %s: %w", hash, err)
	}
	reader, err := object.Reader()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return io.ReadAll(reader)
}

// deleteReference removes a reference when the storage supports it,
// falling back to a zero-hash reference otherwise.
func deleteReference(repo *ggit.Repository, name string) error {
	type referenceRemover interface {
		RemoveReference(plumbing.ReferenceName) error
	}
	if remover, ok := repo.Storer.(referenceRemover); ok {
		return remover.RemoveReference(plumbing.ReferenceName(name))
	}
	return repo.Storer.SetReference(plumbing.NewHashReference(plumbing.ReferenceName(name), plumbing.ZeroHash))
}
