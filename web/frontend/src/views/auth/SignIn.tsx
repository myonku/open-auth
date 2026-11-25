import { useState } from 'react';
import Box from '@mui/material/Box';
import Avatar from '@mui/material/Avatar';
import Button from '@mui/material/Button';
import Checkbox from '@mui/material/Checkbox';
import FormControlLabel from '@mui/material/FormControlLabel';
import Link from '@mui/material/Link';
import Typography from '@mui/material/Typography';
import VpnKeyRounded from '@mui/icons-material/VpnKeyRounded';
import PersonAddRounded from '@mui/icons-material/PersonAddRounded';
import AppsRounded from '@mui/icons-material/AppsRounded';
import { useTranslation } from 'react-i18next';
import AuthLayout from '../../layouts/AuthLayout';
import Field, { PasswordField } from '../../components/forms/Field';
import { pageMeta } from '../../config/pageMeta';

const usernameKey = 'open-auth-remembered-username';

function storedUsername() {
  try {
    return localStorage.getItem(usernameKey) ?? '';
  } catch {
    return '';
  }
}

function rememberUsername(username: string) {
  try {
    if (username) localStorage.setItem(usernameKey, username);
    else localStorage.removeItem(usernameKey);
  } catch {
    // Native form submission works when local storage is unavailable.
  }
}

export default function SignIn() {
  const { t } = useTranslation(['auth', 'common', 'navigation']);
  const [username] = useState(storedUsername);
  const [remember, setRemember] = useState(Boolean(username));
  const failed = pageMeta('login-failed') === 'true';
  const logo = pageMeta('login-logo');

  return (
    <AuthLayout title={t('common:actions.signIn')} footer={
      <>
        <Button href="/register" fullWidth variant="outlined" startIcon={<PersonAddRounded />}>{t('navigation:pages.register')}</Button>
        <Button href="/credentials/action" fullWidth variant="outlined" startIcon={<VpnKeyRounded />}>{t('credentials.useActionCode')}</Button>
        <Typography sx={{ textAlign: 'center' }}><Link href="/">{t('common:actions.backToOverview')}</Link></Typography>
      </>
    }>
      {logo && <Avatar src={logo} sx={{ width: 56, height: 56 }}><AppsRounded /></Avatar>}
      <Box
        component="form"
        method="post"
        action={pageMeta('login-action')}
        onSubmit={(event) => {
          const data = new FormData(event.currentTarget);
          rememberUsername(remember ? String(data.get('username') ?? '').trim() : '');
        }}
        sx={{ display: 'flex', flexDirection: 'column', width: '100%', gap: 2 }}
      >
        <input type="hidden" name="interaction" value={pageMeta('login-interaction')} />
        <Field label={t('signIn.fields.username')} name="username" required autoComplete="username" defaultValue={username}
          slotProps={{ htmlInput: { maxLength: 254 } }} />
        <PasswordField label={t('signIn.fields.password')} name="password" error={failed}
          helperText={failed ? t('signIn.badCredentials') : undefined} />
        <FormControlLabel
          control={<Checkbox color="primary" checked={remember} onChange={(_, checked) => {
            setRemember(checked);
            if (!checked) rememberUsername('');
          }} />}
          label={t('signIn.fields.rememberUsername')}
        />
        <Button fullWidth type="submit" variant="contained">{t('common:actions.signIn')}</Button>
        <Link href="/credentials/recovery" variant="body2" sx={{ alignSelf: 'center' }}>{t('signIn.forgotPassword')}</Link>
      </Box>
    </AuthLayout>
  );
}
