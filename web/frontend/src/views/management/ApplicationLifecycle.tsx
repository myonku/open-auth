import { useState } from 'react';
import Alert from '@mui/material/Alert';
import Button from '@mui/material/Button';
import Checkbox from '@mui/material/Checkbox';
import FormControlLabel from '@mui/material/FormControlLabel';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import type { Application, Delivery, Result } from '../../api/management';
import ActionDialog from '../../components/common/ActionDialog';
import { Resource } from '../../components/common/Feedback';
import Field from '../../components/forms/Field';
import MutationForm, { text } from '../../components/forms/MutationForm';
import { option, ReasonField } from '../../components/forms/managementFields';
import Section from '../../components/common/Section';
import { useResource } from '../../hooks/useResource';
import { useDomainLabel } from '../../i18n/useDomainLabel';
import useNotifications from '../../hooks/useNotifications/useNotifications';

type Action = 'configure' | 'pause' | 'resume' | 'schedule_close' | 'cancel_close' | 'reissue_application' | 'reissue_oidc' | 'close';

const watermarks = ['committed_seq', 'materialized_seq', 'delivered_seq', 'event_acked_seq', 'reconciled_seq'] as const;

export default function ApplicationLifecycle({ application, onClose, onReload, onResult }: {
  application: Application; onClose: () => void; onReload: () => void; onResult: (value: Result) => void;
}) {
  const { t } = useTranslation(['management', 'common']);
  const label = useDomainLabel();
  const notifications = useNotifications();
  const [action, setAction] = useState<Action>('configure');
  const root = '/management/registrations/' + application.id;
  const delivery = useResource<Delivery>(root + '/delivery');
  const available: Action[] = [
    'configure', application.state === 'paused' ? 'resume' : 'pause',
    delivery.data?.close_at ? 'cancel_close' : 'schedule_close', 'reissue_application', 'reissue_oidc', 'close',
  ];
  const current = available.includes(action) ? action : 'configure';

  function reload() {
    onReload();
    delivery.reload();
  }

  function finish(result: Result) {
    reload();
    if (result.application_credential || result.client_secret || result.secret_unavailable) onResult(result);
    else notifications.show(t('applications.lifecycle.saved'), { severity: 'success', autoHideDuration: 3000 });
  }

  return (
    <ActionDialog title={t('applications.lifecycle.dialog', { name: application.name })} onClose={onClose}>
      <Stack spacing={2}>
        <Typography>{t('fields.state')} {label(delivery.data?.state ?? application.state)}</Typography>
        <Typography variant="body2">{t('applications.lifecycle.versions', { application: application.credential_version, oidc: application.oidc_secret_version })}</Typography>
        <Section title={t('applications.lifecycle.delivery')}>
          <Resource query={delivery}>{(status) => (
            <Stack spacing={1}>
              {status.credential_expires_at && <Typography>{t('applications.lifecycle.deadline', { at: new Date(status.credential_expires_at).toLocaleString() })}</Typography>}
              {status.close_at && <Alert severity="warning">{t('applications.lifecycle.plan', { at: new Date(status.close_at).toLocaleString() })}</Alert>}
              {status.unconfirmed_closure && <Alert severity="warning">{t('applications.lifecycle.closedUnconfirmed')}</Alert>}
              {status.needs_reconcile && <Alert severity="warning">{t('applications.lifecycle.reconcile')}</Alert>}
              {watermarks.map((field) => <Typography key={field} variant="body2">{t(`applications.lifecycle.${field}`)} {status[field]}</Typography>)}
              {status.oldest_pending_at && <Typography variant="body2">{t('applications.lifecycle.oldest', { at: new Date(status.oldest_pending_at).toLocaleString() })}</Typography>}
              {status.instances.map((i) => <Typography variant="body2" key={i.instance_name}>
                {t('applications.lifecycle.instance', { name: i.instance_name, at: new Date(i.last_heartbeat).toLocaleString(), state: t(i.connected ? 'applications.lifecycle.online' : 'applications.lifecycle.offline') })}
              </Typography>)}
            </Stack>
          )}</Resource>
          <Button onClick={reload}>{t('applications.lifecycle.refresh')}</Button>
        </Section>
        {application.state !== 'closed' && delivery.data?.state !== 'closed' && (
          <Section title={t('applications.lifecycle.operation')}>
            <Field label={t('applications.lifecycle.choose')} select value={current} onChange={(event) => setAction(event.target.value as Action)}>
              {available.map((item) => option(item, t(`applications.lifecycle.actions.${item}`)))}
            </Field>
            <MutationForm key={application.version + current} endpoint={root + '/lifecycle'} action={t(`applications.lifecycle.actions.${current}`)}
              lookupReceipt onConflict={() => {
                reload();
                notifications.show(t('common:feedback.staleRecord'), { severity: 'warning', autoHideDuration: 4500 });
              }} onSuccess={finish}
              confirm={current === 'close' ? t('applications.lifecycle.confirmClose') : undefined}
              fields={(data) => ({
                action: current, expected_version: application.version, reason: text(data, 'reason'),
                ...(current === 'configure' ? {
                  name: text(data, 'name'), ttl_seconds: Number(text(data, 'ttl')), sync_display_name: data.has('names'),
                  ...(application.state === 'paused' ? { redirect_uri: text(data, 'redirect') } : {}),
                } : {}),
                ...(current === 'schedule_close' ? { close_at: new Date(text(data, 'close_at')).toISOString() } : {}),
              })}>
              {current === 'configure' && (
                <>
                  <Field label={t('applications.fields.displayName')} name="name" required defaultValue={application.name} />
                  <Field label={t('applications.fields.credentialTtl')} name="ttl" type="number" required defaultValue={application.ttl_seconds}
                    slotProps={{ htmlInput: { min: 1, max: 4294967295 } }} />
                  <Field label={t('applications.fields.redirectUri')} name="redirect" type="url" required={application.state === 'paused'}
                    disabled={application.state !== 'paused'} defaultValue={application.redirect_uri}
                    helperText={application.state !== 'paused' ? t('applications.lifecycle.pauseToEdit') : undefined} />
                  <FormControlLabel control={<Checkbox name="names" defaultChecked={application.sync_display_name} />}
                    label={t('applications.lifecycle.syncNames')} />
                </>
              )}
              {current === 'schedule_close' && <Field label={t('applications.lifecycle.closeAt')} type="datetime-local" name="close_at"
                required slotProps={{ inputLabel: { shrink: true } }} />}
              <ReasonField />
            </MutationForm>
          </Section>
        )}
      </Stack>
    </ActionDialog>
  );
}
