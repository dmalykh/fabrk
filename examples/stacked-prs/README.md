# stacked-prs

An issue that is blocked by another one does not wait for a merge: Claude builds it on top of the PR of the other issue. When that PR changes or is merged, the PRs above it move by themselves.

```
main ← issue-11 (PR 21) ← issue-12 (PR 22) ← issue-13 (no PR yet, starts next)
```

fabrk knows nothing about stacks. The trigger is a script that looks at the issues and PRs and gives each issue its place:

| Field | Meaning |
|---|---|
| `branch` | `issue-<number>`, always |
| `waits_for` | Why it cannot start yet, for example `#11 has no PR yet`. Empty when it can. The screen shows it |
| `base`, `base_sha` | The branch it belongs on, and its last commit: the PR of the one open issue that blocks it, or else the default branch |
| `pr`, `pr_base` | Number of its open PR or 0, and the branch that this PR has on GitHub |
| `stands_on`, `stands_at` | Where its commits really are, from a hidden line in the description of the PR |
| `moved` | The two differ, so the PR needs a rebase |

- `implement` runs `implement.sh`: a worktree on `base`, Claude, a push and a PR.
- `restack` runs `restack.sh`: `git rebase --onto` the new place, a push, and a change of the base on GitHub. When there are conflicts, Claude solves them.

## To use it

1. Copy this directory to `~/fabrk/stacked-prs`, or change the paths of the two scripts in `fabrk.hcl`.
2. Clone the repo a second time, only for fabrk, and set `repo` and `checkout` at the top of `fabrk.hcl`. The scripts work in worktrees of it.
3. Put `writer_token` into `secret.vars` with mode 0600. `git push` in the clone must work without a question, for example after `gh auth setup-git`.
4. Install `jq` and `gh`, and log in with `claude`. In `implement.sh`, allow the tools that your repo needs.
5. On GitHub, say what an issue is blocked by, and give the label `ready` to all that may be built.
6. Run `fabrk add ~/fabrk/stacked-prs`, then `fabrk validate`, `fabrk plan` and `fabrk start`.

## Good to know

- **Merge from the bottom.** Then the issue of the merged PR is closed, the next PR moves to the default branch, and its diff has only its own commits, also after a squash merge.
- **Let GitHub delete merged branches,** with its button or the setting of the repo. When something else deletes the branch below, GitHub closes the PR above.
- **An issue with two open blockers waits** until at most one is left, because a stack is a line. The same goes for a blocker in another repo and for one whose PR is a draft.
- **A rebase replaces the commits of the PR.** Do not work on such a branch by hand while `restack` can run, or take the issue out with `fabrk skip`. When somebody pushed in the meantime, the push of the script is refused and nothing is lost.
- **PRs that the scripts did not open** are never moved. Another issue can stand on them when their branch has the right name.
- **Reviews** are not here. Add the rules `review` and `answer-review` of [github-flow](../github-flow) with a `github` trigger for the PRs.
