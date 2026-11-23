import { useState } from "react";
import { Alert, Link, MenuItem, Stack, TextField } from "@mui/material";
import { AuthPage, Form, Query, textValue, useQuery } from "../components";
import { labels, type Organization, type Result } from "../api";
import { useCode } from "./Credentials";

export function Register() {
  const code = useCode();
  return <RegistrationForm key={code} code={code} />;
}

function RegistrationForm({ code }: { code: string }) {
  const [sent, setSent] = useState(false);
  const [submission, setSubmission] = useState<Result>();
  const organizations = useQuery<Organization[]>("/registration/organizations");
  return (
    <AuthPage title="申请注册">
      <Form publicRoute endpoint="/registration/email-verifications" data={(f) => ({ email: textValue(f, "email") })}
        action="发送验证邮件" onResult={() => setSent(true)}>
        <TextField name="email" label="邮箱" required type="email" autoComplete="email" />
      </Form>
      {sent && <Alert severity="info">请求已受理。如果地址可用于注册或查询，请查收验证邮件。</Alert>}
      {submission ? (
        submission.state === "pending"
          ? <Alert severity="success">申请已受理。获批后请通过邮箱设置密码并激活账号。</Alert>
          : <Alert severity="info">请求已受理。如已提交申请，可查询申请状态。</Alert>
      ) : <>
        {(sent || code) && <Query query={organizations}>{(list) => {
          const departments = list.filter((o) => o.kind === "department");
          const names = new Map(list.map((o) => [o.id, o.name]));
          return departments.length ? (
            <Form publicRoute endpoint="/registration/requests" data={(f) => ({
              organization_id: textValue(f, "org"), display_name: textValue(f, "display"), verification_code: textValue(f, "code"),
            })} action="提交申请" onResult={setSubmission}>
              <TextField name="display" label="显示名" required autoComplete="name" />
              <TextField name="org" label="基地及部门" select required defaultValue="">
                {departments.map((o) => <MenuItem key={o.id} value={o.id}>{names.get(o.parent_id)} / {o.name}</MenuItem>)}
              </TextField>
              <TextField name="code" label="邮箱验证码" defaultValue={code} required autoComplete="off" />
            </Form>
          ) : <Alert severity="info">暂无开放注册的部门。请联系管理员。</Alert>;
        }}</Query>}
      </>}
      <RegistrationStatus code={code} />
      <Link href="/platform/login">返回登录</Link>
    </AuthPage>
  );
}

function RegistrationStatus({ code }: { code: string }) {
  const [verificationCode, setVerificationCode] = useState(code);
  const [status, setStatus] = useState<Result>();
  return (
    <Stack spacing={2}>
      <Form publicRoute endpoint="/registration/requests/status" data={() => {
        setStatus(undefined);
        return { verification_code: verificationCode };
      }}
        action="查询申请状态" onResult={setStatus}>
        <TextField label="查询用邮箱验证码" value={verificationCode} onChange={(event) => {
          setVerificationCode(event.target.value);
          setStatus(undefined);
        }} autoComplete="off" required />
      </Form>
      {status && <Alert severity="info">申请状态 {labels[status.state] ?? status.state}</Alert>}
      {status?.state === "pending" && <Form publicRoute endpoint="/registration/requests/withdraw"
        data={() => ({ verification_code: verificationCode })} action="撤回申请"
        confirm="撤回后需重新申请。确定撤回？" onConflict={() => setStatus(undefined)} onResult={setStatus} children={null} />}
    </Stack>
  );
}
