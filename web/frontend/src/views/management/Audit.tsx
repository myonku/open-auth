import { useMemo, useState } from 'react';
import ReceiptLongOutlined from '@mui/icons-material/ReceiptLongOutlined';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import type { GridColDef } from '@mui/x-data-grid';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate, useSearchParams } from 'react-router';
import { scoped, type AuditEntry, type Result } from '../../api/management';
import { Failure, Resource } from '../../components/common/Feedback';
import PageContainer from '../../components/common/PageContainer';
import RecordPage, { RecordFields, RecordMissing, recordPath } from '../../components/common/RecordPage';
import RecordsGrid, { recordActions } from '../../components/common/RecordsGrid';
import StatusChip from '../../components/common/StatusChip';
import Field from '../../components/forms/Field';
import { option } from '../../components/forms/managementFields';
import MutationForm from '../../components/forms/MutationForm';
import { useCursorPage } from '../../hooks/useCursorPage';
import { useResource } from '../../hooks/useResource';
import { useCSVDownload } from '../../hooks/useCSVDownload';
import { useTextFilter } from '../../hooks/useTextFilter';
import { useWorkspace } from '../../router/workspaceContext';

const empty: AuditEntry[] = [];

function auditTimestamp(value: string) {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? '' : date.toISOString();
}

function operationPath(listPath: string, id: string, task?: string) {
  return recordPath(listPath, { operation: id, ...(task && { task }) });
}

export default function Audit() {
  const { t } = useTranslation(['management', 'navigation']);
  const { actingOrgId: organization, root } = useWorkspace();
  const listPath = root + '/audit';
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const operation = params.get('operation');
  const [fromInput, setFrom] = useState('');
  const [toInput, setTo] = useState('');
  const [outcome, setOutcome] = useState('');
  const action = useTextFilter();
  const from = auditTimestamp(fromInput);
  const to = auditTimestamp(toInput);
  const filters = {
    ...(from && { from }),
    ...(to && { to }),
    ...(action.value && { action: action.value }),
    ...(outcome && { outcome }),
  };
  const csv = useCSVDownload();
  const query = useCursorPage<AuditEntry>(scoped('audit', organization, filters));
  const title = t('navigation:pages.audit');

  const columns = useMemo<GridColDef<AuditEntry>[]>(() => [
    { field: 'occurred_at', headerName: t('audit.time'), minWidth: 176, valueFormatter: (at: string) => new Date(at).toLocaleString() },
    { field: 'action', headerName: t('audit.action'), minWidth: 190, flex: 1 },
    {
      field: 'outcome', headerName: t('audit.outcome'), minWidth: 95,
      valueFormatter: (outcome: AuditEntry['outcome']) => t(`audit.outcomes.${outcome}`),
      renderCell: ({ row }) => <StatusChip state={row.outcome} label={t(`audit.outcomes.${row.outcome}`)} />,
    },
    { field: 'result_code', headerName: t('audit.resultCode'), minWidth: 160 },
    { field: 'actor_id', headerName: t('audit.actor'), minWidth: 170 },
    { field: 'subject_id', headerName: t('audit.subject'), minWidth: 170 },
    recordActions<AuditEntry>(t('fields.actions'), ({ operation_id }) => operation_id ? [{
      id: 'operation', icon: <ReceiptLongOutlined />, label: t('audit.openOperation'), onClick: () => void navigate(operationPath(listPath, operation_id)),
    }] : [], 'operation'),
  ], [listPath, navigate, t]);

  if (operation) {
    return <OperationDetail key={operation} id={operation.toLowerCase()} task={params.get('task')} listTitle={title} listPath={listPath} />;
  }

  return (
    <PageContainer title={title} breadcrumbs={[{ title }]} onRefresh={query.reload}>
      <Stack spacing={2}>
        <Box sx={{
          display: 'grid',
          gridTemplateColumns: { xs: 'minmax(0, 1fr)', sm: 'repeat(2, minmax(0, 1fr))', lg: 'repeat(4, minmax(0, 1fr))' },
          alignItems: 'end', gap: 1.5,
        }}>
          <Field label={t('audit.from')} name="from" type="datetime-local" value={fromInput}
            onChange={(event) => setFrom(event.target.value)} />
          <Field label={t('audit.to')} name="to" type="datetime-local" value={toInput}
            onChange={(event) => setTo(event.target.value)} />
          <Field label={t('audit.action')} name="action" {...action.field} />
          <Field label={t('audit.outcome')} name="outcome" select value={outcome}
            onChange={(event) => setOutcome(event.target.value)} slotProps={{ select: { displayEmpty: true } }}>
            {option('', t('audit.anyOutcome'))}
            {(['success', 'denied', 'error'] as const).map((value) => option(value, t(`audit.outcomes.${value}`)))}
          </Field>
        </Box>
        {csv.error !== undefined && <Failure error={csv.error} />}
        <RecordsGrid rows={query.data?.data ?? empty} columns={columns} loading={query.loading}
          error={query.error} onRefresh={query.reload} rowPath={(row) => row.operation_id ? operationPath(listPath, row.operation_id) : undefined}
          actions={<Button variant="outlined" disabled={csv.busy || action.pending} onClick={() => void csv.download(
            (cursor) => scoped('audit/export', organization, { ...filters, cursor, limit: '100' }), 'openauth-audit.csv',
          )}>{t(csv.busy ? 'audit.exporting' : 'audit.exportRecords')}</Button>} />
        <Stack direction="row" spacing={1}>
          {query.first && <Button onClick={query.first}>{t('audit.first')}</Button>}
          {query.next && <Button disabled={query.loading || action.pending} onClick={query.next}>{t('audit.next')}</Button>}
        </Stack>
      </Stack>
    </PageContainer>
  );
}

