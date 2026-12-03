import assert from 'node:assert/strict';
import { mkdir, readFile } from 'node:fs/promises';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { chromium } from 'playwright';

const fixture = JSON.parse(readFileSync(0, 'utf8'));
const evidence = process.env.OPEN_AUTH_P04_EVIDENCE;
const browser = await chromium.launch({ executablePath: process.env.OPEN_AUTH_P04_CHROMIUM || undefined });
const errors = [];
const base = '/orgs/' + fixture.base;
const department = '/orgs/' + fixture.department;
const record = '/system/registrations/' + fixture.registration;
const audit = base + '/audit';
const baseScope = { acting_org_id: fixture.base };

if (evidence) await mkdir(evidence, { recursive: true });

async function newPage(width, height = 900) {
  const context = await browser.newContext({ viewport: { width, height }, locale: 'zh-CN', colorScheme: 'light', acceptDownloads: true });
  const page = await context.newPage();
  page.setDefaultTimeout(12000);
  await page.addInitScript(() => {
    window.consolePolicyViolations = [];
    document.addEventListener('securitypolicyviolation', (event) => {
      window.consolePolicyViolations.push(event.effectiveDirective + ' ' + event.blockedURI);
    });
  });
  page.on('pageerror', (error) => errors.push(error.message));
  page.on('console', (message) => {
    if (/violat(?:es|ion).*Content Security Policy|Content Security Policy.*(?:violat|blocked)/i.test(message.text())) {
      errors.push(message.text());
    }
  });
  return page;
}

function heading(page, name) {
  return page.getByRole('heading', { name, level: 1, exact: true }).waitFor();
}

function action(page, name) {
  return page.getByRole('button', { name, exact: true });
}

function openLink(page, name) {
  return page.getByRole('link', { name, exact: true });
}

async function open(page, path, title) {
  const response = await page.goto(fixture.origin + path);
  assert.equal(response.status(), 200);
  assert.match(response.headers()['content-security-policy'], /style-src 'self' 'nonce-[^']+'/);
  await heading(page, title);
}

async function signIn(page, identity, path, title) {
  await page.goto(fixture.origin + path);
  await openLink(page, '登录').click();
  await assertAuthBrand(page);
  await page.locator('input[name="username"]').fill(identity.login);
  const password = page.locator('input[name="password"]');
  await password.fill(identity.password);
  await password.press('Enter');
  await page.waitForURL(fixture.origin + path);
  await heading(page, title);
}

async function select(page, label, name) {
  await page.getByRole('combobox', { name: new RegExp('^' + label) }).click();
  await page.getByRole('option', { name, exact: typeof name === 'string' }).click();
}

async function assertOrganizationPathColor(option, path) {
  const colors = await option.getByText(path, { exact: true }).evaluate((element) => {
    const style = getComputedStyle(element);
    const secondary = style.getPropertyValue('--template-palette-text-secondary').trim();
    const context = document.createElement('canvas').getContext('2d');
    context.fillStyle = style.color;
    const pathColor = context.fillStyle;
    context.fillStyle = secondary;
    return { secondary, pathColor, themeColor: context.fillStyle };
  });
  assert(colors.secondary);
  assert.equal(colors.pathColor, colors.themeColor);
}

async function closeResult(page) {
  const result = page.getByRole('region', { name: '操作结果' });
  await result.waitFor();
  await action(result, '关闭').click();
  await result.waitFor({ state: 'hidden' });
}

async function write(page, path, data) {
  const cookies = await page.context().cookies();
  const csrf = cookies.find((cookie) => cookie.name === 'open_auth_csrf' || cookie.name === '__Host-open_auth_csrf');
  assert(csrf);
  return page.request.post(fixture.origin + '/v1/management/' + path, {
    data,
    headers: { Origin: fixture.origin, 'X-CSRF-Token': csrf.value, 'Idempotency-Key': crypto.randomUUID() },
  });
}

async function assertLayout(page, width, filename) {
  assert.deepEqual(await page.evaluate(() => window.consolePolicyViolations), []);
  const dimensions = await page.evaluate(() => {
    const main = document.querySelector('main');
    return { window: document.documentElement.clientWidth, page: document.documentElement.scrollWidth, content: main.scrollWidth, main: main.clientWidth };
  });
  assert.equal(dimensions.window, width);
  assert(dimensions.page <= width + 1 && dimensions.content <= dimensions.main + 1, JSON.stringify(dimensions));
  if (evidence && filename) await page.screenshot({ path: join(evidence, filename), animations: 'disabled' });
}

async function assertPageHeader(page, backName) {
  const title = page.getByRole('heading', { level: 1 });
  const header = title.locator('..');
  const refresh = action(header, '刷新');
  await refresh.waitFor();
  assert.equal(await action(page, '刷新').count(), 1);
  const [titleBox, refreshBox] = await Promise.all([title.boundingBox(), refresh.boundingBox()]);
  assert(refreshBox.x >= titleBox.x + titleBox.width - 1);
  assert.equal(refreshBox.width, 40);
  assert.equal(refreshBox.height, 40);
  assert(Math.abs(refreshBox.y + refreshBox.height / 2 - titleBox.y - titleBox.height / 2) <= 1);
  if (!backName) {
    assert.equal(await header.getByText(/^返回(?:组织树)?$/).count(), 0);
    return header;
  }
  const back = openLink(header, backName).or(action(header, backName));
  await back.waitFor();
  assert(await back.evaluate((element) => element.classList.contains('MuiButton-contained')));
  const backBox = await back.boundingBox();
  assert(backBox.x >= refreshBox.x + refreshBox.width - 1);
  assert.equal(refreshBox.height, backBox.height);
  assert.equal(refreshBox.y, backBox.y);
  return header;
}

async function assertLocalRefresh(page, resource) {
  const sidebar = await page.locator('nav[aria-label="主导航"]').first().elementHandle();
  const refreshed = page.waitForResponse((response) => new URL(response.url()).pathname === resource);
  await action(page, '刷新').click();
  assert((await refreshed).ok());
  assert(await sidebar.evaluate((element) => element.isConnected));
}

async function assertGap(filter, content) {
  const [above, below] = await Promise.all([filter.boundingBox(), content.boundingBox()]);
  assert(below.y - above.y - above.height >= 8);
}

async function assertAuthBrand(page) {
  const main = page.getByRole('main');
  const brand = main.getByText('OpenAuth', { exact: true });
  const headerBrand = page.getByRole('banner').getByText('OpenAuth', { exact: true });
  const icon = main.locator('img[src="/assets/favicon_128px.png"]');
  const title = main.getByRole('heading', { level: 1 });
  const label = main.locator('label.MuiInputLabel-root:visible').first();
  await icon.evaluate((image) => image.decode());
  const [iconBox, brandBox, titleBox] = await Promise.all([icon.boundingBox(), brand.boundingBox(), title.boundingBox()]);
  assert(Math.abs(iconBox.x - titleBox.x) <= 1);
  assert(brandBox.x >= iconBox.x + iconBox.width && brandBox.y + brandBox.height <= titleBox.y);
  const [brandStyle, labelSize, headerColor] = await Promise.all([
    brand.evaluate((node) => {
      const { color, fontSize } = getComputedStyle(node);
      return { color, fontSize };
    }),
    label.evaluate((node) => getComputedStyle(node).fontSize),
    headerBrand.evaluate((node) => getComputedStyle(node).color),
  ]);
  assert.equal(brandStyle.fontSize, labelSize);
  assert.equal(brandStyle.color, headerColor);
}

