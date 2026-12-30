# Abyssal Co-op Game Builder · ACOGB

[한국어](../README.md) · [Downloads](https://github.com/jujinkim/abyssal-coop-game-builder/releases) · [Privacy](privacy.md#en) · [Development](extensions.md)

A group chat can keep building the same game. Participants talk about lunch, complain about work or ask for a boss fight. A future version might turn the cafeteria into a boss arena. The agent reads the current source and design, combines ideas from the latest collection, runs tests and checks the rules before publishing each update.

**This is an alpha.** The integration tests use simulated chats and model responses, real isolated CLI processes, local Git and local Cloudflare runtimes. Live chats, paid inference, production hosting, operating system sign-in services and native macOS and Windows execution still require field testing. Keep the server computer powered on. Public games and external API charges are possible once enabled.

## Install

1. Open [Releases](https://github.com/jujinkim/abyssal-coop-game-builder/releases), expand **Assets** and download `SHA256SUMS` and one archive. Choose `windows`, `darwin` (macOS) or `linux`. Use `amd64` for Intel/AMD x64 and `arm64` for Apple Silicon or ARM64. Compare the matching SHA-256 using PowerShell `Get-FileHash`, macOS `shasum -a 256` or Linux `sha256sum`. These builds are unsigned.
2. Extract into a permanent directory. Run `acogb.exe` on Windows or `./acogb` on macOS and Linux. Select English in the upper-right corner. The local UI is embedded. For a headless server, run `./acogb url` and forward the printed port to the same local port over SSH. Never share the management URL or publish that port.
3. Install [Git](https://git-scm.com/downloads), [Docker](https://docs.docker.com/get-started/get-docker/) with Linux containers and [Node.js](https://nodejs.org/en/download). Install the tested Wrangler CLI with `npm install -g wrangler@4.177.0`. Restart ACOGB after changing PATH.
4. Choose Codex or Claude Code, save a dedicated [OpenAI](https://platform.openai.com/api-keys) or [Anthropic](https://platform.claude.com/settings/keys) API key, then **Prepare runner**. This builds a local image containing both CLIs. Existing personal CLI sessions are detected for information only. The host authenticates model calls. Containers run without network access. Set spending limits at each provider. Model and effort are optional.

## Connect one or both platforms

**Discord.** An existing server with a dedicated private text channel works. Use an account allowed to install server apps. In the [Developer Portal](https://discord.com/developers/applications), choose **New Application**, then **Bot → Privileged Gateway Intents → Message Content Intent** and save. Obtain the bot token under **Bot**, enter it only in the local bot token field and choose **Save and verify → Invite bot**. Resetting a token invalidates the old one. Leave the Interactions Endpoint URL blank.

If **Default Install Settings** is hidden, open **Installation → Installation Contexts**, turn on **Guild Install**, then choose **Discord Provided Link** in **Install Link**. The [Discord setup guide](https://docs.discord.com/developers/quick-start/getting-started#setting-up-an-install-link) describes the menu. Select `bot` under Guild Install and request View Channels and Send Messages. The alternative in the wizard uses the numeric **General Information → Application ID** to create an invite with permission value `3072`. In the private channel, grant the bot **View Channel** and **Send Messages**. Limit access to unrelated channels separately. Administrator is unnecessary.

**Telegram.** Use [BotFather](https://t.me/BotFather) to create a dedicated bot with `/newbot`. Verify the token locally. Add the bot to a dedicated group as an administrator for [member checks](https://core.telegram.org/bots/api#getchatmember). Avoid other webhook or polling consumers. Enable collection only if the use is permitted under [Telegram content terms](https://telegram.org/tos/content-licensing) and [bot terms](https://telegram.org/tos/bot-developers). Publish an operator-specific privacy notice. Each participant must opt in for each group.

## Hosting and access

1. Register a `workers.dev` subdomain under Cloudflare **Workers & Pages**. In the wizard, use Wrangler login or a scoped API token with account lookup, Workers Scripts and D1 access. Select the intended account.
2. Enter the Discord application ID and OAuth2 client secret, or Telegram Web Login credentials from BotFather. Select **Provision Cloudflare** to create or update a D1 database, a dashboard Worker and a separate scheduled monitor. Bot credentials are copied to Worker Secrets. Repeat this after rotating credentials.
3. Register the exact displayed URL ending in `/api/callback/discord` under **OAuth2 → Redirects** or the Telegram origin and `/api/callback/telegram` URL under **Web Login → Allowed URLs**. Members sign in to the dashboard. The games are public by default.
4. Create a room. Choose **Pair chat** and send the displayed `!link` or `/link` command in the intended chat within five minutes. **Saving grants the sender bot administrator privileges across rooms.** Use your own account and check the channel before saving. Add an optional room owner by platform and user ID. Name the first game and set its rules.
5. Run **Test connections**, choose whether to start at sign-in and select **Start server**. The dashboard can now send a consent notice. Select **Join** in chat and post an idea. The first game begins after the first non-empty collection. Check the play link, then suggest a change for the next interval.

For a self-hosted game select **Private server + Cloudflare Tunnel**, provide a public hostname and a dedicated loopback port, and separately route a named Tunnel to `http://127.0.0.1:PORT`. Keep `cloudflared` running. Verify the public URL yourself. Optional GitHub backups require an existing private repository, `gh auth login` and SSH write access. Enter `owner/repository` in the project settings.

## Operate

- Use `!help`, `!status`, `!join` and `!leave` on Discord. Use `/` on Telegram. Withdrawal removes pending contributions. Already published changes remain.
- Put `[Game Name]` anywhere in a message. Untagged messages go to the default project when everyday conversation is enabled. Unknown tags are rejected. Defaults are 20 minutes, 10 recent messages per user, 500 characters per message and image analysis off. Image analysis extracts color, brightness and aspect only.
- Owners can use `!create Orchard | One-button controls`, `!pause Orchard`, `!resume Orchard`, `!default Orchard`, `!rules Orchard | Short rounds` and `!settings Orchard | 40 8 300 0 1`. The last five values are minutes, message count, length, everyday chat and image analysis.
- One vote counts per platform account. The last selection wins for that person. Each job can wait up to 180 seconds across questions. The recommendation resolves silence, delivery errors and tied leaders when applicable.
- Use **Updates → Versions → Restore version** to queue an earlier source revision. Restore rechecks current rules and does not rewind multiplayer data. Local administrators can choose **Game settings → Export ZIP**.
- The host sends state every 30 seconds. The independent monitor checks every minute and alerts on the first check after 90 seconds without a heartbeat. Intentional stops can trigger alerts.
- Use `acogb status`, `acogb stop` and `acogb service install|status|remove`. The default data root is `ACOGB` in your OS user configuration directory. Stop the host before backing up the directory, including `master.key`, the database, repositories and game data. Keep it private. Uninstalling the host leaves cloud resources intact.

## Build from source

Use Go 1.26.12 and Node.js 22.20 with npm. Run `npm ci`, `npm run build:go`, `npm run check` and `go test ./...`. See [verification](verification.md) for opt-in container, browser and Worker tests. The [MIT license](../LICENSE) covers ACOGB. Game licenses and repository visibility are separate decisions.
