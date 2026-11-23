import { useState } from "react";
import { Alert, Button, Chip, Dialog, DialogActions, DialogContent, DialogTitle, FormControlLabel, Checkbox, Link, MenuItem, Stack, TextField, Typography } from "@mui/material";
import { type Application, type Me, type Member, type Organization, type Request, type Result, type Source, emptyID, labels } from "../api";
import { Form, Page, Query, Records, Section, textValue as value, useQuery } from "../components";
import { PasswordField } from "./Credentials";

const option = (id: string, name: string) => <MenuItem key={id} value={id}>{name}</MenuItem>;
const label = (key: string) => labels[key] ?? key;
const id = (f: FormData, name: string) => value(f, name) || emptyID;
const scope = (org: string) => "?acting_org_id=" + encodeURIComponent(org);

export function AccountPage({ me, refresh }: { me: Me; refresh: () => void }) {
  const [saved, setSaved] = useState(false);
  const [kind, setKind] = useState("join");
  const [submitted, setSubmitted] = useState(false);
  const directory = useQuery<Organization[]>("/management/directory");
  return (
    <Page title="个人中心">
      <Section title="个人资料">
        <Typography color="text.secondary">登录名 {me.login_name}</Typography>
        <Form key={me.version} endpoint="/management/me/profile" data={(f) => ({
          display_name: value(f, "name"), phone: value(f, "phone"), expected_version: me.version,
        })} action="保存资料" onConflict={refresh} onResult={() => { setSaved(true); refresh(); }}>
          <TextField name="name" label="显示名" required defaultValue={me.display_name} slotProps={{ htmlInput: { maxLength: 160 } }} />
          <TextField name="phone" label="联系电话（可选）" defaultValue={me.phone} type="tel" autoComplete="tel" />
        </Form>
        {saved && <Alert severity="success">资料已保存。</Alert>}
      </Section>
      <Section title="登录与安全">
        <Typography>{me.email || "未绑定邮箱。绑定后可使用邮箱登录和自主找回密码。"}</Typography>
        {!me.system_admin && <Stack direction="row" sx={{ gap: 2, flexWrap: "wrap" }}>
          <Button href="/credentials/password" variant="outlined">修改密码</Button>
          <Button href="/credentials/email" variant="outlined">管理邮箱</Button>
        </Stack>}
      </Section>
      {!me.system_admin && <>
        <Section title="直属成员关系和管理职责">
          <Records columns={["组织", "关系"]} rows={[
            ...me.memberships.map((r) => ({ key: r.id, cells: [r.name, "直属成员"] })),
            ...me.duties.map((r) => ({ key: r.id, cells: [r.name, "管理员"] })),
          ]} />
        </Section>
        <Section title="发起组织申请">
          {submitted && <Alert severity="success">已提交申请。可在审批工作台查看进度。</Alert>}
          <Query query={directory}>{(organizations) => (
            <Form endpoint="/management/membership-requests" action="提交申请" onResult={() => setSubmitted(true)} data={(f) => ({
              kind, target_org_id: id(f, "target"), old_membership_id: id(f, "old"), duty_id: id(f, "duty"), reason: value(f, "reason"),
            })}>
              <TextField label="申请类型" select value={kind} onChange={(e) => setKind(e.target.value)}>
                {["join", "transfer", "leave", "resign"].map((type) => option(type, label(type)))}
              </TextField>
              {(kind === "transfer" || kind === "leave") && <>
                <Alert severity="info">本次操作只变更指定的直属成员关系。现有管理职责仍保留。</Alert>
                <TextField label="原成员关系" name="old" select required defaultValue="">
                  {me.memberships.map((r) => option(r.id, r.name))}
                </TextField>
              </>}
              {(kind === "join" || kind === "transfer") && <TextField label="目标组织" name="target" select required defaultValue="">
                {organizations.map((o) => option(o.id, o.name))}
              </TextField>}
              {kind === "resign" && <TextField label="拟卸任职责" name="duty" select required defaultValue="">
                {me.duties.map((r) => option(r.id, r.name))}
              </TextField>}
              <Reason />
            </Form>
          )}</Query>
        </Section>
      </>}
    </Page>
  );
}

