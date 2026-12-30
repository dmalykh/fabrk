# slack-review

People post links to PRs in a Slack channel. Claude reviews each one and approves it, comments on it, or asks a person in the same channel:

1. The trigger `links` runs `slack.sh links`. It gives every PR that somebody linked in the channel in the last seven days.
2. `review` runs `review.sh`: Claude reads the diff and gives a verdict, and the script posts the review for exactly that commit.
3. When Claude cannot decide, its question goes to the channel and mentions one person. Their reply in the thread is the answer, and the review runs again with it. A reminder follows after 2 and after 24 hours.
4. `mark` puts ✅ or 💬 on the message.

fabrk knows nothing about Slack. The trigger, the [channel](../../docs/channels.md#with-commands) and the rules are commands.

## To use it

1. Create a Slack app for your workspace with a bot token and the scopes `channels:history` (`groups:history` for a private channel), `chat:write` and `reactions:write`. Invite the bot to the channel.
2. Copy this directory, for example to `~/fabrk/slack-review`, and change the three variables at the top of `fabrk.hcl`: the owner of the repos on GitHub, the id of the channel, and the member id of the person who answers.
3. Put `slack_token` and `reviewer_token` into `secret.vars` with mode 0600. The second is a GitHub token of the account that reviews. It cannot approve its own PRs.
4. Install `jq`, `curl` and `gh`, and log in with `claude`.
5. Run `fabrk validate <the directory>` and `fabrk plan <the directory>`. The plan shows which PRs would get a review now.
6. `fabrk done --all <the directory>` leaves out the PRs that are already in the channel.
7. `fabrk add <the directory>`, then `fabrk start`.

## Good to know

- **Another review:** post the link again. New commits alone start nothing, and an approval stays valid on GitHub unless the repo dismisses it.
- **Replies in threads** are not searched for links, and neither are messages of bots.
- **The agent cannot approve anything itself.** It has no GitHub token and no permissions. But the text of a PR can still try to talk it into an approval. When that is a risk, change `APPROVE` in `review.sh` to `COMMENT` and let a person approve.
- **It sees only the diff.** For a review with the whole code, replace the `claude` command in `review.sh` by your own.
- **A large PR** has no diff on GitHub. The review then fails, and the person hears of it.
- **The limit** is 20 dollars a day for all reviews, see [`max_usage_per_day`](../../docs/configuration.md#max_usage_per_day).
