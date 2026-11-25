import { useState } from 'react';
import Alert from '@mui/material/Alert';
import Button from '@mui/material/Button';
import Chip from '@mui/material/Chip';
import List from '@mui/material/List';
import ListItem from '@mui/material/ListItem';
import ListItemText from '@mui/material/ListItemText';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { type Organization, type Relation, type RosterPage } from '../../api/management';
import { useDomainLabel } from '../../i18n/useDomainLabel';
import { Resource } from '../../components/common/Feedback';
import ActionDialog from '../../components/common/ActionDialog';
import PageContainer from '../../components/common/PageContainer';
import Section from '../../components/common/Section';
import Field from '../../components/forms/Field';
import MutationForm, { text } from '../../components/forms/MutationForm';
import { noneOrId, option, ReasonField } from '../../components/forms/managementFields';
import useNotifications from '../../hooks/useNotifications/useNotifications';
import { useResource } from '../../hooks/useResource';
import { useSession } from '../../router/session';
import ProfileSection from './ProfileSection';

export default function Account() {
  const { t } = useTranslation(['management', 'common', 'navigation', 'auth']);
  const label = useDomainLabel();
  const { me } = useSession();
  const title = t('navigation:pages.account');
  const [roster, setRoster] = useState<Relation>();

  return (
    <PageContainer title={title} breadcrumbs={[{ title }]}>
      <Stack spacing={2}>
        <Section title={t('account.profile')}>
          <Typography color="text.secondary">{t('account.loginName', { loginName: me.login_name })}</Typography>
          <Stack direction="row" spacing={1}>
            <Chip size="small" label={label(me.state)} />
            {me.frozen && <Chip size="small" color="warning" label={label('frozen')} />}
          </Stack>
          <ProfileSection />
        </Section>
        <Section title={t('account.security')}>
          <Typography>{me.email || t('account.unboundEmail')}</Typography>
          {!me.system_admin && (
            <Stack direction="row" spacing={1}>
              <Button component={Link} to="/credentials/password" variant="outlined">{t('auth:credentials.changePassword.title')}</Button>
              <Button component={Link} to="/credentials/email" variant="outlined">{t('auth:credentials.manageEmail.title')}</Button>
            </Stack>
          )}
        </Section>
        {!me.system_admin && (
          <>
            <Section title={t('account.relations.title')}>
              {me.memberships.length || me.duties.length ? (
                <List disablePadding dense>
                  {me.memberships.map((relation) => (
                    <ListItem key={relation.id} secondaryAction={
                      <Button size="small" aria-label={t('account.roster.title', { organization: relation.name })}
                        onClick={() => setRoster(relation)}>{t('account.roster.open')}</Button>
                    }>
                      <ListItemText primary={relation.name} secondary={t('account.relations.member')} />
                    </ListItem>
                  ))}
                  {me.duties.map((relation) => <ListItem key={relation.id}><ListItemText primary={relation.name} secondary={t('account.relations.administrator')} /></ListItem>)}
                </List>
              ) : <Alert severity="info">{t('account.relations.empty')}</Alert>}
            </Section>
            <MembershipRequest />
          </>
        )}
      </Stack>
      {roster && <OrganizationRoster key={roster.organization_id} relation={roster} onClose={() => setRoster(undefined)} />}
    </PageContainer>
  );
}

function OrganizationRoster({ relation, onClose }: { relation: Relation; onClose: () => void }) {
  const { t } = useTranslation(['management', 'common']);
  const label = useDomainLabel();
  const [cursors, setCursors] = useState(['']);
  const params = new URLSearchParams({ cursor: cursors.at(-1) ?? '' });
  const query = useResource<RosterPage>('/management/me/organizations/' + relation.organization_id + '/members?' + params);

  return (
    <ActionDialog title={t('account.roster.title', { organization: relation.name })} onClose={onClose}>
      <Stack spacing={1}>
        <Resource query={query}>
          {(page) => page.data.length ? (
            <List disablePadding dense>
              {page.data.map((member) => (
                <ListItem key={member.id} disableGutters divider sx={{ gap: 1 }}>
                  <ListItemText primary={member.display_name} secondary={member.email}
                    sx={{ overflowWrap: 'anywhere' }} />
                  <Chip label={label(member.state)} size="small" />
                </ListItem>
              ))}
            </List>
          ) : <Alert severity="info">{t('account.roster.empty')}</Alert>}
        </Resource>
        {(cursors.length > 1 || query.data?.next_cursor) && (
          <Stack direction="row" spacing={1}>
            <Button disabled={cursors.length === 1 || query.loading}
              onClick={() => setCursors((values) => values.slice(0, -1))}>{t('common:actions.previousPage')}</Button>
            <Button disabled={!query.data?.next_cursor || query.loading} onClick={() => {
              const cursor = query.data?.next_cursor;
              if (cursor) setCursors((values) => [...values, cursor]);
            }}>{t('common:actions.nextPage')}</Button>
          </Stack>
        )}
      </Stack>
    </ActionDialog>
  );
}

function MembershipRequest() {
  const { t } = useTranslation(['management', 'common']);
  const label = useDomainLabel();
  const { me } = useSession();
  const directory = useResource<Organization[]>('/management/directory');
  const [kind, setKind] = useState('join');
  const [submitted, setSubmitted] = useState(false);
  const member = kind === 'transfer' || kind === 'leave';
  const target = kind === 'join' || kind === 'transfer';

  return (
    <Section title={t('account.request.title')}>
      {submitted && (
        <Alert severity="success"
          action={<Button component={Link} to="/approvals" color="inherit" size="small">{t('account.request.viewProgress')}</Button>}>
          {t('account.request.submitted')}
        </Alert>
      )}
      <Field label={t('fields.requestType')} select value={kind} onChange={(event) => setKind(event.target.value)}>
        {['join', 'transfer', 'leave', 'resign'].map((type) => option(type, label(type)))}
      </Field>
      <Resource query={target ? directory : { data: [], loading: false, reload: directory.reload }}>
        {(organizations) => (
          <MutationForm key={kind} endpoint="/management/membership-requests" action={t('common:actions.submitApplication')} lookupReceipt
            confirm={member ? t('account.request.changeConfirm') : undefined}
            onSuccess={() => setSubmitted(true)} fields={(data) => ({
              kind, target_org_id: noneOrId(data, 'target'), old_membership_id: noneOrId(data, 'old'),
              duty_id: noneOrId(data, 'duty'), reason: text(data, 'reason'),
            })}>
            {member && (
              <Field label={t('account.request.previousMembership')} name="old" select required defaultValue="">
                {me.memberships.map((relation) => option(relation.id, relation.name))}
              </Field>
            )}
            {target && (
              <Field label={t('fields.targetOrganization')} name="target" select required defaultValue="">
                {organizations.map((org) => option(org.id, org.name))}
              </Field>
            )}
            {kind === 'resign' && (
              <Field label={t('account.request.departingDuty')} name="duty" select required defaultValue="">
                {me.duties.map((relation) => option(relation.id, relation.name))}
              </Field>
            )}
            <ReasonField />
          </MutationForm>
        )}
      </Resource>
    </Section>
  );
}
