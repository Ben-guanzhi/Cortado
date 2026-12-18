package remoteproto

// Method names for the v0.1 request surface that used to be spelled as raw
// string literals inside internal/remoteserver. They live here so that the
// server whitelist and the client adapters share one source (ADR-0012 §4).
const (
	MethodLSPOpen   = Namespace + "lsp.open"
	MethodLSPChange = Namespace + "lsp.change"
	MethodLSPClose  = Namespace + "lsp.close"

	MethodGitStatus         = Namespace + "git.status"
	MethodGitStage          = Namespace + "git.stage"
	MethodGitCommit         = Namespace + "git.commit"
	MethodGitBranches       = Namespace + "git.branches"
	MethodGitCheckout       = Namespace + "git.checkout"
	MethodGitLog            = Namespace + "git.log"
	MethodGitStashes        = Namespace + "git.stashes"
	MethodGitStash          = Namespace + "git.stash"
	MethodGitStashApply     = Namespace + "git.stashApply"
	MethodGitStashPop       = Namespace + "git.stashPop"
	MethodGitStashDrop      = Namespace + "git.stashDrop"
	MethodGitWorktrees      = Namespace + "git.worktrees"
	MethodGitAddWorktree    = Namespace + "git.addWorktree"
	MethodGitRemoveWorktree = Namespace + "git.removeWorktree"
)

// HandlerMethods returns every request method that must be present in the
// server's whitelist (spec §5). Handshake, shutdown and client.ping are served
// by the protocol core and are deliberately excluded.
func HandlerMethods() []string {
	return []string{
		MethodFileRead, MethodFileWrite, MethodFileList, MethodFileStat,
		MethodLSPRequest, MethodLSPActivate,
		MethodLSPOpen, MethodLSPChange, MethodLSPClose,
		MethodGitStatus, MethodGitStage, MethodGitCommit, MethodGitBranches,
		MethodGitCheckout, MethodGitLog, MethodGitStashes, MethodGitStash,
		MethodGitStashApply, MethodGitStashPop, MethodGitStashDrop,
		MethodGitWorktrees, MethodGitAddWorktree, MethodGitRemoveWorktree,
	}
}

// Notifications returns the server→client notifications (spec §3).
func Notifications() []string {
	return []string{
		NotificationGitProgress, NotificationLSPLog,
		NotificationLSPDiagnostics, NotificationServerExit,
	}
}
