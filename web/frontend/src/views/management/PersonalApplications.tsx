import { useEffect, useRef, useState } from 'react';
import AppsRounded from '@mui/icons-material/AppsRounded';
import LaunchRounded from '@mui/icons-material/LaunchRounded';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import { write } from '../../api/client';
import type { PersonalApplication } from '../../api/management';
import { Failure, Resource } from '../../components/common/Feedback';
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
            {app.quick_login && <LaunchButton id={app.id} />}
          </Section>)}
        </Box>
      ) : <Alert severity="info">{t('management:workspace.applicationEmpty')}</Alert>}</Resource>
    </PageContainer>
  );
}

function LaunchButton({ id }: { id: string }) {
  const { t } = useTranslation(['management', 'common']);
  const active = useRef<AbortController | null>(null);
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    const restore = (event: PageTransitionEvent) => { if (event.persisted) setBusy(false); };
    window.addEventListener('pageshow', restore);
    return () => {
      window.removeEventListener('pageshow', restore);
      active.current?.abort();
    };
  }, []);

  async function launch() {
    if (active.current) return;
    const request = new AbortController();
    active.current = request;
    setBusy(true);
    setError(undefined);
    try {
      const response = await write<{ launch_url: string }>('POST', '/management/me/applications/' + id + '/launch', {}, crypto.randomUUID(), request.signal);
      if (!request.signal.aborted) window.location.assign(response.launch_url);
    } catch (failure) {
      if (!request.signal.aborted) { setError(failure); setBusy(false); }
    } finally {
      active.current = null;
    }
  }

  return <Stack sx={{ alignItems: 'flex-start' }} spacing={1}>
    {error !== undefined && <Failure error={error} />}
    <Button variant="contained" endIcon={<LaunchRounded />} disabled={busy} onClick={() => void launch()}>
      {t(busy ? 'common:feedback.processing' : 'applications.quickLogin')}
    </Button>
  </Stack>;
}
