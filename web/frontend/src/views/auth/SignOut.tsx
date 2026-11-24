import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import AuthLayout from '../../layouts/AuthLayout';
import { BRAND_NAME } from '../../config/brand';
import { pageMeta } from '../../config/pageMeta';

export default function SignOut() {
  const { t } = useTranslation(['auth', 'common']);
  return (
    <AuthLayout title={t('signOut.title')}
      footer={<Button href="/account" variant="outlined" fullWidth>{t('common:actions.backToAccount')}</Button>}>
      <Typography>{t('signOut.description', { brand: BRAND_NAME })}</Typography>
      <Box component="form" action={pageMeta('logout-action')} method="post"
        sx={{ display: 'flex', flexDirection: 'column', width: '100%', gap: 2 }}>
        <input type="hidden" name="confirmation" value={pageMeta('logout-confirmation')} />
        <Button fullWidth type="submit" variant="contained">{t('signOut.confirm')}</Button>
      </Box>
    </AuthLayout>
  );
}
