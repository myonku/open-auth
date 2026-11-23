import { useState } from "react";
import { Alert, Box, Button, FormControl, FormLabel, Link, MenuItem, Stack, TextField, Typography } from "@mui/material";
import { AuthPage, Form, Query, textValue, useQuery } from "../components";
import { labels, type Organization, type Result } from "../api";

export function meta(name: string) {
  return document.querySelector<HTMLMetaElement>('meta[name="' + name + '"]')?.content ?? "";
}

export function SignIn() {
  return (
    <AuthPage title="登录 OpenAuth">
      {meta("login-failed") === "true" && <Alert severity="error">登录失败。请检查登录名和密码，或重新发起登录。</Alert>}
      <Box component="form" action={meta("login-action")} method="post" sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        <input type="hidden" name="interaction" value={meta("login-interaction")} />
        <FormControl>
          <FormLabel htmlFor="username">登录名或已验证邮箱</FormLabel>
          <TextField id="username" name="username" autoComplete="username" required autoFocus slotProps={{ htmlInput: { maxLength: 254 } }} />
        </FormControl>
        <FormControl>
          <FormLabel htmlFor="password">密码</FormLabel>
          <TextField id="password" name="password" type="password" autoComplete="current-password" required />
        </FormControl>
        <Button fullWidth type="submit" variant="contained">登录</Button>
      </Box>
      <Stack direction="row" sx={{ justifyContent: "space-between" }}>
        <Link href="/credentials/recovery" variant="body2">找回密码</Link>
        <Link href="/register" variant="body2">申请注册</Link>
      </Stack>
      <Link href="/credentials/action" variant="body2">使用管理员交付的行动码</Link>
    </AuthPage>
  );
}

export function SignOut() {
  return (
    <AuthPage title="退出中央登录">
      <Typography>退出后，此浏览器的 OpenAuth 会话将结束。已经建立的业务应用会话按各自的有效期处理。</Typography>
      <Stack component="form" action={meta("logout-action")} method="post" spacing={2}>
        <input type="hidden" name="confirmation" value={meta("logout-confirmation")} />
        <Button type="submit" variant="contained">确认退出</Button>
        <Link href="/account">返回个人中心</Link>
      </Stack>
    </AuthPage>
  );
}

function useCode() {
  const [code] = useState(() => {
    const p = new URLSearchParams(location.hash.slice(1)).get("code") ?? "";
    if (p) history.replaceState(null, "", location.pathname);
    return p;
  });
  return code;
}

export function Recovery() {
  const [sent, setSent] = useState(false);
  return (
    <AuthPage title="找回密码">
      {sent ? <Alert severity="info">请求已受理。如果地址符合找回条件，请查收邮件。</Alert> :
        <Form publicRoute endpoint="/credentials/recovery" data={(f) => ({ email: textValue(f, "email") })}
          action="发送找回邮件" onResult={() => setSent(true)}>
          <TextField name="email" label="已验证邮箱" required type="email" autoComplete="email" />
        </Form>}
      <Typography variant="body2" color="text.secondary">没有可用邮箱时，请联系管理员核验身份并领取一次性行动码。</Typography>
      <Link href="/credentials/action">输入行动码</Link>
    </AuthPage>
  );
}

export function CredentialAction() {
  const code = useCode();
  const [done, setDone] = useState(false);
  return (
    <AuthPage title="设置新密码">
      {done ? <>
        <Alert severity="success">密码已设置。可使用登录名或已验证邮箱登录。</Alert>
        <Button href="/platform/login" variant="contained">前往登录</Button>
      </> : <Form publicRoute endpoint="/credentials/actions/redeem"
        data={(f) => ({ action_code: textValue(f, "code"), new_password: textValue(f, "password") })}
        action="设置密码" onResult={() => setDone(true)}>
        <TextField label="一次性行动码" name="code" required defaultValue={code} autoComplete="off" />
        <PasswordField label="新密码" name="password" fresh />
      </Form>}
    </AuthPage>
  );
}

export function EmailConfirmation() {
  const code = useCode();
  const [done, setDone] = useState(false);
  return (
    <AuthPage title="确认新邮箱">
      {done ? <>
        <Alert severity="success">新邮箱已绑定。请重新登录。</Alert>
        <Button href="/platform/login" variant="contained">重新登录</Button>
      </> : <Form publicRoute endpoint="/credentials/email-actions/redeem" data={(f) => ({ action_code: textValue(f, "code") })}
        action="确认绑定新邮箱" onResult={() => setDone(true)}>
        <TextField label="邮箱确认码" name="code" defaultValue={code} autoComplete="off" required />
      </Form>}
    </AuthPage>
  );
}

export function ChangePassword() {
  const [done, setDone] = useState(false);
  return (
    <AuthPage title="修改密码">
      {done ? <>
        <Alert severity="success">密码已更新。请重新登录。</Alert>
        <Button href="/platform/login" variant="contained">重新登录</Button>
      </> : <Form publicRoute endpoint="/credentials/password" data={(f) => ({
        current_password: textValue(f, "current"), new_password: textValue(f, "new"),
      })} action="更新密码" onResult={() => setDone(true)}>
        <PasswordField label="当前密码" name="current" />
        <PasswordField label="新密码" name="new" fresh />
      </Form>}
      <Link href="/account">返回个人中心</Link>
    </AuthPage>
  );
}

