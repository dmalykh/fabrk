# epics

Assign one epic to the bot, and fabrk builds all of its sub-issues in their order. Nobody assigns the sub-issues, and no AI chooses them.

- **Which ones:** a sub-issue without an assignee belongs to whoever has the epic. One that is assigned to a person stays with that person.
- **In which order:** a sub-issue starts when nothing blocks it (`blocked_by`) and everything above it in the list of the epic is closed (`open_before`). A step for a person holds up what comes after it until the person closes it.
- **When the next one starts:** when the issue before it is closed. GitHub does that when a PR that says `Closes #<issue>` is merged into the default branch. This example does not merge: see [github-flow](../github-flow) for reviews.
- **New sub-issues** are found by the next poll.

If your epics have "blocked by" links, remove `length(item.open_before) == 0` from `when`. Sub-issues that do not depend on each other are then built at the same time.

To use it:

1. Copy this directory, outside your repositories.
2. Change the three defaults at the top of `fabrk.hcl`, and the name in `gh auth token`.
3. Run `fabrk add <the directory>`, then `fabrk validate`, `fabrk plan` and `fabrk start`. `fabrk plan` shows what would start.

Only the direct parent of an issue counts: in an epic with sub-issues that have sub-issues again, assign the level in the middle too.

For a project in Linear, see [Build a whole project](../../docs/linear.md#build-a-whole-project).
