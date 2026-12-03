import { useRef, useState } from 'react';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import List from '@mui/material/List';
import ListItem from '@mui/material/ListItem';
import ListItemText from '@mui/material/ListItemText';
import Stack from '@mui/material/Stack';
import Table from '@mui/material/Table';
import TableBody from '@mui/material/TableBody';
import TableCell from '@mui/material/TableCell';
import TableContainer from '@mui/material/TableContainer';
import TableHead from '@mui/material/TableHead';
import TableRow from '@mui/material/TableRow';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { EMPTY_ID, type DirectoryNode, type Profile, type Relation, type RosterPage } from '../../api/management';
import { useDomainLabel } from '../../i18n/useDomainLabel';
import { Resource } from '../../components/common/Feedback';
import PageContainer from '../../components/common/PageContainer';
import Section from '../../components/common/Section';
import StatusChip from '../../components/common/StatusChip';
import Field from '../../components/forms/Field';
import MutationForm, { text } from '../../components/forms/MutationForm';
import LoginAliasForm from '../../components/forms/LoginAliasForm';
import OrganizationSelect, { organizationCandidates, relationLabel } from '../../components/forms/OrganizationSelect';
import { noneOrId, option, NoteField } from '../../components/forms/managementFields';
import { useResource } from '../../hooks/useResource';
import { useSession } from '../../router/session';
import useNotifications from '../../hooks/useNotifications/useNotifications';
import ProfileSection from './ProfileSection';

export default function Account() {
  const { t } = useTranslation(['management', 'common', 'navigation', 'auth']);
  const { me, reload: reloadSession } = useSession();
  const notifications = useNotifications();
  const title = t('navigation:pages.profile');
  const profile = useResource<Profile>('/profile');
  const base = useResource<DirectoryNode[]>(me.base_id === EMPTY_ID ? null : '/management/directory/' + me.base_id + '/path');
  const refresh = () => { profile.reload(); base.reload(); reloadSession(); };

  return (
    <PageContainer title={title} breadcrumbs={[{ title: t('navigation:pages.account') }, { title }]} onRefresh={refresh}>
      <Box sx={{ display: 'grid', alignItems: 'start', gap: 2, gridTemplateColumns: {
        xs: 'minmax(0, 1fr)', lg: me.system_admin ? 'minmax(0, 1fr)' : 'minmax(0, 3fr) minmax(0, 2fr)',
      } }}>
        <Stack spacing={2}>
          <Section title={t('account.profile')} action={<Stack direction="row" spacing={0.5}>
            <StatusChip state={me.state} />{me.frozen && <StatusChip state="frozen" />}
          </Stack>}>
            <Typography color="text.secondary">{t('account.loginName', { loginName: me.login_name })}</Typography>
            {(me.system_admin || me.kind === 'cross_base') && <Typography>{t('common:fields.loginAlias')} · {me.login_alias || '—'}</Typography>}
            <Resource query={profile} loadingShape="fields">{(data) => <ProfileSection
              key={JSON.stringify([data.display_name, data.phone])} profile={data} refreshing={profile.loading} reloadProfile={profile.reload} />}
            </Resource>
          </Section>
          <Section title={t('account.security')}>
            <Typography sx={{ overflowWrap: 'anywhere' }}>{me.email || t('account.unboundEmail')}</Typography>
            {!me.system_admin && (
              <Stack direction="row" useFlexGap sx={{ flexWrap: 'wrap', gap: 1 }}>
                <Button component={Link} to="/credentials/password" variant="outlined">{t('auth:credentials.changePassword.title')}</Button>
                <Button component={Link} to="/credentials/email" variant="outlined">{t('auth:credentials.manageEmail.title')}</Button>
              </Stack>
            )}
          </Section>
          {!me.system_admin && me.kind === 'standard' && <Section title={t('common:fields.loginAlias')}>
            <Box sx={{ maxWidth: '40rem' }}>
              <LoginAliasForm key={me.version} endpoint="/credentials/login-alias" alias={me.login_alias} version={me.version} onConflict={refresh}
                onSuccess={() => { refresh(); notifications.show(t('account.aliasSaved'), { severity: 'success', autoHideDuration: 3000 }); }} />
            </Box>
          </Section>}
        </Stack>
        {!me.system_admin && (
          <Stack spacing={2}>
            <Section title={t('workspace.base')}>
              {me.base_id === EMPTY_ID ? <Typography>{t('workspace.noBase')}</Typography> : (
                <Resource query={base}>{(path) => <Button component={Link} to={'/account/organizations/' + me.base_id}
                  sx={{ alignSelf: 'flex-start' }}>{path[0]?.name ?? me.base_id}</Button>}</Resource>
              )}
            </Section>
            <Section title={t('workspace.membershipSummary')}>
              <Relations relations={me.memberships} showRoster />
            </Section>
            <Section title={t('workspace.dutySummary')}>
              <Relations relations={me.duties} />
            </Section>
            <Button component={Link} to="/account/requests" variant="outlined" sx={{ alignSelf: 'flex-start' }}>
              {t('navigation:pages.personalRequests')}
            </Button>
          </Stack>
        )}
      </Box>
    </PageContainer>
  );
}

