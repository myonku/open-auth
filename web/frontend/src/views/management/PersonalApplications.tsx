import AppsRounded from '@mui/icons-material/AppsRounded';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import type { PersonalApplication } from '../../api/management';
import { Resource } from '../../components/common/Feedback';
import PageContainer from '../../components/common/PageContainer';
import Section from '../../components/common/Section';
import StatusChip from '../../components/common/StatusChip';
import { useResource } from '../../hooks/useResource';
import { useDomainLabel } from '../../i18n/useDomainLabel';

export default function PersonalApplications() {
  const { t } = useTranslation(['navigation', 'management']);
  const label = useDomainLabel();
  const query = useResource<PersonalApplication[]>('/management/me/applications');
  const title = t('pages.personalApplications');
  return (
    <PageContainer title={title} breadcrumbs={[{ title: t('pages.account'), path: '/account' }, { title }]}
      onRefresh={query.reload}>
      <Resource query={query} loadingShape="fields">{(apps) => apps.length ? (
        <Box sx={{ display: 'grid', alignItems: 'start', gap: 1.5, gridTemplateColumns: 'repeat(auto-fit, minmax(min(100%, 20rem), 1fr))' }}>
          {apps.map((app) => <Section title={app.name} key={app.id} action={<StatusChip state={app.state} />}>
            <Stack direction="row" spacing={0.75} sx={{ alignItems: 'center' }}>
              <AppsRounded fontSize="small" color="action" />
              <Typography variant="body2" color="text.secondary">{t(app.available ? 'management:workspace.useRegistration' : 'management:workspace.unavailableRegistration')}</Typography>
            </Stack>
            <Stack spacing={0.75} sx={{ pt: 1, borderTop: 1, borderColor: 'divider', overflowWrap: 'anywhere' }}>
              {app.base_member && <Typography variant="body2">{t('management:workspace.baseMembershipRule')}</Typography>}
              {app.base_duty && <Typography variant="body2">{t('management:workspace.baseDutyRule')}</Typography>}
              {app.sources.map((source) => <Typography key={source.id} variant="body2">{source.organization} · {label(source.kind)}</Typography>)}
            </Stack>
          </Section>)}
        </Box>
      ) : <Alert severity="info">{t('management:workspace.applicationEmpty')}</Alert>}</Resource>
    </PageContainer>
  );
}
