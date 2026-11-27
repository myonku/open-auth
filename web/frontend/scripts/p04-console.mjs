import assert from 'node:assert/strict';
import { mkdir, readFile } from 'node:fs/promises';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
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
  await page.locator('input[name="username"]').fill(identity.login);
  const password = page.locator('input[name="password"]');
  await password.fill(identity.password);
  await password.press('Enter');
  await page.waitForURL(fixture.origin + path);
  await heading(page, title);
}

async function select(page, label, name) {
  await page.getByRole('combobox', { name: new RegExp('^' + label) }).click();
  await page.getByRole('option', { name }).click();
}

async function closeResult(page) {
  const result = page.getByRole('dialog', { name: '操作结果' });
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

async function publicFlow(page) {
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, '/onboarding', '应用接入');
  await assertPageHeader(page);
  for (const [path, title] of [['guide', '接入指南'], ['protocol', '接入协议']]) {
    await open(page, '/onboarding/' + path, title);
    const header = await assertPageHeader(page);
    const source = openLink(header, '查看原文');
    assert.equal(await source.getAttribute('href'), '/v1/public/integration/' + path + '.md');
    const [refreshBox, sourceBox] = await Promise.all([action(header, '刷新').boundingBox(), source.boundingBox()]);
    assert.equal(refreshBox.y, sourceBox.y);
    assert.equal(refreshBox.height, sourceBox.height);
    await page.getByRole('article').waitFor();
    await assertLayout(page, 390, path === 'guide' ? 'p04-mobile-integration-guide.png' : undefined);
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
  await action(page, '代建账号').click();
  await page.locator('input[name="name"]').fill('discarded scope draft');
  await page.keyboard.press('Escape');
  await openLink(page, '更换履职组织').click();
  await openLink(page, /M3 base/).click();
  await heading(page, 'M3 base');
  await page.getByRole('region', { name: '直属子组织' }).getByRole('link', { name: /P04 Department Updated/ }).waitFor();
  await openLink(page.getByRole('region', { name: '审批待办' }), '查看全部审批').waitFor();
  const overviewHeader = await assertPageHeader(page);
  const rename = action(page, '更名');
  await rename.waitFor();
  assert.equal(await action(overviewHeader, '更名').count(), 0);
  const organizationSummary = page.getByRole('main').locator('dl').first();
  assert(await rename.evaluate((button, summary) => Boolean(summary.compareDocumentPosition(button) & Node.DOCUMENT_POSITION_FOLLOWING),
    await organizationSummary.elementHandle()));
  await assertLayout(page, 1440, 'p04-desktop-workspace.png');
  await openLink(page.getByRole('main'), '直属成员').click();
  await action(page, '代建账号').click();
  assert.equal(await page.locator('input[name="name"]').inputValue(), '');
  await page.locator('input[name="name"]').fill('P04 Browser Staff');
  await page.locator('textarea[name="reason"]').fill('P04 create direct member');
  const created = page.waitForResponse((response) => response.url().endsWith('/management/accounts') && response.request().method() === 'POST');
  await action(page, '创建待激活账号').click();
  const staff = await (await created).json();
  assert(staff.id && staff.login_name);
  await closeResult(page);
  const staffPath = base + '/members/' + staff.id;
  await open(page, staffPath, 'P04 Browser Staff');
  await page.getByRole('region', { name: '本组织直属关系' }).getByText('直属关系 ID', { exact: true }).waitFor();
  await action(page.getByRole('region', { name: '账号与凭据' }), '发起激活').click();
  await page.locator('input[name="verified"]').check();
  await page.locator('input[name="password"]').fill(fixture.manager.password);
  await page.locator('textarea[name="reason"]').fill('P04 verify recipient for activation');
  const issued = page.waitForResponse((response) => response.url().endsWith('/credential-actions') && response.request().method() === 'POST');
  await action(page, '生成行动').click();
  const activation = await (await issued).json();
  assert(activation.action_code && activation.operation_id);
  await page.getByRole('dialog', { name: '操作结果' }).waitFor();
  await openLink(page, '查看操作回执').click();
  await heading(page, '操作回执');
  await assertPageHeader(page, '返回');
  assert.equal(await page.locator('input[readonly]').count(), 0);
  const redeemed = await page.request.post(fixture.origin + '/v1/credentials/actions/redeem', {
    data: { action_code: activation.action_code, new_password: crypto.randomUUID() },
    headers: { Origin: fixture.origin, 'Idempotency-Key': crypto.randomUUID() },
  });
  assert.equal(redeemed.status(), 200);
  await open(page, staffPath, 'P04 Browser Staff');
  await action(page, '申请初次下派').click();
  await select(page, '接收组织', 'P04 Department Updated');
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
  await action(page, '变更职责').click();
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

  await page.goto(fixture.origin + '/organizations?account=' + fixture.memberId + '&scope=' + fixture.department);
  await page.waitForURL(fixture.origin + department + '/members/' + fixture.memberId);
  await heading(page, 'P04 Member');
  await open(page, base + '/children/' + fixture.group, '组织详情');
  await page.getByText(/无权执行此操作/).waitFor();
  await open(page, '/orgs/' + fixture.group + '/members', '无法访问当前范围');
  assert.equal(await page.getByRole('navigation', { name: '主导航' }).filter({ visible: true }).getByText('系统管理', { exact: true }).count(), 0);
  console.log('A01–A03 desktop scope, deep links, 409, legacy member and draft reset passed');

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
  await action(page, '授予应用权利').click();
  await select(page, '上游来源', /基地分发权/);
  const tree = page.getByRole('tree', { name: '组织树' });
  const branch = tree.getByRole('treeitem').filter({ has: page.getByText('P04 Department Updated', { exact: true }) }).first();
  await branch.focus();
  await branch.press('ArrowRight');
  await tree.getByText('P04 Other Group', { exact: true }).click();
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
  await action(page, '授予应用权利').click();
  await select(page, '上游来源', /组织分发权/);
  await select(page, '授予权利', '个人使用权');
  await page.getByRole('dialog').getByLabel(/搜索显示名/).fill('P04 Browser Staff');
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
  console.log('A06 and A07 scoped receipt, automatic audit filter, CSV and 401 recovery passed');
}

async function memberFlow(page) {
  await signIn(page, fixture.member, '/account', '个人中心');
  assert.equal(await page.getByRole('navigation', { name: '主导航' }).filter({ visible: true }).getByText('系统管理', { exact: true }).count(), 0);
  await openLink(page.getByRole('main'), '在组织树中定位').first().waitFor();
  const rosterButton = action(page, 'P04 Group的直属成员');
  await rosterButton.click();
  const roster = page.getByRole('dialog', { name: 'P04 Group的直属成员' });
  await action(roster, '下一页').click();
  await action(roster, '上一页').click();
  await page.keyboard.press('Escape');
  await roster.waitFor({ state: 'hidden' });
  await page.waitForFunction(() => document.activeElement?.getAttribute('aria-label') === 'P04 Group的直属成员');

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
  const wide = tree.getByText('P04 Wide Department', { exact: true }).locator('xpath=ancestor::li[@role="treeitem"][1]');
  await wide.focus();
  await wide.press('ArrowRight');
  const more = tree.getByText('加载更多', { exact: true });
  await more.waitFor();
  const moreResponse = page.waitForResponse((response) => response.url().includes('/directory/children?') && response.url().includes('&cursor='));
  await more.click();
  assert.equal((await moreResponse).status(), 200);
  await assertLayout(page, 390, 'p04-mobile-tree.png');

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
  await page.getByText('登记当前可用', { exact: true }).waitFor();
  await page.getByText('基地直属成员', { exact: true }).waitFor();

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

async function systemFlow(page) {
  await signIn(page, fixture.system, '/account', '个人中心');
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
  await action(page, '查询').click();
  await page.getByRole('gridcell', { name: 'P04 Member', exact: true }).waitFor();
  await action(page, '代建账号').click();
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

  await open(page, '/system/registrations', '应用登记');
  const registrationsHeader = await assertPageHeader(page);
  assert.equal(await openLink(registrationsHeader, '接入文档').count(), 0);
  const docsLink = openLink(page, '接入文档');
  const [refreshSize, docsSize] = await Promise.all([action(registrationsHeader, '刷新').boundingBox(), docsLink.boundingBox()]);
  assert.equal(refreshSize.height, docsSize.height);
  const avatarButton = action(page, '账号操作');
  const avatar = avatarButton.locator('.MuiAvatar-root');
  await avatar.waitFor();
  assert.deepEqual(await avatar.boundingBox(), await avatarButton.boundingBox());
  await page.getByRole('grid').waitFor();
  await assertLayout(page, 1440, 'p04-desktop-registration-list.png');
  await action(page, '登记应用').click();
  const registration = page.getByRole('dialog', { name: '登记应用' });
  await select(page, '基地', 'M3 base');
  for (const [name, value] of Object.entries({
    key: 'p04-browser', name: 'P04 Browser App', client: 'p04-browser-client', audience: 'p04-browser-audience',
    redirect: fixture.origin + '/callback/p04-browser', reason: 'P04 browser registration',
  })) {
    await registration.locator('[name="' + name + '"]').fill(value);
  }
  const saved = page.waitForResponse((response) => response.url().endsWith('/management/registrations') && response.request().method() === 'POST');
  await action(registration, '登记并生成凭证').click();
  const result = await (await saved).json();
  assert(result.client_secret && result.application_credential);
  const receipt = page.getByRole('dialog', { name: '操作结果' });
  await receipt.getByLabel('OIDC 客户端秘密', { exact: true }).waitFor();
  const heartbeat = await page.request.post(fixture.origin + '/v1/application/heartbeat', {
    data: { instance_name: 'p04-browser-node' }, headers: { Authorization: 'Bearer ' + result.application_credential },
  });
  assert.equal(heartbeat.status(), 200);
  await closeResult(page);
  const cache = await page.evaluate(() => JSON.stringify({ local: { ...localStorage }, session: { ...sessionStorage } }));
  assert(!cache.includes(result.client_secret) && !cache.includes(result.application_credential));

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

let currentPage;
try {
  const manager = currentPage = await newPage(1440);
  await publicFlow(manager);
  await managerFlow(manager);
  await manager.context().close();
  const member = currentPage = await newPage(390, 844);
  await memberFlow(member);
  await member.context().close();
  const system = currentPage = await newPage(1440);
  await systemFlow(system);
  await system.context().close();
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
