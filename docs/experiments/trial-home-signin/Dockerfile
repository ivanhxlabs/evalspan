FROM node:24.14.1-bookworm
RUN apt-get update -qq && apt-get install -y -qq zsh python3 openssl >/dev/null
RUN npm i -g --silent @anthropic-ai/claude-code@2.1.348 @earendil-works/pi-coding-agent@1.10.0
RUN useradd -m -s /usr/bin/zsh trial
