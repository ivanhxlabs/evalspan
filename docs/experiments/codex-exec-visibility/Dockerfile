FROM node:24.14.1-bookworm
RUN apt-get update -qq && apt-get install -y -qq zsh bubblewrap python3 ripgrep >/dev/null
RUN npm i -g --silent @openai/codex@0.177.4
RUN useradd -m -s /usr/bin/zsh trial