export function ApprovalsPage({ me, org }: { me: Me; org: string }) {
  const [version, setVersion] = useState(0);
  const [selected, setSelected] = useState<{ request: Request; decision: string }>();
  const query = useQuery<Request[]>("/management/requests" + scope(org), version);
  const refresh = () => { setSelected(undefined); setVersion((v) => v + 1); };
  return (
    <Page title="审批工作台" actions={<Button onClick={refresh}>刷新</Button>}>
      <Section title="待办与申请记录">
        <Query query={query}>{(requests) => <Records columns={["申请", "申请人", "状态", "操作"]} rows={requests.map((r) => ({
          key: r.id + r.side,
          cells: [label(r.kind) + " · " + r.organization, r.applicant,
            <Stack direction="row" sx={{ gap: 1, flexWrap: "wrap" }}><Chip size="small" label={label(r.state)} />{r.side && <Chip size="small" variant="outlined" label={label(r.side)} />}</Stack>,
            r.state === "pending" && <Stack direction="row" sx={{ gap: 1, flexWrap: "wrap" }}>
              {r.side && <><Button size="small" onClick={() => setSelected({ request: r, decision: "approve" })}>批准</Button>
                <Button size="small" color="error" onClick={() => setSelected({ request: r, decision: "reject" })}>拒绝</Button></>}
              {r.can_accept && <Button size="small" onClick={() => setSelected({ request: r, decision: "accept" })}>接受邀请</Button>}
              {r.can_withdraw && <Button size="small" onClick={() => setSelected({ request: r, decision: "withdraw" })}>撤回</Button>}
            </Stack>],
        }))} />}</Query>
      </Section>
      {selected && <Dialog open onClose={() => setSelected(undefined)} fullWidth maxWidth="xs">
        <DialogTitle>{({ approve: "批准", reject: "拒绝", accept: "接受邀请", withdraw: "撤回" })[selected.decision]}</DialogTitle>
        <DialogContent dividers>
          <Form endpoint={"/management/requests/" + selected.request.id + "/decisions"} data={(f) => ({
            acting_org_id: me.system_admin ? selected.request.step_org_id : org, side: selected.request.side,
            decision: selected.decision, expected_version: selected.request.version, reason: value(f, "reason"),
          })} action="确认决定" onResult={refresh} onConflict={refresh}>
            <Typography>{label(selected.request.kind)} · {selected.request.organization}</Typography>
            <Reason />
          </Form>
        </DialogContent>
        <DialogActions><Button onClick={() => setSelected(undefined)}>关闭</Button></DialogActions>
      </Dialog>}
    </Page>
  );
}

type AccountAction = { member: Member; mode: "credentials" | "status" | "email" };

