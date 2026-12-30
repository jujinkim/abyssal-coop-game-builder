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
const start = async () => {
  server = spawn('bin/acogb', ['--data', dir, 'serve'], { stdio: 'inherit' });
  for (let i = 0; i < 100; i++) {
    try {
      const s = JSON.parse(await readFile(join(dir, 'control.json'), 'utf8'));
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
  assert.deepEqual(issues, []);
  console.log(
    'Setup, restart, KO/EN, local project management, desktop/mobile and accessibility passed.',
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
