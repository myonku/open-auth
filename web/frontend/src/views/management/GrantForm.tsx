import { useState } from 'react';
import Alert from '@mui/material/Alert';
import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import { EMPTY_ID, scoped, type Application, type MembersPage, type Result, type Source } from '../../api/management';
import { Resource } from '../../components/common/Feedback';
import OrganizationTree from '../../components/common/OrganizationTree';
import Field from '../../components/forms/Field';
import MutationForm, { text } from '../../components/forms/MutationForm';
import { noneOrId, option, NoteField } from '../../components/forms/managementFields';
import { useResource } from '../../hooks/useResource';
import { useDomainLabel } from '../../i18n/useDomainLabel';
import { useWorkspace } from '../../router/workspaceContext';

export default function GrantForm({ application, upstream, onSuccess, onConflict }: {
  application: Application; upstream: Source[];
  onSuccess: (value: Result) => void; onConflict: () => void;
}) {
  const { t } = useTranslation(['management', 'common', 'navigation']);
  const label = useDomainLabel();
  const { actingOrgId } = useWorkspace();
  const [kind, setKind] = useState('org_use');
  const [target, setTarget] = useState<{ id: string; name: string }>();
  const [member, setMember] = useState('');
  const [search, setSearch] = useState('');
  const [cursors, setCursors] = useState(['']);
  const personal = kind === 'member_use';
  const members = useResource<MembersPage>(personal
    ? scoped('accounts', actingOrgId, { q: search, cursor: cursors.at(-1) ?? '' }) : null);
  const selectedMember = members.data?.data.find((row) => row.membership_id === member);

  return (
    <MutationForm endpoint="/management/grants" action={t('applications.sources.grant')} lookupReceipt
      disabled={!upstream.length || (personal ? !selectedMember : !target)}
      onSuccess={onSuccess} onConflict={onConflict} fields={(data) => ({
        acting_org_id: actingOrgId, registration_id: application.id, upstream_id: noneOrId(data, 'upstream'),
        target_org_id: personal ? actingOrgId : target?.id ?? EMPTY_ID, membership_id: personal ? member : EMPTY_ID,
        kind, reason: text(data, 'reason'),
      })}>
      <Typography>{application.name}</Typography>
      <Field label={t('applications.sources.upstream')} name="upstream" select required defaultValue="">
        {upstream.map((source) => option(source.id,
          t('applications.sources.sourceSummary', { organization: source.organization, right: label(source.kind) }) + ' · ' + source.id.slice(0, 8)))}
      </Field>
      <Field label={t('applications.sources.grantKind')} select value={kind} onChange={(event) => setKind(event.target.value)}>
        {['org_use', 'member_use', 'distribution'].map((type) => option(type, label(type)))}
      </Field>
      {personal ? (
        <Stack spacing={1}>
          <Field label={t('organizations.memberSearch')} value={search} onChange={(event) => {
            setSearch(event.target.value); setMember(''); setCursors(['']);
          }} slotProps={{ htmlInput: { maxLength: 160 } }} />
          <Resource query={members}>{(page) => page.data.length ? (
            <>
              <Field label={t('navigation:pages.members')} select value={selectedMember?.membership_id ?? ''}
                onChange={(event) => setMember(event.target.value)} required>
                {page.data.map((row) => option(row.membership_id, t('fields.personReference', { displayName: row.display_name, loginName: row.login_name })))}
              </Field>
              <Stack direction="row" spacing={1}>
                <Button disabled={cursors.length < 2 || members.loading} onClick={() => { setMember(''); setCursors((values) => values.slice(0, -1)); }}>
                  {t('common:actions.previousPage')}
                </Button>
                <Button disabled={!page.next_cursor || members.loading} onClick={() => {
                  if (page.next_cursor) { setMember(''); setCursors((values) => [...values, page.next_cursor!]); }
                }}>{t('common:actions.nextPage')}</Button>
              </Stack>
            </>
          ) : <Alert severity="info">{t('account.roster.empty')}</Alert>}</Resource>
        </Stack>
      ) : (
        <Stack spacing={1}>
          <Typography>{t('fields.targetOrganization')}{target ? ' · ' + target.name : ''}</Typography>
          <OrganizationTree root={actingOrgId} selected={target?.id} onSelect={(id, name) => setTarget({ id, name })} />
        </Stack>
      )}
      <NoteField />
    </MutationForm>
  );
}
