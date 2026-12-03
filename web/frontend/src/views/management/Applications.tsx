import { useEffect, useState } from 'react';
import AddRounded from '@mui/icons-material/AddRounded';
import AppsRounded from '@mui/icons-material/AppsRounded';
import DeleteOutlineRounded from '@mui/icons-material/DeleteOutlineRounded';
import Alert from '@mui/material/Alert';
import Avatar from '@mui/material/Avatar';
import Button from '@mui/material/Button';
import Checkbox from '@mui/material/Checkbox';
import FormControlLabel from '@mui/material/FormControlLabel';
import LinkText from '@mui/material/Link';
import MenuItem from '@mui/material/MenuItem';
import Stack from '@mui/material/Stack';
import Tab from '@mui/material/Tab';
import Tabs from '@mui/material/Tabs';
import Typography from '@mui/material/Typography';
import { SimpleTreeView } from '@mui/x-tree-view/SimpleTreeView';
import { TreeItem, treeItemClasses } from '@mui/x-tree-view/TreeItem';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router';
import { get } from '../../api/client';
import { directoryPresets, EMPTY_ID, scoped, type Application, type ApplicationDirectoryPolicy, type Delivery, type DirectoryPage, type Organization, type Result, type Source } from '../../api/management';
import CursorControls from '../../components/common/CursorControls';
import { Resource } from '../../components/common/Feedback';
import PageContainer from '../../components/common/PageContainer';
import RecordPage, { RecordActionButtons, RecordFields, RecordMissing, recordPath } from '../../components/common/RecordPage';
import RecordsGrid from '../../components/common/RecordsGrid';
import OperationContent from '../../components/common/OperationContent';
import OperationResult from '../../components/common/OperationResult';
import Section from '../../components/common/Section';
import StatusChip from '../../components/common/StatusChip';
import Field from '../../components/forms/Field';
import MutationForm, { text } from '../../components/forms/MutationForm';
import OrganizationSelect, { organizationCandidates } from '../../components/forms/OrganizationSelect';
import { noneOrId, option, NoteField } from '../../components/forms/managementFields';
import { useDomainLabel } from '../../i18n/useDomainLabel';
import { useResource } from '../../hooks/useResource';
import { useCursorPage } from '../../hooks/useCursorPage';
import { useWorkspace } from '../../router/workspaceContext';
import ApplicationLifecycle from './ApplicationLifecycle';
import DirectoryPolicyPanel from './ApplicationDirectoryPolicy';
import GrantForm from './GrantForm';

const emptyApplications: Application[] = [];
const canDistribute = (source: Source) => source.kind === 'distribution' || source.kind === 'root_distribution';

export default function Applications() {
  const { registrationId, sourceId } = useParams();
  const [params] = useSearchParams();
  const workspace = useWorkspace();
  const system = workspace.kind === 'system';
  const path = workspace.root + (system ? '/registrations' : '/grants');
  if (registrationId) {
    const pane = sourceId ?? params.get('view') ?? '';
    return <ApplicationRecord key={registrationId + ':' + pane} id={registrationId.toLowerCase()} listPath={path} sourceId={sourceId?.toLowerCase()} />;
  }
  return <ApplicationDirectory listPath={path} />;
}

function useAppTitle() {
  const { t } = useTranslation('navigation');
  const { kind } = useWorkspace();
  return t(kind === 'system' ? 'pages.registrations' : 'pages.grants');
}

