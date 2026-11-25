import { useMemo, useState } from 'react';
import AddRounded from '@mui/icons-material/AddRounded';
import ArchiveOutlined from '@mui/icons-material/ArchiveOutlined';
import EditOutlined from '@mui/icons-material/EditOutlined';
import GroupOutlined from '@mui/icons-material/GroupOutlined';
import KeyOutlined from '@mui/icons-material/KeyOutlined';
import PersonAddOutlined from '@mui/icons-material/PersonAddOutlined';
import PersonRemoveOutlined from '@mui/icons-material/PersonRemoveOutlined';
import Button from '@mui/material/Button';
import Box from '@mui/material/Box';
import Chip from '@mui/material/Chip';
import Stack from '@mui/material/Stack';
import Tab from '@mui/material/Tab';
import Tabs from '@mui/material/Tabs';
import Typography from '@mui/material/Typography';
import type { GridColDef } from '@mui/x-data-grid';
import { useTranslation } from 'react-i18next';
import { EMPTY_ID, scoped, type Member, type Organization, type Result } from '../../api/management';
import ActionDialog from '../../components/common/ActionDialog';
import { Failure } from '../../components/common/Feedback';
import PageContainer from '../../components/common/PageContainer';
import RecordsGrid, { recordActions } from '../../components/common/RecordsGrid';
import ResultDialog from '../../components/common/ResultDialog';
import Field from '../../components/forms/Field';
import { useCSVDownload } from '../../hooks/useCSVDownload';
import { useDomainLabel } from '../../i18n/useDomainLabel';
import useNotifications from '../../hooks/useNotifications/useNotifications';
import { useResource } from '../../hooks/useResource';
import { useSession } from '../../router/session';
import {
  AccountStatus, AssignMember, ChangeDuty, ChangeMember, CreateAccount, CreateOrganization, EditAccountName, EditOrganization, IssueCredential,
} from './OrganizationForms';

const emptyOrganizations: Organization[] = [];
const emptyMembers: Member[] = [];
const modeTitleKeys = {
  createOrganization: 'organizations.actions.createOrganization',
  createAccount: 'organizations.actions.createAccount',
  addMember: 'organizations.actions.addMember',
  removeMember: 'organizations.actions.removeMember',
  duty: 'organizations.actions.changeDuty',
  rename: 'organizations.dialog.rename',
  archive: 'organizations.dialog.archive',
  assign: 'organizations.dialog.assign',
  status: 'organizations.dialog.status',
  renameAccount: 'organizations.account.rename',
  activate: 'organizations.dialog.activate',
  reset: 'organizations.dialog.reset',
  change: 'organizations.dialog.change',
} as const;

type MemberMode = 'removeMember' | 'assign' | 'status' | 'renameAccount' | 'activate' | 'reset' | 'change';
type Mode = { kind: 'createOrganization' | 'createAccount' | 'addMember' | 'duty' }
  | { kind: 'rename' | 'archive'; org: Organization }
  | { kind: MemberMode; member: Member };

