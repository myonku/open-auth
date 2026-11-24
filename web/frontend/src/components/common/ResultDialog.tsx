import Alert from '@mui/material/Alert';
import Stack from '@mui/material/Stack';
import { useTranslation } from 'react-i18next';
import type { Result } from '../../api/management';
import Field from '../forms/Field';
import ActionDialog from './ActionDialog';

const fields = [
  ['login_name', 'common:fields.loginName'],
  ['action_code', 'auth:credentials.fields.actionCode'],
  ['client_secret', 'receipt.fields.clientSecret'],
  ['application_credential', 'receipt.fields.applicationCredential'],
] as const;

export default function ResultDialog({ result, onClose }: { result: Result; onClose: () => void }) {
  const { t } = useTranslation(['management', 'common', 'auth']);
  const hasSecret = Boolean(result.action_code || result.client_secret || result.application_credential);
  return (
    <ActionDialog title={t('receipt.title')} onClose={onClose}>
      <Stack spacing={2}>
        <Alert severity={hasSecret ? 'warning' : 'success'}>
          {t(hasSecret ? 'receipt.secretWarning'
            : result.secret_unavailable ? 'receipt.secretUnavailable'
            : result.state === 'mail_pending' ? 'receipt.mailPending'
            : result.state === 'pending' ? 'receipt.pending'
            : 'receipt.complete')}
        </Alert>
        {fields.map(([name, key]) => result[name] && (
          <Field key={name} label={t(key)} value={result[name]} slotProps={{ input: { readOnly: true } }} />
        ))}
      </Stack>
    </ActionDialog>
  );
}
