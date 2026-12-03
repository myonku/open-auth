import { useState } from 'react';
import Alert from '@mui/material/Alert';
import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import { EMPTY_ID, scoped, type Application, type Member, type Result, type Source } from '../../api/management';
import { Resource } from '../../components/common/Feedback';
import OrganizationSelect, { organizationCandidates } from '../../components/forms/OrganizationSelect';
import Field from '../../components/forms/Field';
import MutationForm, { text } from '../../components/forms/MutationForm';
import { noneOrId, option, NoteField } from '../../components/forms/managementFields';
import { useCursorPage } from '../../hooks/useCursorPage';
import { useTextFilter } from '../../hooks/useTextFilter';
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
  const [target, setTarget] = useState('');
  const [source, setSource] = useState('');
  const [revision, setRevision] = useState(0);
  const [member, setMember] = useState('');
  const search = useTextFilter(160);
  const personal = kind === 'member_use';
  const members = useCursorPage<Member>(personal ? scoped('accounts', actingOrgId, { q: search.value }) : null);
  const selectedMember = members.data?.data.find((row) => row.membership_id === member);

  return (
    <MutationForm endpoint="/management/grants" action={t('applications.sources.grant')} lookupReceipt
      disabled={!source || (personal ? !selectedMember || members.loading || search.pending : !target)}
      onSuccess={onSuccess} onConflict={() => { setTarget(''); setRevision((value) => value + 1); onConflict(); }} fields={(data) => ({
        acting_org_id: actingOrgId, registration_id: application.id, upstream_id: noneOrId(data, 'upstream'),
        target_org_id: personal ? actingOrgId : target || EMPTY_ID, membership_id: personal ? member : EMPTY_ID,
        kind, reason: text(data, 'reason'),
      })}>
      <Typography>{application.name}</Typography>
      <Field label={t('applications.sources.upstream')} name="upstream" select required value={source}
        onChange={(event) => { setSource(event.target.value); setTarget(''); }}>
        {upstream.map((source) => option(source.id,
          t('applications.sources.sourceSummary', { organization: source.organization, right: label(source.kind) }) + ' · ' + source.id.slice(0, 8)))}
      </Field>
      <Field label={t('applications.sources.grantKind')} select value={kind} onChange={(event) => { setKind(event.target.value); setTarget(''); }}>
        {['org_use', 'member_use', 'distribution'].map((type) => option(type, label(type)))}
      </Field>
      {personal ? (
        <Stack spacing={1}>
          <Field label={t('organizations.memberSearch')} {...search.field} onChange={(event) => {
            search.field.onChange(event);
            setMember('');
          }} />
          <Resource query={members}>{(page) => page.data.length ? (
            <>
              <Field label={t('navigation:pages.members')} select value={selectedMember?.membership_id ?? ''}
                disabled={search.pending || members.loading} onChange={(event) => setMember(event.target.value)} required>
                {page.data.map((row) => option(row.membership_id, t('fields.personReference', { displayName: row.display_name, loginName: row.login_name })))}
              </Field>
              <Stack direction="row" spacing={1}>
                <Button disabled={!members.previous || members.loading || search.pending} onClick={() => { setMember(''); members.previous?.(); }}>
                  {t('common:actions.previousPage')}
                </Button>
                <Button disabled={!members.next || members.loading || search.pending} onClick={() => { setMember(''); members.next?.(); }}>
                  {t('common:actions.nextPage')}
                </Button>
              </Stack>
            </>
          ) : <Alert severity="info">{t('account.roster.empty')}</Alert>}</Resource>
        </Stack>
      ) : source && <OrganizationSelect key={source + ':' + revision} label={t('fields.targetOrganization')} required
        path={organizationCandidates('grant_branch', { acting_org_id: actingOrgId, registration_id: application.id, upstream_id: source })}
        onSelect={(option) => setTarget(option?.id ?? '')} />}
      <NoteField />
    </MutationForm>
  );
}
