package com.homegrownsw.hammock.client

import hammock.v1.Hammock.AgentState
import hammock.v1.Hammock.Group
import hammock.v1.Hammock.Pane
import hammock.v1.Hammock.PullRequestChecks
import hammock.v1.Hammock.Tab
import hammock.v1.Hammock.TabGit

/**
 * Git worktrees (the daemon's worktrees.go): a tab knows its branch and the
 * branch's pull request, and once that's merged, Remove Worktree is offered
 * for a tab in a linked worktree.
 */

private val worktreeNames = Regex("[A-Za-z0-9][A-Za-z0-9._/-]*")

/** Whether [name] can be a new worktree's (and its branch's): the daemon's rule (checkWorktreeName), so a sheet can say before it's refused. */
fun canNameWorktree(name: String): Boolean =
    worktreeNames.matches(name) && name.length <= 100 && ".." !in name && "//" !in name && !name.endsWith("/") && !name.endsWith(".lock")

/** Remove Worktree is offered for [tab] in [g]: its branch was merged a while ago, on one of your computers (not a Group shared with you). */
fun canRemoveWorktree(tab: Tab, g: Group?): Boolean =
    tab.hasGit() && tab.git.removable && g != null && !g.offline && (!g.isRemote || g.isOnLinkedComputer)

/** The worktree's folder's name ("pricing"). */
val TabGit.worktreeName: String get() = worktree.trimEnd('/').substringAfterLast('/')

/** Whether the tab shows a git mark: a linked worktree, or a pull request. */
val TabGit.shown: Boolean get() = worktree.isNotEmpty() || (hasPr() && pr.number > 0)

/** Its open pull request's checks, if it has any. */
val TabGit.checks: PullRequestChecks? get() = if (hasPr() && pr.number > 0 && pr.hasChecks()) pr.checks else null

/** "2 checks failing: lint, test", "3 checks running", "Checks passing". */
val PullRequestChecks.summary: String? get() {
    fun count(n: Int) = if (n == 1) "1 check" else "$n checks"
    return when (state) {
        PullRequestChecks.State.STATE_FAILING -> {
            val names = failingList.map { it.name }
            val more = failed - names.size
            "${count(failed)} failing" + (if (names.isEmpty()) "" else ": " + names.joinToString(", ") + (if (more > 0) " and $more more" else ""))
        }
        PullRequestChecks.State.STATE_RUNNING -> "${count(running)} running"
        PullRequestChecks.State.STATE_PASSING -> "Checks passing"
        else -> null
    }
}

/**
 * The agent in [tab] of [g] that its pull request's failing checks go to (the one its row stands for, else the focused
 * one, else the first), while some fail: null without one, or in a Group shared with you.
 */
fun Workspace.failuresAgent(tab: Tab, g: Group): Pane? {
    if (!tab.hasGit() || tab.git.checks?.state != PullRequestChecks.State.STATE_FAILING || g.offline || (g.isRemote && !g.isOnLinkedComputer)) return null
    val agents = panes(tab).filter { it.hasAgent() && it.agent.harness.isNotEmpty() && !it.exited && it.agent.state != AgentState.AGENT_STATE_EXITED }
    val shown = shownAgentPane(tab)?.id
    return agents.firstOrNull { it.id == shown } ?: agents.firstOrNull { it.id == tab.focusedPaneId } ?: agents.firstOrNull()
}

/** The tab's git state in words: "Worktree on pricing · Pull request #42, open · 2 checks failing: lint, test". */
val TabGit.summary: String get() = listOfNotNull(
    when {
        branch.isNotEmpty() -> (if (worktree.isEmpty()) "On " else if (jj) "Workspace on " else "Worktree on ") + branch
        worktree.isNotEmpty() -> (if (jj) "Workspace " else "Worktree ") + worktreeName // (a jj workspace is on no branch)
        else -> null
    },
    if (hasPr() && pr.number > 0) "Pull request #${pr.number}, ${pr.state}" + (if (pr.title.isEmpty()) "" else ": ${pr.title}") else null,
    checks?.summary,
).joinToString(" · ")

/** What Remove Worktree's confirmation says. [canRemove] false: uncommitted changes the repository's own command won't drop, so nothing to confirm. */
data class WorktreeQuestion(val title: String, val message: String, val canRemove: Boolean)

/** Remove Worktree's confirmation: the command that runs, what closes, what's lost ([busy]: what closing its tabs stops). */
fun removeWorktreeQuestion(git: TabGit, busy: String? = null): WorktreeQuestion {
    if (git.needsClean) return WorktreeQuestion("“${git.worktreeName}” has uncommitted changes",
        "Commit or discard them first: ${git.removeWith} won't remove it with them.", false)
    val lines = mutableListOf((if (git.pr.state == "closed") "Its pull request was closed." else "Its branch is merged.") + " The tabs in it close.")
    if (git.dirty) lines += "It has uncommitted changes, which are lost."
    if (busy != null) lines += busy
    lines += "Runs: ${git.removeWith}"
    return WorktreeQuestion("Remove the worktree “${git.worktreeName}”?", lines.joinToString("\n\n"), true)
}

/** The tab's pull request's page, to open or copy. */
val TabGit.pullRequestURL: String? get() = if (hasPr()) pr.url.takeIf { it.startsWith("https://") || it.startsWith("http://") } else null
