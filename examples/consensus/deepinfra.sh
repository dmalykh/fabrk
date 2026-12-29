#!/bin/bash
# Asks a model of DeepInfra. The question comes on stdin, the name of the model is the argument.
set -euo pipefail
jq -Rs --arg model "$1" '{model: $model, messages: [{role: "user", content: .}]}' |
  curl -sS --fail -H @<(echo "Authorization: Bearer $DEEPINFRA_API_KEY") -H "Content-Type: application/json" \
    --data-binary @- https://api.deepinfra.com/v1/openai/chat/completions |
  jq -er '.choices[0].message.content'
