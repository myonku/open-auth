import { useState } from 'react';
import Alert from '@mui/material/Alert';
import Button from '@mui/material/Button';
import MenuItem from '@mui/material/MenuItem';
import Stack from '@mui/material/Stack';
import Tab from '@mui/material/Tab';
import Tabs from '@mui/material/Tabs';
import { useTranslation } from 'react-i18next';
import AuthLayout from '../../layouts/AuthLayout';
import Field from '../../components/forms/Field';
import MutationForm, { text } from '../../components/forms/MutationForm';
import { Resource } from '../../components/common/Feedback';
import useMailCode from '../../hooks/useMailCode';
import { useResource } from '../../hooks/useResource';
import type { Organization, Result } from '../../api/management';
import { useDomainLabel } from '../../i18n/useDomainLabel';

export default function Register() {
  const code = useMailCode();
  return <Registration key={code} code={code} />;
}

function Registration({ code }: { code: string }) {
  const { t } = useTranslation(['auth', 'common', 'navigation']);
  const [tab, setTab] = useState('apply');
  const [enterCode, setEnterCode] = useState(Boolean(code));
  const [sent, setSent] = useState(false);
  const [submitted, setSubmitted] = useState<Result>();

  return (
    <AuthLayout title={t('navigation:pages.register')} signUp
      footer={<Button href="/platform/login" variant="outlined" fullWidth>{t('registration.backToSignIn')}</Button>}>
      <Tabs value={tab} onChange={(_, value) => setTab(value)} variant="fullWidth" aria-label={t('registration.tabsLabel')}>
        <Tab id="apply-tab" aria-controls="apply" label={t('common:actions.submitApplication')} value="apply" />
        <Tab id="status-tab" aria-controls="status" label={t('registration.viewApplication')} value="status" />
      </Tabs>
      <div role="tabpanel" id="apply" aria-labelledby="apply-tab" hidden={tab !== 'apply'}>
        <Stack spacing={2}>
          {submitted ? (
            <>
              <Alert severity="info">{t(submitted.state === 'pending' ? 'registration.pending' : 'registration.received')}</Alert>
              <Button variant="outlined" onClick={() => setTab('status')}>{t('registration.viewApplication')}</Button>
            </>
          ) : enterCode ? (
            <>
              {sent && <Alert severity="info">{t('registration.verificationSent')}</Alert>}
              <ApplicationForm code={code} onSuccess={setSubmitted} />
              <Button onClick={() => setEnterCode(false)}>{t('registration.requestNewCode')}</Button>
            </>
          ) : (
            <>
              <MutationForm endpoint="/registration/email-verifications" action={t('credentials.sendVerification')}
                fields={(data) => ({ email: text(data, 'email') })}
                onSuccess={() => { setSent(true); setEnterCode(true); }}>
                <Field label={t('common:fields.email')} name="email" type="email" autoComplete="email" required />
              </MutationForm>
              <Button variant="outlined" onClick={() => setEnterCode(true)}>{t('credentials.alreadyHaveCode')}</Button>
            </>
          )}
        </Stack>
      </div>
      <div role="tabpanel" id="status" aria-labelledby="status-tab" hidden={tab !== 'status'}>
        <RegistrationStatus code={code} />
      </div>
    </AuthLayout>
  );
}

function ApplicationForm({ code, onSuccess }: { code: string; onSuccess: (result: Result) => void }) {
  const { t } = useTranslation(['auth', 'common']);
  const directory = useResource<Organization[]>('/registration/organizations');
  return (
    <Resource query={directory}>{(organizations) => {
      const bases = new Map(organizations.filter((org) => org.kind === 'base').map((org) => [org.id, org.name]));
      const departments = organizations.filter((org) => org.kind === 'department');
      if (!departments.length) return <Alert severity="info">{t('registration.departmentsUnavailable')}</Alert>;

      return (
        <MutationForm endpoint="/registration/requests" action={t('common:actions.submitApplication')} onSuccess={onSuccess}
          fields={(data) => ({
            organization_id: text(data, 'department'), display_name: text(data, 'name'), verification_code: text(data, 'code'),
          })}>
          <Field label={t('common:fields.displayName')} name="name" required autoComplete="name" slotProps={{ htmlInput: { maxLength: 160 } }} />
          <Field label={t('registration.fields.department')} name="department" select required defaultValue="" slotProps={{ select: { displayEmpty: true } }}>
            <MenuItem value="" disabled>{t('registration.fields.selectDepartment')}</MenuItem>
            {departments.map((org) => {
              const base = bases.get(org.parent_id);
              return <MenuItem key={org.id} value={org.id}>
                {base ? t('registration.departmentOption', { base, department: org.name }) : org.name}
              </MenuItem>;
            })}
          </Field>
          <Field label={t('registration.fields.code')} name="code" defaultValue={code} required autoComplete="off" />
        </MutationForm>
      );
    }}</Resource>
  );
}

function RegistrationStatus({ code }: { code: string }) {
  const { t } = useTranslation('auth');
  const label = useDomainLabel();
  const [verification, setVerification] = useState(code);
  const [status, setStatus] = useState<Result>();

  return (
    <Stack spacing={2}>
      <MutationForm endpoint="/registration/requests/status" action={t('registration.checkStatus')}
        fields={() => ({ verification_code: verification })} onSuccess={setStatus}>
        <Field label={t('registration.fields.code')} name="code" value={verification} onChange={(event) => {
          setVerification(event.target.value);
          setStatus(undefined);
        }} required autoComplete="off" />
      </MutationForm>
      {status && <Alert severity="info">{status.state === 'approved'
        ? t('registration.approved') : t('registration.status', { status: label(status.state) })}</Alert>}
      {status?.state === 'pending' && (
        <MutationForm endpoint="/registration/requests/withdraw" action={t('registration.withdraw')}
          confirm={t('registration.withdrawConfirm')} fields={() => ({ verification_code: verification })}
          onSuccess={setStatus} onConflict={() => setStatus(undefined)} />
      )}
    </Stack>
  );
}