async function publicFlow(page) {
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, '/onboarding', '应用接入');
  await assertPageHeader(page);
  await page.getByText('v2', { exact: true }).waitFor();
  const logo = openLink(page.getByRole('banner'), 'OpenAuth').locator('img');
  assert.equal(await logo.getAttribute('src'), await page.locator('link[rel="icon"]').getAttribute('href'));
  await logo.evaluate((image) => image.decode());
  for (const [path, title] of [['guide', '接入指南'], ['protocol', '接入协议']]) {
    await open(page, '/onboarding/' + path, title);
    const header = await assertPageHeader(page);
    const source = openLink(header, '查看原文');
    assert.equal(await source.getAttribute('href'), '/v2/public/integration/' + path + '.md');
    const [refreshBox, sourceBox] = await Promise.all([action(header, '刷新').boundingBox(), source.boundingBox()]);
    assert.equal(refreshBox.y, sourceBox.y);
    assert.equal(refreshBox.height, sourceBox.height);
    await page.getByRole('article').waitFor();
    await assertLayout(page, 390, path === 'guide' ? 'p04-mobile-integration-guide.png' : undefined);
  }
  for (const [path, title] of [['/register', '申请注册'], ['/credentials/recovery', '找回密码']]) {
    await open(page, path, title);
    await assertAuthBrand(page);
    await assertLayout(page, 390);
  }
  await page.setViewportSize({ width: 1440, height: 900 });
}

