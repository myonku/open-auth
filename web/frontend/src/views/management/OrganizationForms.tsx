import { useState } from 'react';
import Checkbox from '@mui/material/Checkbox';
import FormControlLabel from '@mui/material/FormControlLabel';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import { EMPTY_ID, type DutySummary, type Member, type MemberDetail, type Organization, type Result } from '../../api/management';
import { useDomainLabel } from '../../i18n/useDomainLabel';
import Field, { PasswordField } from '../../components/forms/Field';
import MutationForm, { text } from '../../components/forms/MutationForm';
import OrganizationSelect, { organizationCandidates } from '../../components/forms/OrganizationSelect';
import { noneOrId, option, NoteField } from '../../components/forms/managementFields';
import { useWorkspace } from '../../router/workspaceContext';

interface FormCallbacks {
  onSuccess: (result: Result) => void;
  onConflict?: () => void;
}

const childKinds: Record<string, string[]> = { base: ['department'], department: ['subdepartment', 'group'], subdepartment: ['group'] };

export function CreateOrganization({ parent, ...callbacks }: FormCallbacks & { parent?: Organization }) {
  const { t } = useTranslation('management');
  const label = useDomainLabel();
  const { kind: workspace } = useWorkspace();
  const kinds = parent ? childKinds[parent.kind] ?? [] : ['base', 'department', 'subdepartment', 'group'];
  const [kind, setKind] = useState(kinds[0]);
  const [revision, setRevision] = useState(0);
  const isBase = kind === 'base';
  return (
    <MutationForm {...callbacks} endpoint="/management/organizations" onConflict={() => { setRevision((value) => value + 1); callbacks.onConflict?.(); }}
      action={t(isBase ? 'organizations.organization.inviteFirstAdmin' : 'organizations.actions.createOrganization')} lookupReceipt
      fields={(data) => ({
        kind, name: text(data, 'name'),
        parent_id: isBase ? EMPTY_ID : parent?.id ?? noneOrId(data, 'parent'),
        candidate_id: noneOrId(data, 'candidate'), initial_membership: data.has('membership'), reason: text(data, 'reason'),
      })}>
      <Field label={t('organizations.organization.kind')} select value={kind} onChange={(event) => setKind(event.target.value)}>
        {kinds.map((type) => option(type, label(type)))}
      </Field>
      <Field label={t('organizations.organization.name')} name="name" required slotProps={{ htmlInput: { maxLength: 160 } }} />
      {workspace === 'system' && !parent && !isBase && (
        <OrganizationSelect key={kind + ':' + revision} label={t('organizations.organization.parent')} name="parent" required
          path={organizationCandidates('create_organization', { child_kind: kind })} />
      )}
      <Field label={t('organizations.organization.candidate')} name="candidate" required />
      {isBase && <FormControlLabel control={<Checkbox name="membership" />} label={t('organizations.organization.initialMembership')} />}
      <NoteField />
    </MutationForm>
  );
}

export function EditOrganization({ org, archive, ...callbacks }: FormCallbacks & { org: Organization; archive: boolean }) {
  const { t } = useTranslation('management');
  const { actingOrgId } = useWorkspace();
  return (
    <MutationForm {...callbacks} endpoint={'/management/organizations/' + org.id}
      action={t(archive ? 'organizations.organization.confirmArchive' : 'organizations.organization.saveName')}
      confirm={archive ? t('organizations.organization.archiveWarning') : undefined} lookupReceipt fields={(data) => ({
        acting_org_id: actingOrgId, name: text(data, 'name'), archive, expected_version: org.version, reason: text(data, 'reason'),
      })}>
      {archive ? <Typography>{org.name}</Typography> : (
        <Field label={t('organizations.organization.name')} name="name" required defaultValue={org.name} slotProps={{ htmlInput: { maxLength: 160 } }} />
      )}
      <NoteField />
    </MutationForm>
  );
}

