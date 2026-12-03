import { useState } from 'react';
import Checkbox from '@mui/material/Checkbox';
import Chip from '@mui/material/Chip';
import FormControlLabel from '@mui/material/FormControlLabel';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import { directoryPresets, type Application, type ApplicationDirectoryPolicy, type DirectoryPreset } from '../../api/management';
import { Resource } from '../../components/common/Feedback';
import { RecordFields } from '../../components/common/RecordPage';
import Section from '../../components/common/Section';
import Field from '../../components/forms/Field';
import { NoteField, option } from '../../components/forms/managementFields';
import MutationForm, { text } from '../../components/forms/MutationForm';
import OrganizationSelect, { organizationCandidates, organizationLabel } from '../../components/forms/OrganizationSelect';
import type { useResource } from '../../hooks/useResource';

export default function DirectoryPolicyPanel({ application, query, onSaved }: {
  application: Application; query: ReturnType<typeof useResource<ApplicationDirectoryPolicy>>; onSaved: () => void;
}) {
  const path = '/management/registrations/' + application.id + '/directory';
  return <Resource query={query} loadingShape="fields">{(policy) => <PolicyForm key={policy.scope_version}
    path={path} app={application} policy={policy} refresh={onSaved} />}</Resource>;
}

function PolicyForm({ path, app, policy, refresh }: { path: string; app: Application; policy: ApplicationDirectoryPolicy; refresh: () => void }) {
  const { t } = useTranslation('management');
  const [preset, setPreset] = useState<DirectoryPreset | ''>(policy.preset === 'legacy' ? '' : policy.preset);
  const [enabled, setEnabled] = useState(policy.permission !== 'none');
  const [roots, setRoots] = useState(policy.root_ids.map((id) => ({ id, label: id === app.base_id ? app.base_name : id })));
  const [duties, setDuties] = useState(policy.include_duties);
  const [unmapped, setUnmapped] = useState(policy.local_accounts === 'unmapped');
  const [revision, setRevision] = useState(0);
  const administrative = preset === 'administrative';
  const enabledForPreset = Boolean(preset) && enabled;
  return <Stack spacing={2}>
    <Section title={t('applications.directory.progress')}>
      <RecordFields fields={[
        { label: t('applications.directory.preset'), value: t(`applications.directory.${policy.preset}`) },
        { label: t('applications.directory.scopeVersion'), value: policy.scope_version },
        { label: t('applications.directory.epoch'), value: policy.epoch },
        { label: t('applications.directory.ready'), value: t(policy.ready ? 'applications.directory.active' : 'applications.directory.inactive') },
        { label: t('applications.directory.snapshot'), value: policy.snapshot_watermark },
        { label: t('applications.directory.sourcePending'), value: policy.source_pending },
        { label: t('applications.directory.acked'), value: policy.acked_seq + ' / ' + policy.delivered_seq },
        { label: t('applications.directory.lag'), value: String(policy.lag_seconds) },
      ]} />
    </Section>
    {app.state !== 'closed' && <Section title={t('applications.directory.title')}>
      <MutationForm endpoint={path} action={t('applications.directory.save')} lookupReceipt disabled={!preset} onSuccess={refresh} onConflict={refresh}
        fields={(data) => ({ preset, permission: enabledForPreset ? administrative ? 'mirror' : 'lookup' : 'none',
          local_accounts: administrative ? 'maintenance' : preset === 'production' && unmapped ? 'unmapped' : 'disabled',
          root_ids: enabledForPreset ? roots.map((root) => root.id) : [], include_duties: enabledForPreset && administrative && duties,
          expected_version: app.version, reason: text(data, 'reason') })}>
        <Field select required label={t('applications.directory.preset')} value={preset} slotProps={{ select: { displayEmpty: true } }}
          onChange={(event) => setPreset(event.target.value as DirectoryPreset | '')}>
          {option('', t('applications.directory.selectPreset'))}
          {directoryPresets.map((value) => option(value, t(`applications.directory.${value}`)))}
        </Field>
        {preset && <FormControlLabel control={<Checkbox checked={enabled} onChange={(event) => setEnabled(event.target.checked)} />}
          label={t(administrative ? 'applications.directory.enableMirror' : 'applications.directory.enableLookup')} />}
        {preset === 'production' && <FormControlLabel control={<Checkbox checked={unmapped} onChange={(event) => setUnmapped(event.target.checked)} />}
          label={t('applications.directory.unmapped')} />}
        {enabledForPreset && <>
          {administrative && <FormControlLabel control={<Checkbox checked={duties} onChange={(event) => setDuties(event.target.checked)} />}
            label={t('applications.directory.duties')} />}
          {roots.length > 0 ? <Stack direction="row" useFlexGap sx={{ flexWrap: 'wrap', gap: 1 }}>
            {roots.map((root) => <Chip key={root.id} label={root.label} onDelete={() => setRoots((items) => items.filter(({ id }) => id !== root.id))}
              sx={{ maxWidth: '100%' }} />)}
          </Stack> : <Typography color="text.secondary">{t('applications.directory.defaultRoot', { base: app.base_name })}</Typography>}
          {roots.length < 64 && <OrganizationSelect key={revision} label={t('applications.directory.addRoot')} path={organizationCandidates('directory_root')}
            onSelect={(item) => {
              if (!item) return;
              setRoots((items) => items.some(({ id }) => id === item.id) ? items : [...items, {
                id: item.id, label: organizationLabel(item.name, item.ancestor_path, item.ambiguous ? item.id : undefined),
              }]);
              setRevision((value) => value + 1);
            }} />}
        </>}
        <NoteField />
      </MutationForm>
    </Section>}
  </Stack>;
}