async function managerFlow(page) {
  const child = base + '/children/' + fixture.department;
  await signIn(page, fixture.manager, child + '?action=rename', '更名组织');
  await page.reload();
  await heading(page, '更名组织');
  await assertPageHeader(page, '返回');
  await page.getByText('履职组织 · M3 base', { exact: true }).waitFor();
  const organization = await (await page.request.get(fixture.origin + '/v1/management/organizations/' + fixture.department + '?' + new URLSearchParams(baseScope))).json();
  const newer = await write(page, 'organizations/' + fixture.department, {
    ...baseScope, name: 'P04 Department Updated', expected_version: organization.version, reason: 'P04 concurrent update',
  });
  assert.equal(newer.status(), 200);
  await page.locator('input[name="name"]').fill('P04 stale draft');
  await page.locator('textarea[name="reason"]').fill('P04 stale version');
  const conflict = page.waitForResponse((response) => response.url().endsWith('/organizations/' + fixture.department) && response.request().method() === 'POST');
  await action(page, '保存名称').click();
  assert.equal((await conflict).status(), 409);
  await page.locator('input[name="name"]').waitFor();
  await page.waitForFunction(() => document.querySelector('input[name="name"]')?.value === 'P04 Department Updated');
  await open(page, child, 'P04 Department Updated');
  await page.getByText('当前对象 · P04 Department Updated', { exact: true }).waitFor();
  await page.getByText('P04 Department Lead', { exact: true }).waitFor();
  await openLink(page.getByRole('main'), '直属成员').click();
  await heading(page, '直属成员');
  await page.waitForURL(fixture.origin + department + '/members');
  await page.getByText('履职组织 · P04 Department Updated', { exact: true }).waitFor();
  await assertPageHeader(page);
  await dutyAndSidebarFlow(page);
  await open(page, department + '/members', '直属成员');
  await openLink(page, '代建账号').click();
  await page.locator('input[name="name"]').fill('discarded scope draft');
  await openLink(page, '更换履职组织').click();
  await page.getByRole('tree', { name: '组织树' }).getByText('M3 base', { exact: true }).click();
  await openLink(page, '进入工作台').click();
  await heading(page, 'M3 base');
  await page.getByRole('region', { name: '直属子组织' }).getByRole('link', { name: /P04 Department Updated/ }).waitFor();
  await openLink(page.getByRole('region', { name: '审批待办' }), '查看全部审批').waitFor();
  const overviewHeader = await assertPageHeader(page);
  await assertLocalRefresh(page, '/v1/management/organizations/' + fixture.base);
  const rename = action(page, '更名');
  await rename.waitFor();
  assert.equal(await action(overviewHeader, '更名').count(), 0);
  const organizationSummary = page.getByRole('main').locator('dl').first();
  assert(await rename.evaluate((button, summary) => Boolean(summary.compareDocumentPosition(button) & Node.DOCUMENT_POSITION_FOLLOWING),
    await organizationSummary.elementHandle()));
  await assertLayout(page, 1440, 'p04-desktop-workspace.png');
  await openLink(page.getByRole('main'), '直属成员').click();
  await openLink(page, '代建账号').click();
  assert.equal(await page.locator('input[name="name"]').inputValue(), '');
  await page.locator('input[name="name"]').fill('P04 Browser Staff');
  await page.locator('textarea[name="reason"]').fill('P04 create direct member');
  const created = page.waitForResponse((response) => response.url().endsWith('/management/accounts') && response.request().method() === 'POST');
  await action(page, '创建待激活账号').click();
  const staff = await (await created).json();
  assert(staff.id && staff.login_name);
  await closeResult(page);
  const staffPath = base + '/members/' + staff.id;
  await open(page, base + '/approvals/accounts', '审批待办');
  await page.getByRole('gridcell', { name: 'P04 Browser Staff', exact: true }).click();
  await page.waitForURL(fixture.origin + staffPath + '?action=activate');
  await page.getByRole('region', { name: '账号与凭据' }).waitFor();
  await page.locator('input[name="verified"]').check();
  await page.locator('input[name="password"]').fill(fixture.manager.password);
  await page.locator('textarea[name="reason"]').fill('P04 verify recipient for activation');
  const issued = page.waitForResponse((response) => response.url().endsWith('/credential-actions') && response.request().method() === 'POST');
  await action(page, '生成行动').click();
  const activation = await (await issued).json();
  assert(activation.action_code && activation.operation_id);
  await page.getByRole('region', { name: '操作结果' }).waitFor();
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write'], { origin: fixture.origin });
  await action(page, '复制一次性行动码').click();
  const copied = await page.evaluate(async (code) => (await navigator.clipboard.readText()) === code, activation.action_code);
  assert(copied, 'One-time action code was copied');
  await page.evaluate(() => navigator.clipboard.writeText(''));
  await openLink(page, '查看操作回执').click();
  await heading(page, '操作回执');
  await assertPageHeader(page, '返回');
  assert.equal(await page.locator('input[readonly]').count(), 0);
  await page.goBack();
  await page.waitForURL(fixture.origin + staffPath + '?action=activate');
  assert.equal(await page.locator('input[readonly]').count(), 0);
  await page.goForward();
  await heading(page, '操作回执');
  const redeemed = await page.request.post(fixture.origin + '/v1/credentials/actions/redeem', {
    data: { action_code: activation.action_code, new_password: crypto.randomUUID() },
    headers: { Origin: fixture.origin, 'Idempotency-Key': crypto.randomUUID() },
  });
  assert.equal(redeemed.status(), 200);
  await open(page, base + '?action=create', '创建组织');
  await page.locator('input[name="name"]').fill('P05 Browser Department');
  await page.locator('input[name="candidate"]').fill(staff.id);
  await page.locator('textarea[name="reason"]').fill('P05 page operation creates an active child organization');
  await action(page, '创建组织').click();
  await closeResult(page);
  await openLink(page.getByRole('main'), /P05 Browser Department/).waitFor();
  const setupMember = '/orgs/' + fixture.sameA + '/members';
  await open(page, setupMember + '?action=add', '添加直属成员');
  await page.locator('input[name="account"]').fill(staff.id);
  await page.locator('textarea[name="reason"]').fill('P05 add the fixture member in a second branch');
  await action(page, '添加直属成员').click();
  await closeResult(page);
  await page.getByRole('gridcell', { name: 'P04 Browser Staff', exact: true }).waitFor();
  await open(page, staffPath, 'P04 Browser Staff');
  await action(page, '申请初次下派').click();
  await select(page, '接收组织', 'P04 Department Updated M3 base');
  await page.locator('textarea[name="reason"]').fill('P04 direct receiving organization');
  const assignment = page.waitForResponse((response) => response.url().endsWith('/membership-requests') && response.request().method() === 'POST');
  await action(page, '提交下派申请').click();
  const pending = await (await assignment).json();
  assert.equal(pending.state, 'pending');
  await closeResult(page);
  await open(page, department + '/approvals/' + pending.id + '/target?decision=approve', '批准');
  await page.locator('textarea[name="reason"]').fill('P04 receive the staff assignment');
  await action(page, '确认决定').click();
  await closeResult(page);
  await open(page, department + '/members/' + staff.id, 'P04 Browser Staff');
  await open(page, child, 'P04 Department Updated');
  await openLink(page, '变更职责').click();
  await page.locator('input[name="candidate"]').fill(staff.id);
  await page.locator('textarea[name="reason"]').fill('P04 appoint an additional department manager');
  await action(page, '提交职责变更').click();
  await closeResult(page);
  await page.getByText('P04 Browser Staff', { exact: true }).waitFor();

  await open(page, department + '/duties', '组织职责');
  await assertPageHeader(page);
  const statusCell = page.getByRole('gridcell', { name: '有效', exact: true }).first();
  await statusCell.waitFor();
  const centerOffset = await statusCell.evaluate((cell) => {
    const cellBounds = cell.getBoundingClientRect();
    const badgeBounds = cell.querySelector('.MuiChip-root').getBoundingClientRect();
    return Math.abs(cellBounds.top + cellBounds.height / 2 - badgeBounds.top - badgeBounds.height / 2);
  });
  assert(centerOffset <= 1, `Duty status is ${centerOffset}px away from the cell center`);
  await assertLayout(page, 1440, 'p04-desktop-duties.png');
  await openLink(page, '变更职责').click();
  await page.locator('input[name="candidate"]').fill(fixture.groupLead);
  await page.locator('textarea[name="reason"]').fill('P05 appoint another administrator on the acting organization page');
  await action(page, '提交职责变更').click();
  await closeResult(page);
  await page.getByRole('gridcell', { name: 'P04 Group Lead', exact: true }).waitFor();

  await page.goto(fixture.origin + '/organizations?account=' + fixture.memberId + '&scope=' + fixture.department);
  await page.waitForURL(fixture.origin + department + '/members/' + fixture.memberId);
  await heading(page, 'P04 Member');
  await open(page, base + '/children/' + fixture.group, '组织详情');
  await page.getByText(/无权执行此操作/).waitFor();
  await open(page, '/orgs/' + fixture.group + '/members', '无法访问当前范围');
  assert.equal(await page.getByRole('navigation', { name: '主导航' }).filter({ visible: true }).getByText('系统管理', { exact: true }).count(), 0);
  console.log('A01–A03 desktop scope, deep links, 409, legacy member and draft reset passed');

  await viewMessage(page, /待审批 · 调动 · M3 base/, fixture.transfer, 'approval');

  const source = department + '/approvals/' + fixture.transfer + '/source';
  await page.goto(fixture.origin + '/approvals?request=' + fixture.transfer + '&side=source&decision=approve');
  await page.waitForURL(fixture.origin + source + '?decision=approve');
  await heading(page, '批准');
  await page.locator('textarea[name="reason"]').fill('P04 source side');
  await action(page, '确认决定').click();
  await closeResult(page);
  await page.getByText('待处理', { exact: true }).waitFor();
  await page.getByText('批准', { exact: true }).waitFor();
  const target = base + '/approvals/' + fixture.transfer + '/target?decision=approve';
  await open(page, target, '批准');
  await page.locator('textarea[name="reason"]').fill('P04 target side');
  await action(page, '确认决定').click();
  await closeResult(page);
  await page.getByText('已批准', { exact: true }).first().waitFor();
  console.log('A04 the same manager completed the two independent approval sides');

  await page.goto(fixture.origin + '/applications?app=' + fixture.registration + '&view=sources&source=' + fixture.direct + '&action=revoke');
  await page.waitForURL(fixture.origin + base + '/grants/' + fixture.registration + '/sources/' + fixture.direct + '?action=revoke');
  await heading(page, '撤销来源');
  await page.getByText(/其他独立来源保留/).waitFor();
  const grantPath = base + '/grants/' + fixture.registration;
  await open(page, grantPath, 'M3 p04');
  await page.getByRole('tree', { name: '来源树' }).waitFor();
  assert.equal(await page.getByRole('main').getByText('OIDC 客户端 ID', { exact: true }).count(), 0);
  await action(page, '来源列表').click();
  await page.getByRole('grid').waitFor();
  await action(page, '来源树').click();
  await page.getByRole('tree', { name: '来源树' }).waitFor();
  await openLink(page, '授予应用权利').click();
  await select(page, '上游来源', /基地分发权/);
  await page.getByLabel('搜索组织名称、路径或 ID', { exact: true }).fill('P04 Department Updated / P04 Other Group');
  await select(page, '目标组织', 'P04 Other Group M3 base / P04 Department Updated');
  await page.locator('textarea[name="reason"]').fill('P04 select a strict descendant');
  const grantResponse = page.waitForResponse((response) => response.url().endsWith('/management/grants') && response.request().method() === 'POST');
  await action(page, '授予').click();
  const granted = await (await grantResponse).json();
  assert.equal(granted.state, 'active');
  await closeResult(page);
  await assertLayout(page, 1440, 'p04-desktop-grants.png');

  await open(page, grantPath + '/sources/' + granted.id, '来源详情');
  await action(page, '撤销').click();
  await heading(page, '撤销来源');
  await page.getByText(/另有 0 条有效下游来源/).waitFor();
  await page.locator('textarea[name="reason"]').fill('P04 revoke the selected source');
  await action(page, '确认撤销').click();
  await closeResult(page);
  await page.getByText('已终止', { exact: true }).waitFor();

  await open(page, department + '/grants/' + fixture.registration, 'M3 p04');
  await openLink(page, '授予应用权利').click();
  await select(page, '上游来源', /组织分发权/);
  await select(page, '授予权利', '个人使用权');
  await page.getByRole('main').getByLabel(/搜索显示名/).fill('P04 Browser Staff');
  await select(page, '直属成员', /P04 Browser Staff/);
  await page.locator('textarea[name="reason"]').fill('P04 select the staff direct membership');
  const personalResponse = page.waitForResponse((response) => response.url().endsWith('/management/grants') && response.request().method() === 'POST');
  await action(page, '授予').click();
  const personal = await personalResponse;
  assert.equal(personal.status(), 200);
  const payload = personal.request().postDataJSON();
  assert.equal(payload.upstream_id, fixture.branch);
  assert.equal(payload.target_org_id, fixture.department);
  assert.match(payload.membership_id, /^[0-9a-f-]{36}$/);
  assert.notEqual(payload.membership_id, staff.id);
  await closeResult(page);
  console.log('A05 scoped source tree, descendant and member selection, and source revocation passed');

  await page.goto(fixture.origin + '/audit?operation=' + fixture.departmentReceipt);
  await page.waitForURL(fixture.origin + department + '/audit?operation=' + fixture.departmentReceipt);
  await heading(page, '操作回执');
  await page.goto(fixture.origin + '/audit?operation=' + fixture.receipt);
  await page.waitForURL(fixture.origin + audit + '?operation=' + fixture.receipt);
  await heading(page, '操作回执');
  await page.getByText(fixture.receipt, { exact: true }).waitFor();
  await open(page, audit, '审计记录');
  const filtered = page.waitForResponse((response) => {
    const url = new URL(response.url());
    return url.pathname === '/v1/management/audit' && url.searchParams.get('action') === 'revoke_grant';
  });
  await page.locator('input[name="action"]').fill('revoke_grant');
  assert.equal((await filtered).status(), 200);
  await page.getByRole('gridcell', { name: 'revoke_grant', exact: true }).first().waitFor();
  const download = page.waitForEvent('download');
  await action(page, '导出审计 CSV').click();
  const csv = await readFile(await (await download).path(), 'utf8');
  assert.match(csv, /occurred_at,action,outcome/);
  assert(csv.includes(fixture.receipt));
  await action(page, '刷新').click();
  await assertLayout(page, 1440, 'p04-desktop-audit.png');
  await page.context().clearCookies();
  await action(page, '刷新').click();
  await openLink(page, '登录').waitFor();
  await signIn(page, fixture.manager, audit, '审计记录');
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, base + '/members', '直属成员');
  await page.getByText('履职组织 · M3 base', { exact: true }).waitFor();
  await assertLayout(page, 390, 'p04-mobile-workspace.png');
  await open(page, '/account/requests?action=create', '发起组织申请');
  await select(page, '申请类型', '卸任');
  await select(page, '拟卸任职责', 'P04 Department Updated M3 base');
  await page.locator('textarea[name="reason"]').fill('P05 submit a resignation request inline');
  await action(page, '提交申请').click();
  await heading(page, '卸任 · P04 Department Updated');
  console.log('A06 and A07 scoped receipt, automatic audit filter, CSV and 401 recovery passed');
  return staff.id;
}

