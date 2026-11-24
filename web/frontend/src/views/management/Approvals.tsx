import { useMemo, useState } from 'react';
import CheckRounded from '@mui/icons-material/CheckRounded';
import CloseRounded from '@mui/icons-material/CloseRounded';
import RefreshRounded from '@mui/icons-material/RefreshRounded';
import UndoRounded from '@mui/icons-material/UndoRounded';
import Button from '@mui/material/Button';
import Chip from '@mui/material/Chip';
import IconButton from '@mui/material/IconButton';
import Stack from '@mui/material/Stack';
import Tab from '@mui/material/Tab';
import Tabs from '@mui/material/Tabs';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import { GridActionsCellItem, type GridColDef } from '@mui/x-data-grid';
import { useTranslation } from 'react-i18next';
import { scoped, type Approval } from '../../api/management';
import { useDomainLabel } from '../../i18n/useDomainLabel';
import ActionDialog from '../../components/common/ActionDialog';
import { Failure } from '../../components/common/Feedback';
import PageContainer from '../../components/common/PageContainer';
import RecordsGrid from '../../components/common/RecordsGrid';
import MutationForm, { text } from '../../components/forms/MutationForm';
import { ReasonField } from '../../components/forms/managementFields';
import useNotifications from '../../hooks/useNotifications/useNotifications';
import { useResource } from '../../hooks/useResource';
import { useSession } from '../../router/session';

const empty: Approval[] = [];
const getRowId = (row: Approval) => row.id + ':' + row.side;

type Decision = 'approve' | 'reject' | 'accept' | 'withdraw';

export default function Approvals() {
  const { t } = useTranslation(['management', 'common', 'navigation']);
  const label = useDomainLabel();
  const { me, organization } = useSession();
  const query = useResource<Approval[]>(scoped('requests', organization));
  const notifications = useNotifications();
  const [tab, setTab] = useState('pending');
  const [selected, setSelected] = useState<{ row: Approval; decision: Decision }>();
  const requests = query.data ?? empty;
  const rows = useMemo(() => tab === 'all' ? requests
    : tab === 'mine' ? requests.filter((row) => row.can_withdraw)
    : requests.filter((row) => row.state === 'pending' && (row.side || row.can_accept)), [requests, tab]);

  const columns = useMemo<GridColDef<Approval>[]>(() => [
    { field: 'kind', headerName: t('fields.requestType'), minWidth: 130, valueFormatter: label },
    { field: 'organization', headerName: t('fields.targetOrganization'), flex: 1, minWidth: 120 },
    { field: 'applicant', headerName: t('approvals.columns.applicant'), minWidth: 120 },
    { field: 'state', headerName: t('fields.state'), minWidth: 100, renderCell: ({ row }) => <Chip size="small" label={label(row.state)} /> },
    { field: 'side', headerName: t('approvals.columns.side'), minWidth: 110, valueFormatter: label },
    { field: 'reason', headerName: t('approvals.columns.outcome'), minWidth: 125 },
    {
      field: 'actions', type: 'actions', headerName: t('fields.actions'),
      getActions: ({ row }) => {
        if (row.state !== 'pending') return [];
        const action = (decision: Decision, icon: React.ReactElement) => (
          <GridActionsCellItem key={decision} label={label(decision)} icon={icon}
            onClick={() => setSelected({ row, decision })} showInMenu />
        );
        return [
          ...(row.side ? [action('approve', <CheckRounded />), action('reject', <CloseRounded />)] : []),
          ...(row.can_accept ? [action('accept', <CheckRounded />)] : []),
          ...(row.can_withdraw ? [action('withdraw', <UndoRounded />)] : []),
        ];
      },
    },
  ], [label, t]);

  function refresh() {
    setSelected(undefined);
    query.reload();
  }

  const title = t('navigation:pages.approvals');
  const refreshLabel = t('common:actions.refresh');
  return (
    <PageContainer title={title} breadcrumbs={[{ title }]}
      actions={<Tooltip title={refreshLabel}><IconButton size="small" aria-label={refreshLabel} onClick={refresh}><RefreshRounded /></IconButton></Tooltip>}>
      <Stack spacing={2}>
        <Tabs value={tab} onChange={(_, value) => setTab(value)} variant="scrollable" aria-label={t('approvals.tabsLabel')}>
          <Tab value="pending" label={t('approvals.tabs.pending')} />
          <Tab value="mine" label={t('approvals.tabs.mine')} />
          <Tab value="all" label={t('approvals.tabs.all')} />
        </Tabs>
        {query.error ? <Failure error={query.error} retry={refresh} /> :
          <RecordsGrid rows={rows} columns={columns} getRowId={getRowId} loading={query.loading} />}
      </Stack>
      {selected && (
        <ActionDialog title={label(selected.decision)} onClose={() => setSelected(undefined)}>
          <MutationForm endpoint={'/management/requests/' + selected.row.id + '/decisions'} action={t('approvals.confirmDecision')} lookupReceipt
            fields={(data) => ({
              acting_org_id: me.system_admin ? selected.row.step_org_id : organization, side: selected.row.side,
              decision: selected.decision, expected_version: selected.row.version, reason: text(data, 'reason'),
            })}
            onConflict={() => { refresh(); notifications.show(t('common:feedback.staleRecord'), { severity: 'warning' }); }}
            onSuccess={(result) => {
              refresh();
              notifications.show(t('approvals.status', { status: label(result.state) }), { severity: 'success', autoHideDuration: 3000 });
            }}>
            <Typography>{t('approvals.requestSummary', { kind: label(selected.row.kind), organization: selected.row.organization })}</Typography>
            {selected.row.side && <Typography color="text.secondary">{t('approvals.side', { side: label(selected.row.side) })}</Typography>}
            <ReasonField />
          </MutationForm>
        </ActionDialog>
      )}
    </PageContainer>
  );
}
