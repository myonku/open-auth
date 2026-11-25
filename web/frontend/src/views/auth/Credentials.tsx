import { useState } from 'react';
import Alert from '@mui/material/Alert';
import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import AuthLayout from '../../layouts/AuthLayout';
import Field, { PasswordField } from '../../components/forms/Field';
import MutationForm, { text } from '../../components/forms/MutationForm';
import useMailCode from '../../hooks/useMailCode';

function SignInLink() {
  const { t } = useTranslation('common');
  return <Button href="/platform/login" variant="outlined" fullWidth>{t('actions.goToSignIn')}</Button>;
}

function AccountLink() {
  const { t } = useTranslation('common');
  return <Button component={Link} to="/account" variant="outlined" fullWidth>{t('actions.backToAccount')}</Button>;
}

export function Recovery() {
  const { t } = useTranslation('auth');
  const [sent, setSent] = useState(false);
  return (
    <AuthLayout title={t('credentials.recovery.title')} footer={
      <>
        <Button component={Link} to="/credentials/action" variant="outlined" fullWidth>{t('credentials.useActionCode')}</Button>
        <SignInLink />
      </>
    }>
      {sent ? <Alert severity="info">{t('credentials.recovery.received')}</Alert> : (
        <MutationForm endpoint="/credentials/recovery" action={t('credentials.recovery.send')}
          fields={(data) => ({ email: text(data, 'email') })} onSuccess={() => setSent(true)}>
          <Field name="email" label={t('credentials.recovery.verifiedEmail')} required type="email" autoComplete="email" placeholder="you@example.com" />
        </MutationForm>
      )}
    </AuthLayout>
  );
}

export function RedeemCredential() {
  const { t } = useTranslation('auth');
  const code = useMailCode();
  const [done, setDone] = useState(false);
  return (
    <AuthLayout title={t('credentials.redeem.title')} footer={<SignInLink />}>
      {done ? <Alert severity="success">{t('credentials.redeem.done')}</Alert> : (
        <MutationForm key={code} endpoint="/credentials/actions/redeem" action={t('credentials.redeem.submit')}
          fields={(data) => ({ action_code: text(data, 'code'), new_password: text(data, 'password') })}
          onSuccess={() => setDone(true)}>
          <Field label={t('credentials.fields.actionCode')} name="code" required defaultValue={code} autoComplete="off" />
          <PasswordField label={t('credentials.fields.newPassword')} name="password" fresh />
        </MutationForm>
      )}
    </AuthLayout>
  );
}

export function ConfirmEmail() {
  const { t } = useTranslation('auth');
  const code = useMailCode();
  const [done, setDone] = useState(false);
  return (
    <AuthLayout title={t('credentials.confirmEmail.title')} footer={<SignInLink />}>
      {done ? <Alert severity="success">{t('credentials.confirmEmail.done')}</Alert> : (
        <MutationForm key={code} endpoint="/credentials/email-actions/redeem" action={t('credentials.confirmEmail.submit')}
          fields={(data) => ({ action_code: text(data, 'code') })} onSuccess={() => setDone(true)}>
          <Field label={t('credentials.confirmEmail.code')} name="code" required defaultValue={code} autoComplete="off" />
        </MutationForm>
      )}
    </AuthLayout>
  );
}

export function ChangePassword() {
  const { t } = useTranslation('auth');
  const [done, setDone] = useState(false);
  return (
    <AuthLayout title={t('credentials.changePassword.title')} showAccountMenu={!done} footer={done ? <SignInLink /> : <AccountLink />}>
      {done ? <Alert severity="success">{t('credentials.changePassword.done')}</Alert> : (
        <MutationForm endpoint="/credentials/password" action={t('credentials.changePassword.submit')} onSuccess={() => setDone(true)}
          fields={(data) => ({ current_password: text(data, 'current'), new_password: text(data, 'new') })}>
          <PasswordField label={t('credentials.fields.currentPassword')} name="current" />
          <PasswordField label={t('credentials.fields.newPassword')} name="new" fresh />
        </MutationForm>
      )}
    </AuthLayout>
  );
}

export function ManageEmail({ email, code }: { email: string; code: string }) {
  const { t } = useTranslation('auth');
  const [verifiedAddress, setVerifiedAddress] = useState('');
  const [enterCode, setEnterCode] = useState(false);
  const [done, setDone] = useState(false);
  const verify = Boolean(code || enterCode);

  return (
    <AuthLayout title={t('credentials.manageEmail.title')} showAccountMenu={!done} footer={done ? <SignInLink /> : <AccountLink />}>
      {done ? <Alert severity="success">{t('credentials.manageEmail.done')}</Alert> : (
        <>
          <Typography color="text.secondary">{email ? t('credentials.manageEmail.boundAddress', { email }) : t('credentials.manageEmail.unbound')}</Typography>
          {verify ? (
            <MutationForm key={code} endpoint="/credentials/email-binding" action={t('credentials.manageEmail.confirmBinding')}
              fields={(data) => ({
                email: text(data, 'email'), current_password: text(data, 'password'), verification_code: text(data, 'code'),
              })} onSuccess={() => setDone(true)}>
              {verifiedAddress && <Alert severity="info">{t('credentials.manageEmail.verificationSent')}</Alert>}
              <Field label={t('credentials.manageEmail.newEmail')} name="email" type="email" required defaultValue={verifiedAddress} autoComplete="email" />
              <Field label={t('credentials.manageEmail.verificationCode')} name="code" required defaultValue={code} autoComplete="off" />
              <PasswordField label={t('credentials.fields.currentPassword')} name="password" />
            </MutationForm>
          ) : (
            <Stack spacing={2}>
              <MutationForm endpoint="/credentials/email-verifications" action={t('credentials.sendVerification')}
                fields={(data) => {
                  const address = text(data, 'email');
                  setVerifiedAddress(address);
                  return { email: address, current_password: text(data, 'password') };
                }} onSuccess={() => setEnterCode(true)}>
                <Field label={t('credentials.manageEmail.newEmail')} name="email" type="email" required autoComplete="email" />
                <PasswordField label={t('credentials.fields.currentPassword')} name="password" />
              </MutationForm>
              <Button variant="outlined" onClick={() => setEnterCode(true)}>{t('credentials.alreadyHaveCode')}</Button>
              {email && (
                <MutationForm endpoint="/credentials/email-binding" action={t('credentials.manageEmail.unbind')}
                  fields={(data) => ({ current_password: text(data, 'password') })}
                  confirm={t('credentials.manageEmail.unbindConfirm')}
                  onSuccess={() => setDone(true)}>
                  <PasswordField label={t('credentials.manageEmail.unbindPassword')} name="password" />
                </MutationForm>
              )}
            </Stack>
          )}
        </>
      )}
    </AuthLayout>
  );
}