async function dutyAndSidebarFlow(page) {
  const nav = page.getByRole('navigation', { name: '主导航' }).filter({ visible: true });
  const banner = page.getByRole('banner');
  const main = page.getByRole('main');
  const chooser = openLink(nav, '选择履职组织');
  await openLink(nav, '资料与安全').click();
  await heading(page, '资料与安全');
  await page.evaluate(() => sessionStorage.removeItem('open-auth.acting-organization'));
  await page.reload();
  await chooser.click();
  await heading(page, '选择履职组织');
  const quick = action(banner, '切换履职组织');
  assert.equal(await action(main, '切换履职组织').count(), 0);
  await quick.press('Enter');
  const menu = page.getByRole('menu', { name: '切换履职组织' });
  const sameNameDuties = menu.getByRole('menuitem', { name: 'P05 同名小组', exact: true });
  await sameNameDuties.nth(1).waitFor();
  const dutyLinks = await sameNameDuties.evaluateAll((items) => items.map((item) => item.getAttribute('href')));
  assert.deepEqual(dutyLinks.sort(), [fixture.sameA, fixture.sameB].map((id) => '/orgs/' + id).sort());
  await menu.getByRole('menuitem', { name: 'P04 Department Updated', exact: true }).press('Enter');
  await page.waitForURL(fixture.origin + department);
  await heading(page, 'P04 Department Updated');
  assert.equal(await chooser.count(), 0);
  await quick.waitFor();
  await openLink(nav, '资料与安全').click();
  assert.equal(await openLink(nav, '直属成员').getAttribute('href'), department + '/members');
  await openLink(page.getByRole('banner'), 'OpenAuth').click();
  await heading(page, '平台概览');
  await page.reload();
  await openLink(nav, '直属成员').waitFor();
  assert.equal(await openLink(nav, '直属成员').getAttribute('href'), department + '/members');
  await openLink(nav, '组织概览').click();
  await openLink(main, '更换履职组织').click();
  const tree = page.getByRole('tree', { name: '组织树' });
  await tree.getByText('P05 同名小组', { exact: true }).first().waitFor();
  for (const name of ['P04 Department Updated', 'P04 Wide Department']) {
    const branch = tree.getByRole('treeitem').filter({ has: page.getByText(name, { exact: true }) }).last();
    await branch.getByText('P05 同名小组', { exact: true }).click();
    await page.getByText('M3 base / ' + name + ' / P05 同名小组', { exact: true }).waitFor();
  }
  await openLink(page, '进入工作台').click();
  await page.waitForURL(fixture.origin + '/orgs/' + fixture.sameB);
  await heading(page, 'P05 同名小组');
  await nav.locator('a[href="/orgs/' + fixture.sameB + '/members"]').waitFor();

  for (const width of [1440, 768, 390, 375, 360, 320]) {
    await page.setViewportSize({ width, height: 390 });
    if (width === 320) {
      await action(page, '颜色模式').click();
      await page.getByRole('menuitem', { name: '深色', exact: true }).click();
    }
    const expand = action(page, '展开导航');
    if (await expand.isVisible()) await expand.press('Enter');
    await nav.waitFor();
    const report = await nav.evaluate((element) => {
      const main = document.querySelector('main');
      const banner = document.querySelector('header');
      const y = banner.getBoundingClientRect().y;
      const scroll = main.scrollTop;
      const headers = [...element.querySelectorAll('.MuiListSubheader-root')];
      element.scrollTop = 0;
      const first = headers[0].getBoundingClientRect().y;
      element.scrollTop = element.scrollHeight;
      return {
        overflow: element.scrollHeight > element.clientHeight,
        moves: headers[0].getBoundingClientRect().y < first,
        staticHeaders: headers.every((header) => getComputedStyle(header).position !== 'sticky'),
        independent: main.scrollTop === scroll && banner.getBoundingClientRect().y === y,
      };
    });
    assert(report.overflow && report.moves && report.staticHeaders && report.independent, `P05 sidebar geometry at ${width}: ${JSON.stringify(report)}`);
    const item = openLink(nav, '审计记录');
    await item.focus();
    assert(await item.evaluate((node) => document.activeElement === node));
    if (width < 600) {
      if (evidence) await page.screenshot({ path: join(evidence, `p05-drawer-${width}.png`) });
      await page.keyboard.press('Escape');
    }
    await quick.waitFor();
    const [brandBox, languageBox, accountBox] = await Promise.all([
      openLink(banner, 'OpenAuth').boundingBox(), action(banner, '语言').boundingBox(), action(banner, '账号操作').boundingBox(),
    ]);
    assert(brandBox.x + brandBox.width <= languageBox.x + 1 && accountBox.x + accountBox.width <= width + 1,
      `P05 header actions fit at ${width}px`);
    await assertLayout(page, width, `p05-sidebar-${width}.png`);
  }
  await action(page, '颜色模式').click();
  await page.getByRole('menuitem', { name: '浅色', exact: true }).click();
  await page.setViewportSize({ width: 1440, height: 900 });
  await action(page, '收起导航').press('Enter');
  await openLink(nav, '组织概览').focus();
  await action(page, '展开导航').press('Enter');
  console.log('P05-A01/A02 responsive layout, name-only duty menu, same-name tree paths and keyboard passed');
}

function messageButton(page) {
  return page.getByRole('link', { name: /^站内消息/ });
}

async function waitForMessage(page, requestId, kind) {
  const deadline = Date.now() + 12_000;
  do {
    const response = await page.request.get(fixture.origin + '/v1/management/messages', { timeout: 3_000 });
    try {
      assert.equal(response.status(), 200);
      const { data } = await response.json();
      const message = data.find((item) => item.request_id === requestId && item.kind === kind);
      if (message) return message.id;
    } finally {
      await response.dispose();
    }
    await delay(250);
  } while (Date.now() < deadline);
  assert.fail(`No ${kind} message delivered for request ${requestId}`);
}