export function EmailBinding({ email }: { email: string }) {
  const code = useCode();
  const [address, setAddress] = useState("");
  const [sent, setSent] = useState(false);
  const [done, setDone] = useState(false);
  return (
    <AuthPage title="管理邮箱">
      {done ? <>
        <Alert severity="success">邮箱设置已更新。请重新登录。</Alert>
        <Button href="/platform/login" variant="contained">重新登录</Button>
      </> : <>
        <Typography color="text.secondary">{email ? "当前绑定 " + email : "当前未绑定邮箱"}</Typography>
        {!sent && !code && <Form publicRoute endpoint="/credentials/email-verifications" data={(f) => {
          const next = textValue(f, "email");
          setAddress(next);
          return { email: next, current_password: textValue(f, "password") };
        }} action="发送验证邮件" onResult={() => setSent(true)}>
          <TextField label="新邮箱" name="email" type="email" required autoComplete="email" />
          <PasswordField label="当前密码" name="password" />
        </Form>}
        {(sent || code) && <Form publicRoute endpoint="/credentials/email-binding" data={(f) => ({
          email: textValue(f, "email"), current_password: textValue(f, "password"), verification_code: textValue(f, "code"),
        })} action="确认绑定" onResult={() => setDone(true)}>
          {sent && <Alert severity="info">请求已受理。请查收邮件并填写验证码。</Alert>}
          <TextField label="新邮箱" name="email" type="email" required defaultValue={address} autoComplete="email" />
          <TextField label="验证码" name="code" required defaultValue={code} autoComplete="off" />
          <PasswordField label="当前密码" name="password" />
        </Form>}
        {email && !sent && !code && <Form publicRoute endpoint="/credentials/email-binding"
          data={(f) => ({ current_password: textValue(f, "password") })} action="解除绑定"
          confirm="解除后无法使用旧邮箱登录和自主找回。确定解除？" onResult={() => setDone(true)}>
          <PasswordField label="解除绑定时验证当前密码" name="password" />
        </Form>}
      </>}
      <Link href="/account">返回个人中心</Link>
    </AuthPage>
  );
}

export function Register() {
  const code = useCode();
  const [sent, setSent] = useState(false);
  const [submitted, setSubmitted] = useState(false);
  const [status, setStatus] = useState<Result>();
  const organizations = useQuery<Organization[]>("/registration/organizations");
  return (
    <AuthPage title="申请注册">
      {submitted ? <Alert severity="success">申请已受理。获批后请通过邮箱设置密码并激活账号。</Alert> : <>
        {!code && <Form publicRoute endpoint="/registration/email-verifications" data={(f) => ({ email: textValue(f, "email") })}
          action="发送验证邮件" onResult={() => setSent(true)}>
          <TextField name="email" label="邮箱" required type="email" autoComplete="email" />
        </Form>}
        {sent && <Alert severity="info">请求已受理。如果地址可用于注册，请查收验证邮件。</Alert>}
        {(sent || code) && <Query query={organizations}>{(list) => {
          const departments = list.filter((o) => o.kind === "department");
          const names = new Map(list.map((o) => [o.id, o.name]));
          return departments.length ? (
            <Form publicRoute endpoint="/registration/requests" data={(f) => ({
              organization_id: textValue(f, "org"), display_name: textValue(f, "display"), verification_code: textValue(f, "code"),
            })} action="提交申请" onResult={() => setSubmitted(true)}>
              <TextField name="display" label="显示名" required autoComplete="name" />
              <TextField name="org" label="基地及部门" select required defaultValue="">
                {departments.map((o) => <MenuItem key={o.id} value={o.id}>{names.get(o.parent_id)} / {o.name}</MenuItem>)}
              </TextField>
              <TextField name="code" label="邮箱验证码" defaultValue={code} required autoComplete="off" />
            </Form>
          ) : <Alert severity="info">暂无开放注册的部门。请联系管理员。</Alert>;
        }}</Query>}
      </>}
      {submitted && <>
        <Form publicRoute endpoint="/registration/requests/status" data={(f) => ({ verification_code: textValue(f, "code") })}
          action="查询申请状态" onResult={setStatus}>
          <TextField name="code" label="邮箱验证码" defaultValue={code} autoComplete="off" required />
        </Form>
        {status && <Alert severity="info">申请状态 {labels[status.state] ?? status.state}</Alert>}
        {status?.state === "pending" && <Form publicRoute endpoint="/registration/requests/withdraw"
          data={(f) => ({ verification_code: textValue(f, "code") })} action="撤回申请" confirm="撤回后需重新申请。确定撤回？" onResult={setStatus}>
          <TextField name="code" label="撤回时使用的邮箱验证码" defaultValue={code} autoComplete="off" required />
        </Form>}
      </>}
      <Link href="/platform/login">返回登录</Link>
    </AuthPage>
  );
}

export function PasswordField({ label, name, fresh }: { label: string; name: string; fresh?: boolean }) {
  return (
    <TextField type="password" label={label} name={name} required
      autoComplete={fresh ? "new-password" : "current-password"} helperText={fresh ? "至少 15 个字符" : undefined}
      slotProps={{ htmlInput: { minLength: fresh ? 15 : undefined, maxLength: 128 } }} />
  );
}
