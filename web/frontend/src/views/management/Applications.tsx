import { useMemo, useState } from 'react';
import AddRounded from '@mui/icons-material/AddRounded';
import DeleteOutlineRounded from '@mui/icons-material/DeleteOutlineRounded';
import HubOutlined from '@mui/icons-material/HubOutlined';
import AppsRounded from '@mui/icons-material/AppsRounded';
import SettingsOutlined from '@mui/icons-material/SettingsOutlined';
import Alert from '@mui/material/Alert';
import Avatar from '@mui/material/Avatar';
import Button from '@mui/material/Button';
import Checkbox from '@mui/material/Checkbox';
import Chip from '@mui/material/Chip';
import FormControlLabel from '@mui/material/FormControlLabel';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import type { GridColDef } from '@mui/x-data-grid';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { EMPTY_ID, scoped, type Application, type Organization, type Member, type Result, type Source } from '../../api/management';
import ActionDialog from '../../components/common/ActionDialog';
import { Failure, Resource } from '../../components/common/Feedback';
import PageContainer from '../../components/common/PageContainer';
import RecordsGrid, { recordActions } from '../../components/common/RecordsGrid';
import ResultDialog from '../../components/common/ResultDialog';
import Section from '../../components/common/Section';
import Field from '../../components/forms/Field';
import MutationForm, { text } from '../../components/forms/MutationForm';
import { noneOrId, option, ReasonField } from '../../components/forms/managementFields';
import { useDomainLabel } from '../../i18n/useDomainLabel';
import useNotifications from '../../hooks/useNotifications/useNotifications';
import { useResource } from '../../hooks/useResource';
import { useSession } from '../../router/session';
import ApplicationLifecycle from './ApplicationLifecycle';

const emptyApplications: Application[] = [];
const emptySources: Source[] = [];

