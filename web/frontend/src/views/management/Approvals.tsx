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
import { useTranslation } from 'react-i18next';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router';
import { EMPTY_ID, scoped, type Approval, type Result } from '../../api/management';
import { useDomainLabel } from '../../i18n/useDomainLabel';
import CursorControls from '../../components/common/CursorControls';
import { Resource } from '../../components/common/Feedback';
import PageContainer from '../../components/common/PageContainer';
import RecordPage, { RecordActionButtons, RecordFields, RecordMissing, recordPath } from '../../components/common/RecordPage';
import RecordsGrid, { recordActions, type RecordAction } from '../../components/common/RecordsGrid';
import OperationResult from '../../components/common/OperationResult';
import Section from '../../components/common/Section';
import StatusChip from '../../components/common/StatusChip';
import MutationForm, { text } from '../../components/forms/MutationForm';
import Field from '../../components/forms/Field';
import { NoteField, option } from '../../components/forms/managementFields';
import useNotifications from '../../hooks/useNotifications/useNotifications';
import { useResource } from '../../hooks/useResource';
import { useCursorPage } from '../../hooks/useCursorPage';
import { useTextFilter } from '../../hooks/useTextFilter';
import { useSession } from '../../router/session';
import { useWorkspace } from '../../router/workspaceContext';
import { MembershipRequest } from './Account';
import { ApprovalQueues } from './ActivationQueue';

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
  const query = useResource<Approval[]>(personal || requestId ? scoped('requests', workspace.actingOrgId, {
    view: personal ? 'personal' : 'work', ...(requestId && { request_id: requestId }),
  }) : null);
  const notifications = useNotifications();
  const navigate = useNavigate();
  const [kind, setKind] = useState('');
  const [state, setState] = useState('actionable');
  const search = useTextFilter(160);
  const page = useCursorPage<Approval>(!personal && !requestId ? scoped('requests/page', workspace.actingOrgId, {
    kind, q: search.value, ...(state === 'actionable' ? { actionable: 'true' } : { state }),
  }) : null);
  const creating = personal && !me.system_admin && !requestId && params.get('action') === 'create';
  const [result, setResult] = useState<Result>();
  const requests = query.data ?? empty;
  const listQuery = personal ? query : page;
  const rows = personal ? requests : page.data?.data ?? empty;
  const title = t(personal ? 'navigation:pages.personalRequests' : 'navigation:pages.approvals');
  const receipt = result && !params.has('decision') && <OperationResult result={result} onClose={() => setResult(undefined)} />;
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

  if (creating) return (
    <RecordPage title={t('account.request.title')} parent={{ title, path: listPath }} ancestors={[personalCrumb]}>
      <Stack sx={{ maxWidth: '40rem' }}>
        <MembershipRequest onSuccess={(id) => {
          reloadSession();
          void navigate(listPath + '/' + id, { replace: true });
        }} />
      </Stack>
    </RecordPage>
  );

  return (
    <PageContainer title={title} breadcrumbs={[...(personal ? [personalCrumb] : []), { title }]} onRefresh={listQuery.reload}>
      <Stack spacing={2}>
        {!personal && <>
          <ApprovalQueues />
          <Field label={t('approvals.search')} name="q" {...search.field} />
          <Stack direction={{ xs: 'column', sm: 'row' }} spacing={1}>
            <Field label={t('fields.requestType')} select value={kind} onChange={(event) => setKind(event.target.value)}
              slotProps={{ select: { displayEmpty: true } }}>
              {option('', t('filters.all'))}
              {['register', 'join', 'transfer', 'assign_child', 'leave', 'resign', 'bootstrap'].map((value) => option(value, label(value)))}
            </Field>
            <Field label={t('fields.state')} select value={state} onChange={(event) => setState(event.target.value)}
              slotProps={{ select: { displayEmpty: true } }}>
              {option('actionable', t('approvals.tabs.pending'))}{option('', t('filters.all'))}
              {['pending', 'approved', 'rejected', 'withdrawn', 'expired', 'invalid'].map((value) => option(value, label(value)))}
            </Field>
          </Stack>
        </>}
        <RecordsGrid rows={rows} getRowId={getRowId} loading={listQuery.loading} error={listQuery.error} onRefresh={listQuery.reload} rowPath={approvalPath}
          hideFooter={!personal} paginationModel={personal ? undefined : { page: 0, pageSize: 50 }}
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
          actions={personal && !me.system_admin && <Button variant="contained" startIcon={<AddRounded />} component={Link} to={recordPath(listPath, { action: 'create' })}>
            {t('account.request.title')}
          </Button>} />
        {!personal && <CursorControls {...page} />}
      </Stack>
    </PageContainer>
  );
}
