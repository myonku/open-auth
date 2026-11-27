import { useState, type ReactElement } from 'react';
import AddRounded from '@mui/icons-material/AddRounded';
import CheckRounded from '@mui/icons-material/CheckRounded';
import CloseRounded from '@mui/icons-material/CloseRounded';
import UndoRounded from '@mui/icons-material/UndoRounded';
import Alert from '@mui/material/Alert';
import Button from '@mui/material/Button';
import List from '@mui/material/List';
import ListItem from '@mui/material/ListItem';
import ListItemText from '@mui/material/ListItemText';
import Stack from '@mui/material/Stack';
import Tab from '@mui/material/Tab';
import Tabs from '@mui/material/Tabs';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router';
import { EMPTY_ID, scoped, type Approval, type Result } from '../../api/management';
import { useDomainLabel } from '../../i18n/useDomainLabel';
import ActionDialog from '../../components/common/ActionDialog';
import { Resource } from '../../components/common/Feedback';
import PageContainer from '../../components/common/PageContainer';
import RecordPage, { RecordActionButtons, RecordFields, RecordMissing, recordPath } from '../../components/common/RecordPage';
import RecordsGrid, { recordActions, type RecordAction } from '../../components/common/RecordsGrid';
import ResultDialog from '../../components/common/ResultDialog';
import Section from '../../components/common/Section';
import StatusChip from '../../components/common/StatusChip';
import MutationForm, { text } from '../../components/forms/MutationForm';
import { NoteField } from '../../components/forms/managementFields';
import useNotifications from '../../hooks/useNotifications/useNotifications';
import { useResource } from '../../hooks/useResource';
import { useSession } from '../../router/session';
import { useWorkspace } from '../../router/workspaceContext';
import { MembershipRequest } from './Account';

const empty: Approval[] = [];
const getRowId = (row: Approval) => row.id + ':' + row.side;
type Decision = 'approve' | 'reject' | 'accept' | 'withdraw';