export default function Organizations() {
  const { t } = useTranslation(['management', 'common', 'navigation']);
  const label = useDomainLabel();
  const { me, organization } = useSession();
  const notifications = useNotifications();
  const [tab, setTab] = useState('organizations');
  const [selectedScope, setSelectedScope] = useState(organization);
  const [cursors, setCursors] = useState(['']);
  const [search, setSearch] = useState('');
  const csv = useCSVDownload();
  const [mode, setMode] = useState<Mode>();
  const [result, setResult] = useState<Result>();

  const organizations = useResource<Organization[]>(scoped('organizations', organization));
  const accounts = useResource<{ data: Member[]; next_cursor?: string }>(
    tab === 'members' ? scoped('accounts', selectedScope, { cursor: cursors.at(-1) ?? '', q: search }) : null,
  );
  const duties = useResource<Member[]>(tab === 'duties' && selectedScope !== EMPTY_ID ? scoped('duties', selectedScope) : null);
  const orgs = organizations.data ?? emptyOrganizations;
  const scopeName = orgs.find((org) => org.id === selectedScope)?.name;
  const children = orgs.filter((org) => org.parent_id === organization && org.state === 'active');

  function selectOrg(id: string) {
    setSelectedScope(id);
    setCursors(['']);
    setSearch('');
    setTab('members');
  }

  const orgColumns = useMemo<GridColDef<Organization>[]>(() => [
    { field: 'name', headerName: t('fields.organization'), flex: 1, minWidth: 150 },
    { field: 'kind', headerName: t('organizations.columns.kind'), minWidth: 110, valueFormatter: label },
    { field: 'state', headerName: t('fields.state'), minWidth: 110, renderCell: ({ row }) => <Chip size="small" label={label(row.state)} /> },
    recordActions<Organization>(t('fields.actions'), (row) => [
      ...(me.system_admin || row.id === organization ? [{
        id: 'members', icon: <GroupOutlined />, label: t('organizations.actions.viewMembers'), onClick: () => selectOrg(row.id),
      }] : []),
      ...(row.state === 'active' ? [{
        id: 'rename', icon: <EditOutlined />, label: t('organizations.actions.rename'), onClick: () => setMode({ kind: 'rename', org: row }),
      }] : []),
      ...(row.state === 'active' && (me.system_admin || row.parent_id === organization) ? [{
        id: 'archive', icon: <ArchiveOutlined />, label: t('organizations.actions.archive'), onClick: () => setMode({ kind: 'archive', org: row }),
      }] : []),
    ]),
  ], [me.system_admin, organization, label, t]);

  const memberColumns = useMemo<GridColDef<Member>[]>(() => [
    { field: 'display_name', headerName: t('organizations.columns.member'), flex: 1, minWidth: 130 },
    { field: 'login_name', headerName: t('common:fields.loginName'), minWidth: 150 },
    { field: 'id', headerName: t('fields.accountId'), minWidth: 260 },
    ...(selectedScope === EMPTY_ID ? [{
      field: 'kind', headerName: t('organizations.account.kind'), minWidth: 110,
      renderCell: ({ row }: { row: Member }) => row.kind === 'cross_base' ?
        t('organizations.account.crossBase') : row.id === me.id ? t('organizations.account.system') : t('organizations.account.standard'),
    }] : []),
    ...(selectedScope === EMPTY_ID ? [] : [{ field: 'membership_id', headerName: t('fields.membershipId'), minWidth: 260 }]),
    { field: 'state', headerName: t('fields.state'), minWidth: 100, renderCell: ({ row }) => <Chip size="small" label={label(row.frozen ? 'frozen' : row.state)} /> },
    recordActions<Member>(t('fields.actions'), (row) => {
      if (row.id === me.id) return [];
      const action = (kind: MemberMode, icon: React.ReactElement) => ({
        id: kind, icon, label: t(modeTitleKeys[kind]), onClick: () => setMode({ kind, member: row }),
      });
      const crossBase = row.kind === 'cross_base';
      return [
        ...(crossBase ? [action('renameAccount', <EditOutlined />)] : []),
        ...(row.state === 'pending' ? [action('activate', <KeyOutlined />)] : [
          action('reset', <KeyOutlined />),
          ...(!crossBase ? [action('change', <EditOutlined />)] : []),
          action('status', <EditOutlined />),
        ]),
        ...(selectedScope !== EMPTY_ID ? [action('removeMember', <PersonRemoveOutlined />)] : []),
        ...(!me.system_admin && children.length ? [action('assign', <GroupOutlined />)] : []),
      ];
    }),
  ], [me.id, me.system_admin, selectedScope, children.length, label, t]);

  const dutyColumns = useMemo<GridColDef<Member>[]>(() => [
    { field: 'display_name', headerName: t('organizations.columns.administrator'), flex: 1, minWidth: 130 },
    { field: 'login_name', headerName: t('common:fields.loginName'), minWidth: 150 },
    { field: 'membership_id', headerName: t('organizations.columns.dutyId'), minWidth: 260 },
    { field: 'state', headerName: t('fields.state'), minWidth: 100, renderCell: ({ row }) => <Chip size="small" label={label(row.frozen ? 'frozen' : row.state)} /> },
  ], [label, t]);

  function refresh() {
    setMode(undefined);
    organizations.reload();
    accounts.reload();
    duties.reload();
  }
  const callbacks = {
    onSuccess: (value: Result) => { refresh(); setResult(value); },
    onConflict: () => { refresh(); notifications.show(t('common:feedback.staleRecord'), { severity: 'warning' }); },
  };

  const title = t('navigation:pages.organizations');
  return (
    <PageContainer title={title} breadcrumbs={[{ title }]}>
      <Stack spacing={2}>
        <Tabs value={tab} onChange={(_, value) => setTab(value)} variant="scrollable" aria-label={t('organizations.sectionsLabel')}>
          <Tab value="organizations" label={t('fields.organization')} />
          <Tab value="members" label={t(selectedScope === EMPTY_ID ? 'organizations.sections.directory' : 'organizations.sections.members')} />
          <Tab value="duties" label={t('organizations.sections.duties')} disabled={selectedScope === EMPTY_ID} />
        </Tabs>
        {tab === 'organizations' && (
          <>
            <div><Button variant="contained" startIcon={<AddRounded />} onClick={() => setMode({ kind: 'createOrganization' })}>{t('organizations.actions.createOrganization')}</Button></div>
            {organizations.error ? <Failure error={organizations.error} retry={organizations.reload} /> :
              <RecordsGrid rows={orgs} columns={orgColumns} loading={organizations.loading} />}
          </>
        )}
        {tab === 'members' && (
          <>
            {scopeName && <Typography component="h2" variant="h6">{scopeName}</Typography>}
            <Box key={selectedScope} component="form" onSubmit={(event) => {
              event.preventDefault();
              setSearch(String(new FormData(event.currentTarget).get('q') ?? '').trim());
              setCursors(['']);
            }} sx={{ display: 'flex', flexWrap: 'wrap', alignItems: 'end', gap: 1 }}>
              <Field label={t('organizations.memberSearch')} name="q" slotProps={{ htmlInput: { maxLength: 160 } }} />
              <Button type="submit" variant="outlined">{t('audit.search')}</Button>
              <Button disabled={csv.busy} onClick={() => void csv.download(
                (cursor) => scoped('accounts/export', selectedScope, { cursor, q: search }), 'openauth-members.csv',
              )}>{t(csv.busy ? 'audit.exporting' : 'audit.export')}</Button>
            </Box>
            {csv.error !== undefined && <Failure error={csv.error} />}
            <Stack direction="row" spacing={1}>
              <Button variant="contained" startIcon={<PersonAddOutlined />} onClick={() => setMode({ kind: 'createAccount' })}>{t('organizations.actions.createAccount')}</Button>
              {selectedScope !== EMPTY_ID && <Button variant="outlined" onClick={() => setMode({ kind: 'addMember' })}>{t('organizations.actions.addMember')}</Button>}
              {me.system_admin && selectedScope !== EMPTY_ID && <Button onClick={() => selectOrg(EMPTY_ID)}>{t('organizations.actions.allAccounts')}</Button>}
            </Stack>
            {accounts.error ? <Failure error={accounts.error} retry={accounts.reload} /> :
              <RecordsGrid hideFooter rows={accounts.data?.data ?? emptyMembers} columns={memberColumns}
                loading={accounts.loading} paginationModel={{ page: 0, pageSize: 50 }} />}
            <Stack direction="row" spacing={1}>
              <Button disabled={cursors.length === 1 || accounts.loading} onClick={() => setCursors((values) => values.slice(0, -1))}>{t('common:actions.previousPage')}</Button>
              <Button disabled={!accounts.data?.next_cursor || accounts.loading} onClick={() => {
                const cursor = accounts.data?.next_cursor;
                if (cursor) setCursors((values) => [...values, cursor]);
              }}>{t('common:actions.nextPage')}</Button>
            </Stack>
          </>
        )}
        {tab === 'duties' && (
          <>
            {scopeName && <Typography component="h2" variant="h6">{scopeName}</Typography>}
            <div><Button variant="contained" onClick={() => setMode({ kind: 'duty' })}>{t('organizations.actions.changeDuty')}</Button></div>
            {duties.error ? <Failure error={duties.error} retry={duties.reload} /> :
              <RecordsGrid rows={duties.data ?? emptyMembers} columns={dutyColumns} loading={duties.loading} />}
          </>
        )}
      </Stack>
      {mode && (
        <ActionDialog title={t(modeTitleKeys[mode.kind])} onClose={() => setMode(undefined)}>
          {mode.kind === 'createOrganization' && <CreateOrganization organizations={orgs} {...callbacks} />}
          {mode.kind === 'createAccount' && <CreateAccount organizations={orgs} {...callbacks} />}
          {(mode.kind === 'rename' || mode.kind === 'archive') && <EditOrganization org={mode.org} archive={mode.kind === 'archive'} {...callbacks} />}
          {mode.kind === 'addMember' && <ChangeMember org={selectedScope} {...callbacks} />}
          {mode.kind === 'removeMember' && <ChangeMember org={selectedScope} member={mode.member} {...callbacks} />}
          {mode.kind === 'assign' && <AssignMember member={mode.member} children={children} {...callbacks} />}
          {mode.kind === 'duty' && <ChangeDuty org={selectedScope} duties={duties.data ?? emptyMembers} {...callbacks} />}
          {mode.kind === 'status' && <AccountStatus member={mode.member} {...callbacks} />}
          {mode.kind === 'renameAccount' && <EditAccountName member={mode.member} {...callbacks} />}
          {(mode.kind === 'activate' || mode.kind === 'reset' || mode.kind === 'change') && <IssueCredential member={mode.member} purpose={mode.kind} {...callbacks} />}
        </ActionDialog>
      )}
      {result && <ResultDialog result={result} onClose={() => setResult(undefined)} />}
    </PageContainer>
  );
}