function ApplicationDirectory({ listPath }: { listPath: string }) {
  const { t } = useTranslation(['management', 'public']);
  const label = useDomainLabel();
  const { actingOrgId, kind } = useWorkspace();
  const [params] = useSearchParams();
  const navigate = useNavigate();
  const creating = kind === 'system' && params.get('action') === 'create';
  const [base, setBase] = useState('');
  const [state, setState] = useState('');
  const [preset, setPreset] = useState('');
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    if (!creating) setPreset('');
  }, [creating]);
  const query = useResource<Application[]>(kind === 'organization' ? scoped('registrations', actingOrgId) : null);
  const page = useCursorPage<Application>(kind === 'system' && !creating
    ? '/management/registrations/page?' + new URLSearchParams({ base_id: base, state }) : null);
  const directory = useResource<Organization[]>(kind === 'system' ? '/management/system-organizations/children?include_archived=true' : null, loadBases);
  const list = kind === 'system' ? page : query;
  const title = useAppTitle();
  const refresh = () => { list.reload(); directory.reload(); };
  if (creating) return (
    <RecordPage title={t('applications.register.title')} parent={{ title, path: listPath }} onRefresh={refresh}>
      <OperationContent onClose={() => void navigate(listPath, { replace: true })}>
        {(finish) => (
            <MutationForm endpoint="/management/registrations" action={t('applications.register.submit')} lookupReceipt disabled={!preset}
              onConflict={() => { setRevision((value) => value + 1); refresh(); }} onSuccess={finish} fields={(data) => ({
                base_id: noneOrId(data, 'base'), app_key: text(data, 'key'), name: text(data, 'name'),
                client_id: text(data, 'client'), audience: text(data, 'audience'), redirect_uri: text(data, 'redirect'),
                launch_uri: text(data, 'launch').trim() || null,
                directory_preset: preset,
                ttl_seconds: Number(text(data, 'ttl')), reason: text(data, 'reason'),
              })}>
              <OrganizationSelect key={revision} label={label('base')} name="base" required path={organizationCandidates('register_application')} />
              <Field label={t('applications.directory.preset')} name="preset" select required value={preset}
                onChange={(event) => setPreset(event.target.value)} slotProps={{ select: { displayEmpty: true } }}>
                <MenuItem value="" disabled>{t('applications.directory.selectPreset')}</MenuItem>
                {directoryPresets.map((value) => option(value, t(`applications.directory.${value}`)))}
              </Field>
              <Field label={t('applications.fields.key')} name="key" required />
              <Field label={t('applications.fields.displayName')} name="name" required />
              <Field label={t('applications.fields.clientId')} name="client" required />
              <Field label={t('applications.fields.audience')} name="audience" required />
              <Field label={t('applications.fields.redirectUri')} type="url" name="redirect" required />
              <Field label={t('applications.fields.launchUri')} type="url" name="launch" helperText={t('applications.fields.launchHint')}
                slotProps={{ htmlInput: { maxLength: 2048 } }} />
              <Field label={t('applications.fields.credentialTtl')} type="number" name="ttl" required defaultValue={86400}
                slotProps={{ htmlInput: { min: 1, max: 4294967295 } }} />
              <NoteField />
            </MutationForm>
        )}
      </OperationContent>
    </RecordPage>
  );
  return (
    <PageContainer title={title} breadcrumbs={[{ title }]} onRefresh={refresh}>
      {kind === 'system' && <Stack direction={{ xs: 'column', sm: 'row' }} spacing={1}>
        <Resource query={directory}>{(bases) => <Field label={t('workspace.base')} select value={base} onChange={(event) => setBase(event.target.value)}
          slotProps={{ select: { displayEmpty: true } }}>
          {option('', t('filters.all'))}{bases.map((item) => option(item.id, item.name))}
        </Field>}</Resource>
        <Field label={t('fields.state')} select value={state} onChange={(event) => setState(event.target.value)}
          slotProps={{ select: { displayEmpty: true } }}>
          {option('', t('filters.all'))}{['provisioning', 'active', 'paused', 'closed'].map((value) => option(value, label(value)))}
        </Field>
      </Stack>}
      <RecordsGrid rows={(kind === 'system' ? page.data?.data : query.data) ?? emptyApplications}
        loading={list.loading} error={list.error} onRefresh={refresh}
        hideFooter={kind === 'system'} paginationModel={kind === 'system' ? { page: 0, pageSize: 50 } : undefined}
        rowPath={(row) => listPath + '/' + row.id}
        columns={[
          { field: 'name', headerName: t('applications.fields.application'), flex: 1, minWidth: 140, renderCell: ({ row }) => (
            <Stack direction="row" spacing={1} sx={{ alignItems: 'center', height: '100%', overflow: 'hidden' }}>
              <Avatar src={row.has_logo ? '/v1' + scoped('registrations/' + row.id + '/logo', actingOrgId, { v: row.branding_version }) : undefined}
                sx={{ width: 24, height: 24 }}><AppsRounded fontSize="small" /></Avatar>
              <Typography variant="body2" noWrap>{row.name}</Typography>
            </Stack>
          ) },
          { field: 'state', headerName: t('fields.state'), minWidth: 100, renderCell: ({ row }) => <StatusChip state={row.state} /> },
          ...(kind === 'system' ? [{ field: 'base_name', headerName: label('base'), minWidth: 145 }] : []),
          { field: 'app_key', headerName: t('applications.fields.key'), minWidth: 140 },
          ...(kind === 'system' ? [{ field: 'client_id', headerName: t('applications.fields.clientId'), minWidth: 160 }] : []),
        ]}
        actions={kind === 'system' && <>
          <Button component={Link} to="/onboarding" variant="outlined">{t('public:onboarding.documents.title')}</Button>
          <Button variant="contained" startIcon={<AddRounded />} component={Link} to={recordPath(listPath, { action: 'create' })}>{t('applications.register.title')}</Button>
        </>} />
      {kind === 'system' && <CursorControls {...page} />}
    </PageContainer>
  );
}