export function OrganizationPage({ me, org }: { me: Me; org: string }) {
  const [version, setVersion] = useState(0);
  const [result, setResult] = useState<Result>();
  const [dialog, setDialog] = useState<AccountAction>();
  const [cursor, setCursor] = useState("");
  const [history, setHistory] = useState<string[]>([]);
  const [filter, setFilter] = useState(org);
  const [kind, setKind] = useState(me.system_admin ? "base" : "department");
  const organizations = useQuery<Organization[]>("/management/organizations" + scope(org), version);
  const accounts = useQuery<{ data: Member[]; next_cursor?: string }>("/management/accounts" + scope(filter) + "&cursor=" + encodeURIComponent(cursor), version);
  const duties = useQuery<Member[]>("/management/duties" + scope(filter), version);
  const refresh = () => setVersion((n) => n + 1);
  const finish = (out: Result) => { setResult(out); setDialog(undefined); refresh(); };
  return (
    <Page title="组织与成员">
      <Query query={organizations}>{(list) => <>
        <Section title="组织">
          <Records columns={["组织", "类型", "状态"]} rows={list.map((o) => ({
            key: o.id, cells: [me.system_admin ? <Button onClick={() => { setFilter(o.id); setCursor(""); setHistory([]); }}>{o.name}</Button> : o.name, label(o.kind), label(o.state)],
          }))} />
        </Section>
        <Section title="组织管理">
          <Form endpoint="/management/organizations" action={kind === "base" ? "邀请首任管理员" : "创建子组织"}
            onResult={finish} onConflict={refresh} data={(f) => ({
              kind, name: value(f, "name"), parent_id: me.system_admin ? id(f, "parent") : org,
              candidate_id: id(f, "candidate"), initial_membership: f.has("initial"), reason: value(f, "reason"),
            })}>
            <TextField label="组织类型" select value={kind} onChange={(e) => setKind(e.target.value)}>
              {["base", "department", "subdepartment", "group"].filter((k) => k !== "base" || me.system_admin).map((k) => option(k, label(k)))}
            </TextField>
            <TextField label="名称" name="name" required />
            {me.system_admin && kind !== "base" && <TextField label="父组织" name="parent" select required defaultValue="">
              {list.filter((o) => o.state === "active").map((o) => option(o.id, o.name))}
            </TextField>}
            <TextField label="首任管理员账号 ID" name="candidate" required />
            {kind === "base" && <FormControlLabel control={<Checkbox name="initial" />} label="同时建立基地直属成员关系" />}
            <Reason />
          </Form>
        </Section>
        <Section title="代建账号">
          <Form endpoint="/management/accounts" action="创建待激活账号" onResult={finish} onConflict={refresh} data={(f) => ({
            display_name: value(f, "display"), email: value(f, "email"), acting_org_id: me.system_admin ? id(f, "org") : org,
            reason: value(f, "reason"),
          })}>
            {me.system_admin && <TextField label="直属组织" name="org" select defaultValue="">
              {option("", "暂不分配组织")}
              {list.filter((o) => o.state === "active").map((o) => option(o.id, o.name))}
            </TextField>}
            <TextField label="显示名" name="display" required />
            <TextField label="邮箱（可选）" type="email" name="email" />
            <Reason />
          </Form>
        </Section>
      </>}</Query>
      <Section title={filter === emptyID ? "账号目录" : "直属成员"}>
        {me.system_admin && filter !== emptyID && <Button sx={{ alignSelf: "start" }} onClick={() => { setFilter(emptyID); setCursor(""); setHistory([]); }}>返回全局账号</Button>}
        <Query query={accounts}>{({ data: people, next_cursor }) => <>
          <Records columns={["成员", "登录名和账号 ID", "状态", "操作"]} rows={people.map((member) => ({
            key: member.id, cells: [member.display_name, <Stack><Typography variant="body2">{member.login_name}</Typography>
              <Typography variant="caption" sx={{ overflowWrap: "anywhere" }}>{member.id}</Typography></Stack>,
            <Chip label={label(member.frozen ? "frozen" : member.state)} size="small" />,
            member.id !== me.id && <Stack direction="row" sx={{ gap: 1, flexWrap: "wrap" }}>
              <Button size="small" onClick={() => setDialog({ member, mode: "credentials" })}>{member.state === "pending" ? "发起激活" : "代办重置"}</Button>
              {member.state !== "pending" && <>
                <Button size="small" onClick={() => setDialog({ member, mode: "email" })}>代办改绑</Button>
                <Button size="small" onClick={() => setDialog({ member, mode: "status" })}>账号状态</Button>
              </>}
            </Stack>],
          }))} />
          <Stack direction="row" spacing={1}>
            {history.length > 0 && <Button onClick={() => { setCursor(history.at(-1) ?? ""); setHistory(history.slice(0, -1)); }}>上一页</Button>}
            {next_cursor && <Button onClick={() => { setHistory([...history, cursor]); setCursor(next_cursor); }}>下一页</Button>}
          </Stack>
        </>}</Query>
      </Section>
      {filter !== emptyID && <Section title="组织职责">
        <Query query={duties}>{(list) => <Records columns={["管理员", "职责 ID", "状态"]} rows={list.map((m) => ({
          key: m.membership_id, cells: [m.display_name, m.membership_id, label(m.frozen ? "frozen" : m.state)],
        }))} />}</Query>
        <Form endpoint="/management/duties" action="提交职责变更" onResult={finish} onConflict={refresh} data={(f) => ({
          acting_org_id: org, organization_id: value(f, "target") || filter, candidate_id: id(f, "candidate"),
          remove_duty_id: id(f, "duty"), reason: value(f, "reason"),
        })}>
          <TextField label="目标组织 ID（默认当前组织）" name="target" />
          <TextField label="继任或新增账号 ID" name="candidate" />
          <TextField label="卸任职责 ID" name="duty" />
          <Reason />
        </Form>
      </Section>}
      {dialog && <AccountDialog key={dialog.member.id + dialog.mode} item={dialog} org={me.system_admin ? emptyID : org} close={() => setDialog(undefined)}
        finish={finish} conflict={refresh} />}
      {result && <ResultDialog result={result} close={() => setResult(undefined)} />}
    </Page>
  );
}