async function viewMessage(page, label, requestId, kind) {
  const id = await waitForMessage(page, requestId, kind);
  await page.bringToFront();
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  await messageButton(page).click();
  await heading(page, '站内消息');
  const unreadList = page.waitForResponse((response) => {
    const url = new URL(response.url());
    return response.ok() && url.pathname === '/v1/management/messages' && url.searchParams.get('unread') === 'true';
  });
  await action(page, '仅看未读').click();
  const { data: unread } = await (await unreadList).json();
  assert(unread.some((item) => item.id === id));
  await openLink(page, `站内消息 · ${unread.length} 条未读`).waitFor();
  const message = page.getByRole('main').locator(`a[href="/account/messages/${id}"]`);
  await message.waitFor();
  assert.match(await message.innerText(), label);
  await message.click();
  const detail = page.url();
  await action(page, '标记为已读').click();
  await page.getByRole('main').getByText('已读', { exact: true }).waitFor();
  await page.reload();
  await page.getByRole('main').getByText('已读', { exact: true }).waitFor();
  assert.equal(await page.getByRole('button', { name: '标记为已读', exact: true }).count(), 0);
  await openLink(page, '打开申请').click();
  await page.waitForURL((url) => url.pathname.includes(requestId));
  return detail;
}

async function profileFlow(page) {
  const crumbs = page.getByRole('navigation', { name: '面包屑' });
  assert.deepEqual(await crumbs.locator('li:not(.MuiBreadcrumbs-separator)').allTextContents(), ['个人中心', '资料与安全']);
  await assertLocalRefresh(page, '/v1/profile');

  const profile = await (await page.request.get(fixture.origin + '/v1/profile')).json();
  const name = page.locator('input[name="name"]');
  const phone = page.locator('input[name="phone"]');
  const save = action(page, '保存资料');
  await name.fill(profile.display_name + ' ');
  assert(await save.isDisabled());
  await name.press('Enter');
  assert.equal(await page.getByText('资料已保存。', { exact: true }).count(), 0);

  const upload = action(page, '上传头像');
  const uploadEnabled = page.locator('button[aria-label="上传头像"]:enabled');
  await uploadEnabled.waitFor();
  assert((await upload.boundingBox()).width >= 88);
  const chooser = page.waitForEvent('filechooser');
  await upload.press('Enter');
  assert.equal(await (await chooser).element().getAttribute('accept'), 'image/jpeg,image/png');

  for (const values of [
    { display_name: 'P04 Profile Updated', phone: '+86 555 0100' },
    { display_name: profile.display_name, phone: profile.phone ?? '' },
  ]) {
    await name.fill(values.display_name);
    await phone.fill(values.phone);
    const saved = page.waitForResponse((response) => response.request().method() === 'POST' &&
      new URL(response.url()).pathname === '/v1/management/me/profile');
    await save.click();
    const response = await saved;
    assert(response.ok());
    const { display_name, phone: submittedPhone } = response.request().postDataJSON();
    assert.deepEqual({ display_name, phone: submittedPhone }, values);
    await page.getByText('资料已保存。', { exact: true }).last().waitFor();
    await uploadEnabled.waitFor();
    assert(await save.isDisabled());
  }
  await assertLayout(page, 390, 'p04-mobile-profile.png');
}

async function memberFlow(page) {
  await signIn(page, fixture.member, '/account', '资料与安全');
  await profileFlow(page);
  assert.equal(await page.getByRole('navigation', { name: '主导航' }).filter({ visible: true }).getByText('系统管理', { exact: true }).count(), 0);
  await openLink(page.getByRole('main'), '在组织树中定位').first().waitFor();
  const rosterButton = openLink(page, 'P04 Group的直属成员');
  await rosterButton.click();
  const roster = page.getByRole('region', { name: 'P04 Group的直属成员' });
  await action(roster, '下一页').click();
  await action(roster, '上一页').click();
  await page.goBack();
  await roster.waitFor({ state: 'hidden' });
  await heading(page, '资料与安全');

  const node = '/account/organizations/' + fixture.group;
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, node, '组织浏览');
  await page.getByRole('tree', { name: '组织树' }).waitFor();
  await page.getByRole('heading', { name: 'P04 Group的直属成员', exact: true }).waitFor();
  await assertLayout(page, 1440, 'p04-desktop-tree.png');
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, node, '组织浏览');
  const rosterHeading = page.getByRole('heading', { name: 'P04 Group的直属成员', exact: true });
  await rosterHeading.waitFor();
  await page.getByRole('columnheader', { name: '已验证邮箱', exact: true }).waitFor();
  assert.equal(await page.getByRole('columnheader', { name: '登录名', exact: true }).count(), 0);
  const rosterBounds = await rosterHeading.boundingBox();
  assert(rosterBounds && rosterBounds.y < 450);
  await assertPageHeader(page, '返回组织树');
  await action(page, '返回组织树').click();
  const tree = page.getByRole('tree', { name: '组织树' });
  await tree.locator('[aria-selected="true"]').waitFor();
  await page.waitForFunction(() => document.activeElement?.getAttribute('aria-selected') === 'true');
  await assertPageHeader(page);
  await tree.getByText('P04 Group', { exact: true }).click();
  await page.getByRole('heading', { name: 'P04 Group的直属成员', exact: true }).waitFor();
  await assertLayout(page, 390, 'p04-mobile-tree-detail.png');
  await open(page, '/account/organizations/' + fixture.otherGroup, '组织浏览');
  await page.getByText('P04 Other Group', { exact: true }).filter({ visible: true }).first().waitFor();
  assert.equal(await page.getByRole('heading', { name: /的直属成员/ }).count(), 0);
  await open(page, '/account/organizations/' + fixture.otherBase, '组织浏览');
  await page.getByText(/无权执行此操作/).waitFor();
  await open(page, '/account/organizations/' + fixture.wide, '组织浏览');
  await action(page, '返回组织树').click();
  const wideLabel = tree.getByText('P04 Wide Department', { exact: true });
  await wideLabel.click();
  const more = tree.getByText('加载更多', { exact: true });
  await more.waitFor();
  const moreResponse = page.waitForResponse((response) => response.url().includes('/directory/children?') && response.url().includes('&cursor='));
  await more.click();
  assert.equal((await moreResponse).status(), 200);
  await assertLayout(page, 390, 'p04-mobile-tree.png');
  await action(page, '打开组织详情').click();
  await page.getByRole('region', { name: 'P04 Wide Department', exact: true }).waitFor();

  await open(page, '/account/requests/' + fixture.transfer, '调动 · M3 base');
  await page.getByText('已批准', { exact: true }).first().waitFor();
  await page.getByRole('heading', { name: '审批进度', exact: true }).waitFor();
  const me = await (await page.request.get(fixture.origin + '/v1/management/me')).json();
  assert(me.memberships.some((membership) => membership.id === fixture.unchangedMembership));
  await page.route('**/v1/management/me/applications', (route) => route.fulfill({
    status: 503, json: { error: { code: 'DEPENDENCY_UNAVAILABLE' } },
  }), { times: 1 });
  await open(page, '/account/applications', '我的应用');
  await page.getByText('服务暂时不可用，请稍后重试。', { exact: true }).waitFor();
  await action(page, '重试').click();
  await page.getByRole('heading', { name: 'M3 p04', exact: true }).waitFor();
  const ordinary = page.getByRole('region', { name: 'M3 p04' });
  await ordinary.getByText('登记当前可用', { exact: true }).waitFor();
  await ordinary.getByText('基地直属成员', { exact: true }).waitFor();
  assert.equal(await action(ordinary, '快速登录').count(), 0);
  await viewMessage(page, /审批进度更新 · 调动 · M3 base/, fixture.transfer, 'result');
  await page.getByText('已批准', { exact: true }).first().waitFor();
  await open(page, '/account/requests?action=create', '发起组织申请');
  await select(page, '申请类型', '退出');
  await select(page, '原成员关系', /^P04 Group M3 base/);
  await page.locator('textarea[name="reason"]').fill('P05 submit a personal organization request inline');
  const submitted = page.waitForResponse((response) => response.url().endsWith('/membership-requests') && response.request().method() === 'POST');
  await action(page, '提交申请').click();
  await action(page.getByRole('dialog'), '确认').click();
  const requested = await submitted;
  assert.equal(requested.status(), 200);
  const personalRequest = await requested.json();
  await page.waitForURL(fixture.origin + '/account/requests/' + personalRequest.id);

  await page.setViewportSize({ width: 320, height: 740 });
  await action(page, '颜色模式').click();
  await page.getByRole('menuitem', { name: '深色', exact: true }).click();
  await page.waitForFunction(() => document.documentElement.getAttribute('data-mui-color-scheme') === 'dark');
  await action(page, '展开导航').click();
  await openLink(page.getByRole('navigation', { name: '主导航' }).filter({ visible: true }), '组织浏览').click();
  await heading(page, '组织浏览');
  await assertPageHeader(page);
  await assertLayout(page, 320, 'p04-mobile-dark.png');
  await open(page, '/system/accounts', '无法访问当前范围');
  console.log('A07–A08 390px roster, focus, large tree, progress, 503 recovery and 320px dark navigation passed');
  await open(page, '/account/applications', '我的应用');
  const pilot = page.getByRole('region', { name: 'P05 Browser Pilot' });
  await action(pilot, '快速登录').click();
  await page.waitForURL(fixture.pilotOrigin + '/');
  await heading(page, 'P05 试点业务页');
  const admitted = await page.request.get(fixture.pilotOrigin + '/protected');
  assert.equal(admitted.status(), 200);
  const identity = await admitted.json();
  assert(identity.issuer === fixture.origin && identity.sub === fixture.pilotSubject && identity.registration_id === fixture.pilotId);
  console.log('P05-A09 browser reached the independent protected page as the initiating subject');
}