export function CreateAccount({ org, ...callbacks }: FormCallbacks & { org: string }) {
  const { t } = useTranslation(['management', 'common']);
  const { kind: workspace } = useWorkspace();
  const global = workspace === 'system' && org === EMPTY_ID;
  const [kind, setKind] = useState('standard');
  const [revision, setRevision] = useState(0);
  const crossBase = kind === 'cross_base';
  return (
    <MutationForm {...callbacks} endpoint="/management/accounts" action={t('organizations.account.createPending')} lookupReceipt
      onConflict={() => { setRevision((value) => value + 1); callbacks.onConflict?.(); }}
      fields={(data) => ({
        display_name: text(data, 'name'), email: text(data, 'email'), reason: text(data, 'reason'),
        acting_org_id: global ? noneOrId(data, 'org') : org,
        ...(crossBase && { kind }),
      })}>
      {global && (
        <Field label={t('organizations.account.kind')} select value={kind} onChange={(event) => setKind(event.target.value)}>
          {option('standard', t('organizations.account.standard'))}
          {option('cross_base', t('organizations.account.crossBase'))}
        </Field>
      )}
      {global && !crossBase && (
        <OrganizationSelect key={revision} label={t('organizations.account.membership')} name="org"
          emptyLabel={t('organizations.account.noMembership')} path={organizationCandidates('create_account')} />
      )}
      <Field label={t('common:fields.displayName')} name="name" required slotProps={{ htmlInput: { maxLength: 160 } }} />
      {!crossBase && <Field label={t('organizations.account.optionalEmail')} type="email" name="email" />}
      <NoteField />
    </MutationForm>
  );
}

export function EditAccountName({ member, ...callbacks }: FormCallbacks & { member: Member }) {
  const { t } = useTranslation(['management', 'common']);
  return (
    <MutationForm {...callbacks} endpoint={'/management/accounts/' + member.id + '/display-name'}
      action={t('organizations.account.saveName')} lookupReceipt fields={(data) => ({
        display_name: text(data, 'name'), expected_version: member.version, reason: text(data, 'reason'),
      })}>
      <Field label={t('common:fields.displayName')} name="name" defaultValue={member.display_name} required
        slotProps={{ htmlInput: { maxLength: 160 } }} />
      <NoteField />
    </MutationForm>
  );
}

export function ChangeMember({ member, org, ...callbacks }: FormCallbacks & { member?: Member; org: string }) {
  const { t } = useTranslation('management');
  return (
    <MutationForm {...callbacks} endpoint="/management/memberships"
      action={t(member ? 'organizations.actions.removeMember' : 'organizations.actions.addMember')}
      confirm={member ? t('organizations.membership.removeWarning') : undefined} lookupReceipt fields={(data) => ({
        acting_org_id: org, account_id: member?.id ?? noneOrId(data, 'account'),
        membership_id: member?.membership_id ?? EMPTY_ID, reason: text(data, 'reason'),
      })}>
      {member
        ? <Typography>{t('fields.personReference', { displayName: member.display_name, loginName: member.login_name })}</Typography>
        : <Field label={t('fields.accountId')} name="account" required />}
      <NoteField />
    </MutationForm>
  );
}

export function AssignMember({ member, ...callbacks }: FormCallbacks & { member: Member }) {
  const { t } = useTranslation('management');
  const { actingOrgId } = useWorkspace();
  const [revision, setRevision] = useState(0);
  return (
    <MutationForm {...callbacks} endpoint="/management/membership-requests" action={t('organizations.membership.submitAssignment')} lookupReceipt
      onConflict={() => { setRevision((value) => value + 1); callbacks.onConflict?.(); }}
      fields={(data) => ({
        kind: 'assign_child', acting_org_id: actingOrgId, target_org_id: noneOrId(data, 'target'),
        old_membership_id: member.membership_id, reason: text(data, 'reason'),
      })}>
      <Typography>{t('fields.personReference', { displayName: member.display_name, loginName: member.login_name })}</Typography>
      <Typography variant="body2">{t('workspace.memberAssignment')}</Typography>
      <OrganizationSelect key={revision} label={t('organizations.membership.receivingOrganization')} name="target" required
        path={organizationCandidates('assign_child', { acting_org_id: actingOrgId, membership_id: member.membership_id })} />
      <NoteField />
    </MutationForm>
  );
}

