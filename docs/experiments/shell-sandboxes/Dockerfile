# bare: no sandbox helper installed. nosocat: bubblewrap only. full: what both harnesses document for Linux.
FROM node:24.14.1-bookworm AS bare
RUN apt-get update -qq && apt-get install -y -qq zsh python3 ripgrep >/dev/null
RUN npm i -g --silent @openai/codex@0.177.4 @anthropic-ai/claude-code@2.1.348
RUN useradd -m -s /usr/bin/zsh trial
FROM bare AS nosocat
RUN apt-get install -y -qq bubblewrap >/dev/null
FROM nosocat AS full
RUN apt-get install -y -qq socat >/dev/null
