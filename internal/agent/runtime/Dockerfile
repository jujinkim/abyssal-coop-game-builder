FROM node:22-bookworm-slim@sha256:c88745c2d38bc82ba20d2bdfdb18423b1d2b8968dbcfc6dbae140044ed14b31e
ENV NODE_ENV=production DISABLE_AUTOUPDATER=1 CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 DO_NOT_TRACK=1
RUN npm install -g --no-audit --no-fund @openai/codex@0.180.0 @anthropic-ai/claude-code@2.1.358 && npm cache clean --force && codex --version && claude --version
COPY . /opt/acogb/
RUN chmod -R a+rX /opt/acogb
WORKDIR /work
USER node
ENTRYPOINT ["node", "/opt/acogb/relay.mjs"]