function cardBounds(cards) {
  return cards.evaluateAll((elements) => elements.map((element) => {
    const { x, y, width, height } = element.getBoundingClientRect();
    return { x, y, width, height };
  }));
}

async function assertSystemLoading(page) {
  const module = /\/assets\/SystemHome-[^/]+\.js$/;
  const gate = Promise.withResolvers();
  await page.route(module, async (route) => {
    await gate.promise;
    await route.continue();
  });
  const fluid = page.getByRole('main');
  const skeletons = fluid.getByRole('status', { name: '正在加载页面' }).locator('.MuiCard-root');
  let desktop;
  let desktopLeft;
  try {
    const response = await page.goto(fixture.origin + '/system', { waitUntil: 'domcontentloaded' });
    assert.equal(response.status(), 200);
    await skeletons.first().waitFor();
    for (const [width, height, columns, snapshot] of [
      [1440, 900, 3, 'p04-desktop-system-loading.png'],
      [768, 900, 2],
      [390, 844, 1, 'p04-mobile-system-loading.png'],
    ]) {
      await page.setViewportSize({ width, height });
      const bounds = await cardBounds(skeletons);
      const content = await fluid.boundingBox();
      assert.equal(bounds.length, 5);
      assert.equal(new Set(bounds.map(({ x }) => x)).size, columns);
      assert(bounds.every(({ x, width: w }) => x > content.x + 8 && x + w < content.x + content.width - 8));
      if (width === 1440) {
        desktop = bounds;
        desktopLeft = content.x;
      }
      await assertLayout(page, width, snapshot);
    }
  } finally {
    await page.setViewportSize({ width: 1440, height: 900 });
    gate.resolve();
  }
  await heading(page, '系统管理');
  await page.unroute(module);
  await page.waitForFunction((left) => Math.abs(document.querySelector('main').getBoundingClientRect().left - left) <= 1, desktopLeft);
  const loaded = await cardBounds(fluid.locator('.MuiCard-root'));
  assert.equal(loaded.length, desktop.length);
  for (const [index, card] of loaded.entries()) {
    for (const property of ['x', 'y', 'width', 'height']) {
      assert(Math.abs(card[property] - desktop[index][property]) <= 2, `${property}: ${card[property]} vs ${desktop[index][property]}`);
    }
  }
}

