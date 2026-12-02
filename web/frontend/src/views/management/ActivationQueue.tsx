import { useState } from 'react';
import Stack from '@mui/material/Stack';
import KeyOutlined from '@mui/icons-material/KeyOutlined';
import Tab from '@mui/material/Tab';
import Tabs from '@mui/material/Tabs';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate } from 'react-router';
import { scoped, type PendingActivation } from '../../api/management';
import CursorControls from '../../components/common/CursorControls';
import PageContainer from '../../components/common/PageContainer';
import { recordPath } from '../../components/common/RecordPage';
import RecordsGrid, { recordActions } from '../../components/common/RecordsGrid';
import Field from '../../components/forms/Field';
import { option } from '../../components/forms/managementFields';
import { useCursorPage } from '../../hooks/useCursorPage';
import { useWorkspace } from '../../router/workspaceContext';

export function ApprovalQueues({ accounts = false }: { accounts?: boolean }) {
  const { t } = useTranslation('management');
  const { root } = useWorkspace();
  return <Tabs value={accounts ? 'accounts' : 'requests'} aria-label={t('approvals.queueLabel')}>
    <Tab component={Link} to={root + '/approvals'} label={t('approvals.requests')} value="requests" />
    <Tab component={Link} to={root + '/approvals/accounts'} label={t('approvals.accounts')} value="accounts" />
  </Tabs>;
}

const states = ['needs_action', 'mail_pending', 'awaiting_recipient'] as const;

export default function ActivationQueue() {
  const { t } = useTranslation(['management', 'navigation', 'common']);
  const workspace = useWorkspace();
  const system = workspace.kind === 'system';
  const [state, setState] = useState('');
  const navigate = useNavigate();
  const queue = useCursorPage<PendingActivation>(scoped('accounts/activations', workspace.actingOrgId, { state }));
  const detailRoot = workspace.root + (system ? '/accounts' : '/members');
  const detailPath = (row: PendingActivation) => recordPath(detailRoot + '/' + row.id, { action: 'activate' });
  const title = t('navigation:pages.approvals');
  return <PageContainer title={title} breadcrumbs={[{ title, path: workspace.root + '/approvals' }, { title: t('approvals.accounts') }]} onRefresh={queue.reload}>
    <Stack spacing={2}>
      <ApprovalQueues accounts />
      <Field select label={t('approvals.activationState')} value={state} onChange={(event) => setState(event.target.value)}
        sx={{ maxWidth: '20rem' }} slotProps={{ select: { displayEmpty: true } }}>
        {option('', t('filters.all'))}{states.map((value) => option(value, t(`approvals.${value}`)))}
      </Field>
      <RecordsGrid rows={queue.data?.data ?? []} loading={queue.loading} error={queue.error} onRefresh={queue.reload}
        rowPath={detailPath}
        hideFooter paginationModel={{ page: 0, pageSize: 50 }} columns={[
          { field: 'display_name', headerName: t('organizations.columns.member'), flex: 1, minWidth: 140 },
          { field: 'login_name', headerName: t('common:fields.loginName'), minWidth: 145 },
          { field: 'activation_state', headerName: t('approvals.activationState'), minWidth: 140,
            valueFormatter: (value: typeof states[number]) => t(`approvals.${value}`) },
          { field: 'channel', headerName: t('approvals.activationChannel'), minWidth: 130, valueFormatter: (value?: string) =>
            value ? t(value === 'email' ? 'organizations.credential.sendEmail' : 'organizations.credential.inPerson') : '—' },
          { field: 'mail_state', headerName: t('approvals.mailState'), minWidth: 120,
            valueFormatter: (value: PendingActivation['mail_state']) => value ? t(`approvals.mailStates.${value}`) : '—' },
          { field: 'action_expires_at', headerName: t('approvals.actionDeadline'), minWidth: 175,
            valueFormatter: (value?: string) => value ? new Date(value).toLocaleString() : '—' },
          recordActions<PendingActivation>(t('fields.actions'), (row) => [{ id: 'activate', icon: <KeyOutlined />,
            label: t(row.channel ? 'approvals.resendActivation' : 'organizations.dialog.activate'), onClick: () => void navigate(detailPath(row)) }]),
        ]} />
      <CursorControls {...queue} />
    </Stack>
  </PageContainer>;
}