async function loadBases(path: string, signal: AbortSignal) {
  const bases: Organization[] = [];
  let cursor = '';
  do {
    const page = await get<DirectoryPage>(path + '&cursor=' + encodeURIComponent(cursor), signal);
    bases.push(...page.data);
    cursor = page.next_cursor ?? '';
  } while (cursor);
  return bases.sort((a, b) => a.name.localeCompare(b.name, 'zh-CN'));
}

function ApplicationRecord({ id, listPath, sourceId }: { id: string; listPath: string; sourceId?: string }) {
  const { t } = useTranslation('management');
  const label = useDomainLabel();
  const workspace = useWorkspace();
  const system = workspace.kind === 'system';
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const [result, setResult] = useState<Result>();
  const query = useResource<Application[]>(scoped('registrations', workspace.actingOrgId, { registration_id: id }));
  const app = query.data?.find((row) => row.id === id);
  const list = { title: useAppTitle(), path: listPath };
  const record = { title: app?.name ?? t('applications.details'), path: listPath + '/' + id };
  const view = params.get('view');
  const granting = !system && params.get('action') === 'grant';
  const section = system && (view === 'settings' || view === 'lifecycle' || view === 'delivery' || view === 'directory') ? view : null;
  const showSources = !system || view === 'sources';
  const sources = useResource<Source[]>(app && !sourceId && showSources
    ? scoped('registrations/' + id + '/sources', workspace.actingOrgId) : null);
  const delivery = useResource<Delivery>(app && !sourceId && (section === 'lifecycle' || section === 'delivery')
    ? '/management/registrations/' + id + '/delivery' : null);
  const directory = useResource<ApplicationDirectoryPolicy>(app && section === 'directory'
    ? '/management/registrations/' + id + '/directory' : null);
  const refresh = () => { query.reload(); sources.reload(); delivery.reload(); directory.reload(); };
  const sourcesPath = system ? recordPath(record.path, { view: 'sources' }) : record.path;
  const tabs = [
    { value: 'overview', title: t('workspace.registrationOverview'), to: record.path },
    { value: 'settings', title: t('workspace.registrationSettings'), to: recordPath(record.path, { view: 'settings' }) },
    { value: 'lifecycle', title: t('workspace.registrationOperations'), to: recordPath(record.path, { view: 'lifecycle' }) },
    { value: 'delivery', title: t('applications.lifecycle.delivery'), to: recordPath(record.path, { view: 'delivery' }) },
    { value: 'directory', title: t('applications.directory.title'), to: recordPath(record.path, { view: 'directory' }) },
    { value: 'sources', title: t('applications.sources.label'), to: sourcesPath },
  ];

  if (app && sourceId) {
    return <SourceRecord key={sourceId} application={app} sourceId={sourceId} appPath={record.path} parent={list}
      sourcesPath={sourcesPath} reloadApplication={query.reload} onResult={setResult} result={result} onClear={() => setResult(undefined)} />;
  }

  if (granting) return (
    <RecordPage title={t('applications.sources.grantTitle')} parent={record} ancestors={[list]} onRefresh={refresh}>
      <Resource query={query} loadingShape="fields">{() => !app || app.state === 'closed' ? <RecordMissing /> : (
        <Resource query={sources} loadingShape="fields">{(rows) => {
          const upstream = rows.filter((source) => source.active && source.organization_id === workspace.actingOrgId && canDistribute(source));
          return upstream.length ? <OperationContent onSaved={refresh} onClose={() => void navigate(record.path, { replace: true })}>
            {(finish) => <GrantForm application={app} upstream={upstream} onConflict={refresh} onSuccess={finish} />}
          </OperationContent> : <RecordMissing />;
        }}</Resource>
      )}</Resource>
    </RecordPage>
  );

  return (
    <RecordPage title={record.title} parent={list} onRefresh={refresh}>
      <Resource query={query} loadingShape="fields">{() => app && (view === null || section || (system && view === 'sources')) ? (
        <Stack spacing={2}>
          {system && <Tabs value={view ?? 'overview'} variant="scrollable" scrollButtons="auto" allowScrollButtonsMobile
            aria-label={t('workspace.registrationSections')} sx={{ minWidth: 0, borderBottom: 1, borderColor: 'divider' }}>
            {tabs.map((tab) => <Tab key={tab.value} component={Link} to={tab.to} value={tab.value} label={tab.title} />)}
          </Tabs>}
          {section === 'directory' ? <DirectoryPolicyPanel application={app} query={directory} onSaved={refresh} /> : section ?
            <ApplicationLifecycle key={section} application={app} section={section} delivery={delivery} onReload={refresh} /> : (
            <>
              {view !== 'sources' && <RecordFields fields={[
                { label: label('base'), value: app.base_name ?? app.base_id },
                { label: t('fields.state'), value: <StatusChip state={app.state} /> },
                { label: t('applications.fields.key'), value: app.app_key },
                ...(system ? [
                  { label: t('applications.fields.clientId'), value: app.client_id },
                  { label: t('applications.fields.audience'), value: app.audience },
                ] : []),
              ]} />}
              {showSources && <Sources key={app.id} application={app} path={record.path} query={sources} />}
            </>
          )}
        </Stack>
      ) : <RecordMissing />}</Resource>
    </RecordPage>
  );
}

