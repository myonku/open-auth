import { useMemo, useState, type FormEvent } from 'react';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import type { GridColDef } from '@mui/x-data-grid';
import ReceiptLongOutlined from '@mui/icons-material/ReceiptLongOutlined';
import { useTranslation } from 'react-i18next';
import { scoped, type AuditEntry, type Result } from '../../api/management';
import ActionDialog from '../../components/common/ActionDialog';
import { Failure, Resource } from '../../components/common/Feedback';
import PageContainer from '../../components/common/PageContainer';
import RecordsGrid, { recordActions } from '../../components/common/RecordsGrid';
import Field from '../../components/forms/Field';
import { option } from '../../components/forms/managementFields';
import MutationForm, { text } from '../../components/forms/MutationForm';
import { useResource } from '../../hooks/useResource';
import { useCSVDownload } from '../../hooks/useCSVDownload';
import { useDomainLabel } from '../../i18n/useDomainLabel';
import { useSession } from '../../router/session';

const empty: AuditEntry[] = [];
type Filters = Record<string, string>;

export default function Audit() {
  const { t } = useTranslation(['management', 'navigation']);
  const { organization } = useSession();
  const [filters, setFilters] = useState<Filters>({});
  const [cursor, setCursor] = useState('');
  const [operation, setOperation] = useState('');
  const csv = useCSVDownload();
  const query = useResource<{ data: AuditEntry[]; next_cursor?: string }>(
    scoped('audit', organization, cursor ? { ...filters, cursor } : filters),
  );
  const title = t('navigation:pages.audit');

  const columns = useMemo<GridColDef<AuditEntry>[]>(() => [
    { field: 'occurred_at', headerName: t('audit.time'), minWidth: 176, valueFormatter: (at: string) => new Date(at).toLocaleString() },
    { field: 'action', headerName: t('audit.action'), minWidth: 190, flex: 1 },
    { field: 'outcome', headerName: t('audit.outcome'), minWidth: 95, valueFormatter: (outcome: AuditEntry['outcome']) => t(`audit.outcomes.${outcome}`) },
    { field: 'result_code', headerName: t('audit.resultCode'), minWidth: 160 },
    { field: 'actor_id', headerName: t('audit.actor'), minWidth: 170 },
    { field: 'subject_id', headerName: t('audit.subject'), minWidth: 170 },
    recordActions<AuditEntry>(t('fields.actions'), ({ operation_id }) => operation_id ? [{
      id: 'operation', icon: <ReceiptLongOutlined />, label: t('audit.openOperation'), onClick: () => setOperation(operation_id),
    }] : [], 'operation'),
  ], [t]);

  function search(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    const values: Filters = {};
    for (const name of ['from', 'to']) {
      const value = text(form, name);
      if (value) values[name] = new Date(value).toISOString();
    }
    for (const name of ['action', 'outcome']) {
      const value = text(form, name).trim();
      if (value) values[name] = value;
    }
    setFilters(values);
    setCursor('');
  }

  return (
    <PageContainer title={title} breadcrumbs={[{ title }]}>
      <Stack spacing={2}>
        <Box component="form" onSubmit={search} sx={{ display: 'flex', flexWrap: 'wrap', alignItems: 'end', gap: 1.5 }}>
          <Field label={t('audit.from')} name="from" type="datetime-local" slotProps={{ inputLabel: { shrink: true } }} />
          <Field label={t('audit.to')} name="to" type="datetime-local" slotProps={{ inputLabel: { shrink: true } }} />
          <Field label={t('audit.action')} name="action" />
          <Field label={t('audit.outcome')} name="outcome" select defaultValue="">
            {option('', t('audit.anyOutcome'))}
            {(['success', 'denied', 'error'] as const).map((value) => option(value, t(`audit.outcomes.${value}`)))}
          </Field>
          <Button type="submit" variant="contained">{t('audit.search')}</Button>
          <Button variant="outlined" disabled={csv.busy} onClick={() => void csv.download(
            (cursor) => scoped('audit/export', organization, { ...filters, cursor, limit: '100' }), 'openauth-audit.csv',
          )}>{t(csv.busy ? 'audit.exporting' : 'audit.export')}</Button>
        </Box>
        {csv.error !== undefined && <Failure error={csv.error} />}
        {query.error ? <Failure error={query.error} retry={query.reload} /> :
          <RecordsGrid rows={query.data?.data ?? empty} columns={columns} loading={query.loading} />}
        <Stack direction="row" spacing={1}>
          {cursor && <Button onClick={() => setCursor('')}>{t('audit.first')}</Button>}
          {query.data?.next_cursor && <Button onClick={() => setCursor(query.data?.next_cursor ?? '')}>{t('audit.next')}</Button>}
        </Stack>
      </Stack>
      {operation && <OperationDetail id={operation} onClose={() => setOperation('')} />}
    </PageContainer>
  );
}

function OperationDetail({ id, onClose }: { id: string; onClose: () => void }) {
  const { t } = useTranslation('management');
  const label = useDomainLabel();
  const { organization } = useSession();
  const query = useResource<Result>(scoped('operations/' + id, organization));
  const [task, setTask] = useState('');
  return (
    <ActionDialog title={t('audit.openOperation')} onClose={onClose}>
      <Typography variant="body2" sx={{ overflowWrap: 'anywhere' }}>{id}</Typography>
      <Resource query={query}>{(result) => (
        <Stack spacing={1}>
          <Typography>{t('fields.state')} {label(result.state)}</Typography>
          {result.delivery && (
            <>
              <Typography>{t('audit.delivery', result.delivery)}</Typography>
              {!!result.delivery.unconfirmed_closed_events && <Alert severity="warning">{t('applications.lifecycle.closedUnconfirmed')}</Alert>}
              {result.delivery.pending_event_tasks?.map((id) =>
                <Button key={id} onClick={() => setTask(id)}>{t('audit.eventTask', { id })}</Button>
              )}
              {result.delivery.mail?.map((mail) => <Typography key={mail.id}>
                {t('audit.mail', { state: mail.state, attempts: mail.attempts })} {mail.last_error_code ?? ''}
                <Button onClick={() => setTask(mail.id)}>{t('audit.task')}</Button>
              </Typography>)}
            </>
          )}
        </Stack>
      )}</Resource>
      {task && <TaskDetail key={task} id={task} close={() => setTask('')} reload={query.reload} />}
    </ActionDialog>
  );
}

function TaskDetail({ id, close, reload }: { id: string; close: () => void; reload: () => void }) {
  const { t } = useTranslation('management');
  const { organization } = useSession();
  const task = useResource<{ state: string; attempts: number; target_version: string; next_attempt_at: string; last_error_code?: string }>(
    scoped('tasks/' + id, organization),
  );
  return <ActionDialog title={t('audit.task')} onClose={close}>
    <Resource query={task}>{(info) => (
      <Stack spacing={1}>
        <Typography>{t(info.state === 'reconciled' ? 'audit.taskReconciled' : 'audit.taskState', {
          state: info.state, attempts: info.attempts, at: new Date(info.next_attempt_at).toLocaleString(),
        })}</Typography>
        {info.last_error_code && <Typography>{info.last_error_code}</Typography>}
        {info.state === 'pending' && <MutationForm endpoint={'/management/tasks/' + id + '/retry'} action={t('audit.retryTask')}
          fields={() => ({ acting_org_id: organization, expected_version: info.target_version })} onSuccess={() => { task.reload(); reload(); }}
          onConflict={task.reload} lookupReceipt />}
      </Stack>
    )}</Resource>
  </ActionDialog>;
}
