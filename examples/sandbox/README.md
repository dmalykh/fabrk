# sandbox

A rule whose command runs in a Docker container. The agent sees one directory and the tokens that you name, not your home directory. fabrk itself knows nothing about it: `sandbox.sh` stands in front of the command.

What the container gets:

| | |
|---|---|
| The `workdir` | As `/work`, readable and writable |
| `FABRK_*` | All variables, and the files that they name at the same path |
| `SANDBOX_ENV` | The names of the other variables that it may see, for example `GH_TOKEN` |

To use it:

1. Copy this directory to `~/fabrk/sandbox`, or change `sandbox` in `fabrk.hcl`.
2. Build an image with everything that the agent needs, for example:

   ```dockerfile
   FROM node:22-slim
   RUN apt-get update && apt-get install -y git gh jq && npm install -g @anthropic-ai/claude-code
   ENV HOME=/tmp
   ```

   `docker build -t my-agent .`
3. Change `query` and `workdir`, and put `reviewer_token` and `claude_token` into `secret.vars` with mode 0600. `claude setup-token` makes the second one.
4. Run `fabrk add ~/fabrk/sandbox`, then `fabrk validate`, `fabrk plan` and `fabrk start`.

**`stop` is needed.** The container belongs to Docker and not to fabrk. When fabrk stops a run it ends only the client, and the container could go on while a retry starts.

**What it does not do.** The container still has the network, so an agent can send away what it can read. Give it a token with few rights, and add `--network` or a proxy to `sandbox.sh` when you need more. Files that the agent changes in `workdir` are run by you later, for example a git hook.
