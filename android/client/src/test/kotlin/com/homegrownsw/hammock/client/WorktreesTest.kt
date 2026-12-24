package com.homegrownsw.hammock.client

import hammock.v1.Hammock.Group
import hammock.v1.Hammock.PullRequest
import hammock.v1.Hammock.Role
import hammock.v1.Hammock.Tab
import hammock.v1.Hammock.TabGit
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** Remove Worktree is offered once the daemon says so, only on your own computers; the mark says what the branch is. */
class WorktreesTest {
    private val merged = TabGit.newBuilder().setBranch("pricing").setWorktree("/Users/me/Developer/app/.claude/worktrees/pricing")
        .setPr(PullRequest.newBuilder().setNumber(42).setState("merged")).setDone(true)

    @Test fun offeredOnceRemovable() {
        val mine = Group.getDefaultInstance()
        assertFalse(canRemoveWorktree(Tab.newBuilder().setGit(merged).build(), mine))
        val tab = Tab.newBuilder().setGit(merged.clone().setRemovable(true)).build()
        assertTrue(canRemoveWorktree(tab, mine))
        assertTrue(canRemoveWorktree(tab, Group.newBuilder().setHostUserId("u").setMyRole(Role.ROLE_OWNER).build()))
        assertFalse("a Group shared with you", canRemoveWorktree(tab, Group.newBuilder().setHostUserId("u").setMyRole(Role.ROLE_DRIVER).build()))
        assertFalse(canRemoveWorktree(tab, null))
    }

    @Test fun names() {
        for (n in listOf("fix-login", "me/fix.login_2", "7")) assertTrue(n, canNameWorktree(n))
        for (n in listOf("", "fix login", "-x", "/x", "x/", "a..b", "a//b", "x.lock", "café", "x\n", "a".repeat(101))) assertFalse(n, canNameWorktree(n))
    }

    @Test fun inWords() {
        val g = merged.build()
        assertTrue(g.shown)
        assertEquals("pricing", g.worktreeName)
        assertEquals("Worktree on pricing · Pull request #42, merged", g.summary)
        assertEquals("Workspace pricing", TabGit.newBuilder().setWorktree(g.worktree).setJj(true).build().summary)
        val q = removeWorktreeQuestion(g.toBuilder().setRemoveWith("git worktree remove x").build())
        assertEquals("Remove the worktree “pricing”?", q.title)
        assertEquals("Its branch is merged. The tabs in it close.\n\nRuns: git worktree remove x", q.message)
        assertTrue(q.canRemove)
        assertFalse("its own command won't drop changes", removeWorktreeQuestion(g.toBuilder().setDirty(true).setNeedsClean(true).build()).canRemove)
        assertFalse(TabGit.newBuilder().setBranch("main").build().shown)
    }

    @Test fun pullRequestToOpen() {
        assertNull(merged.build().pullRequestURL)
        assertNull(TabGit.newBuilder().setBranch("main").build().pullRequestURL)
        val url = "https://github.com/acme/widgets/pull/42"
        assertEquals(url, merged.clone().setPr(PullRequest.newBuilder().setNumber(42).setUrl(url)).build().pullRequestURL)
        assertNull("a page only", merged.clone().setPr(PullRequest.newBuilder().setNumber(42).setUrl("intent:x")).build().pullRequestURL)
    }
}
