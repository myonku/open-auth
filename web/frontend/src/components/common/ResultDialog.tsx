import Alert from '@mui/material/Alert';
import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import { useTranslation } from 'react-i18next';
import type { Result } from '../../api/management';
import Field from '../forms/Field';
import ActionDialog from './ActionDialog';
import useNotifications from '../../hooks/useNotifications/useNotifications';

const fields = [
  ['login_name', 'common:fields.loginName'],
  ['action_code', 'auth:credentials.fields.actionCode'],
  ['client_secret', 'receipt.fields.clientSecret'],
  ['application_credential', 'receipt.fields.applicationCredential'],
] as const;

export default function ResultDialog({ result, onClose }: { result: Result; onClose: () => void }) {
  const { t } = useTranslation(['management', 'common', 'auth']);
  const notifications = useNotifications();
  const hasSecret = Boolean(result.action_code || result.client_secret || result.application_credential);
  const pending = result.state === 'mail_pending' || result.state === 'pending';
  async function copy(value: string) {
    try {
      await navigator.clipboard.writeText(value);
      notifications.show(t('receipt.copied'), { severity: 'success', autoHideDuration: 2500 });
    } catch {
      notifications.show(t('receipt.copyFailed'), { severity: 'warning', autoHideDuration: 3500 });
    }
  }
  return (
    <ActionDialog title={t('receipt.title')} onClose={onClose}>
      <Stack spacing={2}>
        <Alert severity={hasSecret || result.secret_unavailable ? 'warning' : pending ? 'info' : 'success'}>
          {t(hasSecret ? 'receipt.secretWarning'
            : result.secret_unavailable ? 'receipt.secretUnavailable'
            : result.state === 'mail_pending' ? 'receipt.mailPending'
            : result.state === 'pending' ? 'receipt.pending'
            : 'receipt.complete')}
        </Alert>
        {fields.map(([name, key]) => result[name] && (
          <Stack direction="row" key={name} spacing={1} sx={{ alignItems: 'end' }}>
            <Field label={t(key)} value={result[name]} autoComplete="off" slotProps={{ input: { readOnly: true } }} />
            {name !== 'login_name' && <Button aria-label={t('receipt.copyField', { field: t(key) })}
              onClick={() => void copy(result[name]!)}>{t('receipt.copy')}</Button>}
          </Stack>
        ))}
      </Stack>
    </ActionDialog>
  );
}