function AccountDialog({ item, org, finish, close, conflict }: {
  item: AccountAction; org: string; finish: (result: Result) => void; close: () => void; conflict: () => void;
}) {
  const changeEmail = item.mode === "email";
  const action = changeEmail ? "change" : item.member.state === "pending" ? "activate" : "reset";
  const credential = item.mode !== "status";
  const base = "/management/accounts/" + item.member.id;
  return (
    <Dialog open fullWidth maxWidth="xs" onClose={close}>
      <DialogTitle>{changeEmail ? "代办改绑邮箱" : credential ? (action === "activate" ? "发起激活" : "代办重置") : "更新账号状态"}</DialogTitle>
      <DialogContent dividers>
        <Typography gutterBottom>{item.member.display_name} · {item.member.login_name}</Typography>
        {credential ? <Form endpoint={base + "/credential-actions"} action="生成行动" onResult={finish} onConflict={conflict} data={(f) => ({
          acting_org_id: org, purpose: action, channel: changeEmail ? "email" : value(f, "channel"), reason: value(f, "reason"),
          email: value(f, "email"),
          current_password: value(f, "password"), identity_verified: f.has("verified"),
        })}>
          {changeEmail ? <TextField name="email" label="由本人验证的新邮箱" type="email" required /> :
            <TextField name="channel" label="交付方式" select required defaultValue="in_person">
              {option("in_person", "当面交付")}{option("email", "发送邮件")}
            </TextField>}
          <FormControlLabel control={<Checkbox name="verified" required />} label="已核验受领人身份" />
          <Reason />
          <PasswordField label="验证管理员当前密码" name="password" />
        </Form> : <Form endpoint={base + "/status"} action="保存状态" onResult={finish} onConflict={conflict}
          confirm="此变更将影响该账号的平台会话和应用准入。确定提交？" data={(f) => ({
            acting_org_id: org, state: value(f, "state"), frozen: f.has("frozen"), immediate: f.has("immediate"),
            expected_version: item.member.version, reason: value(f, "reason"),
          })}>
          <TextField name="state" label="账号状态" select required defaultValue={item.member.state}>
            {option("active", "有效")}{option("disabled", "停用")}
          </TextField>
          <FormControlLabel control={<Checkbox name="frozen" defaultChecked={item.member.frozen} />} label="冻结账号" />
          <FormControlLabel control={<Checkbox name="immediate" />} label="立即撤销应用会话" />
          <Reason />
        </Form>}
      </DialogContent>
      <DialogActions><Button onClick={close}>关闭</Button></DialogActions>
    </Dialog>
  );
}

function Reason() {
  return <TextField name="reason" label="原因" required multiline minRows={2} slotProps={{ htmlInput: { maxLength: 1000 } }} />;
}

function ResultDialog({ result, close }: { result: Result; close: () => void }) {
  const secret = result.action_code || result.client_secret || result.application_credential;
  return (
    <Dialog open onClose={close} fullWidth maxWidth="sm">
      <DialogTitle>操作结果</DialogTitle>
      <DialogContent dividers>
        <Stack spacing={2}>
          {secret && <Alert severity="warning">以下凭据仅在本次结果中展示。请通过约定渠道交付。</Alert>}
          {result.login_name && <TextField label="登录名" value={result.login_name} slotProps={{ input: { readOnly: true } }} />}
          {result.action_code && <>
            <TextField label="一次性行动码" value={result.action_code} slotProps={{ input: { readOnly: true } }} />
            <Typography variant="body2">受领人可在行动页面自行设置密码。激活码有效期 24 小时，重置码有效期 30 分钟。</Typography>
          </>}
          {result.client_secret && <TextField label="OIDC 客户端秘密" value={result.client_secret} slotProps={{ input: { readOnly: true } }} />}
          {result.application_credential && <TextField label="应用接入凭证" value={result.application_credential} slotProps={{ input: { readOnly: true } }} />}
          {result.secret_unavailable && <Alert severity="info">操作已提交。凭据只能展示一次，若未收到请通过有权账号重新发起。</Alert>}
          {result.state === "mail_pending" && <Alert severity="info">邮件已排队。</Alert>}
          {!secret && !result.login_name && result.state !== "mail_pending" && <Typography>操作已提交。</Typography>}
        </Stack>
      </DialogContent>
      <DialogActions><Button onClick={close}>完成</Button></DialogActions>
    </Dialog>
  );
}

