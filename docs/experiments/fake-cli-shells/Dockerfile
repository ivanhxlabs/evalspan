FROM node:24.14.1-bookworm
RUN apt-get update -qq && apt-get install -y -qq zsh >/dev/null
RUN npm i -g --silent @openai/codex@0.177.4 @anthropic-ai/claude-code@2.1.348 @earendil-works/pi-coding-agent@1.10.0
