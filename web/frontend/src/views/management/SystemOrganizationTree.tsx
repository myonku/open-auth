import { useState } from 'react';
import AddRounded from '@mui/icons-material/AddRounded';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import List from '@mui/material/List';
import ListItemButton from '@mui/material/ListItemButton';
import ListItemText from '@mui/material/ListItemText';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import { Link, useSearchParams } from 'react-router';
import type { DirectoryNode } from '../../api/management';
import CursorControls from '../../components/common/CursorControls';
import { Resource } from '../../components/common/Feedback';
import OrganizationTree from '../../components/common/OrganizationTree';
import PageContainer from '../../components/common/PageContainer';
import { recordPath } from '../../components/common/RecordPage';
import Section from '../../components/common/Section';
import StatusChip from '../../components/common/StatusChip';
import Field from '../../components/forms/Field';
import { option } from '../../components/forms/managementFields';
import { useCursorPage } from '../../hooks/useCursorPage';
import { useResource } from '../../hooks/useResource';
import { useTextFilter } from '../../hooks/useTextFilter';
import { useDomainLabel } from '../../i18n/useDomainLabel';
import { isRecordId } from '../../router/workspaceContext';

const path = '/system/organizations';
const directory = '/management/system-organizations';

export default function SystemOrganizationTree() {
  const { t } = useTranslation(['management', 'navigation']);
  const label = useDomainLabel();
  const [params, setParams] = useSearchParams();
  const name = useTextFilter(160);
  const [kind, setKind] = useState('');
  const [state, setState] = useState('');
  const [reveal, setReveal] = useState(0);
  const raw = params.get('node');
  const selected = isRecordId(raw) ? raw.toLowerCase() : undefined;
  const ancestry = useResource<DirectoryNode[]>(selected ? directory + '/' + selected + '/path' : null);
  const results = useCursorPage<DirectoryNode>(name.value || kind || state
    ? directory + '/search?' + new URLSearchParams({ q: name.value, kind, state }) : null);
  const archived = state === 'archived' || ancestry.data?.some((node) => node.state === 'archived');
  const title = t('navigation:pages.organizations');
  const locate = (id: string) => setParams({ node: id }, { replace: true });
  const refresh = () => { ancestry.reload(); results.reload(); setReveal((value) => value + 1); };

  return <PageContainer title={title} breadcrumbs={[{ title }]} onRefresh={refresh}>
    <Stack direction="row" sx={{ justifyContent: 'flex-end' }}>
      <Button component={Link} to={recordPath(path, { action: 'create' })} startIcon={<AddRounded />} variant="contained">
        {t('organizations.actions.createOrganization')}
      </Button>
    </Stack>
    <Box sx={{ display: 'grid', gap: 1, alignItems: 'end',
      gridTemplateColumns: 'repeat(auto-fit, minmax(min(100%, 11rem), 1fr))' }}>
      <Field label={t('filters.organizationName')} name="q" {...name.field} />
      <Field label={t('organizations.organization.kind')} name="kind" select value={kind}
        onChange={(event) => setKind(event.target.value)} slotProps={{ select: { displayEmpty: true } }}>
        {option('', t('filters.all'))}{['base', 'department', 'subdepartment', 'group'].map((value) => option(value, label(value)))}
      </Field>
      <Field label={t('fields.state')} name="state" select value={state}
        onChange={(event) => setState(event.target.value)} slotProps={{ select: { displayEmpty: true } }}>
        {option('', t('filters.currentOrganizations'))}{['active', 'draft', 'archived'].map((value) => option(value, label(value)))}
      </Field>
    </Box>
    {results.path && <Section title={t('filters.matches')}>
      <Resource query={results}>{({ data }) => data.length ? <List disablePadding dense sx={{ maxHeight: '16rem', overflowY: 'auto' }}>
        {data.map((node) => <ListItemButton key={node.id} component="li" onClick={() => { locate(node.id); setReveal((value) => value + 1); }}>
          <ListItemText primary={node.name} secondary={[label(node.kind), node.id].join(' · ')} sx={{ overflowWrap: 'anywhere' }} />
          <StatusChip state={node.state} />
        </ListItemButton>)}
      </List> : <Typography color="text.secondary">{t('filters.noMatches')}</Typography>}</Resource>
      <CursorControls {...results} loading={results.loading || name.pending} />
    </Section>}
    <Box sx={{ display: 'grid', gap: 2, gridTemplateColumns: { xs: 'minmax(0, 1fr)', md: 'minmax(0, 1fr) minmax(0, 1fr)' } }}>
      <Section title={t('workspace.tree')}>
        <Box sx={{ maxHeight: 'min(55dvh, 37rem)', overflow: 'auto' }}>
          <OrganizationTree key={String(Boolean(archived)) + ':' + reveal} system includeArchived={Boolean(archived)}
            selected={selected} paths={ancestry.data ? [ancestry.data] : []} onSelect={locate}
            describe={(node) => node.state !== 'active' && <Typography variant="caption" color="text.secondary">{label(node.state)}</Typography>} />
        </Box>
      </Section>
      {selected && <Resource query={ancestry} loadingShape="fields">{(nodes) => {
        const node = nodes.at(-1);
        if (!node) return null;
        const detail = path + '/' + node.id;
        return <Section title={node.name} action={<StatusChip state={node.state} />}>
          <Stack spacing={1} sx={{ overflowWrap: 'anywhere' }}>
            <Typography variant="body2">{nodes.map((item) => item.name).join(' / ')}</Typography>
            <Typography variant="caption" color="text.secondary">{node.id}</Typography>
            <Stack direction="row" useFlexGap sx={{ flexWrap: 'wrap', gap: 1 }}>
              <Button variant="outlined" component={Link} to={detail}>{t('filters.openOrganization')}</Button>
              {node.state === 'active' && <>
                <Button component={Link} to={detail + '/members'}>{t('navigation:pages.members')}</Button>
                <Button component={Link} to={detail + '/duties'}>{t('navigation:pages.duties')}</Button>
              </>}
            </Stack>
          </Stack>
        </Section>;
      }}</Resource>}
    </Box>
  </PageContainer>;
}
