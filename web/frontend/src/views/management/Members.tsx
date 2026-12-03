import { useEffect, useState } from 'react';
import EditOutlined from '@mui/icons-material/EditOutlined';
import GroupOutlined from '@mui/icons-material/GroupOutlined';
import KeyOutlined from '@mui/icons-material/KeyOutlined';
import PersonAddOutlined from '@mui/icons-material/PersonAddOutlined';
import PersonRemoveOutlined from '@mui/icons-material/PersonRemoveOutlined';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router';
import { EMPTY_ID, scoped, type Member, type MemberDetail, type OrganizationCandidate, type OrganizationDetail, type Result } from '../../api/management';
import CursorControls from '../../components/common/CursorControls';
import { Failure, Resource } from '../../components/common/Feedback';
import PageContainer from '../../components/common/PageContainer';
import RecordPage, { RecordActionButtons, RecordFields, RecordMissing, recordPath } from '../../components/common/RecordPage';
import RecordsGrid, { type RecordAction } from '../../components/common/RecordsGrid';
import OperationContent from '../../components/common/OperationContent';
import OperationResult from '../../components/common/OperationResult';
import Section from '../../components/common/Section';
import StatusChip from '../../components/common/StatusChip';
import Field from '../../components/forms/Field';
import { option } from '../../components/forms/managementFields';
import { useCSVDownload } from '../../hooks/useCSVDownload';
import { useResource } from '../../hooks/useResource';
import { useCursorPage } from '../../hooks/useCursorPage';
import { useTextFilter } from '../../hooks/useTextFilter';
import { useDomainLabel } from '../../i18n/useDomainLabel';
import { useSession } from '../../router/session';
import { useWorkspace } from '../../router/workspaceContext';
import { AccountStatus, AssignMember, ChangeMember, CreateAccount, EditAccountName, IssueCredential } from './OrganizationForms';
import { organizationCandidates } from '../../components/forms/OrganizationSelect';
import LoginAliasForm from '../../components/forms/LoginAliasForm';

const empty: Member[] = [];
const hiddenIdentifiers = { columns: { columnVisibilityModel: { id: false, membership_id: false } } };
const actions = {
  alias: { label: 'account.saveAlias', icon: <EditOutlined /> },
  removeMember: { label: 'organizations.actions.removeMember', icon: <PersonRemoveOutlined /> },
  assign: { label: 'organizations.dialog.assign', icon: <GroupOutlined /> },
  status: { label: 'organizations.dialog.status', icon: <EditOutlined /> },
  renameAccount: { label: 'organizations.account.rename', icon: <EditOutlined /> },
  activate: { label: 'organizations.dialog.activate', icon: <KeyOutlined /> },
  reset: { label: 'organizations.dialog.reset', icon: <KeyOutlined /> },
  change: { label: 'organizations.dialog.change', icon: <EditOutlined /> },
} as const;
type Action = keyof typeof actions;

function useAccountKind() {
  const { t } = useTranslation('management');
  const { me } = useSession();
  return (row: Member) => t(row.kind === 'cross_base' ? 'organizations.account.crossBase'
    : row.id === me.id && me.system_admin ? 'organizations.account.system' : 'organizations.account.standard');
}

export default function Members() {
  const workspace = useWorkspace();
  const { orgId, accountId } = useParams();
  const org = orgId?.toLowerCase() ?? workspace.actingOrgId;
  const parent = orgId ? '/system/organizations/' + org : workspace.root;
  const path = org === EMPTY_ID ? '/system/accounts' : parent + '/members';
  return <MemberDirectory key={path} org={org} path={path} parent={parent} accountId={accountId?.toLowerCase()} />;
}

