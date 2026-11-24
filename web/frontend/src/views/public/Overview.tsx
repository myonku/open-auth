import AccountTreeOutlined from '@mui/icons-material/AccountTreeOutlined';
import ArrowForwardRounded from '@mui/icons-material/ArrowForwardRounded';
import LockOutlined from '@mui/icons-material/LockOutlined';
import VerifiedUserOutlined from '@mui/icons-material/VerifiedUserOutlined';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
import CardContent from '@mui/material/CardContent';
import Grid from '@mui/material/Grid';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import PageContainer from '../../components/common/PageContainer';
import { BRAND_NAME } from '../../config/brand';

const capabilities = [
  { id: 'singleSignOn', Icon: LockOutlined },
  { id: 'admission', Icon: VerifiedUserOutlined },
  { id: 'organizations', Icon: AccountTreeOutlined },
] as const;

export default function Overview() {
  const { t } = useTranslation(['public', 'navigation']);
  const title = t('navigation:pages.overview');
  return (
    <PageContainer title={title} breadcrumbs={[{ title }]}>
      <Stack spacing={2}>
        <Card id="overview" tabIndex={-1} variant="outlined">
          <CardContent>
            <Stack spacing={2}>
              <Typography component="h2" variant="h5">{t('overview.heading')}</Typography>
              <Typography color="text.secondary">{t('overview.description', { brand: BRAND_NAME })}</Typography>
              <div>
                <Button component={Link} to="/onboarding" variant="contained" endIcon={<ArrowForwardRounded />}>
                  {t('overview.openOnboarding')}
                </Button>
              </div>
            </Stack>
          </CardContent>
        </Card>
        <Grid container spacing={2} id="management" tabIndex={-1}>
          {capabilities.map(({ id, Icon }) => (
            <Grid key={id} size={{ xs: 12, sm: 4 }}>
              <Card variant="outlined">
                <CardContent>
                  <Stack spacing={1}>
                    <Icon color="primary" />
                    <Typography component="h2" variant="h6">{t(`overview.capabilities.${id}.title`)}</Typography>
                    <Typography variant="body2" color="text.secondary">{t(`overview.capabilities.${id}.description`)}</Typography>
                  </Stack>
                </CardContent>
              </Card>
            </Grid>
          ))}
        </Grid>
      </Stack>
    </PageContainer>
  );
}
