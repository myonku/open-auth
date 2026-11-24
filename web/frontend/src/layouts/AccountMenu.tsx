import { useRef, useState } from 'react';
import AccountCircleOutlined from '@mui/icons-material/AccountCircleOutlined';
import LogoutRounded from '@mui/icons-material/LogoutRounded';
import IconButton from '@mui/material/IconButton';
import ListItemIcon from '@mui/material/ListItemIcon';
import ListSubheader from '@mui/material/ListSubheader';
import Menu from '@mui/material/Menu';
import MenuItem from '@mui/material/MenuItem';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { ApiError, post } from '../api/client';
import useNotifications from '../hooks/useNotifications/useNotifications';
import { useSession } from '../router/session';

export default function AccountMenu() {
  const { t } = useTranslation('navigation');
  const { me, organization, selectOrganization } = useSession();
  const [anchor, setAnchor] = useState<HTMLElement | null>(null);
  const loggingOut = useRef(false);
  const notifications = useNotifications();

  async function logout() {
    setAnchor(null);
    if (loggingOut.current) return;
    loggingOut.current = true;
    try {
      await post('/platform/logout', {});
      location.assign('/');
    } catch (error) {
      if (error instanceof ApiError && error.status === 401) location.assign('/');
      else notifications.show(t('accountMenu.signOutFailed'), { severity: 'error' });
    } finally {
      loggingOut.current = false;
    }
  }

  return (
    <>
      <IconButton size="small" aria-label={t('accountMenu.label')} aria-haspopup="menu" aria-expanded={Boolean(anchor)}
        aria-controls={anchor ? 'account-menu' : undefined} onClick={(event) => setAnchor(event.currentTarget)}>
        <AccountCircleOutlined />
      </IconButton>
      <Menu id="account-menu" anchorEl={anchor} open={Boolean(anchor)} onClose={() => setAnchor(null)}
        slotProps={{ paper: { variant: 'outlined', elevation: 0, sx: { my: '4px' } } }}
        transformOrigin={{ horizontal: 'right', vertical: 'top' }}
        anchorOrigin={{ horizontal: 'right', vertical: 'bottom' }}>
        <ListSubheader>{me.display_name}</ListSubheader>
        <MenuItem component={Link} to="/account" onClick={() => setAnchor(null)}>{t('pages.account')}</MenuItem>
        {me.duties.length > 0 && <ListSubheader>{t('accountMenu.actingOrganization')}</ListSubheader>}
        {me.duties.map((duty) => (
          <MenuItem key={duty.id} selected={duty.organization_id === organization}
            onClick={() => { selectOrganization(duty.organization_id); setAnchor(null); }}>
            {duty.name}
          </MenuItem>
        ))}
        <MenuItem onClick={logout}><ListItemIcon><LogoutRounded fontSize="small" /></ListItemIcon>{t('accountMenu.signOut')}</MenuItem>
      </Menu>
    </>
  );
}