async function systemFlow(page, staffId) {
  await signIn(page, fixture.system, '/system/registrations?action=create', '登记应用');
  await open(page, '/account', '资料与安全');
  await assertSystemLoading(page);
  const nav = page.getByRole('navigation', { name: '主导航' }).filter({ visible: true });
  const systemEntry = openLink(nav, '系统管理');
  const entryGroup = await systemEntry.evaluate((link) => {
    let sibling = link.closest('li')?.previousElementSibling;
    while (sibling && !sibling.classList.contains('MuiListSubheader-root')) sibling = sibling.previousElementSibling;
    return sibling?.textContent;
  });
  assert.equal(entryGroup, '个人中心');
  await assertPageHeader(page);
  await openLink(page.getByRole('navigation', { name: '面包屑' }), '个人中心').click();
  await page.waitForURL(fixture.origin + '/account');
  await systemEntry.click();
  await page.waitForURL(fixture.origin + '/system');
  await open(page, record + '?view=settings', 'M3 p04');
  await assertPageHeader(page, '返回');
  await page.getByLabel('精确回调地址', { exact: true }).waitFor();
  await page.goto(fixture.origin + '/applications?app=' + fixture.registration + '&view=settings');
  await page.waitForURL(fixture.origin + record + '?view=settings');
  await heading(page, 'M3 p04');
  await open(page, '/system/accounts', '全局账号');
  await assertPageHeader(page);
  await page.locator('input[name="q"]').fill('P04 Member');
  assert.equal(await action(page, '查询').count(), 0);
  await page.getByRole('gridcell', { name: 'P04 Member', exact: true }).waitFor();
  await openLink(page, '代建账号').click();
  await select(page, '账号类型', '跨基地账号');
  await page.locator('input[name="name"]').fill('P04 Browser Cross');
  await page.locator('textarea[name="reason"]').fill('P04 system-managed cross-base account');
  const crossCreated = page.waitForResponse((response) => response.url().endsWith('/management/accounts') && response.request().method() === 'POST');
  await action(page, '创建待激活账号').click();
  const cross = await (await crossCreated).json();
  assert(cross.id && cross.login_name);
  await closeResult(page);
  await open(page, '/system/accounts/' + cross.id, 'P04 Browser Cross');
  await page.getByText('跨基地账号', { exact: true }).waitFor();
  await action(page, '修改展示名').waitFor();
  await open(page, '/system/approvals/accounts', '审批待办');
  await page.getByRole('gridcell', { name: 'P04 Browser Cross', exact: true }).click();
  await page.waitForURL(fixture.origin + '/system/accounts/' + cross.id + '?action=activate');
  await open(page, '/system/organizations', '基地与组织');
  await page.getByRole('tree', { name: '组织树' }).getByText('P04 Other Base', { exact: true }).waitFor();
  await assertGap(page.locator('input[name="q"]'), page.getByRole('region', { name: '组织树' }));
  await page.locator('input[name="q"]').fill('P05 Browser Archived');
  await select(page, '状态', '已归档');
  assert.equal(await action(page, '查询').count(), 0);
  await page.getByRole('region', { name: '匹配组织' }).getByText('P05 Browser Archived').click();
  await page.getByText('M3 base / P04 Wide Department / P05 Browser Archived', { exact: true }).waitFor();
  await openLink(page, '打开组织详情').click();
  await page.waitForURL(fixture.origin + '/system/organizations/' + fixture.archived);
  await heading(page, 'P05 Browser Archived');
  const systemOrg = '/system/organizations/' + fixture.wide;
  await open(page, systemOrg + '/members?action=create', '代建账号');
  await page.locator('input[name="name"]').fill('P05 System Scoped Account');
  await page.locator('textarea[name="reason"]').fill('P05 build an account in a system-selected organization');
  await action(page, '创建待激活账号').click();
  await closeResult(page);
  await page.getByRole('gridcell', { name: 'P05 System Scoped Account', exact: true }).waitFor();
  await open(page, systemOrg + '/members?action=add', '添加直属成员');
  await page.locator('input[name="account"]').fill(staffId);
  await page.locator('textarea[name="reason"]').fill('P05 add a direct member in the system workspace');
  await action(page, '添加直属成员').click();
  await closeResult(page);
  await page.getByRole('gridcell', { name: 'P04 Browser Staff', exact: true }).waitFor();
  await open(page, systemOrg + '/duties?action=change', '变更职责');
  await page.locator('input[name="candidate"]').fill(staffId);
  await page.locator('textarea[name="reason"]').fill('P05 appoint a duty in the system workspace');
  await action(page, '提交职责变更').click();
  await closeResult(page);
  await page.getByRole('gridcell', { name: 'P04 Browser Staff', exact: true }).waitFor();

  await open(page, '/system/registrations', '应用登记');
  const registrationsHeader = await assertPageHeader(page);
  assert.equal(await openLink(registrationsHeader, '接入文档').count(), 0);
  const docsLink = openLink(page, '接入文档');
  await assertGap(page.getByRole('combobox', { name: /^状态/ }), docsLink);
  const activeRegistrations = page.waitForResponse((response) => {
    const url = new URL(response.url());
    return url.pathname === '/v1/management/registrations/page' && url.searchParams.get('state') === 'active';
  });
  await select(page, '状态', '有效');
  assert((await activeRegistrations).ok());
  const [refreshSize, docsSize] = await Promise.all([action(registrationsHeader, '刷新').boundingBox(), docsLink.boundingBox()]);
  assert.equal(refreshSize.height, docsSize.height);
  const avatarButton = action(page, '账号操作');
  const avatar = avatarButton.locator('.MuiAvatar-root');
  await avatar.waitFor();
  assert.deepEqual(await avatar.boundingBox(), await avatarButton.boundingBox());
  await page.getByRole('grid').waitFor();
  await assertLayout(page, 1440, 'p04-desktop-registration-list.png');
  await openLink(page, '登记应用').click();
  const registration = page.getByRole('main');
  await select(page, '基地', 'M3 base');
  for (const [name, value] of Object.entries({
    key: 'p04-browser', name: 'P04 Browser App', client: 'p04-browser-client', audience: 'p04-browser-audience',
    redirect: fixture.origin + '/callback/p04-browser', reason: 'P04 browser registration',
  })) {
    await registration.locator('[name="' + name + '"]').fill(value);
  }
  assert(await action(registration, '登记并生成凭证').isDisabled());
  const preset = registration.getByRole('combobox', { name: /^人员管理预设/ });
  assert.equal((await preset.innerText()).trim(), '请选择人员管理预设');
  await preset.click();
  const placeholder = page.getByRole('option', { name: '请选择人员管理预设', exact: true });
  assert(await placeholder.isDisabled());
  await page.getByRole('option', { name: '生产类', exact: true }).click();
  await preset.click();
  assert(await placeholder.isDisabled());
  await page.keyboard.press('Escape');
  const saved = page.waitForResponse((response) => response.url().endsWith('/management/registrations') && response.request().method() === 'POST');
  await action(registration, '登记并生成凭证').click();
  const result = await (await saved).json();
  assert(result.client_secret && result.application_credential);
  const receipt = page.getByRole('region', { name: '操作结果' });
  await receipt.getByLabel('OIDC 客户端秘密', { exact: true }).waitFor();
  const heartbeat = await page.request.post(fixture.origin + '/v2/application/heartbeat', {
    data: { instance_name: 'p04-browser-node' }, headers: { Authorization: 'Bearer ' + result.application_credential },
  });
  assert.equal(heartbeat.status(), 200);
  await closeResult(page);
  const cache = await page.evaluate(() => JSON.stringify({ local: { ...localStorage }, session: { ...sessionStorage } }));
  assert(!cache.includes(result.client_secret) && !cache.includes(result.application_credential));
  await openLink(page, '登记应用').click();
  assert(await action(page, '登记并生成凭证').isDisabled());

  const path = '/system/registrations/' + result.id;
  await open(page, path + '?view=delivery', 'P04 Browser App');
  await page.getByRole('region', { name: '应用实例' }).getByText('p04-browser-node', { exact: true }).waitFor();
  await page.getByRole('region', { name: '交付进度' }).getByText('普通事件已确认', { exact: true }).waitFor();
  await page.getByText('已连接', { exact: true }).waitFor();
  await page.getByText(/平台凭证截止/).waitFor();
  const deliveryHeader = await assertPageHeader(page, '返回');
  const deliveryRefreshed = page.waitForResponse((response) => response.url().endsWith('/registrations/' + result.id + '/delivery'));
  await action(deliveryHeader, '刷新').click();
  assert.equal((await deliveryRefreshed).status(), 200);
  await page.getByRole('tab', { name: '生命周期与凭证', exact: true }).click();
  await page.locator('textarea[name="reason"]').fill('P04 pause');
  await action(page, '暂停应用').click();
  await closeResult(page);
  await page.getByText('已暂停', { exact: true }).waitFor();
  await page.locator('textarea[name="reason"]').fill('P04 resume');
  await action(page, '恢复应用').click();
  await closeResult(page);
  await action(page, '暂停应用').waitFor();
  await select(page, '选择操作', '设置计划注销');
  const future = new Date(Date.now() + 60 * 60 * 1000);
  const localDateTime = new Date(future.getTime() - future.getTimezoneOffset() * 60 * 1000).toISOString().slice(0, 16);
  await page.locator('input[name="close_at"]').fill(localDateTime);
  await page.locator('textarea[name="reason"]').fill('P04 scheduled closure');
  await action(page, '设置计划注销').click();
  await closeResult(page);
  await page.getByRole('tab', { name: '交付与连接', exact: true }).click();
  await page.getByText(/计划在 .* 注销/).waitFor();

  await page.getByRole('tab', { name: '接入配置', exact: true }).click();
  let submitted = 0;
  page.on('request', (request) => {
    if (request.method() === 'POST' && request.url().endsWith('/registrations/' + result.id + '/lifecycle')) submitted += 1;
  });
  await page.route('**/registrations/' + result.id + '/lifecycle', async (route) => {
    const response = await route.fetch();
    assert.equal(response.status(), 200);
    await route.abort();
  }, { times: 1 });
  await page.locator('input[name="name"]').fill('P04 Browser App Updated');
  await page.locator('textarea[name="reason"]').fill('P04 recover prior write');
  await action(page, '保存配置').click();
  await page.getByText(/提交结果待确认/).waitFor();
  const lookup = page.waitForResponse((response) => response.url().includes('/operations/by-key/'));
  await action(page, '查询操作回执').click();
  const recovered = await (await lookup).json();
  assert(submitted === 1 && recovered.operation_id);
  await closeResult(page);
  await heading(page, 'P04 Browser App Updated');
  await page.getByRole('tab', { name: '生命周期与凭证', exact: true }).click();
  await select(page, '选择操作', '重发 OIDC 客户端秘密');
  await page.locator('textarea[name="reason"]').fill('P04 clear one-time secret when leaving the lifecycle tab');
  await action(page, '重发 OIDC 客户端秘密').click();
  await receipt.getByLabel('OIDC 客户端秘密', { exact: true }).waitFor();
  await page.goBack();
  await page.waitForURL(fixture.origin + path + '?view=settings');
  await receipt.waitFor({ state: 'hidden' });
  await page.goForward();
  await page.waitForURL(fixture.origin + path + '?view=lifecycle');
  await receipt.waitFor({ state: 'hidden' });
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, path + '?view=delivery', 'P04 Browser App Updated');
  await assertLayout(page, 390, 'p04-mobile-delivery.png');
  await open(page, path + '/sources/' + fixture.ended, '来源详情');
  await page.getByText('当前范围内找不到这条记录。', { exact: true }).waitFor();
  console.log('A06–A08 registration, heartbeat, lifecycle, one-time secrets and lost response recovery passed');
}

