import { useState } from 'react';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import MenuItem from '@mui/material/MenuItem';
import Stack from '@mui/material/Stack';
import { useTranslation } from 'react-i18next';
import type { OrganizationCandidate, Relation } from '../../api/management';
import { useCursorPage } from '../../hooks/useCursorPage';
import { useTextFilter } from '../../hooks/useTextFilter';
import CursorControls from '../common/CursorControls';
import { Resource } from '../common/Feedback';
import Field from './Field';

export function organizationCandidates(action: string, scope?: Record<string, string>) {
  return '/management/organization-candidates?' + new URLSearchParams({ action, ...scope });
}

export function organizationLabel(name: string, path: string, id?: string) {
  const title = path ? name + ' ' + path : name;
  return id ? title + ' · ' + id : title;
}

function OrganizationOptionLabel({ name, path, id }: { name: string; path: string; id?: string }) {
  return <span>
    {name}
    {path && <Box component="span" sx={{ color: 'text.secondary' }}>{' '}{path}</Box>}
    {id && ' · ' + id}
  </span>;
}

export function relationLabel(relation: Relation, options: Relation[]) {
  const { name, ancestor_path, organization_id } = relation;
  const duplicate = options.some((row) => row.organization_id !== organization_id && row.name === name && row.ancestor_path === ancestor_path);
  return <OrganizationOptionLabel name={name} path={ancestor_path} id={duplicate ? organization_id : undefined} />;
}

export default function OrganizationSelect({ path, label, name, required, emptyLabel, onSelect }: {
  path: string; label: string; name?: string; required?: boolean; emptyLabel?: string;
  onSelect?: (option: OrganizationCandidate | undefined) => void;
}) {
  const { t } = useTranslation('management');
  const search = useTextFilter(650);
  const query = useCursorPage<OrganizationCandidate>(path + (path.includes('?') ? '&' : '?') + new URLSearchParams({ q: search.value }));
  const [selected, setSelected] = useState<OrganizationCandidate>();
  const options = query.data?.data ?? [];
  const visible = selected && !options.some((item) => item.id === selected.id) ? [selected, ...options] : options;

  return (
    <Stack spacing={1} sx={{ minWidth: 0 }}>
      <Field label={t('filters.organizationPath')} {...search.field} onKeyDown={(event) => {
        if (event.key === 'Enter' && !event.nativeEvent.isComposing) event.preventDefault();
      }} />
      <Resource query={query}>{() => options.length === 0 && <Alert severity="info">{t('filters.noMatches')}</Alert>}</Resource>
      <Field select value={selected?.id ?? ''} label={label} name={name} required={required} onChange={(event) => {
        const next = visible.find((option) => option.id === event.target.value);
        setSelected(next);
        onSelect?.(next);
      }} slotProps={{ select: { displayEmpty: true, sx: { '& .MuiSelect-select': { whiteSpace: 'normal', overflowWrap: 'anywhere' } } } }}>
        <MenuItem value="" disabled={required}>{emptyLabel ?? t('filters.selectOrganization')}</MenuItem>
        {visible.map((option) => <MenuItem key={option.id} value={option.id} disabled={query.loading || search.pending}
          sx={{ whiteSpace: 'normal', overflowWrap: 'anywhere', maxWidth: 'min(85vw, 42rem)', display: 'block' }}>
          <OrganizationOptionLabel name={option.name} path={option.ancestor_path} id={option.ambiguous ? option.id : undefined} />
        </MenuItem>)}
      </Field>
      <CursorControls {...query} loading={search.pending || query.loading} />
    </Stack>
  );
}
