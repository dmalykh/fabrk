# consensus

Three models answer the same question, and a fourth run forms the consensus:

1. `triage`: Claude reads an issue with the label `question`, writes the question down and says if it needs a consensus.
2. `ask`: Claude, Antigravity and a model of DeepInfra get the question at the same time. This is one rule with [`for_each`](../../docs/configuration.md#for_each).
3. `decide`: when all of them answered or gave up, and at least two answered, Claude compares the answers and comments on the issue.

A rule reads what another one printed with [`runs`](../../docs/configuration.md#runs) in a condition, and from the file `$FABRK_RUNS` in a command.

To use it:

1. Copy this directory to `~/fabrk/consensus`, or change the path of `deepinfra.sh`.
2. Change `repo` and `workdir` at the top of `fabrk.hcl`.
3. Put the key into `secret.vars` with mode 0600: `deepinfra_key = "..."`.
4. Install `jq`, and log in with `gh`, `claude` and `agy`.
5. Run `fabrk add ~/fabrk/consensus`, then `fabrk validate`, `fabrk plan` and `fabrk start`.

For another model, add a line to `for_each`. All entries share one identity, so all of them get the DeepInfra key. When that is not acceptable, make DeepInfra a rule of its own and use both in `decide`.

The issue text reaches the models. In a public repo, filter the issues by author.