async function invitationFlow(system, candidate) {
  await open(system, '/system/organizations?action=create', '创建组织');
  await system.locator('input[name="name"]').fill('P05 Browser Invitation Base');
  await system.locator('input[name="candidate"]').fill(fixture.candidateId);
  await system.locator('textarea[name="reason"]').fill('P05 create the first administrator invitation in the browser');
  const waiting = system.waitForResponse((response) => response.url().endsWith('/management/organizations') && response.request().method() === 'POST');
  await action(system, '邀请首任管理员').click();
  const response = await waiting;
  assert.equal(response.status(), 200);
  const invitation = await response.json();
  await closeResult(system);
  await signIn(candidate, fixture.candidate, '/account', '资料与安全');
  await viewMessage(candidate, /首任管理员邀请 · P05 Browser Invitation Base/, invitation.id, 'invitation');
  await action(candidate, '接受邀请').click();
  await candidate.locator('textarea[name="reason"]').fill('P05 recipient accepts');
  await action(candidate, '确认决定').click();
  await closeResult(candidate);
  await viewMessage(system, /待审批 · 首任管理员邀请 · P05 Browser Invitation Base/, invitation.id, 'approval');
  await action(system, '批准').click();
  await system.locator('textarea[name="reason"]').fill('P05 system enables the candidate base');
  await action(system, '确认决定').click();
  await closeResult(system);
  await system.getByText('已批准', { exact: true }).first().waitFor();
  console.log('P05-A03/A04/A05/A07 inline creation, organization search and invitation decision passed');
}

async function p06MemberFlow(page) {
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, '/account', '资料与安全');
  await page.locator('input[name="alias"]').fill('P06-Browser-Staff');
  await page.locator('input[name="alias_password"]').fill(fixture.member.password);
  const saved = page.waitForResponse((response) => response.url().endsWith('/credentials/login-alias'));
  await action(page, '保存登录别名').click();
  assert.equal((await saved).status(), 200);
  await page.getByText('登录别名已保存', { exact: true }).waitFor();

  await open(page, '/account/requests?action=create', '发起组织申请');
  const search = page.getByLabel('搜索组织名称、路径或 ID', { exact: true });
  await search.fill('P04 Wide Department / P04 Branch');
  await action(page, '下一页').waitFor();
  await action(page, '下一页').click();
  await action(page, '上一页').waitFor();
  const queried = page.waitForResponse((response) => {
    const target = new URL(response.url());
    return target.pathname.endsWith('/organization-candidates') && target.searchParams.get('q') === 'P04 Wide Department / P04 Branch 251';
  });
  await search.fill('P04 Wide Department / P04 Branch 251');
  assert.equal((await queried).status(), 200);
  const choice = page.getByRole('combobox', { name: /^目标组织/ });
  await choice.press('Space');
  const path = 'M3 base / P04 Wide Department';
  const option = page.getByRole('option', { name: 'P04 Branch 251 ' + path, exact: true });
  await option.waitFor();
  await assertOrganizationPathColor(option, path);
  await assertLayout(page, 390, 'p06-mobile-organization-options.png');
  await option.press('Enter');
  assert.match(await choice.innerText(), /P04 Branch 251/);
  await assertLayout(page, 390, 'p06-mobile-organization-picker.png');

  await page.context().clearCookies();
  await signIn(page, { ...fixture.member, login: 'P06-BROWSER-STAFF' }, '/account', '资料与安全');
  console.log('P06-A01/A05 browser saved an alias, signed back in and selected a paginated path by keyboard');
}

async function p06SystemFlow(page) {
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, '/system/accounts', '全局账号');
  await page.getByLabel(/搜索显示名、登录名、别名/).fill('p06-browser-staff');
  await page.getByRole('gridcell', { name: 'p06-browser-staff', exact: true }).waitFor();
  await page.getByRole('columnheader', { name: /^联系电话/ }).waitFor();
  await page.getByRole('columnheader', { name: /^已验证邮箱/ }).waitFor();
  await open(page, '/system/approvals', '审批待办');
  await page.getByLabel('按登录名、别名、注册申请编号或显示名查找', { exact: true }).fill('p06-browser-staff');
  await page.getByRole('gridcell', { name: 'P04 Member', exact: true }).waitFor();

  await open(page, record + '?view=directory', 'M3 p04');
  await select(page, '人员管理预设', '行政类');
  await page.getByRole('checkbox', { name: '允许同步组织、人员及直属关系' }).check();
  await page.locator('textarea[name="reason"]').fill('P06 directory authorization from the production build');
  const changed = page.waitForResponse((response) => response.url().endsWith('/directory') && response.request().method() === 'POST');
  await action(page, '保存目录授权').click();
  assert.equal((await changed).status(), 200);
  await page.getByText('目录启用时默认授权归属基地 M3 base。', { exact: true }).waitFor({ state: 'hidden' });
  const policy = await (await page.request.get(fixture.origin + '/v1/management/registrations/' + fixture.registration + '/directory')).json();
  assert.equal(policy.permission, 'mirror');
  assert.deepEqual(policy.root_ids, [fixture.base]);
  console.log('P06-A03/A04/A06 browser checked approval filtering, contact columns and directory registration');
}

async function p06PublicFlow(page) {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(fixture.origin + '/register');
  await action(page, '已有验证码').click();
  await page.getByLabel('搜索组织名称、路径或 ID', { exact: true }).fill('M3 base / P06 同路径部门');
  await page.getByRole('combobox', { name: /^基地及部门/ }).click();
  for (const id of [fixture.openMatchA, fixture.openMatchB]) {
    const option = page.getByRole('option', { name: 'P06 同路径部门 M3 base · ' + id, exact: true });
    await assertOrganizationPathColor(option, 'M3 base');
  }
  await page.keyboard.press('Escape');
  await assertLayout(page, 390, 'p06-mobile-registration-picker.png');
  console.log('P06-A05 public registration distinguished departments with the same name and path');
}

let currentPage;
try {
  const manager = currentPage = await newPage(1440);
  await publicFlow(manager);
  const staffId = await managerFlow(manager);
  await manager.context().close();
  const member = currentPage = await newPage(390, 844);
  await memberFlow(member);
  await p06MemberFlow(member);
  await member.context().close();
  const system = currentPage = await newPage(1440);
  await systemFlow(system, staffId);
  const candidate = currentPage = await newPage(390, 844);
  await invitationFlow(system, candidate);
  await candidate.context().close();
  currentPage = system;
  await p06SystemFlow(system);
  await system.context().close();
  const signup = currentPage = await newPage(390, 844);
  await p06PublicFlow(signup);
  await signup.context().close();
  assert.deepEqual(errors, []);
  console.log('Production-build browser verification passed in Chromium ' + browser.version());
} catch (error) {
  if (evidence && currentPage && !currentPage.isClosed()) {
    await currentPage.screenshot({
      path: join(evidence, 'p04-failure.png'),
      mask: [currentPage.locator('input[type="password"], input[readonly], input[name="username"]')],
      timeout: 5000,
    });
  }
  throw error;
} finally {
  await browser.close();
}