export default function Applications() {
  const { t } = useTranslation(['management', 'navigation', 'public']);
  const label = useDomainLabel();
  const { me, organization } = useSession();
  const [creating, setCreating] = useState(false);
  const [result, setResult] = useState<Result>();
  const [application, setApplication] = useState<Application>();
  const [configuring, setConfiguring] = useState<string>();
  const query = useResource<Application[]>(scoped('registrations', organization));
  const directory = useResource<Organization[]>('/management/directory');
  const names = useMemo(() => new Map(directory.data?.map((org) => [org.id, org.name])), [directory.data]);
  const columns = useMemo<GridColDef<Application>[]>(() => [
    { field: 'name', headerName: t('applications.fields.application'), flex: 1, minWidth: 140, renderCell: ({ row }) => (
      <Stack direction="row" spacing={1} sx={{ alignItems: 'center', height: '100%', overflow: 'hidden' }}>
        <Avatar src={row.has_logo ? '/v1' + scoped('registrations/' + row.id + '/logo', organization, { v: row.branding_version }) : undefined}
          sx={{ width: 24, height: 24 }}><AppsRounded fontSize="small" /></Avatar>
        <Typography variant="body2" noWrap>{row.name}</Typography>
      </Stack>
    ) },
    { field: 'base_id', headerName: label('base'), minWidth: 160, valueFormatter: (id: string) => names.get(id) ?? id },
    { field: 'app_key', headerName: t('applications.fields.key'), minWidth: 140 },
    { field: 'client_id', headerName: t('applications.fields.clientId'), minWidth: 160 },
    { field: 'audience', headerName: t('applications.fields.audience'), minWidth: 140 },
    { field: 'state', headerName: t('fields.state'), minWidth: 100, renderCell: ({ row }) => <Chip size="small" label={label(row.state)} /> },
    recordActions<Application>(t('fields.actions'), (row) => [
      { id: 'sources', icon: <HubOutlined />, label: t('applications.sources.label'), onClick: () => setApplication(row) },
      ...(me.system_admin ? [{
        id: 'settings', icon: <SettingsOutlined />, label: t('applications.lifecycle.title'), onClick: () => setConfiguring(row.id),
      }] : []),
    ]),
  ], [names, label, t, me.system_admin, organization]);

  const selected = query.data?.find((row) => row.id === configuring);

  const title = t('navigation:pages.applications');
  return (
    <PageContainer title={title} breadcrumbs={[{ title }]}>
      <Stack spacing={2}>
        <Stack direction="row" spacing={1}>
          {me.system_admin && <Button variant="contained" startIcon={<AddRounded />} onClick={() => setCreating(true)}>{t('applications.register.title')}</Button>}
          <Button component={Link} to="/onboarding" variant="outlined">{t('public:onboarding.documents.title')}</Button>
        </Stack>
        {query.error ? <Failure error={query.error} retry={query.reload} /> :
          <RecordsGrid rows={query.data ?? emptyApplications} columns={columns} loading={query.loading} />}
      </Stack>
      {creating && (
        <ActionDialog title={t('applications.register.title')} onClose={() => setCreating(false)}>
          <Resource query={directory}>{(organizations) => {
            const bases = organizations.filter((org) => org.kind === 'base');
            if (!bases.length) return <Alert severity="info">{t('applications.register.noBase')}</Alert>;

            return (
              <MutationForm endpoint="/management/registrations" action={t('applications.register.submit')} lookupReceipt onConflict={query.reload}
                onSuccess={(value) => { setCreating(false); setResult(value); query.reload(); }}
                fields={(data) => ({
                  base_id: noneOrId(data, 'base'), app_key: text(data, 'key'), name: text(data, 'name'),
                  client_id: text(data, 'client'), audience: text(data, 'audience'), redirect_uri: text(data, 'redirect'),
                  ttl_seconds: Number(text(data, 'ttl')), reason: text(data, 'reason'),
                })}>
                <Field label={label('base')} name="base" select defaultValue="" required>
                  {bases.map((base) => option(base.id, base.name))}
                </Field>
                <Field label={t('applications.fields.key')} name="key" required />
                <Field label={t('applications.fields.displayName')} name="name" required />
                <Field label={t('applications.fields.clientId')} name="client" required />
                <Field label={t('applications.fields.audience')} name="audience" required />
                <Field label={t('applications.fields.redirectUri')} type="url" name="redirect" required />
                <Field label={t('applications.fields.credentialTtl')} type="number" name="ttl" required defaultValue={86400}
                  slotProps={{ htmlInput: { min: 1 } }} />
                <ReasonField />
              </MutationForm>
            );
          }}</Resource>
        </ActionDialog>
      )}
      {application && <Sources key={application.id} application={application} onClose={() => setApplication(undefined)} />}
      {selected && <ApplicationLifecycle application={selected} onClose={() => setConfiguring(undefined)} onReload={query.reload}
        onResult={(value) => { setConfiguring(undefined); setResult(value); }} />}
      {result && <ResultDialog result={result} onClose={() => setResult(undefined)} />}
    </PageContainer>
  );
}