function MemberDirectory({ org, path, parent, accountId }: { org: string; path: string; parent: string; accountId?: string }) {
  const { t } = useTranslation(['management', 'common', 'navigation']);
  const { me, reload: reloadSession } = useSession();
  const workspace = useWorkspace();
  const global = org === EMPTY_ID;
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const mode = accountId ? null : params.get('action');
  const [result, setResult] = useState<{ accountId?: string; value: Result }>();
  const name = useTextFilter(160);
  const [state, setState] = useState('');
  const [frozen, setFrozen] = useState('');
  const [kind, setKind] = useState('');
  const filters = { q: name.value, state, frozen, kind };
  const csv = useCSVDownload();
  const accountKind = useAccountKind();
  const label = useDomainLabel();
  const title = t(global ? 'navigation:pages.accounts' : 'navigation:pages.members');
  const organization = useResource<OrganizationDetail>(global ? null : scoped('organizations/' + org, workspace.actingOrgId));
  const accounts = useCursorPage<Member>(accountId || mode ? null : scoped('accounts', org, filters));
  const detail = useResource<MemberDetail>(accountId ? scoped('accounts/' + accountId, org) : null);
  const membership = detail.data?.membership_id;
  const children = useCursorPage<OrganizationCandidate>(workspace.kind === 'organization' && membership && membership !== EMPTY_ID
    ? organizationCandidates('assign_child', { acting_org_id: org, membership_id: membership }) : null);
  const parentCrumb = { title: organization.data?.name ?? t('fields.organization'), path: parent };
  const receipt = result && !params.has('action') && result.accountId === accountId
    && <OperationResult result={result.value} onClose={() => setResult(undefined)} />;

  useEffect(() => {
    setResult((current) => current?.accountId === accountId ? current : undefined);
  }, [accountId]);

  function refresh() {
    accounts.reload();
    detail.reload();
    children.reload();
    organization.reload();
    reloadSession();
  }

  if (accountId) {
    const row = detail.data;
    const choice = params.get('action');
    const record = { title: row?.display_name ?? t('organizations.account.details'), path: path + '/' + accountId };
    const list = { title, path };
    const available: Action[] = [];
    if (row && row.id !== me.id) {
      if (row.can_manage) {
        if (row.kind === 'cross_base') available.push('renameAccount', 'alias');
        if (row.state === 'pending') {
          available.push('activate');
        } else {
          available.push('reset', 'status');
          if (row.kind !== 'cross_base') available.push('change');
        }
      }
      if (!global && row.membership_id !== EMPTY_ID) {
        if (children.data?.data.length) available.push('assign');
        available.push('removeMember');
      }
    }
    const links: RecordAction[] = available.map((id) => ({
      id, label: t(actions[id].label), icon: actions[id].icon, color: id === 'removeMember' ? 'error' : undefined,
      onClick: () => void navigate(recordPath(record.path, { action: id })),
    }));
    const edit = links.find((action) => action.id === choice);
    const movesMembership = (action: RecordAction) => action.id === 'assign' || action.id === 'removeMember';
    const relationshipActions = links.filter(movesMembership);
    const accountActions = links.filter((action) => !movesMembership(action));
    const ancestors = global ? [] : [parentCrumb];
    const onSuccess = (value: Result) => {
      refresh();
      setResult({ accountId: choice === 'removeMember' ? undefined : accountId, value });
      void navigate(choice === 'removeMember' ? path : record.path, { replace: true });
    };
    const callbacks = { onSuccess, onConflict: refresh };
    return (
      <RecordPage title={edit?.label ?? record.title} parent={edit ? record : list}
        ancestors={edit ? [...ancestors, list] : ancestors} scopeTarget={edit ? row?.display_name : undefined} onRefresh={refresh}>
        <Resource query={detail} loadingShape="fields">{(member) => (
          <Stack spacing={2}>
            <RecordFields fields={[
              { label: t('common:fields.loginName'), value: member.login_name },
              ...(global && member.kind === 'cross_base' ? [{ label: t('common:fields.loginAlias'), value: member.login_alias || '—' }] : []),
              { label: t('organizations.account.kind'), value: accountKind(member) },
              { label: t('fields.state'), value: <Stack direction="row" useFlexGap sx={{ flexWrap: 'wrap', gap: 0.5 }}>
                <StatusChip state={member.state} />{member.frozen && <StatusChip state="frozen" />}
              </Stack> },
              { label: t('workspace.base'), value: organization.data?.path[0]?.name ?? (member.base_id === EMPTY_ID ? undefined : member.base_id) },
            ]} />
            {(!choice || (edit && movesMembership(edit))) && !global && <Section title={t('workspace.membershipOperations')}
              action={!choice && relationshipActions.length > 0 && <RecordActionButtons actions={relationshipActions} />}>
              <RecordFields fields={[
                { label: t('fields.organization'), value: organization.data?.name },
                { label: t('fields.membershipId'), value: member.membership_id },
              ]} />
            </Section>}
            {(!choice || (edit && !movesMembership(edit))) && <Section title={t('workspace.accountOperations')}
              action={!choice && accountActions.length > 0 && <RecordActionButtons actions={accountActions} />}>
              <RecordFields fields={[{ label: t('fields.accountId'), value: member.id }]} />
              {!choice && !global && !member.can_manage && <Alert severity="info">{t('workspace.manageScope')}</Alert>}
            </Section>}
            {choice && !edit && (choice === 'assign' && children.loading
              ? <Resource query={children} loadingShape="fields">{() => <RecordMissing />}</Resource> : <RecordMissing />)}
            {edit && <Box key={member.id + edit.id + member.version} sx={{ maxWidth: '40rem' }}>
              {edit.id === 'renameAccount' && <EditAccountName member={member} {...callbacks} />}
              {edit.id === 'alias' && <LoginAliasForm endpoint={'/management/accounts/' + member.id + '/login-alias'}
                alias={member.login_alias ?? ''} version={member.version} managed {...callbacks} />}
              {edit.id === 'removeMember' && <ChangeMember org={org} member={member} {...callbacks} />}
              {edit.id === 'assign' && <AssignMember member={member} {...callbacks} />}
              {edit.id === 'status' && <AccountStatus org={org} member={member} {...callbacks} />}
              {(edit.id === 'activate' || edit.id === 'reset' || edit.id === 'change') &&
                <OperationContent key={edit.id} onSaved={refresh} onClose={() => void navigate(record.path, { replace: true })}>
                  {(finish) => <IssueCredential org={org} member={member} purpose={edit.id} onSuccess={finish} onConflict={refresh} />}
                </OperationContent>}
            </Box>}
          </Stack>
        )}</Resource>
        {receipt}
      </RecordPage>
    );
  }

  if (mode === 'create' || (mode === 'add' && !global)) {
    const creating = mode === 'create';
    const heading = t(creating ? 'organizations.actions.createAccount' : 'organizations.actions.addMember');
    const operation = <OperationContent onSaved={refresh} onClose={() => void navigate(path, { replace: true })}>
      {(finish) => !creating ? <ChangeMember org={org} onSuccess={finish} onConflict={refresh} />
        : <CreateAccount org={org} onSuccess={finish} onConflict={refresh} />}
    </OperationContent>;
    return <RecordPage title={heading} parent={{ title, path }} ancestors={global ? [] : [parentCrumb]} onRefresh={refresh}>
      {global ? operation : <Resource query={organization} loadingShape="fields">
        {(row) => row.state === 'active' ? operation : <RecordMissing />}
      </Resource>}
    </RecordPage>;
  }
  const table = (
    <Stack spacing={2}>
      <Box sx={{ display: 'grid', gap: 1, gridTemplateColumns: 'repeat(auto-fit, minmax(min(100%, 12rem), 1fr))' }}>
        <Field label={t('organizations.memberSearch')} name="q" {...name.field} />
        <Field label={t('fields.state')} select name="state" value={state}
          onChange={(event) => setState(event.target.value)} slotProps={{ select: { displayEmpty: true } }}>
          {option('', t('filters.all'))}{['pending', 'active', 'disabled'].map((value) => option(value, label(value)))}
        </Field>
        <Field label={t('filters.frozen')} select name="frozen" value={frozen}
          onChange={(event) => setFrozen(event.target.value)} slotProps={{ select: { displayEmpty: true } }}>
          {option('', t('filters.all'))}{option('true', label('frozen'))}{option('false', t('filters.unfrozen'))}
        </Field>
        {global && <Field label={t('organizations.account.kind')} select name="kind" value={kind}
          onChange={(event) => setKind(event.target.value)} slotProps={{ select: { displayEmpty: true } }}>
          {option('', t('filters.all'))}{option('standard', t('organizations.account.standard'))}{option('cross_base', t('organizations.account.crossBase'))}
        </Field>}
      </Box>
      {csv.error !== undefined && <Failure error={csv.error} />}
      <RecordsGrid rows={accounts.data?.data ?? empty} loading={accounts.loading} error={accounts.error} onRefresh={accounts.reload}
        hideFooter initialState={hiddenIdentifiers} paginationModel={{ page: 0, pageSize: 50 }} rowPath={(row) => path + '/' + row.id}
        columns={[
          { field: 'display_name', headerName: t('organizations.columns.member'), flex: 1, minWidth: 130 },
          { field: 'state', headerName: t('fields.state'), minWidth: 118, renderCell: ({ row }) => (
            <Stack direction="row" spacing={0.5} sx={{ alignItems: 'center', height: '100%' }}>
              <StatusChip state={row.state} />{row.frozen && <StatusChip state="frozen" />}
            </Stack>
          ) },
          { field: 'login_name', headerName: t('common:fields.loginName'), minWidth: 150 },
          { field: 'login_alias', headerName: t('common:fields.loginAlias'), minWidth: 130, valueFormatter: (value) => value || '—' },
          { field: 'phone', headerName: t('common:fields.phone'), minWidth: 140, valueFormatter: (value) => value || '—' },
          { field: 'email', headerName: t('common:fields.verifiedEmail'), minWidth: 185, valueFormatter: (value) => value || '—' },
          ...(global ? [{ field: 'kind', headerName: t('organizations.account.kind'), minWidth: 115, renderCell: ({ row }: { row: Member }) => accountKind(row) }]
            : [{ field: 'membership_id', headerName: t('fields.membershipId'), minWidth: 260 }]),
          { field: 'id', headerName: t('fields.accountId'), minWidth: 260 },
        ]}
        actions={<>
          <Button variant="outlined" disabled={csv.busy || name.pending || Boolean(accounts.error)} onClick={() => void csv.download(
            (cursor) => scoped('accounts/export', org, { ...filters, cursor }), 'openauth-members.csv',
          )}>{t(csv.busy ? 'audit.exporting' : 'audit.export')}</Button>
          {!global && organization.data?.state === 'active' && <Button variant="outlined" component={Link} to={recordPath(path, { action: 'add' })}>{t('organizations.actions.addMember')}</Button>}
          {(global || organization.data?.state === 'active') && (
            <Button variant="contained" startIcon={<PersonAddOutlined />} component={Link} to={recordPath(path, { action: 'create' })}>{t('organizations.actions.createAccount')}</Button>
          )}
        </>} />
      <CursorControls {...accounts} loading={accounts.loading || name.pending} />
    </Stack>
  );

  return (
    <PageContainer title={title} scopeTarget={workspace.kind === 'system' ? organization.data?.name : undefined} onRefresh={refresh}
      back={workspace.kind === 'system' && !global ? { to: parent } : undefined}
      breadcrumbs={[...(!global ? [parentCrumb] : []), { title }]}>
      {global ? table : <Resource query={organization} loadingShape="fields">{() => table}</Resource>}
      {receipt}
    </PageContainer>
  );
}
