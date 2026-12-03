import { useState } from 'react';
import BadgeOutlined from '@mui/icons-material/BadgeOutlined';
import IconButton from '@mui/material/IconButton';
import Menu from '@mui/material/Menu';
import MenuItem from '@mui/material/MenuItem';
import Tooltip from '@mui/material/Tooltip';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { useSession } from '../router/session';
import { orgPath } from '../router/workspaceContext';

export default function DutyMenu() {
  const { t } = useTranslation('navigation');
  const { me, actingOrgId } = useSession();
  const [anchor, setAnchor] = useState<HTMLElement | null>(null);
  const current = me.duties.find((duty) => duty.organization_id === actingOrgId);
  const label = t('scope.quickSelect');
  if (!me.duties.length) return null;

  return <>
    <Tooltip title={current ? label + ' · ' + current.name : label}>
      <IconButton size="small" aria-label={label} aria-haspopup="menu" aria-expanded={Boolean(anchor)}
        aria-controls={anchor ? 'duty-menu' : undefined} onClick={(event) => setAnchor(event.currentTarget)}>
        <BadgeOutlined fontSize="small" />
      </IconButton>
    </Tooltip>
    <Menu id="duty-menu" anchorEl={anchor} open={Boolean(anchor)} onClose={() => setAnchor(null)}
      slotProps={{ list: { 'aria-label': label } }}>
      {me.duties.map((duty) => (
        <MenuItem key={duty.organization_id} component={Link} to={orgPath(duty.organization_id)}
          selected={duty.organization_id === actingOrgId} onClick={() => setAnchor(null)}
          sx={{ whiteSpace: 'normal', overflowWrap: 'anywhere', maxWidth: '85vw', display: 'block' }}>
          {duty.name}
        </MenuItem>
      ))}
    </Menu>
  </>;
}
