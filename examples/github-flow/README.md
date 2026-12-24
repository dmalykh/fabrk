# github-flow

From an issue to a merged PR, with two GitHub accounts:

1. An issue gets the label `ready` and is not blocked: the writer opens a session and builds it.
2. The PR is ready: the reviewer reviews every new commit once. "Update branch" does not count.
3. Comments wait or CI is red: the writer fixes it.
4. A person merges. The issue is closed.

To use it:

1. Copy this directory, outside your repositories.
2. Change the three defaults at the top of `fabrk.hcl`: `owner`, `writer`, `reviewer`.
3. Log in with both accounts (`gh auth login`) and change the names in the two `gh auth token` commands. Without `gh`, remove the commands and put the tokens into `secret.vars` with mode 0600:

   ```
   writer_token   = "..."
   reviewer_token = "..."
   ```

4. Replace the skill names (`/chris:do` and others) and the paths in `workdir` with your own.
5. `implement` opens a terminal with Herdr (`hc`). For another terminal, change `run` and `stop`. The command in `run` must live as long as the session.
6. Run `fabrk add <the directory>`, then `fabrk validate`, `fabrk plan` and `fabrk start`. `fabrk` shows what happens.

The PR must say `Closes #<issue>` and target the default branch, because GitHub links the two only then.

The fields that `when` uses come from the `github` driver: [all fields](../../docs/github.md).
