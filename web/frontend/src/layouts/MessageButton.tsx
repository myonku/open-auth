import { useEffect, useEffectEvent } from 'react';
import NotificationsOutlined from '@mui/icons-material/NotificationsOutlined';
import Badge from '@mui/material/Badge';
import IconButton from '@mui/material/IconButton';
import Tooltip from '@mui/material/Tooltip';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { messageReadEvent } from '../api/messages';
import { useResource } from '../hooks/useResource';

export default function MessageButton() {
  const { t } = useTranslation('navigation');
  const count = useResource<{ unread: number }>('/management/messages/unread');
  const refresh = useEffectEvent(() => count.reload());
  useEffect(() => {
    const refreshVisible = () => { if (!document.hidden) refresh(); };
    const interval = window.setInterval(refreshVisible, 60_000);
    document.addEventListener('visibilitychange', refreshVisible);
    window.addEventListener('focus', refreshVisible);
    window.addEventListener(messageReadEvent, refreshVisible);
    return () => {
      window.clearInterval(interval);
      document.removeEventListener('visibilitychange', refreshVisible);
      window.removeEventListener('focus', refreshVisible);
      window.removeEventListener(messageReadEvent, refreshVisible);
    };
  }, []);

  const unread = count.data?.unread ?? 0;
  const label = unread > 0 ? t('messagesUnread', { count: unread }) : t('pages.messages');
  return <Tooltip title={label}>
    <IconButton size="small" aria-label={label} component={Link} to="/account/messages">
      <Badge color="primary" badgeContent={unread} max={99}><NotificationsOutlined fontSize="small" /></Badge>
    </IconButton>
  </Tooltip>;
}
