#!/bin/bash
# Everything that talks to Slack: links, ask, answers and react.
set -euo pipefail

# Calls a method of the Slack API, and fails when Slack says no: slack <method> <curl arguments>
slack() {
  local method="$1"
  shift
  curl -sS --fail --max-time 30 -H @<(echo "Authorization: Bearer $SLACK_TOKEN") "$@" "https://slack.com/api/$method" |
    jq -e --arg method "$method" 'if .ok then . else error("Slack, \($method): \(.error)") end'
}

# Prints all messages of a method, one per line: messages <method> <curl arguments>
messages() {
  local cursor="" page
  while true; do
    page="$(slack "$@" -G -d "channel=$SLACK_CHANNEL" -d limit=200 --data-urlencode "cursor=$cursor")"
    jq -c '.messages[]' <<<"$page"
    cursor="$(jq -r '.response_metadata.next_cursor // ""' <<<"$page")"
    [ -n "$cursor" ] || break
  done
}

post() {
  slack chat.postMessage -H "Content-Type: application/json; charset=utf-8" --data-binary @-
}

case "$1" in
  # The trigger: one item for each linked PR. The newest message with the link counts.
  links)
    messages conversations.history -d "oldest=$(($(date +%s) - 7 * 24 * 3600))" |
      jq -s '[.[]
        | select(.bot_id == null)
        | {ts, user, text: (.text // "")} as $message
        | $message.text
        | capture("(?<url>https://github\\.com/(?<owner>[\\w.-]+)/(?<repo>[\\w.-]+)/pull/(?<number>[0-9]+))"; "g")
        | . + $message]
        | group_by(.url) | map(max_by(.ts | tonumber))'
    ;;

  # The channel: sends one question, or a reminder in the thread of the question. It prints which message that was.
  ask)
    jq --arg channel "$SLACK_CHANNEL" --arg person "$SLACK_PERSON" '
      def escaped: gsub("&"; "&amp;") | gsub("<"; "&lt;") | gsub(">"; "&gt;");
      if .reminder then {$channel, thread_ts: .sent, text: "<@\($person)> this still waits for your answer."}
      else {$channel, text: "<@\($person)> *\(.name | escaped)* \(.url // "")\n\(.question | escaped)\n_Answer in this thread._"} end' |
      post | jq -r .ts
    ;;

  # The channel: prints what the person wrote in the threads. Nobody else can answer.
  answers)
    jq -c '.[] | select(.sent != "")' | while read -r question; do
      messages conversations.replies -d "ts=$(jq -r .sent <<<"$question")" |
        jq -s --arg person "$SLACK_PERSON" --argjson question "$question" '
          [.[] | select(.user == $person and .ts != $question.sent) | .text // ""] | join("\n")
          | gsub("&lt;"; "<") | gsub("&gt;"; ">") | gsub("&amp;"; "&")
          | select(. != "") | {id: $question.id, answer: .}'
    done
    ;;

  # Adds an emoji to a message: react <ts> <emoji>. It may be there already, after a retry.
  react)
    curl -sS --fail --max-time 30 -H @<(echo "Authorization: Bearer $SLACK_TOKEN") \
      -d "channel=$SLACK_CHANNEL" -d "timestamp=$2" -d "name=$3" https://slack.com/api/reactions.add |
      jq -e 'if .ok or .error == "already_reacted" then true else error("Slack, reactions.add: \(.error)") end'
    ;;
esac