export function ChangeDuty({ org, duties, allowRemove, ...callbacks }: FormCallbacks & { org: string; duties: DutySummary[]; allowRemove: boolean }) {
  const { t } = useTranslation('management');
  const { actingOrgId } = useWorkspace();
  return (
    <MutationForm {...callbacks} endpoint="/management/duties" action={t('organizations.duty.submit')} lookupReceipt
      fields={(data) => ({
        acting_org_id: actingOrgId, organization_id: org, candidate_id: noneOrId(data, 'candidate'),
        remove_duty_id: noneOrId(data, 'duty'), reason: text(data, 'reason'),
      })}>
      <Field label={t('organizations.duty.candidate')} name="candidate" required={!allowRemove} />
      {allowRemove && <Field label={t('organizations.duty.remove')} name="duty" select defaultValue="" slotProps={{ select: { displayEmpty: true } }}>
        {option('', t('organizations.duty.keepExisting'))}
        {duties.map((duty) => option(duty.id, duty.display_name))}
      </Field>}
      <NoteField />
    </MutationForm>
  );
}

export function AccountStatus({ member, org, ...callbacks }: FormCallbacks & { member: Member; org: string }) {
  const { t } = useTranslation(['management', 'domain']);
  return (
    <MutationForm {...callbacks} endpoint={'/management/accounts/' + member.id + '/status'} action={t('organizations.status.save')} lookupReceipt
      confirm={t('organizations.status.warning')} fields={(data) => ({
        acting_org_id: org, state: text(data, 'state'), frozen: data.has('frozen'),
        immediate: data.has('immediate'), expected_version: member.version, reason: text(data, 'reason'),
      })}>
      <Typography>{t('fields.personReference', { displayName: member.display_name, loginName: member.login_name })}</Typography>
      <Field label={t('organizations.status.label')} name="state" select required defaultValue={member.state}>
        {option('active', t('domain:active'))}{option('disabled', t('organizations.status.disable'))}
      </Field>
      <FormControlLabel control={<Checkbox name="frozen" defaultChecked={member.frozen} />} label={t('organizations.status.freeze')} />
      <FormControlLabel control={<Checkbox name="immediate" />} label={t('organizations.status.revokeSessions')} />
      <NoteField />
    </MutationForm>
  );
}

export function IssueCredential({ member, org, purpose, ...callbacks }: FormCallbacks & { member: MemberDetail; org: string; purpose: string }) {
  const { t } = useTranslation('management');
  const changeEmail = purpose === 'change';
  const crossBase = member.kind === 'cross_base';
  const fixedChannel = purpose === 'activate' ? member.activation_channel : crossBase ? 'in_person' : undefined;
  return (
    <MutationForm {...callbacks} endpoint={'/management/accounts/' + member.id + '/credential-actions'} action={t('organizations.credential.issue')} lookupReceipt
      fields={(data) => ({
        acting_org_id: org, purpose, channel: changeEmail ? 'email' : fixedChannel ?? text(data, 'channel'),
        reason: text(data, 'reason'), email: text(data, 'email'), current_password: text(data, 'password'),
        identity_verified: data.has('verified'), expected_version: member.version,
      })}>
      <Typography>{t('fields.personReference', { displayName: member.display_name, loginName: member.login_name })}</Typography>
      <Typography variant="body2">{t('workspace.accountImpact')}</Typography>
      {changeEmail && <Field label={t('organizations.credential.newEmail')} name="email" required type="email" />}
      {fixedChannel && <Typography>{t(fixedChannel === 'email' ? 'organizations.credential.sendEmail' : 'organizations.credential.inPerson')}</Typography>}
      {!changeEmail && !fixedChannel && (
        <Field label={t('organizations.credential.channel')} name="channel" select required defaultValue="in_person">
          {option('in_person', t('organizations.credential.inPerson'))}{option('email', t('organizations.credential.sendEmail'))}
        </Field>
      )}
      <FormControlLabel control={<Checkbox name="verified" required />} label={t('organizations.credential.identityVerified')} />
      <NoteField />
      <PasswordField label={t('organizations.credential.adminPassword')} name="password" />
    </MutationForm>
  );
}