function SourceRecord({ application, sourceId, appPath, parent, sourcesPath, result, reloadApplication, onResult, onClear }: {
  application: Application; sourceId: string; appPath: string; parent: { title: string; path: string }; sourcesPath: string;
  result?: Result; reloadApplication: () => void; onResult: (result: Result) => void; onClear: () => void;
}) {
  const { t } = useTranslation('management');
  const label = useDomainLabel();
  const { actingOrgId } = useWorkspace();
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const action = params.get('action');
  const path = appPath + '/sources/' + sourceId;
  const query = useResource<Source[]>(scoped('registrations/' + application.id + '/sources', actingOrgId, { source_id: sourceId }));
  const source = query.data?.find((row) => row.id === sourceId);
  const upstreamId = source?.upstream_id;
  const upstreamQuery = useResource<Source[]>(upstreamId && upstreamId !== EMPTY_ID
    ? scoped('registrations/' + application.id + '/sources', actingOrgId, { source_id: upstreamId }) : null);
  const upstream = upstreamQuery.data?.find((row) => row.id === upstreamId);
  const canRevoke = source?.can_revoke;
  const refresh = () => { reloadApplication(); query.reload(); upstreamQuery.reload(); };
  return (
    <RecordPage title={action === 'revoke' && canRevoke ? t('applications.sources.revokeTitle') : t('applications.sources.details')}
      parent={{ title: application.name, path: sourcesPath }} ancestors={[parent]} scopeTarget={source?.organization}
      onRefresh={refresh}>
      <Resource query={query} loadingShape="fields">{() => source ? (
        <Stack spacing={2}>
          <RecordFields fields={[
            { label: t('applications.fields.application'), value: application.name },
            { label: t('fields.organization'), value: source.organization },
            { label: t('applications.sources.right'), value: label(source.kind) },
            { label: t('applications.sources.sourceId'), value: source.id },
            { label: t('applications.sources.upstream'), value: upstream ? (
              <LinkText component={Link} to={appPath + '/sources/' + upstream.id}>{upstream.organization} · {label(upstream.kind)}</LinkText>
            ) : upstreamId !== EMPTY_ID ? t('workspace.sourceOutside') : undefined },
            { label: t('fields.state'), value: <SourceStatus source={source} /> },
          ]} />
          {!action && canRevoke && <RecordActionButtons actions={[{
            id: 'revoke', icon: <DeleteOutlineRounded />, label: t('applications.sources.revoke'), color: 'error',
            onClick: () => void navigate(recordPath(path, { action: 'revoke' })),
          }]} />}
          {action && (action === 'revoke' && canRevoke ? <Stack sx={{ maxWidth: '40rem' }}>
            <Alert severity="warning">{t('applications.sources.revokeWarning')}</Alert>
            {source.active_descendants !== undefined && (
              <Typography variant="body2" sx={{ mt: 1, mb: 2 }}>{t('applications.sources.activeDescendants', { count: source.active_descendants })}</Typography>
            )}
            <MutationForm endpoint={'/management/grants/' + source.id + '/revoke'} action={t('applications.sources.confirmRevoke')}
              lookupReceipt fields={(data) => ({ acting_org_id: actingOrgId, immediate: data.has('immediate'), reason: text(data, 'reason') })}
              onConflict={query.reload} onSuccess={(value) => {
                onResult(value); query.reload(); void navigate(path, { replace: true });
              }}>
              <FormControlLabel control={<Checkbox name="immediate" />} label={t('applications.sources.revokeLastSession')} />
              <NoteField />
            </MutationForm>
          </Stack> : <RecordMissing />)}
        </Stack>
      ) : <RecordMissing />}</Resource>
      {result && !action && <OperationResult result={result} onClose={onClear} />}
    </RecordPage>
  );
}