function Relations({ relations, showRoster }: { relations: Relation[]; showRoster?: boolean }) {
  const { t } = useTranslation('management');
  if (!relations.length) return <Typography>{t(showRoster ? 'workspace.noMemberships' : 'workspace.noDuties')}</Typography>;
  return (
    <List disablePadding dense>
      {relations.map((relation) => (
        <ListItem key={relation.id} disableGutters divider sx={{ flexWrap: 'wrap', gap: 1 }}>
          <ListItemText primary={relation.name} sx={{ minWidth: 0, overflowWrap: 'anywhere' }} />
          <Button component={Link} to={'/account/organizations/' + relation.organization_id} size="small">{t('workspace.openTree')}</Button>
          {showRoster && <Button component={Link} size="small" to={'/account/organizations/' + relation.organization_id + '/members'}
            aria-label={t('account.roster.title', { organization: relation.name })}>{t('account.roster.open')}</Button>}
        </ListItem>
      ))}
    </List>
  );
}

export function OrganizationRoster({ organization }: { organization: string }) {
  const { t } = useTranslation(['management', 'common']);
  const listRegion = useRef<HTMLDivElement>(null);
  const [cursors, setCursors] = useState(['']);
  const params = new URLSearchParams({ cursor: cursors.at(-1) ?? '' });
  const query = useResource<RosterPage>('/management/me/organizations/' + organization + '/members?' + params);

  return (
      <Stack ref={listRegion} tabIndex={-1} spacing={1}>
        <Resource query={query} loadingShape="fields">
          {(page) => page.data.length ? (
            <TableContainer sx={{ maxHeight: 'min(55dvh, 28rem)' }}>
              <Table size="small" stickyHeader sx={{ tableLayout: 'fixed', '& th, & td': { px: { xs: 0.75, sm: 1.25 }, overflowWrap: 'anywhere' } }}>
                <TableHead>
                  <TableRow>
                    <TableCell scope="col" sx={{ width: '34%' }}>{t('common:fields.displayName')}</TableCell>
                    <TableCell scope="col">{t('account.roster.verifiedEmail')}</TableCell>
                    <TableCell scope="col" align="right" sx={{ width: '5.25rem' }}>{t('fields.state')}</TableCell>
                  </TableRow>
                </TableHead>
                <TableBody>
                  {page.data.map((member) => <TableRow key={member.id}>
                    <TableCell component="th" scope="row">{member.display_name}</TableCell>
                    <TableCell>{member.email || '—'}</TableCell>
                    <TableCell align="right"><StatusChip state={member.state} /></TableCell>
                  </TableRow>)}
                </TableBody>
              </Table>
            </TableContainer>
          ) : <Alert severity="info">{t('account.roster.empty')}</Alert>}
        </Resource>
        {(cursors.length > 1 || query.data?.next_cursor) && (
          <Stack direction="row" spacing={1} sx={{ justifyContent: 'flex-end' }}>
            <Button disabled={cursors.length === 1 || query.loading}
              onClick={() => {
                listRegion.current?.focus({ preventScroll: true });
                setCursors((values) => values.slice(0, -1));
              }}>{t('common:actions.previousPage')}</Button>
            <Button disabled={!query.data?.next_cursor || query.loading} onClick={() => {
              const cursor = query.data?.next_cursor;
              if (cursor) {
                listRegion.current?.focus({ preventScroll: true });
                setCursors((values) => [...values, cursor]);
              }
            }}>{t('common:actions.nextPage')}</Button>
          </Stack>
        )}
      </Stack>
  );
}

export function MembershipRequest({ onSuccess }: { onSuccess: (id: string) => void }) {
  const { t } = useTranslation(['management', 'common']);
  const label = useDomainLabel();
  const { me } = useSession();
  const [kind, setKind] = useState('join');
  const [source, setSource] = useState('');
  const [revision, setRevision] = useState(0);
  const member = kind === 'transfer' || kind === 'leave';
  const target = kind === 'join' || kind === 'transfer';

  return (
    <Stack spacing={2}>
      <Field label={t('fields.requestType')} select value={kind} onChange={(event) => { setKind(event.target.value); setSource(''); }}>
        {['join', 'transfer', 'leave', 'resign'].map((type) => option(type, label(type)))}
      </Field>
      <MutationForm key={kind} endpoint="/management/membership-requests" action={t('common:actions.submitApplication')} lookupReceipt
        confirm={member ? t('account.request.changeConfirm') : undefined} disabled={member && !source}
        onConflict={() => setRevision((value) => value + 1)} onSuccess={(result) => onSuccess(result.id)} fields={(data) => ({
          kind, target_org_id: noneOrId(data, 'target'), old_membership_id: noneOrId(data, 'old'),
          duty_id: noneOrId(data, 'duty'), reason: text(data, 'reason'),
        })}>
        {member && (
          <Field label={t('account.request.previousMembership')} name="old" select required value={source} onChange={(event) => setSource(event.target.value)}>
            {me.memberships.map((relation) => option(relation.id, relationLabel(relation, me.memberships)))}
          </Field>
        )}
        {target && (!member || source) && <OrganizationSelect key={source + ':' + revision} name="target" required label={t('fields.targetOrganization')}
          path={organizationCandidates(kind, member ? { membership_id: source } : undefined)} />}
        {kind === 'resign' && (
          <Field label={t('account.request.departingDuty')} name="duty" select required defaultValue="">
            {me.duties.map((relation) => option(relation.id, relationLabel(relation, me.duties)))}
          </Field>
        )}
        <NoteField />
      </MutationForm>
    </Stack>
  );
}