export default function Approvals() {
  const { t } = useTranslation(['management', 'common', 'navigation']);
  const label = useDomainLabel();
  const { me, reload: reloadSession } = useSession();
  const workspace = useWorkspace();
  const personal = workspace.kind === 'personal';
  const listPath = workspace.root + (personal ? '/requests' : '/approvals');
  const { requestId, side } = useParams();
  const [params] = useSearchParams();
  const query = useResource<Approval[]>(scoped('requests', workspace.actingOrgId, {
    view: personal ? 'personal' : 'work', ...(requestId && { request_id: requestId }),
  }));
  const notifications = useNotifications();
  const navigate = useNavigate();
  const [tab, setTab] = useState('pending');
  const [creating, setCreating] = useState(false);
  const [result, setResult] = useState<Result>();
  const requests = query.data ?? empty;
  const rows = personal || tab === 'all' ? requests : requests.filter((row) => row.can_decide);
  const title = t(personal ? 'navigation:pages.personalRequests' : 'navigation:pages.approvals');
  const receipt = result && <ResultDialog result={result} onClose={() => setResult(undefined)} />;
  const personalCrumb = { title: t('navigation:pages.account'), path: '/account' };

  function refresh() { query.reload(); reloadSession(); }

  function approvalPath(row: Approval) {
    return listPath + '/' + row.id + (personal ? '' : '/' + row.side);
  }

  function actionsFor(row: Approval): RecordAction[] {
    if (row.state !== 'pending') return [];
    const action = (decision: Decision, icon: ReactElement, color?: RecordAction['color']): RecordAction => ({
      id: decision, label: label(decision), icon, color, onClick: () => void navigate(recordPath(approvalPath(row), { decision })),
    });
    if (personal) return [
      ...(row.can_accept ? [action('accept', <CheckRounded />)] : []),
      ...(row.can_withdraw ? [action('withdraw', <UndoRounded />)] : []),
    ];
    return row.can_decide ? [action('approve', <CheckRounded />), action('reject', <CloseRounded />, 'error')] : [];
  }

  if (requestId) {
    const row = requests.find((request) => request.id === requestId.toLowerCase() && request.side === (side ?? ''));
    const decision = params.get('decision');
    const actions = row ? actionsFor(row) : [];
    const selected = actions.find(({ id }) => id === decision);
    const detailTitle = row ? t('approvals.requestSummary', { kind: label(row.kind), organization: row.organization }) : t('approvals.details');
    const list = { title, path: listPath };
    const parent = selected && row ? { title: detailTitle, path: approvalPath(row) } : list;
    const breadcrumbs = personal ? [personalCrumb] : [];
    return (
      <RecordPage title={selected?.label ?? detailTitle} parent={parent} ancestors={selected ? [...breadcrumbs, list] : breadcrumbs}
        onRefresh={refresh}>
        <Resource query={query} loadingShape="fields">{() => row ? (
          <Stack spacing={2}>
            <RecordFields fields={[
              { label: t('fields.requestType'), value: label(row.kind) },
              { label: t('fields.targetOrganization'), value: row.organization },
              { label: t('approvals.columns.applicant'), value: row.applicant },
              { label: t('fields.state'), value: <StatusChip state={row.state} /> },
              ...(!personal ? [
                { label: t('approvals.columns.side'), value: label(row.side) },
                { label: t('workspace.sideDecision'), value: row.decision ? label(row.decision) : t('workspace.pendingDecision') },
              ] : []),
              ...(row.reason && row.reason !== row.state ? [{ label: t('approvals.columns.outcome'), value: label(row.reason) }] : []),
            ]} />
            {!decision && actions.length > 0 && <RecordActionButtons actions={actions} emphasizeFirst />}
            {row.kind === 'bootstrap' && row.state === 'pending' && (
              <Alert severity="info">{t(row.candidate_accepted_at ? 'workspace.invitationAccepted' : 'workspace.invitationWaiting')}</Alert>
            )}
            {personal && row.steps && <Section title={t('workspace.decisionProgress')}>
              <List dense disablePadding>
                {row.candidate_accepted_at && <ListItem disableGutters>
                  <ListItemText primary={t('workspace.accepted')} secondary={new Date(row.candidate_accepted_at).toLocaleString()} />
                </ListItem>}
                {row.steps.map((step) => (
                  <ListItem key={step.side} disableGutters divider sx={{ gap: 1, flexWrap: 'wrap' }}>
                    <ListItemText primary={[label(step.side), step.organization].filter(Boolean).join(' · ')}
                      secondary={step.decided_at && new Date(step.decided_at).toLocaleString()} sx={{ minWidth: 0, overflowWrap: 'anywhere' }} />
                    {step.decision ? <StatusChip state={step.decision === 'approve' ? 'approved' : 'rejected'} label={label(step.decision)} />
                      : <StatusChip state={row.state === 'pending' ? 'pending' : 'ended'}
                        label={t(row.state === 'pending' ? 'workspace.pendingDecision' : 'workspace.unhandledDecision')} />}
                  </ListItem>
                ))}
              </List>
            </Section>}
            {!personal && me.system_admin && row.kind === 'bootstrap' && row.can_withdraw && (
              <Button component={Link} to={'/account/requests/' + row.id} sx={{ alignSelf: 'flex-start' }}>{t('workspace.applicantRequests')}</Button>
            )}
            {decision && !selected && <RecordMissing />}
            {selected && <Stack sx={{ maxWidth: '40rem' }}>
              <MutationForm key={getRowId(row) + selected.id + row.version}
                endpoint={'/management/requests/' + row.id + '/decisions'} action={t('approvals.confirmDecision')} lookupReceipt
                fields={(data) => ({
                  acting_org_id: personal ? EMPTY_ID : me.system_admin ? row.step_org_id : workspace.actingOrgId, side: row.side,
                  decision: selected.id, expected_version: row.version, reason: text(data, 'reason'),
                })}
                onConflict={() => { refresh(); notifications.show(t('common:feedback.staleRecord'), { severity: 'warning' }); }}
                onSuccess={(value) => {
                  refresh();
                  void navigate(approvalPath(row), { replace: true });
                  setResult(value);
                }}>
                <NoteField />
              </MutationForm>
            </Stack>}
          </Stack>
        ) : <RecordMissing />}</Resource>
        {receipt}
      </RecordPage>
    );
  }

  return (
    <PageContainer title={title} breadcrumbs={[...(personal ? [personalCrumb] : []), { title }]} onRefresh={query.reload}>
      <Stack spacing={2}>
        {!personal && <Tabs value={tab} onChange={(_, value) => setTab(value)} variant="scrollable" aria-label={t('approvals.tabsLabel')}>
          <Tab value="pending" label={t('approvals.tabs.pending')} />
          <Tab value="all" label={t('approvals.tabs.all')} />
        </Tabs>}
        <RecordsGrid rows={rows} getRowId={getRowId} loading={query.loading} error={query.error} onRefresh={query.reload} rowPath={approvalPath}
          columns={[
            { field: 'kind', headerName: t('fields.requestType'), minWidth: 120, valueFormatter: label },
            { field: 'organization', headerName: t('fields.targetOrganization'), flex: 1, minWidth: 130 },
            { field: 'state', headerName: t('fields.state'), minWidth: 95, renderCell: ({ row }) => <StatusChip state={row.state} /> },
            ...(!personal ? [
              { field: 'applicant', headerName: t('approvals.columns.applicant'), minWidth: 115 },
              { field: 'side', headerName: t('approvals.columns.side'), minWidth: 105, valueFormatter: label },
            ] : []),
            recordActions(t('fields.actions'), actionsFor),
          ]}
          actions={personal && !me.system_admin && <Button variant="contained" startIcon={<AddRounded />} onClick={() => setCreating(true)}>
            {t('account.request.title')}
          </Button>} />
      </Stack>
      {creating && <ActionDialog title={t('account.request.title')} onClose={() => setCreating(false)}>
        <MembershipRequest onSuccess={(id) => {
          setCreating(false);
          reloadSession();
          void navigate(listPath + '/' + id);
        }} />
      </ActionDialog>}
    </PageContainer>
  );
}