export function ApplicationsPage({ me, org }: { me: Me; org: string }) {
  const [version, setVersion] = useState(0);
  const [result, setResult] = useState<Result>();
  const [application, setApplication] = useState<Application>();
  const directory = useQuery<Organization[]>("/management/directory");
  const query = useQuery<Application[]>("/management/registrations" + scope(org), version);
  const refresh = () => setVersion((v) => v + 1);
  return (
    <Page title="应用与授权">
      <Section title="应用登记">
        <Query query={query}>{(apps) => <Records columns={["应用", "OIDC 客户端", "状态", "来源"]} rows={apps.map((a) => ({
          key: a.id, cells: [a.name, a.client_id, <Chip size="small" label={label(a.state)} />,
            <Button onClick={() => setApplication(a)} size="small">授权来源</Button>],
        }))} />}</Query>
        <Link href="/v1/public/integration/guide.md">接入指南</Link>
      </Section>
      {me.system_admin && <Section title="登记应用">
        <Query query={directory}>{(list) => (
          <Form endpoint="/management/registrations" action="登记并生成凭证" onResult={(out) => { setResult(out); refresh(); }} data={(f) => ({
            base_id: id(f, "base"), app_key: value(f, "key"), name: value(f, "name"), client_id: value(f, "client"),
            audience: value(f, "audience"), redirect_uri: value(f, "redirect"), ttl_seconds: Number(value(f, "ttl")), reason: value(f, "reason"),
          })}>
            <TextField label="基地" name="base" select required defaultValue="">
              {list.filter((o) => o.kind === "base").map((o) => option(o.id, o.name))}
            </TextField>
            <TextField label="应用标识" name="key" required />
            <TextField label="显示名称" name="name" required />
            <TextField label="OIDC 客户端 ID" name="client" required />
            <TextField label="应用受众" name="audience" required />
            <TextField label="准确的回调地址" type="url" name="redirect" required />
            <TextField label="应用凭证有效期（秒）" name="ttl" type="number" required defaultValue={86400} slotProps={{ htmlInput: { min: 1 } }} />
            <Reason />
          </Form>
        )}</Query>
      </Section>}
      {application && <SourcesDialog key={application.id} application={application} me={me} org={org} close={() => setApplication(undefined)} />}
      {result && <ResultDialog result={result} close={() => setResult(undefined)} />}
    </Page>
  );
}

function SourcesDialog({ application, me, org, close }: { application: Application; me: Me; org: string; close: () => void }) {
  const [version, setVersion] = useState(0);
  const [revoking, setRevoking] = useState<Source>();
  const query = useQuery<Source[]>("/management/registrations/" + application.id + "/sources" + scope(org), version);
  const refresh = () => { setRevoking(undefined); setVersion((v) => v + 1); };
  return (
    <Dialog open onClose={close} fullWidth maxWidth="md">
      <DialogTitle>{application.name} · 授权来源</DialogTitle>
      <DialogContent dividers>
        <Stack spacing={3}>
          <Alert severity="info">基地直属成员、基地管理员和部门管理员按身份规则取得本基地应用资格。</Alert>
          <Query query={query}>{(list) => <>
            <Records columns={["组织", "权利", "来源和上游", "状态", "操作"]} rows={list.map((s) => ({
              key: s.id, cells: [s.organization, label(s.kind), <Stack><Typography variant="caption">{s.id}</Typography>
                {s.upstream_id !== emptyID && <Typography variant="caption">上游 {s.upstream_id}</Typography>}</Stack>,
              s.active ? "有效" : "已终止", s.active && s.kind !== "root_distribution" && <Button size="small" onClick={() => setRevoking(s)}>撤销</Button>],
            }))} />
            {revoking && <Section title="撤销来源">
              <Form key={revoking.id} endpoint={"/management/grants/" + revoking.id + "/revoke"} action="确认撤销" onResult={refresh} onConflict={refresh}
                confirm="依赖此来源的下游将一起失效。其他独立来源继续有效。确定撤销？" data={(f) => ({
                  acting_org_id: org, immediate: f.has("immediate"), reason: value(f, "reason"),
                })}>
                <FormControlLabel control={<Checkbox name="immediate" />} label="失去最后来源时立即撤销会话" />
                <Reason />
              </Form>
            </Section>}
            {!me.system_admin && <Section title="授予应用权利">
              <Form endpoint="/management/grants" action="授予" onResult={refresh} onConflict={refresh} data={(f) => ({
                acting_org_id: org, registration_id: application.id, upstream_id: id(f, "upstream"), target_org_id: id(f, "target"),
                membership_id: id(f, "member"), kind: value(f, "kind"), reason: value(f, "reason"),
              })}>
                <TextField name="upstream" label="上游来源" select required defaultValue="">
                  {list.filter((s) => s.active && s.organization_id === org && s.kind.endsWith("distribution")).map((s) => option(s.id, s.organization + " · " + label(s.kind)))}
                </TextField>
                <TextField name="kind" label="授予权利" select required defaultValue="org_use">
                  {["org_use", "member_use", "distribution"].map((kind) => option(kind, label(kind)))}
                </TextField>
                <TextField label="目标组织 ID" name="target" required />
                <TextField label="直属关系 ID（授予个人使用权时填写）" name="member" />
                <Reason />
              </Form>
            </Section>}
          </>}</Query>
        </Stack>
      </DialogContent>
      <DialogActions><Button onClick={close}>关闭</Button></DialogActions>
    </Dialog>
  );
}
