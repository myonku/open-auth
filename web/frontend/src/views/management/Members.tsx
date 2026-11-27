import { useEffect, useId, useState } from 'react';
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
import { useNavigate, useParams, useSearchParams } from 'react-router';
import { EMPTY_ID, scoped, type Member, type MemberDetail, type MembersPage, type Organization, type OrganizationDetail, type Result } from '../../api/management';
import ActionDialog from '../../components/common/ActionDialog';
import { Failure, Resource } from '../../components/common/Feedback';
import PageContainer from '../../components/common/PageContainer';
import RecordPage, { RecordActionButtons, RecordFields, RecordMissing, recordPath } from '../../components/common/RecordPage';
import RecordsGrid, { type RecordAction } from '../../components/common/RecordsGrid';
import ResultDialog from '../../components/common/ResultDialog';
import Section from '../../components/common/Section';
import StatusChip from '../../components/common/StatusChip';
import Field from '../../components/forms/Field';
import { useCSVDownload } from '../../hooks/useCSVDownload';
import { useResource } from '../../hooks/useResource';
import { useSession } from '../../router/session';
import { useWorkspace } from '../../router/workspaceContext';
import { AccountStatus, AssignMember, ChangeMember, CreateAccount, EditAccountName, IssueCredential } from './OrganizationForms';

const empty: Member[] = [];
const hiddenIdentifiers = { columns: { columnVisibilityModel: { id: false, membership_id: false } } };
const actions = {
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
  const [modal, setModal] = useState<'create' | 'add'>();
  const [result, setResult] = useState<{ accountId?: string; value: Result }>();
  const [search, setSearch] = useState('');
  const [cursors, setCursors] = useState(['']);
  const form = useId();
  const csv = useCSVDownload();
  const accountKind = useAccountKind();
  const title = t(global ? 'navigation:pages.accounts' : 'navigation:pages.members');
  const organization = useResource<OrganizationDetail>(global ? null : scoped('organizations/' + org, workspace.actingOrgId));
  const directory = useResource<Organization[]>(global && modal === 'create' ? '/management/directory' : null);
  const children = useResource<Organization[]>(accountId && workspace.kind === 'organization' ? scoped('organizations', org) : null);
  const childOptions = children.data?.filter((item) => item.parent_id === org && item.state === 'active') ?? [];
  const accounts = useResource<MembersPage>(accountId ? null : scoped('accounts', org, { q: search, cursor: cursors.at(-1) ?? '' }));
  const detail = useResource<MemberDetail>(accountId ? scoped('accounts/' + accountId, org) : null);
  const parentCrumb = { title: organization.data?.name ?? t('fields.organization'), path: parent };
  const receipt = result && result.accountId === accountId && <ResultDialog result={result.value} onClose={() => setResult(undefined)} />;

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
        if (row.kind === 'cross_base') available.push('renameAccount');
        if (row.state === 'pending') {
          available.push('activate');
        } else {
          available.push('reset', 'status');
          if (row.kind !== 'cross_base') available.push('change');
        }
      }
      if (!global && row.membership_id !== EMPTY_ID) {
        if (workspace.kind === 'organization' && childOptions.length) available.push('assign');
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
              {edit.id === 'removeMember' && <ChangeMember org={org} member={member} {...callbacks} />}
              {edit.id === 'assign' && <AssignMember member={member} children={childOptions} {...callbacks} />}
              {edit.id === 'status' && <AccountStatus org={org} member={member} {...callbacks} />}
              {(edit.id === 'activate' || edit.id === 'reset' || edit.id === 'change') &&
                <IssueCredential org={org} member={member} purpose={edit.id} {...callbacks} />}
            </Box>}
          </Stack>
        )}</Resource>
        {receipt}
      </RecordPage>
    );
  }

  const onSuccess = (value: Result) => { setModal(undefined); setResult({ value }); refresh(); };
  const table = (
    <Stack spacing={2}>
      <Box component="form" id={form} onSubmit={(event) => {
        event.preventDefault();
        setSearch(String(new FormData(event.currentTarget).get('q') ?? '').trim());
        setCursors(['']);
      }}>
        <Field label={t('organizations.memberSearch')} name="q" slotProps={{ htmlInput: { maxLength: 160 } }} />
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
          ...(global ? [{ field: 'kind', headerName: t('organizations.account.kind'), minWidth: 115, renderCell: ({ row }: { row: Member }) => accountKind(row) }]
            : [{ field: 'membership_id', headerName: t('fields.membershipId'), minWidth: 260 }]),
          { field: 'id', headerName: t('fields.accountId'), minWidth: 260 },
        ]}
        actions={<>
          <Button variant="outlined" disabled={csv.busy || Boolean(accounts.error)} onClick={() => void csv.download(
            (cursor) => scoped('accounts/export', org, { cursor, q: search }), 'openauth-members.csv',
          )}>{t(csv.busy ? 'audit.exporting' : 'audit.export')}</Button>
          <Button variant="outlined" type="submit" form={form}>{t('audit.search')}</Button>
          {!global && organization.data?.state === 'active' && <Button variant="outlined" onClick={() => setModal('add')}>{t('organizations.actions.addMember')}</Button>}
          {(global || organization.data?.state === 'active') && (
            <Button variant="contained" startIcon={<PersonAddOutlined />} onClick={() => setModal('create')}>{t('organizations.actions.createAccount')}</Button>
          )}
        </>} />
      <Stack direction="row" spacing={1} sx={{ justifyContent: 'flex-end' }}>
        <Button disabled={cursors.length < 2 || accounts.loading} onClick={() => setCursors((values) => values.slice(0, -1))}>
          {t('common:actions.previousPage')}
        </Button>
        <Button disabled={!accounts.data?.next_cursor || accounts.loading}
          onClick={() => { const next = accounts.data?.next_cursor; if (next) setCursors((values) => [...values, next]); }}>
          {t('common:actions.nextPage')}
        </Button>
      </Stack>
    </Stack>
  );

  return (
    <PageContainer title={title} scopeTarget={workspace.kind === 'system' ? organization.data?.name : undefined} onRefresh={refresh}
      back={workspace.kind === 'system' && !global ? { to: parent } : undefined}
      breadcrumbs={[...(!global ? [parentCrumb] : []), { title }]}>
      {global ? table : <Resource query={organization} loadingShape="fields">{() => table}</Resource>}
      {modal && <ActionDialog title={t(modal === 'add' ? 'organizations.actions.addMember' : 'organizations.actions.createAccount')} onClose={() => setModal(undefined)}>
        {modal === 'add' ? <ChangeMember org={org} onSuccess={onSuccess} onConflict={refresh} />
          : global ? <Resource query={directory}>{(data) => <CreateAccount org={org} organizations={data} onSuccess={onSuccess} onConflict={refresh} />}</Resource>
          : <CreateAccount org={org} organizations={[]} onSuccess={onSuccess} onConflict={refresh} />}
      </ActionDialog>}
      {receipt}
    </PageContainer>
  );
}
