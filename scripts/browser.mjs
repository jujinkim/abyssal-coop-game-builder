import { chromium } from '@playwright/test';
import { AxeBuilder } from '@axe-core/playwright';
import { mkdir, mkdtemp, rm, readFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { setTimeout as delay } from 'node:timers/promises';
import assert from 'node:assert/strict';
import { join } from 'node:path';

const dir = await mkdtemp(join(tmpdir(), 'acogb-ui-'));
const shots = 'test-results';
await mkdir(shots, { recursive: true });
const issues = [];
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
let server;
const start = async (root = dir) => {
  server = spawn('bin/acogb', ['--data', root, 'serve'], { stdio: 'inherit' });
  for (let i = 0; i < 100; i++) {
    try {
      const s = JSON.parse(await readFile(join(root, 'control.json'), 'utf8'));
      return 'http://' + s.Host + '/#key=' + s.Token;
    } catch {
      await delay(120);
    }
  }
  throw Error('daemon did not start');
};
async function stop() {
  if (!server || server.exitCode !== null) return;
  const done = once(server, 'exit');
  server.kill('SIGTERM');
  await done;
}
const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'ko-KR' });
const page = await context.newPage();
page.setDefaultTimeout(7000);
page.on('pageerror', (e) => issues.push(e.message));
page.on('console', (e) => {
  if (e.type() === 'error') issues.push(e.text());
});
page.on('request', (r) => {
  if (!r.url().startsWith('http://127.0.0.1:') && !r.url().startsWith('data:'))
    issues.push('unexpected external request');
});
async function shot(name, scan = false) {
  await page.evaluate(() => document.fonts.ready);
  await page.waitForTimeout(200);
  await page.screenshot({ path: shots + '/' + name + '.png', fullPage: true });
  assert.ok(
    await page.evaluate(() => document.body.scrollWidth <= innerWidth),
    name + ' horizontal overflow',
  );
  if (scan) {
    const audit = await new AxeBuilder({ page })
      .withTags(['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa'])
      .analyze();
    for (const v of audit.violations)
      issues.push(
        name +
          ' ' +
          v.id +
          ' ' +
          v.nodes.map((n) => n.target.join(' ') + n.failureSummary?.slice(0, 180)).join(' | '),
      );
  }
}
const button = (name) => page.getByRole('button', { name, exact: true });
const click = async (name) => {
  await button(name).click();
  await page.waitForTimeout(140);
};
const step = async (n) => {
  await page
    .locator('nav button')
    .nth(n - 1)
    .click();
  await page.waitForTimeout(170);
};
try {
  await page.goto(await start());
  await page.getByText('서버 환경 검사').waitFor();
  await page.getByText('확인 중', { exact: true }).first().waitFor({ state: 'hidden', timeout: 26000 });
  assert.equal(new URL(page.url()).hash, '');
  await shot('setup', true);
  await page.setViewportSize({ width: 390, height: 844 });
  await shot('setup-phone', true);
  await click('다음 단계');
  await page.getByText('OpenAI API key').first().waitFor();
  await shot('agent-phone', true);
  await step(3);
  await page.getByText('Discord 봇 토큰').waitFor();
  await shot('bot-phone', true);
  await page.getByText('Default Install Settings가 안 보이나요?').click();
  const appID = page.getByLabel('Application ID');
  await appID.fill('not-an-id');
  const invite = page.getByRole('link', { name: '기존 서버에 초대' });
  assert.equal(await invite.count(), 0);
  await appID.fill('123456789012345678');
  assert.equal(
    await invite.getAttribute('href'),
    'https://discord.com/oauth2/authorize?client_id=123456789012345678&scope=bot&permissions=3072&integration_type=0',
  );
  await shot('discord-invite', true);
  await stop();
  await page.goto(await start());
  await page.getByText('Discord 봇 토큰').waitFor();
  await page.setViewportSize({ width: 1280, height: 900 });
  await click('English로 보기');
  await page.getByText('Discord bot token').waitFor();
  await shot('bots-en');
  await click('한국어로 보기');
  await step(4);
  await shot('cloud');
  await step(5);
  await shot('monitor');
  await step(6);
  await page.getByPlaceholder('예) 심해 탐험대').fill('심해 탐험대');
  await page.getByPlaceholder('예) 좀비식당').fill('좀비식당');
  await page.getByText('직접 연결·방장 지정').click();
  await page.getByLabel('서버 ID').fill('101');
  await page.getByLabel('채널 ID').fill('102');
  await click('채널 추가');
  await shot('room', true);
  await click('다음 단계');
  await button('서버 시작').waitFor();
  await shot('finish', true);
  await click('서버 시작');
  await button('참여 안내 보내기').waitFor();
  if (await button('닫기').count()) await click('닫기');
  await shot('dashboard', true);
  await page.setViewportSize({ width: 375, height: 820 });
  await shot('dashboard-phone', true);
  await click('게임 설정');
  await page.getByRole('dialog').waitFor();
  await shot('manage-phone', true);
  await page.keyboard.press('Escape');
  await click('새 게임');
  await page.getByRole('dialog').getByPlaceholder('예) 좀비식당').fill('우주농장');
  await click('저장');
  await page.getByRole('heading', { name: '우주농장' }).first().waitFor();
  await click('게임 설정');
  await click('중지');
  await page.getByText('중지됨', { exact: true }).first().waitFor();
  // The same embedded assets handle a paired local host and remote dashboard.
  // Keep all remote calls in the browser and model the host acknowledgment.
  const snapshot = await page.evaluate(async () => (await fetch('/api/state')).json());
  const config = await page.evaluate(async () => (await fetch('/api/config')).json());
  await stop();
  const collectingRoot = join(dir, 'collecting');
  await page.goto(await start(collectingRoot));
  await page.getByText('서버 환경 검사').waitFor();
  await step(6);
  await page.getByPlaceholder('예) 심해 탐험대').fill('대화방');
  await page.getByRole('radio', { name: '방만 초기화' }).check();
  assert.equal(await page.getByLabel('게임 이름').count(), 0);
  await page.getByText('직접 연결·방장 지정').click();
  await page.getByLabel('서버 ID').fill('301');
  await page.getByLabel('채널 ID').fill('302');
  await click('채널 추가');
  await click('다음 단계');
  await button('서버 시작').waitFor();
  await page.reload();
  await click('서버 시작');
  await page.getByText('모은 대화 0개').waitFor();
  await stop();
  await page.goto(await start(collectingRoot));
  await page.getByText('모은 대화 0개').waitFor();
  await page.getByLabel('게임 이름').fill('빈 바다');
  assert.ok(await button('대화로 시작하기').isDisabled());
  await page.getByLabel('대화 범위').selectOption('new');
  page.once('dialog', (dialog) => dialog.accept());
  await click('새 대화부터 시작하기');
  await button('게임 설정').waitFor();
  const dashboard = 'https://acogb-dash-local.example.workers.dev';
  let pending = true,
    collecting = false,
    queued = false,
    remote = false,
    online = false,
    submitted;
  const room = snapshot.rooms[0];
  const id = room.id;
  await page.route('**/api/**', (route) => {
    const request = route.request();
    const api = new URL(request.url()).pathname.slice(5);
    switch (api) {
      case 'mode':
        return route.fulfill({ json: { local: !remote, platforms: ['discord'] } });
      case 'config':
        return route.fulfill({
          json: {
            ...config,
            handoff: pending ? 'discord' : '',
            settings: { ...config.settings, dashboard, enabled: !pending },
          },
        });
      case 'handoff/cancel':
        pending = false;
        return route.fulfill({ json: { ok: true } });
      case 'state':
        if (collecting)
          return route.fulfill({
            json: {
              ...snapshot,
              online: true,
              rooms: [
                {
                  id,
                  role: 3,
                  name: 'Ocean',
                  default: '',
                  projects: [],
                  waiting: {
                    since: Math.floor(Date.now() / 1000) - 4 * 86400,
                    count: 21,
                    hours: { 1: 3, 3: 5, 24: 8, 96: 5 },
                    queued,
                  },
                },
              ],
            },
          });
        if (!pending) return route.fulfill({ json: snapshot });
        return route.fulfill({
          json: {
            rooms: remote ? [{ id, role: 3, projects: [] }] : [],
            online,
            setup: remote ? { platform: 'discord', queued } : undefined,
          },
        });
      case 'action':
        assert.equal(request.method(), 'POST');
        submitted = request.postDataJSON();
        queued = true;
        return route.fulfill({ status: 202, json: { queued } });
      default:
        throw Error('Unexpected browser API: ' + api);
    }
  });
  await page.reload();
  const open = page.getByRole('link', { name: '대시보드 열기' });
  await open.waitFor();
  assert.equal(await open.getAttribute('href'), dashboard);
  await page.getByText('로그인 콜백 주소').click();
  await page.getByText(dashboard + '/api/callback/discord').waitFor();
  await shot('handoff-local', true);
  page.once('dialog', (dialog) => dialog.accept());
  await click('이관 취소');
  await button('게임 설정').waitFor();
  remote = true;
  pending = true;
  await page.reload();
  const first = button('첫 게임 시작');
  await first.waitFor();
  await page.getByLabel('방 이름').fill('심해 탐험대');
  await page.getByLabel('게임 이름').fill('좀비식당');
  assert.ok(await first.isDisabled(), 'offline host');
  online = true;
  await click('상태 확인');
  assert.ok(await first.isEnabled());
  await page.getByLabel('수집 주기').selectOption({ label: '40분' });
  await page.getByLabel('일상 대화 포함').uncheck();
  await shot('handoff-phone', true);
  await page.setViewportSize({ width: 1280, height: 900 });
  await click('English로 보기');
  await button('Start first game').waitFor();
  await shot('handoff-en', true);
  await click('Start first game');
  assert.deepEqual(submitted, {
    kind: 'first-game',
    room: id,
    roomName: '심해 탐험대',
    roomRules: '',
    value: '좀비식당',
    settings: { rules: '', schedule: 40, limit: 10, length: 500, daily: false, images: false },
  });
  assert.ok(await button('Start first game').isDisabled(), 'duplicate start');
  await page.reload();
  await page.getByText(/Waiting for the host to start/).waitFor();
  pending = false;
  await page.getByText(/Server started.*!join/).waitFor({ timeout: 9000 });
  await button('Game settings').waitFor();
  await click('한국어로 보기');
  pending = true;
  queued = false;
  await page.reload();
  await page.getByLabel('방 이름').fill('바다');
  await page.getByRole('radio', { name: '방만 초기화' }).check();
  await shot('room-only', true);
  await click('방 초기화 및 수집 시작');
  assert.deepEqual(submitted, { kind: 'room-only', room: id, roomName: '바다', roomRules: '' });
  pending = false;
  queued = false;
  collecting = true;
  await click('상태 확인');
  if (await button('닫기').count()) await click('닫기');
  await page.getByText('모은 대화 21개').waitFor();
  await page.getByText('21개', { exact: true }).waitFor();
  await page.getByLabel('게임 이름').fill('해저 도시');
  const range = page.getByLabel('대화 범위');
  await range.selectOption('hours');
  await page.getByText('3개', { exact: true }).waitFor();
  await page.getByLabel('시간 수').fill('3');
  await page.getByText('8개', { exact: true }).waitFor();
  await shot('waiting-room', true);
  await page.setViewportSize({ width: 375, height: 820 });
  await range.selectOption('days');
  await page.getByLabel('일 수').fill('0');
  assert.ok(await button('대화로 시작하기').isDisabled());
  await page.getByLabel('일 수').fill('1');
  await page.getByText('16개', { exact: true }).waitFor();
  await shot('waiting-phone', true);
  page.once('dialog', (dialog) => dialog.dismiss());
  await click('대화로 시작하기');
  assert.equal(queued, false);
  page.once('dialog', (dialog) => dialog.accept());
  await click('대화로 시작하기');
  assert.deepEqual(submitted, {
    kind: 'start-game',
    room: id,
    value: '해저 도시',
    settings: { rules: '' },
    window: { unit: 'days', amount: 1 },
  });
  assert.ok(await button('대화로 시작하기').isDisabled());
  collecting = false;
  await click('새로고침');
  await button('게임 설정').waitFor();
  assert.deepEqual(issues, []);
  console.log(
    'Setup, restart, KO/EN, local project management, dashboard handoff, desktop/mobile and accessibility passed.',
  );
} catch (e) {
  await page.screenshot({ path: shots + '/failure.png', fullPage: true }).catch(() => {});
  console.error(issues.slice(0, 6));
  throw e;
} finally {
  await stop();
  await browser.close();
  await rm(dir, { recursive: true, force: true });
}
