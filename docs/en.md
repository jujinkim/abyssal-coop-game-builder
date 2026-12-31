# Abyssal Co-op Game Builder · ACOGB

[한국어](../README.md) · [Downloads](https://github.com/jujinkim/abyssal-coop-game-builder/releases) · [Privacy](privacy.md#en) · [Development](extensions.md) · [Requirements](requirements.md#english)

A group chat can keep building the same game. Participants talk about lunch, complain about work or ask for a boss fight. A future version might turn the cafeteria into a boss arena. The agent reads the current source and design, combines ideas from the latest collection, runs tests and checks the rules before publishing each update.

**This is an alpha.** The integration tests use simulated chats and model responses, real isolated CLI processes, local Git and local Cloudflare runtimes. Live chats, paid inference, production hosting, operating system sign-in services and native macOS and Windows execution still require field testing. Keep the server computer powered on. Public games and external API charges are possible once enabled.

## Install

1. Open [Releases](https://github.com/jujinkim/abyssal-coop-game-builder/releases), expand **Assets** and download `SHA256SUMS` and one archive. Choose `windows`, `darwin` (macOS) or `linux`. Use `amd64` for Intel/AMD x64 and `arm64` for Apple Silicon or ARM64. Compare the matching SHA-256 using PowerShell `Get-FileHash`, macOS `shasum -a 256` or Linux `sha256sum`. These builds are unsigned.
2. Extract into a permanent directory. Run `acogb.exe` on Windows or `./acogb` on macOS and Linux. Select English in the upper-right corner. The local UI is embedded. For a headless server, run `./acogb url` and forward the printed port to the same local port over SSH. Never share the management URL or publish that port.
3. Install [Git](https://git-scm.com/downloads), [Docker](https://docs.docker.com/get-started/get-docker/) with Linux containers and [Node.js](https://nodejs.org/en/download). Install the tested Wrangler CLI with `npm install -g wrangler@4.177.0`. Restart ACOGB after changing PATH.
4. Choose Codex or Claude Code, save a dedicated [OpenAI](https://platform.openai.com/api-keys) or [Anthropic](https://platform.claude.com/settings/keys) API key, then **Prepare runner**. This builds a local image containing both CLIs. Existing personal CLI sessions are detected for information only. The host authenticates model calls. Containers run without network access. Set spending limits at each provider. Model and effort are optional.

## Terminal setup

Use a [source build](#build-from-source) for these commands. The `v0.1.0-alpha.1` archives predate this feature. From the repository, run `./bin/acogb init --lang en`. From an extracted directory, use `./acogb` or `.\acogb.exe` instead. The `setup` alias accepts the same options.

| Command | Result |
| --- | --- |
| `acogb init` | Check credentials and link one chat, then finish setup in the Cloudflare dashboard. |
| `acogb init --start room` | Name the room in the terminal and begin opt-in text collection. Select a range later. |
| `acogb init --start game` | Name both the room and its first game. Development starts after the first collection with messages. |
| `acogb init --local` | Verify the AI and bot credentials, then continue at Cloudflare account setup in the local console. |
| `acogb init --cancel` | Revoke a pending handoff. Saved keys and cloud resources remain. |

1. Install Git and Wrangler for cloud setup. You can connect the room before installing Docker. Select one agent and one chat platform. Enter credentials only at hidden prompts. Press Enter to keep a stored key. Enter `:local` to continue in the local console.
2. Follow the printed invite link. Discord's application ID is detected from the bot. Grant the bot access to the chosen private channel.
3. Use an existing Wrangler login, run `wrangler login` in another terminal, or supply a scoped API token. Choose the Cloudflare account if prompted. Enter the OAuth client secret and, for Telegram, the Web Login client ID.
4. Confirm deployment of the two Workers and D1 database. Charges may apply. Register the exact callback shown, using the settings below. Send the five-minute link command in the target chat yourself and confirm the channel ID.
5. By default, open the dashboard from any browser and sign in as the account that sent the link command. Only this account with current chat access can finish setup. Choose **Create a game now** or **Set up the room only**. Collection, development and outage notices wait for that choice. Run `init` again to recover a pending link. Keep the daemon running.
6. Send `!join` on Discord or `/join` on Telegram after setup. Each person must opt in. Credentials and hosting settings are managed on the host. Use `--data DIR` before the command to select an existing data directory.

## Connect an external bot

The current source build includes a [local HTTP API](bridge.md#english) and a [Node.js client](../examples/bridge.mjs) for custom bots, including bots you operate on Slack or KakaoTalk. The bot handles platform access and message delivery. You can start with only an external bot using `acogb bridge init "Team" lounge NEW_FILE.json`. Append a game name to create the first project. For an existing room, run `acogb bridge list` and `acogb bridge link ROOM_ID ALIAS NEW_FILE.json`.

Use one key per chat. The bot must verify each sender and their explicit consent. The host accepts `!join` for instructions, `!agree` for consent, `!leave` for withdrawal and `!vote POLL_ID 1` for the first choice. Only the last vote per sender in each external chat counts. Use the local dashboard for external-only rooms. The external API stops with the host.

## Connect Discord or Telegram

**Discord.** An existing server with a dedicated private text channel works. Use an account allowed to install server apps. In the [Developer Portal](https://discord.com/developers/applications), choose **New Application**, then **Bot → Privileged Gateway Intents → Message Content Intent** and save. Obtain the bot token under **Bot**, enter it only in the local bot token field and choose **Save and verify → Invite bot**. Resetting a token invalidates the old one. Leave the Interactions Endpoint URL blank.

If **Default Install Settings** is hidden, open **Installation → Installation Contexts**, turn on **Guild Install**, then choose **Discord Provided Link** in **Install Link**. The [Discord setup guide](https://docs.discord.com/developers/quick-start/getting-started#setting-up-an-install-link) describes the menu. Select `bot` under Guild Install and request View Channels and Send Messages. The alternative in the wizard uses the numeric **General Information → Application ID** to create an invite with permission value `3072`. In the private channel, grant the bot **View Channel** and **Send Messages**. Limit access to unrelated channels separately. Administrator is unnecessary.

**Telegram.** Use [BotFather](https://t.me/BotFather) to create a dedicated bot with `/newbot`. Verify the token locally. Add the bot to a dedicated group as an administrator for [member checks](https://core.telegram.org/bots/api#getchatmember). Avoid other webhook or polling consumers. Enable collection only if the use is permitted under [Telegram content terms](https://telegram.org/tos/content-licensing) and [bot terms](https://telegram.org/tos/bot-developers). Publish an operator-specific privacy notice. Each participant must opt in for each group.

## Hosting and access

1. Register a `workers.dev` subdomain under Cloudflare **Workers & Pages**. In the wizard, use Wrangler login or a scoped API token with account lookup, Workers Scripts and D1 access. Select the intended account.
2. Enter the Discord application ID and OAuth2 client secret, or Telegram Web Login credentials from BotFather. Select **Provision Cloudflare** to create or update a D1 database, a dashboard Worker and a separate scheduled monitor. Discord and Telegram credentials are copied to Worker Secrets. Repeat this after rotating those credentials. External bot keys remain local.
3. Register the exact displayed URL ending in `/api/callback/discord` under **OAuth2 → Redirects** or the Telegram origin and `/api/callback/telegram` URL under **Web Login → Allowed URLs**. Members sign in to the dashboard. The games are public by default.
4. Create a room. Choose **Pair chat** and send the displayed `!link` or `/link` command in the intended chat within five minutes. **Saving grants the sender bot administrator privileges across rooms.** Use your own account and check the channel before saving. Add an optional room owner by platform and user ID. Create the first game or choose **Set up the room only**.
5. Run **Test connections**, choose whether to start at sign-in and select **Start server**. The local dashboard can now send an invitation. Select **Join** in chat and post an idea. For a preconfigured project, development begins after the first non-empty collection.

### Start from collected chat

Room-only setup saves opted-in text on the host, encrypted, up to the latest 10 messages per person every 20 minutes and 500 characters each. No images, AI jobs or prior chat history are included. Use untagged chat while waiting. Withdrawal deletes pending messages.

The room owner or administrator can choose **All so far**, **Last N hours**, **Last N days** or **New messages only**. Counts reflect the latest sync. The host checks original message times when it processes the request. A day is 24 hours and the lower boundary is inclusive. **Start from chat** queues the first job immediately and deletes messages outside the selection. An empty range leaves collection intact. **Start fresh** discards the backlog and waits for new messages. The default interval after launch is 20 minutes.

For a self-hosted game select **Private server + Cloudflare Tunnel**, provide a public hostname and a dedicated loopback port, and separately route a named Tunnel to `http://127.0.0.1:PORT`. Keep `cloudflared` running. Verify the public URL yourself. Optional GitHub backups require an existing private repository, `gh auth login` and SSH write access. Enter `owner/repository` in the project settings.

## Operate

- Use `!help`, `!status`, `!join` and `!leave` on Discord. Use `/` on Telegram. Withdrawal removes pending contributions. Already published changes remain.
- Put `[Game Name]` anywhere in a message. Untagged messages go to the default project when everyday conversation is enabled. Unknown tags are rejected. Defaults are 20 minutes, 10 recent messages per user, 500 characters per message and image analysis off. Image analysis extracts color, brightness and aspect only.
- Owners can use `!create Orchard | One-button controls`, `!pause Orchard`, `!resume Orchard`, `!default Orchard`, `!rules Orchard | Short rounds` and `!settings Orchard | 40 8 300 0 1`. The last five values are minutes, message count, length, everyday chat and image analysis. Pausing a game, a withdrawal, an unlinked chat or turning off everyday chat or images stops the affected model request and vote at once. Usage up to that point may be billed, and the job later restarts from planning. A rule edit does not stop work: the result gets a new review before release.
- Only the last vote counts per Discord or Telegram account, or per sender in each external chat. Each job can wait up to 180 seconds across questions. The recommendation resolves silence, failed delivery to every chat and tied leaders when applicable. If only some chats receive the question, voting continues there.
- When a provider reports a rate limit or overload, the host waits for the time it names and retries up to four times. Without a named time, waits start at 5 seconds and double. A wait over 2 minutes or exhausted credit counts as an agent error immediately. If a response breaks off, the CLI requests it again. A command received just before the break may run twice in the isolated workspace. The broken request may still be billed.
- Use **Updates → Versions → Restore version** to queue an earlier source revision. Restore rechecks current rules and does not rewind multiplayer data. On a private server, a stopped game server restarts on the next visit or health check, at least 10 seconds apart. Multiplayer rooms nobody has joined for 30 days are deleted, except `main`. Local administrators can choose **Game settings → Export ZIP**.
- When configured, the host sends dashboard state every 30 seconds. The record of ended jobs is sent again only when another job ends. It checks its own services every minute and reuses a successful Cloudflare account check for 10 minutes. Deployment `auth` means Cloudflare rejected the login or token, or it cannot access the selected account. `unavailable` means a lost connection, a Cloudflare outage or a game link that does not respond, so the login needs no change. For `wrangler-missing`, install Wrangler, restart ACOGB and update any autostart registration. The independent monitor checks every minute and alerts Discord and Telegram on the first check after 90 seconds without a heartbeat. Intentional stops can trigger alerts.
- You can close the terminal once `open`, `url`, `init` or `bridge init` finishes. Keep it open if running `serve` in the foreground. Use `acogb status`, `acogb stop` and `acogb service install|status|remove`. The default data root is `ACOGB` in your OS user configuration directory. Stop the host before backing up the directory, including `master.key`, the database, repositories and game data. Keep it private. Uninstalling the host leaves cloud resources intact.

### When development is waiting for Docker

Only the host needs Docker. The host checks it at startup and every minute, including while collecting chat for a future game. During handoff, the paired administrator sees the result before any chat notice is sent. After activation, the dashboard and linked chats report new faults, changes in cause and recovery. Unresolved issues appear in collection reports and in `!status` on Discord and external chats or `/status` on Telegram. Failed deliveries are retried per channel.

Run `acogb status` on the host to see the current diagnosis. The local dashboard also has a **Check again** button.

| Diagnosis | Host administrator action |
| --- | --- |
| Docker missing | [Install Docker](https://docs.docker.com/get-docker/) or check PATH. Restart ACOGB after PATH changes and update any autostart registration. |
| Unreachable or timed out | Start Docker Desktop or Docker Engine. Run [`docker info`](https://docs.docker.com/engine/daemon/troubleshoot/) as the account running ACOGB. |
| Access denied | Verify Docker access for that account. See [Linux permissions](https://docs.docker.com/engine/install/linux-postinstall/). |
| Linux containers required | Switch to Linux containers and use a Linux runner image. |
| Runner missing | Click **Prepare runner** in the local dashboard or run `acogb prepare` with the same data directory. Check internet access and disk space if preparation fails. |
| Custom runner missing | Check the tag under **Server setup → AI agents** and make the selected image available locally. |

`init` attempts to build a missing default image when Docker is available. ACOGB never installs Docker or changes OS permissions. Collection continues under the usual opt-in rules. New jobs wait, interrupted jobs restart from retained input after recovery, and withdrawal removes pending material. Repeated model calls may incur charges.

## Updating

Run `acogb stop`, replace the executable and start it again. The host adapts stored data at startup and undoes everything if a step fails. Do not open data that a newer version has used with an older one. Later versions refuse with `newer-data`, in which case install the latest version. `v0.1.0-alpha.1` cannot detect this. If startup fails with `unavailable`, check the code after `start failed` in `daemon.log` in the data directory.

To be able to go back, stop the host and copy the whole data directory before updating. ACOGB makes no copy itself, since that would keep chat after a withdrawal. Delete your copy when you no longer need it.

## Build from source

Use Go 1.26.12 and Node.js 22.20 with npm. Run `npm ci`, `npm run build:go`, `npm run check` and `go test ./...`. See [requirements and state flow](requirements.md#english) for behavior that changes must preserve and [verification](verification.md) for opt-in container, browser and Worker tests. [GitHub Actions](../.github/workflows/ci.yml) runs them on every push and pull request, plus the default Go tests on macOS and Windows, without real accounts or secrets. The [MIT license](../LICENSE) covers ACOGB. Game licenses and repository visibility are separate decisions.
