# simple

Every open issue with the label `ready` gets one Claude session.

1. Copy `fabrk.hcl` into its own directory, outside your repositories.
2. Replace `OWNER` and `REPO`. The `workdir` must exist.
3. Run `fabrk check`, then `fabrk dry`, then `fabrk run`.

`claude -p` cannot ask for permissions. Give it what it needs in the Claude settings of the repository.