function SourceStatus({ source }: { source: Source }) {
  const { t } = useTranslation('management');
  return <StatusChip state={source.active ? 'active' : 'ended'} label={source.active ? undefined : t('applications.sources.ended')} />;
}

function Sources({ application, path, query }: {
  application: Application; path: string; query: ReturnType<typeof useResource<Source[]>>;
}) {
  const { t } = useTranslation('management');
  const label = useDomainLabel();
  const { actingOrgId, kind } = useWorkspace();
  const navigate = useNavigate();
  const [tree, setTree] = useState(kind === 'organization');
  const sourcePath = (source: Source) => path + '/sources/' + source.id;

  return (
    <Resource query={query} loadingShape="fields">{(sources) => {
      const held = sources.filter((source) => source.active && source.organization_id === actingOrgId);
      const upstream = held.filter(canDistribute);
      const organizationUse = held.filter((source) => source.kind === 'org_use');
      const grant = kind === 'organization' && upstream.length > 0 && application.state !== 'closed';
      const toolbar = <>
        <Button onClick={() => setTree(!tree)} aria-pressed={tree}>{t(tree ? 'workspace.sourceList' : 'workspace.sourceTree')}</Button>
        {grant && <Button variant="contained" startIcon={<AddRounded />} component={Link} to={recordPath(path, { action: 'grant' })}>
          {t('applications.sources.grantTitle')}</Button>}
      </>;
      return (
        <Stack spacing={2}>
          {kind === 'organization' && <>
            <RecordFields fields={[
              { label: t('workspace.organizationUse'), value: organizationUse.length ? label('org_use') : t('workspace.noSource') },
              { label: t('workspace.organizationDistribution'), value: [...new Set(upstream.map((source) => label(source.kind)))].join(' · ') || t('workspace.noSource') },
            ]} />
            <Typography variant="body2" color="text.secondary">{t('applications.sources.eligibility')}</Typography>
          </>}
          <Section title={t('applications.sources.label')} action={(
            <Stack direction="row" useFlexGap sx={{ flexWrap: 'wrap', justifyContent: 'flex-end', gap: 1, ml: 'auto' }}>
              {toolbar}
            </Stack>
          )}>
            {tree ? <>
              {sources.length ? <SourceTree sources={sources} onSelect={(id) => void navigate(path + '/sources/' + id)} />
                : <Typography variant="body2" color="text.secondary">{t('workspace.noVisibleSources')}</Typography>}
            </> : <RecordsGrid rows={sources} loading={query.loading} onRefresh={query.reload} rowPath={sourcePath}
              columns={[
                { field: 'organization', headerName: t('fields.organization'), flex: 1, minWidth: 125 },
                { field: 'kind', headerName: t('applications.sources.right'), minWidth: 110, valueFormatter: label },
                { field: 'active', headerName: t('fields.state'), minWidth: 100, renderCell: ({ row }) => <SourceStatus source={row} /> },
                { field: 'id', headerName: t('applications.sources.sourceId'), minWidth: 260 },
              ]} />}
          </Section>
        </Stack>
      );
    }}</Resource>
  );
}