function Sources({ application, onClose }: { application: Application; onClose: () => void }) {
  const { t } = useTranslation('management');
  const label = useDomainLabel();
  const { me, organization } = useSession();
  const notifications = useNotifications();
  const [revoking, setRevoking] = useState<Source>();
  const [granting, setGranting] = useState(false);
  const sources = useResource<Source[]>(scoped('registrations/' + application.id + '/sources', organization));
  const columns = useMemo<GridColDef<Source>[]>(() => [
    { field: 'organization', headerName: t('fields.organization'), flex: 1, minWidth: 120 },
    { field: 'kind', headerName: t('applications.sources.right'), minWidth: 120, valueFormatter: label },
    { field: 'id', headerName: t('applications.sources.sourceId'), minWidth: 270 },
    { field: 'upstream_id', headerName: t('applications.sources.upstream'), minWidth: 270, valueFormatter: (id: string) => id === EMPTY_ID ? '—' : id },
    {
      field: 'active', headerName: t('fields.state'), minWidth: 100,
      renderCell: ({ row }) => <Chip size="small" label={row.active ? label('active') : t('applications.sources.ended')} />,
    },
    recordActions<Source>(t('fields.actions'), (row) => row.active && row.kind !== 'root_distribution' ? [{
      id: 'revoke', icon: <DeleteOutlineRounded />, label: t('applications.sources.revoke'),
      onClick: () => { setGranting(false); setRevoking(row); },
    }] : []),
  ], [label, t]);
  const available = sources.data?.filter((source) =>
    source.active && source.organization_id === organization && source.kind.endsWith('distribution')) ?? emptySources;

  function finish(message: string, severity: 'success' | 'warning') {
    setRevoking(undefined);
    setGranting(false);
    sources.reload();
    notifications.show(message, { severity, autoHideDuration: 4000 });
  }

  return (
    <ActionDialog title={t('applications.sources.title', { application: application.name })} wide onClose={onClose}>
      <Stack spacing={2}>
        <Alert severity="info">{t('applications.sources.eligibility')}</Alert>
        {!me.system_admin && available.length > 0 && (
          <div><Button variant="contained" startIcon={<AddRounded />} onClick={() => { setRevoking(undefined); setGranting(true); }}>{t('applications.sources.grantTitle')}</Button></div>
        )}
        {sources.error ? <Failure error={sources.error} retry={sources.reload} /> :
          <RecordsGrid rows={sources.data ?? emptySources} columns={columns} loading={sources.loading} />}
        {revoking && (
          <Section title={t('applications.sources.revokeTitle')}>
            <MutationForm key={revoking.id} endpoint={'/management/grants/' + revoking.id + '/revoke'} action={t('applications.sources.confirmRevoke')}
              confirm={t('applications.sources.revokeWarning')} lookupReceipt fields={(data) => ({
                acting_org_id: organization, immediate: data.has('immediate'), reason: text(data, 'reason'),
              })}
              onSuccess={() => finish(t('applications.sources.revoked'), 'success')}
              onConflict={() => finish(t('applications.sources.changed'), 'warning')}>
              <Typography>{t('applications.sources.sourceSummary', { organization: revoking.organization, right: label(revoking.kind) })}</Typography>
              <FormControlLabel control={<Checkbox name="immediate" />} label={t('applications.sources.revokeLastSession')} />
              <ReasonField />
            </MutationForm>
          </Section>
        )}
        {granting && <GrantForm application={application} upstream={available}
          onSuccess={() => finish(t('applications.sources.granted'), 'success')}
          onConflict={() => finish(t('applications.sources.changed'), 'warning')} />}
      </Stack>
    </ActionDialog>
  );
}

function GrantForm({ application, upstream, onSuccess, onConflict }: {
  application: Application;
  upstream: Source[];
  onSuccess: () => void;
  onConflict: () => void;
}) {
  const { t } = useTranslation('management');
  const label = useDomainLabel();
  const { organization } = useSession();
  const [kind, setKind] = useState('org_use');
  const members = useResource<{ data: Member[]; next_cursor?: string }>(kind === 'member_use' ? scoped('accounts', organization) : null);

  return (
    <Section title={t('applications.sources.grantTitle')}>
      <MutationForm endpoint="/management/grants" action={t('applications.sources.grant')}
        onSuccess={onSuccess} onConflict={onConflict} lookupReceipt fields={(data) => ({
        acting_org_id: organization, registration_id: application.id, upstream_id: noneOrId(data, 'upstream'),
        target_org_id: kind === 'member_use' ? organization : noneOrId(data, 'target'), membership_id: noneOrId(data, 'member'),
        kind, reason: text(data, 'reason'),
      })}>
        <Field label={t('applications.sources.upstream')} name="upstream" select required defaultValue="">
          {upstream.map((source) => option(source.id,
            t('applications.sources.sourceSummary', { organization: source.organization, right: label(source.kind) })))}
        </Field>
        <Field label={t('applications.sources.grantKind')} select value={kind} onChange={(event) => setKind(event.target.value)}>
          {['org_use', 'member_use', 'distribution'].map((type) => option(type, label(type)))}
        </Field>
        {kind === 'member_use' ? (
          <>
            <Field label={t('fields.membershipId')} name="member" required />
            <Resource query={members}>{({ data }) => (
              <Typography variant="body2" color="text.secondary">
                {t('applications.sources.membersLoaded', { count: data.length })}
              </Typography>
            )}</Resource>
          </>
        ) : <Field label={t('applications.sources.childOrganizationId')} name="target" required />}
        <ReasonField />
      </MutationForm>
    </Section>
  );
}
