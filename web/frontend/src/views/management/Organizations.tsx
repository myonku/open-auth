import { useState } from 'react';
import AddRounded from '@mui/icons-material/AddRounded';
import ArchiveOutlined from '@mui/icons-material/ArchiveOutlined';
import AppsRounded from '@mui/icons-material/AppsRounded';
import BadgeOutlined from '@mui/icons-material/BadgeOutlined';
import ChevronRightRounded from '@mui/icons-material/ChevronRightRounded';
import EditOutlined from '@mui/icons-material/EditOutlined';
import GroupOutlined from '@mui/icons-material/GroupOutlined';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import List from '@mui/material/List';
import ListItem from '@mui/material/ListItem';
import ListItemButton from '@mui/material/ListItemButton';
import ListItemText from '@mui/material/ListItemText';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router';
import { scoped, type Approval, type DutySummary, type Organization, type OrganizationDetail, type Result } from '../../api/management';
import ActionDialog from '../../components/common/ActionDialog';
import { Resource } from '../../components/common/Feedback';
import OrganizationChildren from '../../components/common/OrganizationChildren';
import PageContainer from '../../components/common/PageContainer';
import RecordPage, { RecordActionButtons, RecordFields, RecordMissing, recordPath } from '../../components/common/RecordPage';
import RecordsGrid from '../../components/common/RecordsGrid';
import ResultDialog from '../../components/common/ResultDialog';
import Section from '../../components/common/Section';
import StatusChip from '../../components/common/StatusChip';
import WorkspaceLinks from '../../components/common/WorkspaceLinks';
import { useDomainLabel } from '../../i18n/useDomainLabel';
import { useResource } from '../../hooks/useResource';
import useNotifications from '../../hooks/useNotifications/useNotifications';
import { useSession } from '../../router/session';
import { orgPath, useWorkspace } from '../../router/workspaceContext';
import { ChangeDuty, CreateOrganization, EditOrganization } from './OrganizationForms';

const directoryPath = '/system/organizations';
const empty: Organization[] = [];

export default function Organizations() {
  const { orgId, childOrgId } = useParams();
  const workspace = useWorkspace();
  if (workspace.kind === 'system' && !orgId) return <OrganizationDirectory />;
  const target = (orgId ?? childOrgId ?? workspace.actingOrgId).toLowerCase();
  return <OrganizationRecord key={target + ':' + Boolean(childOrgId)} target={target} child={Boolean(childOrgId)} />;
}

function OrganizationDirectory() {
  const { t } = useTranslation(['management', 'navigation']);
  const { actingOrgId } = useWorkspace();
  const query = useResource<Organization[]>(scoped('organizations', actingOrgId));
  const [creating, setCreating] = useState(false);
  const [result, setResult] = useState<Result>();
  const title = t('navigation:pages.organizations');
  return (
    <PageContainer title={title} breadcrumbs={[{ title }]} onRefresh={query.reload}>
      <OrganizationGrid rows={query.data ?? empty} query={query} path={(row) => directoryPath + '/' + row.id}
        create={() => setCreating(true)} />
      {creating && <ActionDialog title={t('organizations.actions.createOrganization')} onClose={() => setCreating(false)}>
        <Resource query={query} loadingShape="fields">{(data) => <CreateOrganization organizations={data}
          onSuccess={(value) => { setCreating(false); setResult(value); query.reload(); }} onConflict={query.reload} />}</Resource>
      </ActionDialog>}
      {result && <ResultDialog result={result} onClose={() => setResult(undefined)} />}
    </PageContainer>
  );
}

