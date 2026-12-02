import { useState } from 'react';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import { Link, Outlet, useParams } from 'react-router';
import { get } from '../api/client';
import { EMPTY_ID, type DirectoryNode } from '../api/management';
import { Resource } from '../components/common/Feedback';
import OrganizationTree from '../components/common/OrganizationTree';
import PageContainer from '../components/common/PageContainer';
import Section from '../components/common/Section';
import DialogsProvider from '../hooks/useDialogs/DialogsProvider';
import { useResource } from '../hooks/useResource';
import { useSession } from './session';
import { orgPath, WorkspaceContext } from './workspaceContext';

export function ScopeUnavailable({ organization = false }: { organization?: boolean }) {
  const { t } = useTranslation('navigation');
  const { me } = useSession();
  const destination = organization && me.duties.length
    ? { path: '/orgs', title: t('pages.chooseOrganization') }
    : { path: '/account', title: t('pages.account') };
  return (
    <PageContainer title={t('scope.unavailable')}>
      <Alert severity="warning" action={<Button color="inherit" component={Link} to={destination.path}>{destination.title}</Button>}>
        {t(organization ? 'scope.noDuty' : 'scope.systemOnly')}
      </Alert>
    </PageContainer>
  );
}

export function OrganizationPicker() {
  const { t } = useTranslation(['navigation', 'management']);
  const { me, actingOrgId, reload: reloadSession } = useSession();
  const [selected, setSelected] = useState(actingOrgId ?? me.duties[0]?.organization_id);
  const [treeRevision, setTreeRevision] = useState(0);
  const eligible = new Set(me.duties.map((duty) => duty.organization_id));
  const paths = useResource<DirectoryNode[][]>([...eligible].sort().join(',') || null, dutyPaths);
  const ancestry = useResource<DirectoryNode[]>(selected ? '/management/directory/' + selected + '/path' : null);
  const refresh = () => { paths.reload(); ancestry.reload(); reloadSession(); setTreeRevision((value) => value + 1); };
  if (!me.duties.length) return <ScopeUnavailable organization />;
  const title = t('pages.chooseOrganization');
  return (
    <PageContainer title={title} breadcrumbs={[{ title: t('pages.orgWorkspace') }, { title }]} onRefresh={refresh}>
      <Box sx={{ display: 'grid', gap: 2, gridTemplateColumns: { xs: 'minmax(0, 1fr)', md: 'minmax(0, 1fr) minmax(0, 1fr)' } }}>
        <Section title={t('management:workspace.tree')}>
          <Box sx={{ overflow: 'auto', maxHeight: 'min(58dvh, 40rem)' }}>
            <OrganizationTree key={treeRevision} selected={selected} onSelect={setSelected}
              paths={[...(paths.data ?? []), ...(ancestry.data ? [ancestry.data] : [])]}
              describe={(node) => eligible.has(node.id) && (
                <Typography variant="caption" color="primary.main">{t('scope.administrator')}</Typography>
              )} />
          </Box>
        </Section>
        {selected && <Resource query={ancestry} loadingShape="fields">{(path) => (
          <Section title={path.at(-1)?.name ?? title}>
            <Stack spacing={1} sx={{ overflowWrap: 'anywhere', alignItems: 'flex-start' }}>
              <Typography variant="body2">{path.map((node) => node.name).join(' / ')}</Typography>
              {eligible.has(selected) ? <Button variant="contained" component={Link} to={orgPath(selected)}>
                {t('scope.enterOrganization')}
              </Button> : <Typography color="text.secondary" variant="body2">{t('scope.noDuty')}</Typography>}
            </Stack>
          </Section>
        )}</Resource>}
      </Box>
    </PageContainer>
  );
}

async function dutyPaths(ids: string, signal: AbortSignal) {
  const paths = await Promise.allSettled(ids.split(',').map((id) => get<DirectoryNode[]>('/management/directory/' + id + '/path', signal)));
  return paths.flatMap((path) => path.status === 'fulfilled' ? [path.value] : []);
}

export function OrganizationWorkspace() {
  const { me } = useSession();
  const { actingOrgId } = useParams();
  const duty = me.duties.find((relation) => relation.organization_id === actingOrgId?.toLowerCase());
  if (!duty) return <ScopeUnavailable organization />;
  return (
    <WorkspaceContext.Provider value={{ kind: 'organization', root: orgPath(duty.organization_id), actingOrgId: duty.organization_id, name: duty.name }}>
      <DialogsProvider key={duty.organization_id}><Outlet /></DialogsProvider>
    </WorkspaceContext.Provider>
  );
}

export function SystemWorkspace() {
  const { me } = useSession();
  if (!me.system_admin) return <ScopeUnavailable />;
  return (
    <WorkspaceContext.Provider value={{ kind: 'system', root: '/system', actingOrgId: EMPTY_ID }}>
      <DialogsProvider><Outlet /></DialogsProvider>
    </WorkspaceContext.Provider>
  );
}