function SourceTree({ sources, onSelect }: { sources: Source[]; onSelect: (id: string) => void }) {
  const { t } = useTranslation('management');
  const label = useDomainLabel();
  const ids = new Set(sources.map((source) => source.id));
  const children = new Map<string, Source[]>();
  for (const source of sources) {
    const parent = ids.has(source.upstream_id) ? source.upstream_id : EMPTY_ID;
    const siblings = children.get(parent) ?? [];
    siblings.push(source);
    children.set(parent, siblings);
  }
  function branch(parent: string) {
    return children.get(parent)?.map((source) => <TreeItem key={source.id} itemId={source.id} label={
      <Stack direction="row" useFlexGap sx={{ alignItems: 'center', flexWrap: 'wrap', gap: 0.75, py: 0.5 }}>
        <Typography variant="body2">{source.organization} · {label(source.kind)}</Typography>
        <SourceStatus source={source} />
        {parent === EMPTY_ID && source.upstream_id !== EMPTY_ID && <Typography variant="caption">{t('workspace.sourceOutside')}</Typography>}
      </Stack>
    }>{branch(source.id)}</TreeItem>);
  }
  return (
    <SimpleTreeView aria-label={t('workspace.sourceTree')} expansionTrigger="iconContainer"
      defaultExpandedItems={children.get(EMPTY_ID)?.map((source) => source.id) ?? []}
      sx={{
        overflow: 'auto', maxHeight: 'min(58dvh, 30rem)',
        [`& .${treeItemClasses.content}`]: { py: 0.5 },
        [`& .${treeItemClasses.groupTransition}`]: { borderInlineStart: '1px solid', borderColor: 'divider', ml: 1, pl: 0.5 },
      }}
      onSelectedItemsChange={(_, id) => { if (id) onSelect(id); }}>
      {branch(EMPTY_ID)}
    </SimpleTreeView>
  );
}