function OrganizationRecord({ target, child }: { target: string; child: boolean }) {
  const { t } = useTranslation(['management', 'navigation', 'common']);
  const label = useDomainLabel();
  const workspace = useWorkspace();
  const { me, reload: reloadSession } = useSession();
  const system = workspace.kind === 'system';
  const { actingOrgId, root } = workspace;
  const navigate = useNavigate();
  const notifications = useNotifications();
  const [params] = useSearchParams();
  const action = params.get('action');
  const query = useResource<OrganizationDetail>(scoped('organizations/' + target, actingOrgId));
  const [creating, setCreating] = useState(false);
  const [childRevision, setChildRevision] = useState(0);
  const [result, setResult] = useState<Result>();
  const org = query.data;

  const path = system ? directoryPath + '/' + target : child ? root + '/children/' + target : root;
  const parent = system ? { title: t('navigation:pages.organizations'), path: directoryPath }
    : child && workspace.kind === 'organization' ? { title: workspace.name, path: root }
    : { title: t('navigation:pages.orgWorkspace'), path: '/orgs' };
  const allowed = org && (!child || org.parent_id === actingOrgId);
  const title = allowed ? org.name : t('organizations.organization.details');
  const rename = allowed && org.state === 'active';
  const archive = rename && (system || child);
  const edit = (action === 'rename' && rename) || (action === 'archive' && archive);
  const canOpenMembers = rename && (system || !child || me.duties.some((duty) => duty.organization_id === target));
  const memberRoot = !system && child ? orgPath(target) : path;
  const canCreate = rename && org.kind !== 'group' && !child;
  const showPending = rename && !system && !child;
  const actions = [
    ...(rename ? [{ id: 'rename', label: t('organizations.actions.rename'), icon: <EditOutlined />,
      onClick: () => void navigate(recordPath(path, { action: 'rename' })) }] : []),
    ...(archive ? [{ id: 'archive', label: t('organizations.actions.archive'), icon: <ArchiveOutlined />, color: 'error' as const,
      onClick: () => void navigate(recordPath(path, { action: 'archive' })) }] : []),
  ];
  const refresh = () => { query.reload(); reloadSession(); };
  const finish = (value: Result) => {
    refresh();
    setResult(value);
    setCreating(false);
    if (action) void navigate(path, { replace: true });
  };

  return (
    <RecordPage title={edit ? t(action === 'archive' ? 'organizations.dialog.archive' : 'organizations.dialog.rename') : title}
      scopeTarget={allowed && (child || system || edit) ? org.name : undefined}
      returnToParent={Boolean(system || child || edit)}
      parent={edit ? { title, path } : parent} ancestors={edit ? [parent] : []} onRefresh={edit ? refresh : undefined}>
      <Resource query={query} loadingShape="fields">{(row) => allowed && (!action || edit) ? (
        <Stack spacing={2}>
          <RecordFields fields={[
            { label: t('workspace.path'), value: row.path.map((node) => node.name).join(' / ') },
            { label: t('organizations.organization.kind'), value: label(row.kind) },
            { label: t('fields.state'), value: <StatusChip state={row.state} /> },
            { label: t('organizations.organization.id'), value: row.id },
          ]} />
          {!action && actions.length > 0 && <RecordActionButtons actions={actions} emphasizeFirst />}
          {row.in_custody && <Alert severity="warning">{t('workspace.custody')}</Alert>}
          {edit ? (
            <Box sx={{ maxWidth: '40rem' }}>
              <EditOrganization key={action + row.version} org={row} archive={action === 'archive'} onSuccess={finish} onConflict={() => {
                refresh();
                notifications.show(t('common:feedback.staleRecord'), { severity: 'warning' });
              }} />
            </Box>
          ) : (
            <>
              {row.bootstrap && (
                <Section title={t('workspace.invitation')}>
                  <Stack direction="row" useFlexGap sx={{ alignItems: 'center', flexWrap: 'wrap', gap: 1 }}>
                    <StatusChip state={row.bootstrap.state} />
                    {row.bootstrap.state === 'pending' && t(row.bootstrap.candidate_accepted_at ? 'workspace.invitationAccepted' : 'workspace.invitationWaiting')}
                    <Button component={Link} to={`/system/approvals/${row.bootstrap.id}/system`}>{t('workspace.invitation')}</Button>
                  </Stack>
                </Section>
              )}
              {canOpenMembers && <WorkspaceLinks items={[
                { title: t('navigation:pages.members'), path: memberRoot + '/members', icon: <GroupOutlined fontSize="small" />,
                  description: t(child ? 'navigation:entry.childMembership' : 'navigation:entry.organizationMembers') },
                ...(!child ? [{ title: t('navigation:pages.duties'), path: path + '/duties', icon: <BadgeOutlined fontSize="small" />,
                  description: t(system ? 'workspace.systemDuty' : 'navigation:entry.organizationDuties') }] : []),
                ...(!system && !child ? [{ title: t('navigation:pages.grants'), path: root + '/grants', icon: <AppsRounded fontSize="small" />,
                  description: t('navigation:entry.organizationGrants') }] : []),
              ]} />}
              {child && <ChildDuty target={target} onResult={finish} />}
              {(showPending || canCreate) && <Box sx={{
                display: 'grid', alignItems: 'start', gap: 2,
                gridTemplateColumns: { xs: 'minmax(0, 1fr)', lg: showPending && canCreate ? 'repeat(2, minmax(0, 1fr))' : 'minmax(0, 1fr)' },
              }}>
                {canCreate && <OrganizationChildren key={row.id + ':' + childRevision} parent={row.id}
                  href={(id) => system ? directoryPath + '/' + id : root + '/children/' + id}
                  action={<Button size="small" variant="outlined" startIcon={<AddRounded />} onClick={() => setCreating(true)}>
                    {t('organizations.actions.createOrganization')}
                  </Button>} />}
                {showPending && <PendingApprovals actingOrgId={actingOrgId} path={root + '/approvals'} />}
              </Box>}
            </>
          )}
        </Stack>
      ) : <RecordMissing />}</Resource>
      {creating && org && <ActionDialog title={t('organizations.actions.createOrganization')} onClose={() => setCreating(false)}>
        <CreateOrganization parent={org} organizations={empty} onSuccess={(value) => {
          setChildRevision((revision) => revision + 1);
          finish(value);
        }} onConflict={refresh} />
      </ActionDialog>}
      {result && <ResultDialog result={result} onClose={() => setResult(undefined)} />}
    </RecordPage>
  );
}

