import { useEffect, useRef, useState } from 'react';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import useMediaQuery from '@mui/material/useMediaQuery';
import type { Theme } from '@mui/material/styles';
import { useTranslation } from 'react-i18next';
import { Link, useLocation, useNavigate, useParams } from 'react-router';
import { get } from '../../api/client';
import { EMPTY_ID, type DirectoryNode } from '../../api/management';
import { Resource } from '../../components/common/Feedback';
import OrganizationChildren from '../../components/common/OrganizationChildren';
import OrganizationTree from '../../components/common/OrganizationTree';
import PageContainer from '../../components/common/PageContainer';
import { RecordMissing } from '../../components/common/RecordPage';
import Section from '../../components/common/Section';
import StatusChip from '../../components/common/StatusChip';
import { useResource } from '../../hooks/useResource';
import { useDomainLabel } from '../../i18n/useDomainLabel';
import { useSession } from '../../router/session';
import { OrganizationRoster } from './Account';

const treePath = '/account/organizations';
const nodePath = (id: string) => '/management/directory/' + id + '/path';

async function relationPaths(ids: string, signal: AbortSignal) {
  const responses = await Promise.allSettled(ids.split(',').map((id) => get<DirectoryNode[]>(nodePath(id), signal)));
  return responses.flatMap((response) => response.status === 'fulfilled' ? [response.value] : []);
}

export default function OrganizationBrowser() {
  const { t } = useTranslation(['management', 'navigation', 'errors']);
  const { me } = useSession();
  const { orgId } = useParams();
  const { pathname } = useLocation();
  const desktop = useMediaQuery((theme: Theme) => theme.breakpoints.up('md'));
  const id = orgId?.toLowerCase();
  const navigate = useNavigate();
  const label = useDomainLabel();
  const [treeLocation, setTreeLocation] = useState<string>();
  const [revision, setRevision] = useState(0);
  const treeRegion = useRef<HTMLDivElement>(null);
  const members = new Set(me.memberships.map((relation) => relation.organization_id));
  const duties = new Set(me.duties.map((relation) => relation.organization_id));
  const selected = id ?? me.base_id;
  const direct = members.has(selected);
  const ancestry = useResource<DirectoryNode[]>(me.base_id !== EMPTY_ID ? nodePath(selected) : null);
  const relationIds = [...new Set([...members, ...duties])].sort().join(',');
  const related = useResource<DirectoryNode[][]>(relationIds || null, relationPaths);
  const title = t('navigation:pages.browseOrganizations');
  const row = ancestry.data?.at(-1);
  const showDetail = Boolean(id) && treeLocation !== id;
  const rosterOnly = pathname.endsWith('/members');
  const paths = [...(related.data ?? []), ...(ancestry.data ? [ancestry.data] : [])];
  const refresh = () => { ancestry.reload(); related.reload(); setRevision((value) => value + 1); };

  useEffect(() => {
    if (id && treeLocation === id) {
      const active = treeRegion.current?.querySelector<HTMLElement>('[aria-selected="true"]');
      (active ?? treeRegion.current)?.focus({ preventScroll: true });
    }
  }, [id, treeLocation]);

  function openNode(next: string, keepTree = false) {
    setTreeLocation(keepTree ? next : undefined);
    const target = treePath + '/' + next;
    if (pathname !== target) void navigate(target);
  }

  return (
    <PageContainer title={title} onRefresh={refresh} back={id && (desktop || showDetail) ? (desktop
      ? { to: treePath }
      : { label: t('workspace.treeBack'), onClick: () => setTreeLocation(id) }) : undefined} breadcrumbs={[
      { title: t('navigation:pages.account'), path: '/account' },
      id ? { title, path: treePath } : { title },
      ...(id ? [{ title: row?.name ?? t('organizations.organization.details') }] : []),
    ]}>
      {me.base_id === EMPTY_ID ? (
        <Alert severity="info" action={!me.system_admin && <Button color="inherit" component={Link} to="/account/requests">
          {t('navigation:pages.personalRequests')}
        </Button>}>{t('workspace.noBase')}</Alert>
      ) : (
        <Box sx={{ display: 'grid', gridTemplateColumns: { xs: 'minmax(0, 1fr)', md: 'minmax(220px, 1fr) minmax(0, 2fr)' }, gap: 2 }}>
          <Box sx={{ display: { xs: showDetail ? 'none' : 'block', md: 'block' }, minWidth: 0 }}>
            <Section title={t('workspace.tree')} action={!desktop && row?.has_children && (
              <Button size="small" variant="outlined" onClick={() => openNode(selected)}>{t('filters.openOrganization')}</Button>
            )}>
              <Box ref={treeRegion} tabIndex={-1} sx={{ overflow: 'auto', maxHeight: { xs: '62dvh', md: 'min(64dvh, 40rem)' }, pr: 0.25 }}>
                <OrganizationTree key={me.base_id + ':' + revision} selected={selected} paths={paths}
                  onSelect={(next, _, hasChildren) => openNode(next, !desktop && hasChildren)}
                  describe={(node) => (members.has(node.id) || duties.has(node.id)) && (
                    <Stack direction="row" useFlexGap sx={{ flexWrap: 'wrap', gap: 0.5 }}>
                      {members.has(node.id) && <Typography variant="caption" color="primary.main">{t('account.relations.member')}</Typography>}
                      {duties.has(node.id) && <Typography variant="caption" color="text.secondary">{t('workspace.dutySummary')}</Typography>}
                    </Stack>
                  )} />
              </Box>
            </Section>
          </Box>
          <Stack spacing={2} sx={{ display: { xs: showDetail ? 'flex' : 'none', md: 'flex' }, minWidth: 0 }}>
            <Resource query={ancestry} loadingShape="fields">{(path) => {
              const node = path.at(-1);
              if (!node) return <RecordMissing />;
              return <>
                {!rosterOnly && <Section title={node.name} action={<StatusChip state={node.state} />}>
                  <Stack spacing={0.75} sx={{ overflowWrap: 'anywhere' }}>
                    <Typography variant="body2" color="text.secondary">{path.map((item) => item.name).join(' / ')}</Typography>
                    <Stack direction="row" useFlexGap sx={{ alignItems: 'center', flexWrap: 'wrap', gap: 1 }}>
                      <Typography variant="body2">{label(node.kind)}</Typography>
                      {direct && <Typography variant="caption" color="primary.main">{t('account.relations.member')}</Typography>}
                      {duties.has(selected) && <Typography variant="caption" color="text.secondary">{t('workspace.dutySummary')}</Typography>}
                    </Stack>
                  </Stack>
                </Section>}
                {direct ? <Section title={t('account.roster.title', { organization: node.name })}>
                  <OrganizationRoster key={selected + ':' + revision} organization={selected} />
                </Section> : rosterOnly && <Alert severity="warning">{t('errors:codes.ACCESS_DENIED')}</Alert>}
                {!rosterOnly && node.has_children && <OrganizationChildren key={selected + ':' + revision} parent={selected} href={(id) => treePath + '/' + id} />}
              </>;
            }}</Resource>
          </Stack>
        </Box>
      )}
    </PageContainer>
  );
}