function OperationDetail({ id, task, listTitle, listPath }: { id: string; task: string | null; listTitle: string; listPath: string }) {
  const { t } = useTranslation('management');
  const { actingOrgId: organization } = useWorkspace();
  const query = useResource<Result>(scoped('operations/' + encodeURIComponent(id), organization, { view: 'work' }));
  const list = { title: listTitle, path: listPath };
  const receipt = { title: t('audit.receipt'), path: operationPath(listPath, id) };

  if (task) {
    return (
      <RecordPage title={t('audit.taskDetail')} parent={receipt} ancestors={[list]}>
        <TaskDetail key={task} id={task} operation={id} reload={query.reload} />
      </RecordPage>
    );
  }

  return (
    <RecordPage title={receipt.title} parent={list} onRefresh={query.reload}>
      <Resource query={query} loadingShape="fields">{(result) => (
        <Stack spacing={2}>
          <RecordFields fields={[
            { label: t('audit.operationId'), value: id },
            { label: t('fields.state'), value: <StatusChip state={result.state} /> },
          ]} />
          {result.delivery && (
            <>
              <Typography>{t('audit.delivery', result.delivery)}</Typography>
              {!!result.delivery.unconfirmed_closed_events && <Alert severity="warning">{t('applications.lifecycle.closedUnconfirmed')}</Alert>}
              {result.delivery.pending_event_tasks?.map((taskId) =>
                <Button key={taskId} component={Link} to={operationPath(listPath, id, taskId)}
                  sx={{ alignSelf: 'flex-start', textAlign: 'left', overflowWrap: 'anywhere' }}>{t('audit.eventTask', { id: taskId })}</Button>
              )}
              {result.delivery.mail?.map((mail) => <Typography key={mail.id} component="div">
                {t('audit.mail', { state: mail.state, attempts: mail.attempts })} {mail.last_error_code ?? ''}
                <Button component={Link} to={operationPath(listPath, id, mail.id)}>{t('audit.task')}</Button>
              </Typography>)}
            </>
          )}
        </Stack>
      )}</Resource>
    </RecordPage>
  );
}

function TaskDetail({ id, operation, reload }: { id: string; operation: string; reload: () => void }) {
  const { t } = useTranslation('management');
  const { actingOrgId: organization } = useWorkspace();
  const taskPath = 'tasks/' + encodeURIComponent(id);
  const task = useResource<{ operation_id: string; state: string; attempts: number; target_version: string; next_attempt_at: string; last_error_code?: string }>(
    scoped(taskPath, organization),
  );

  return (
    <Resource query={task} loadingShape="fields">{(info) => info.operation_id === operation ? (
      <Stack spacing={2}>
        <RecordFields fields={[
          { label: t('audit.taskId'), value: id },
          { label: t('fields.state'), value: <StatusChip state={info.state} /> },
        ]} />
        <Typography>{t(info.state === 'reconciled' ? 'audit.taskReconciled' : 'audit.taskState', {
          state: info.state, attempts: info.attempts, at: new Date(info.next_attempt_at).toLocaleString(),
        })}</Typography>
        {info.last_error_code && <Typography>{info.last_error_code}</Typography>}
        {info.state === 'pending' && <Box sx={{ maxWidth: '40rem' }}>
          <MutationForm endpoint={'/management/' + taskPath + '/retry'} action={t('audit.retryTask')}
            fields={() => ({ acting_org_id: organization, expected_version: info.target_version })} onSuccess={() => { task.reload(); reload(); }}
            onConflict={task.reload} lookupReceipt />
        </Box>}
      </Stack>
    ) : <RecordMissing />}</Resource>
  );
}