function PendingApprovals({ actingOrgId, path }: { actingOrgId: string; path: string }) {
  const { t } = useTranslation(['management', 'navigation']);
  const label = useDomainLabel();
  const query = useResource<Approval[]>(scoped('requests', actingOrgId, { view: 'work' }));
  return (
    <Section title={t('navigation:pages.approvals')} action={<Button component={Link} to={path} size="small">{t('workspace.allApprovals')}</Button>}>
      <Resource query={query}>{(requests) => {
        const pending = requests.filter((row) => row.can_decide && row.step_org_id === actingOrgId).slice(0, 3);
        return pending.length ? <List disablePadding dense>
          {pending.map((row) => <ListItem key={row.id + ':' + row.side} disablePadding divider>
            <ListItemButton component={Link} to={path + '/' + row.id + '/' + row.side} sx={{ px: 1, gap: 1 }}>
              <ListItemText primary={t('approvals.requestSummary', { kind: label(row.kind), organization: row.organization })}
                secondary={[row.applicant, label(row.side)].filter(Boolean).join(' · ')} sx={{ minWidth: 0, overflowWrap: 'anywhere' }} />
              <ChevronRightRounded fontSize="small" color="action" />
            </ListItemButton>
          </ListItem>)}
        </List> : <Typography variant="body2" color="text.secondary">{t('workspace.noPendingApprovals')}</Typography>;
      }}</Resource>
    </Section>
  );
}

function OrganizationGrid({ rows, query, path, create }: {
  rows: Organization[];
  query: { error?: unknown; loading: boolean; reload: () => void };
  path: (row: Organization) => string;
  create?: () => void;
}) {
  const { t } = useTranslation('management');
  const label = useDomainLabel();
  return (
    <RecordsGrid rows={rows} rowPath={path} error={query.error} loading={query.loading} onRefresh={query.reload}
      columns={[
        { field: 'name', headerName: t('fields.organization'), flex: 1, minWidth: 150 },
        { field: 'kind', headerName: t('organizations.columns.kind'), minWidth: 95, valueFormatter: label },
        { field: 'state', headerName: t('fields.state'), minWidth: 95, renderCell: ({ row }) => <StatusChip state={row.state} /> },
      ]}
      actions={create && <Button variant="contained" startIcon={<AddRounded />} onClick={create}>{t('organizations.actions.createOrganization')}</Button>} />
  );
}

function ChildDuty({ target, onResult }: { target: string; onResult: (result: Result) => void }) {
  const { t } = useTranslation('management');
  const { actingOrgId } = useWorkspace();
  const [changing, setChanging] = useState(false);
  const query = useResource<DutySummary[]>(scoped('duties', actingOrgId, { target_org_id: target }));
  return (
    <Section title={t('workspace.childDuty')} action={query.data && <Button variant="outlined" size="small" onClick={() => setChanging(true)}>
      {t('organizations.actions.changeDuty')}
    </Button>}>
      <Resource query={query} loadingShape="fields">{(duties) => (
        <>
          {duties.length ? <List disablePadding dense>{duties.map((duty) => <ListItem key={duty.id} disableGutters divider>
            <ListItemText primary={duty.display_name} sx={{ overflowWrap: 'anywhere' }} />
          </ListItem>)}</List> : <Typography variant="body2" color="text.secondary">{t('workspace.noDuties')}</Typography>}
          {changing && <ActionDialog title={t('workspace.childDuty')} onClose={() => setChanging(false)}>
            <ChangeDuty org={target} duties={duties} allowRemove onConflict={query.reload}
              onSuccess={(result) => { setChanging(false); query.reload(); onResult(result); }} />
          </ActionDialog>}
        </>
      )}</Resource>
    </Section>
  );
}
